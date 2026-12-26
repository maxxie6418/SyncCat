// After both production builds: node tests/source-waiting.browser.mjs [dist-web] [dist]
// Exercise a cold reopen using only local fixtures for the engine and the files.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const [webDir = 'dist-web', desktopDir = 'dist'] = process.argv.slice(2);
const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });
const origin = 'https://fixture.invalid';
const empty = { items: [], recent: [], records: [], batches: [], partial: false, total: 0 };
const entry = { name: 'notes.txt', path: 'notes.txt', directory: false, size: 300, modifiedAt: Date.now() };
const transfer = { space: 'A', path: entry.path, direction: 'receive', state: 'syncing', size: 300, done: 150, rate: 200 };
const waiting = { space: 'A', path: entry.path, direction: 'receive', state: 'source-waiting', reason: 'awaiting-device' };
const label = '等待来源设备';

async function exercise(web) {
  const page = await browser.newPage({ viewport: { width: 1240, height: 820 } });
  page.setDefaultTimeout(7000);
  const errors = [], queries = [];
  page.on('pageerror', error => errors.push(error.message));
  const folder = { id: 'A', label: '工作', path: 'A', paused: false, state: 'syncing', type: 'sendreceive' };
  const source = { id: 'B', name: 'Office', connected: true, tailnetOnline: true };
  const others = [];
  const queue = { ...empty, items: [transfer] };
  function snapshot() {
    const observedAt = new Date().toISOString();
    const peer = { deviceId: 'B', state: 'valid', observedAt, completion: 100, needItems: 0, needDeletes: 0 };
    return { engineState: 'ready', deviceId: 'LOCAL', networkState: 'online', deviceName: '本机', observedAt,
      activityAvailable: true, invitations: [], pendingDevices: [], devices: [source, ...others],
      spaces: [{ ...folder, peers: [peer] }] };
  }
  function native(query) {
    if (query.kind === 'errors') queries.push(query.space);
    return query.kind === 'focus' ? { paths: [] } : empty;
  }
  await page.route('**/*', route => {
    const { origin: host, pathname, searchParams } = new URL(route.request().url());
    if (host !== origin) return route.abort();
    if (/^\/(web\.html|index\.html|tray\.html|assets\/[\w.-]+)$/.test(pathname)) {
      return route.fulfill({ path: join(web ? webDir : desktopDir, pathname) });
    }
    if (!web || !pathname.startsWith('/api/')) return route.abort();
    const send = json => route.fulfill({ json });
    if (pathname.startsWith('/api/auth/')) return send({ signedIn: true });
    if (pathname.endsWith('/workspace')) return send(snapshot());
    if (pathname.endsWith('/activity/queue')) return send(queue);
    if (pathname.endsWith('/native/query')) return send(native(route.request().postDataJSON()));
    if (pathname.endsWith('/files/access')) return send({ mode: 'read' });
    if (pathname.endsWith('/files')) return send({ items: [entry] });
    if (pathname.endsWith('/file')) return searchParams.get('view') === 'info' ? send(entry)
      : route.fulfill({ body: 'text', headers: { ETag: '"v1"', 'Content-Type': 'text/plain' } });
    return send(empty);
  });
  if (!web) {
    await page.exposeFunction('command', (command, args) => {
      if (command === 'snapshot') return snapshot();
      if (command === 'tray_state') return { ...snapshot(), queue: queue.items, recent: [] };
      if (command === 'activity_queue') return queue;
      if (command === 'native_query') return native(args.query);
      if (command === 'local_file') {
        if (args.request.action === 'list') return { items: [entry] };
        if (args.request.action === 'info') return entry;
        if (args.request.action === 'preview') return { text: 'text', tag: '"v1"' };
      }
      return command.startsWith('activity_') ? empty : null;
    });
    await page.addInitScript(() => {
      window.isTauri = true;
      window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener() {} };
      window.__TAURI_INTERNALS__ = { metadata: { currentWindow: { label: 'main' } }, transformCallback: fn => fn,
        invoke: (command, args) => window.command(command, ['native_query', 'local_file'].includes(command) ? args : null) };
    });
  }
  const button = name => page.getByRole('button', { name, exact: true });
  const open = name => page.locator('.nav-item').filter({ hasText: name }).click();
  const refresh = () => page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  const badge = scope => page.locator(scope + ' .badge.tone-waiting').filter({ hasText: label }).waitFor();
  const task = page.locator('.task-row');
  await page.goto(origin + (web ? '/web.html' : '/index.html'));
  await task.getByText('传输中', { exact: true }).waitFor();
  // A stale queue sample must not override a newer space-wide waiting state.
  source.connected = false;
  folder.state = waiting.state;
  await page.reload();
  await badge('.task-row');
  await task.getByText('等待中 1').waitFor();
  assert.doesNotMatch(await task.innerText(), /传输中|200 B|50%/);
  await badge('.overview-table');
  await page.locator('.identity').getByText(label).waitFor();
  assert.equal(await page.locator('.app-logo').getAttribute('title'), '等待连接');
  assert.equal(await page.locator('.issue-count').count(), 0);

  queue.items = [waiting];
  await task.click();
  const row = page.locator('.activity-queue-file').filter({ hasText: entry.path });
  await badge('.activity-queue-file');
  await badge('.transfer-queue');
  const filter = page.getByLabel('按队列状态筛选');
  await filter.selectOption(waiting.state);
  assert.match(await row.innerText(), /等待可提供此文件的设备/);
  await button('查看任务 ' + entry.path).click();
  const dialog = page.locator('dialog[open]');
  await dialog.getByText(label, { exact: true }).waitFor();
  assert.equal(await dialog.getByText('优先下载').count(), 0);
  await dialog.getByRole('button', { name: '关闭', exact: true }).last().click();
  await filter.selectOption('syncing');
  assert.equal(await row.count(), 0);

  await open('内容浏览');
  await page.locator('.console-list-button').filter({ hasText: entry.name }).first().click();
  await badge('.file-facts');
  await page.locator('.file-facts').getByText('同步未连接').waitFor();
  await open('网络状态');
  await page.getByLabel('筛选传输状态').selectOption(waiting.state);
  await badge('.network-table');
  await open('同步空间');
  await badge('.sp-entry');
  await badge('.sp-title');
  assert.equal(await page.locator('.sp-inline-issue, .sp-track').count(), 0);
  assert.doesNotMatch(await page.locator('.sp-detail').innerText(), /项文件错误|已追平|处理失败/);

  // A partial error list is inspectable without asserting an exact count.
  Object.assign(folder, { errorsPending: true, state: 'sync-waiting' });
  await refresh();
  await button('核对文件状态').click();
  await dialog.getByText('本页没有可显示的记录。').waitFor();
  assert.deepEqual(queries, ['A']);
  await dialog.getByRole('button', { name: '关闭', exact: true }).last().click();
  assert.equal(await page.locator('.sp-inline-issue').count(), 0);
  Object.assign(folder, { errorsPending: false, issue: '本地目录不可读', errorCount: 1 });
  await refresh();
  await button('查看 1 项文件错误').waitFor();
  await page.locator('.sp-title').getByText('空间异常').waitFor();
  Object.assign(folder, { paused: true, issue: '', errorCount: 0, state: waiting.state });
  await refresh();
  await page.locator('.sp-title').getByText('已暂停').waitFor();

  // Other devices may reconnect before this file has a source.
  folder.paused = false;
  others.push({ id: 'C', name: 'Other', connected: true });
  await refresh();
  await badge('.sp-title');
  await page.locator('.app-logo[title="等待连接"]').waitFor();
  source.connected = true;
  folder.state = 'syncing';
  queue.items = [waiting, { ...transfer, path: 'other.txt' }];
  await refresh();
  await page.locator('.sp-title').getByText('同步中').waitFor();
  await page.locator('.app-logo[title="正常"]').waitFor();
  await open('总概览');
  await task.getByText(/传输中 1 · 等待中 1/).waitFor();
  await task.click();
  await badge('.activity-queue-file');
  await page.locator('.activity-queue-file').filter({ hasText: 'other.txt' }).getByText('传输中').waitFor();
  queue.items = [transfer];
  await page.locator('.activity-view').getByRole('button', { name: '刷新', exact: true }).click();
  await row.getByText('传输中').waitFor();
  assert.match(await row.innerText(), /50%/);

  if (!web) {
    source.connected = false;
    folder.state = waiting.state;
    queue.items = [waiting];
    await page.setViewportSize({ width: 310, height: 460 });
    await page.goto(origin + '/tray.html');
    await page.locator('.tray-task-status.tone-waiting').filter({ hasText: label }).waitFor();
    await page.locator('.app-logo[title="等待连接"]').waitFor();
    assert.equal(await page.locator('.tray-meter, .tray-error').count(), 0);
    assert(await page.locator('.tray-row').evaluate(el => el.scrollWidth <= el.clientWidth + 1));
  }
  assert.deepEqual(errors, []);
  await page.close();
}

try {
  await exercise(true);
  await exercise(false);
  console.log('Web, desktop and tray source wait states passed.');
} finally { await browser.close(); }
