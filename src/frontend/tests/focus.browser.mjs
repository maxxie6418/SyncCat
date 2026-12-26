// node tests/focus.browser.mjs [dist-web] [dist] or node tests/focus.browser.mjs --dev
// Exercise the desktop and Web entry points. No real nodes or files are accessed.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const [webDir = 'dist-web', desktopDir = 'dist'] = process.argv.slice(2);
const dev = webDir === '--dev';
const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });
let server, origin = 'https://fixture.invalid';

async function exercise(web) {
  const page = await browser.newPage({ viewport: { width: 1220, height: 760 } });
  page.setDefaultTimeout(10000);
  const errors = [], calls = [], lookups = [], priorities = [];
  const paths = new Set();
  let granted = 'write', expired = false, stalePeer = false, verification = false;
  let competing = false, priorityUntil;
  page.on('pageerror', error => errors.push(error.message));
  const stats = { space: 'A', path: '笔记/交接.md' };
  const snapshot = () => {
    const observedAt = new Date().toISOString();
    const peers = [{ deviceId: 'remote', state: 'valid', observedAt, stale: stalePeer,
      completion: 100, needItems: 0, needDeletes: 0 }];
    return { engineState: 'ready', deviceId: 'LOCAL', deviceName: '本机', observedAt, activityAvailable: true,
      devices: [{ id: 'remote', name: 'Office', connected: true }], onlineDeviceCount: 1, invitations: [], pendingDevices: [],
      spaces: [{ id: 'A', path: 'A', label: '工作', type: 'sendreceive', paused: false, state: 'idle', peers,
        priorityCandidate: competing && !priorityUntil, priorityUntil },
      { id: 'B', path: 'B', label: '相册', type: 'sendreceive', paused: false, state: 'idle',
        priorityCandidate: competing && !priorityUntil }] };
  };
  function native(query) {
    const { kind, path, space } = query;
    if (kind === 'priority_begin' || kind === 'priority_cancel') {
      priorities.push({ kind, space, verification });
      verification = false;
      priorityUntil = kind === 'priority_begin' ? Date.now() + 30000 : undefined;
      return true;
    }
    if (kind === 'focus') return { paths: space === 'A' ? [...paths] : [], readOnly: granted !== 'write' };
    if (kind?.startsWith('focus_')) {
      calls.push({ kind, path, space, verification });
      verification = false;
      if (kind === 'focus_add') paths.add(path);
      if (kind === 'focus_remove') paths.delete(path);
      return true;
    }
    return { items: [] };
  }
  function lookup({ space, path }) {
    lookups.push({ space, path });
    return { at: Date.now() - (expired ? 30000 : 0), state: 'matched', devices: { remote: 'available' } };
  }
  const files = path => ({ items: path ? [] : [{ name: '笔记', path: '笔记', directory: true, size: 0, modifiedAt: Date.now() }] });
  const versions = { versions: [], conflicts: [], writable: true, policy: 'simple' };
  const empty = { items: [], recent: [], batches: [], records: [], total: 0, partial: false };
  await page.route('**/*', route => {
    const { origin: host, pathname, searchParams } = new URL(route.request().url());
    if (host !== origin) return route.abort();
    if (!pathname.startsWith('/api/')) {
      if (dev) return route.continue();
      return /^\/(web\.html|index\.html|assets\/[\w.-]+)$/.test(pathname)
        ? route.fulfill({ path: join(web ? webDir : desktopDir, pathname) }) : route.abort();
    }
    if (!web) { errors.push('Desktop requested ' + pathname); return route.abort(); }
    const send = json => route.fulfill({ json });
    if (pathname.startsWith('/api/auth/')) return send({ signedIn: true });
    if (pathname.endsWith('/workspace')) return send(snapshot());
    if (pathname.endsWith('/files/access')) return send({ mode: granted });
    if (pathname.endsWith('/files')) return send(files(searchParams.get('path')));
    if (pathname.endsWith('/file/availability')) return send(lookup(Object.fromEntries(searchParams)));
    if (pathname.endsWith('/verify')) {
      verification = route.request().postDataJSON().password === 'fixture';
      return send({});
    }
    if (pathname.includes('/native/')) {
      const query = route.request().postDataJSON();
      if (/^(focus_|priority_)/.test(query.kind) && !pathname.endsWith('/apply')) errors.push('Unexpected write to ' + pathname);
      if (granted === 'hidden' || (pathname.endsWith('/apply') && granted !== 'write')) {
        return route.fulfill({ status: 403, json: { error: '此空间已撤销访问权限。' } });
      }
      return send(native(query));
    }
    if (pathname.endsWith('/versions')) return send(versions);
    return send(empty);
  });
  if (!web) {
    await page.exposeFunction('command', (command, args) => {
      if (command === 'snapshot') return snapshot();
      if (command === 'native_query') return native(args.query);
      if (command === 'cloud') return { available: true, accounts: [], tasks: [] };
      if (command === 'local_recovery') return versions;
      if (command === 'local_file') return args.request.action === 'availability'
        ? lookup(args.request) : files(args.request.path);
      return command.startsWith('activity_') ? empty : null;
    });
    await page.addInitScript(() => {
      window.isTauri = true;
      window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener() {} };
      window.__TAURI_INTERNALS__ = { metadata: { currentWindow: { label: 'main' } }, transformCallback: fn => fn,
        invoke: (command, args) => window.command(command, ['native_query', 'local_file'].includes(command) ? args : null) };
    });
  }
  await page.goto(origin + (web ? '/web.html' : '/index.html'));
  const button = name => page.getByRole('button', { name, exact: true });
  const click = name => button(name).click();
  const dialog = page.locator('dialog[open]');
  async function apply(action) {
    await click(action);
    if (web) {
      await dialog.getByLabel('管理员密码').fill('fixture');
      await click('确认');
      await dialog.waitFor({ state: 'hidden' });
    }
  }
  await click('恢复管理');
  await page.getByRole('heading', { name: '恢复管理' }).waitFor();
  if (web) assert.equal(await button('云端存储').count(), 0);
  else { await click('云端存储'); await page.locator('.cloud-view').waitFor(); }
  await click('内容浏览');
  await apply('关注空间');
  await button('取消关注').waitFor();
  await apply('取消关注');
  await button('关注空间').waitFor();
  await page.locator('.console-list-button').filter({ hasText: '笔记' }).click();
  if (web) {
    await click('关注目录');
    await click('取消');
    assert.equal(calls.length, 2);
  }
  await apply('关注目录');
  await button('取消关注').waitFor();
  await click('同步空间');
  await page.locator('.sp-focus').getByText('笔记').waitFor();
  await apply('快扫');
  await apply('取消关注');
  await page.locator('.sp-focus').waitFor({ state: 'hidden' });
  assert.deepEqual(calls, [
    ['focus_add', ''], ['focus_remove', ''], ['focus_add', '笔记'], ['focus_scan', '笔记'], ['focus_remove', '笔记'],
  ].map(([kind, path]) => ({ kind, path, space: 'A', verification: web })));

  await click('同步检测');
  await dialog.getByText('对端索引已追平').waitFor();
  await dialog.getByLabel('文件相对路径').fill(stats.path);
  await click('核验单个文件');
  await dialog.getByText('持有当前版本').waitFor();
  assert.deepEqual(lookups.at(-1), stats);
  expired = true;
  await click('重新核验');
  await dialog.getByText('暂无法确认').waitFor();
  assert.equal(await dialog.getByText('持有当前版本').count(), 0);
  expired = false;
  await click('重新核验');
  await dialog.getByText('持有当前版本').waitFor();
  stalePeer = true;
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await dialog.getByText('暂无法确认').waitFor();
  stalePeer = false;
  await page.keyboard.press('Escape');
  await dialog.getByText('对端索引已追平').waitFor();
  assert.equal(await dialog.getByLabel('文件相对路径').inputValue(), stats.path);
  await click('核验单个文件');
  await dialog.getByText('持有当前版本').waitFor();
  await click('关闭');
  await dialog.getByText('对端索引已追平').waitFor();
  await click('关闭弹窗');
  await dialog.waitFor({ state: 'hidden' });

  assert.equal(await button('本次优先接收').count(), 0);
  competing = true;
  await click('刷新空间列表');
  await click('本次优先接收');
  await click('取消');
  assert.deepEqual(priorities, []);
  for (const [action, next] of [['本次优先接收', '结束优先'], ['结束优先', '本次优先接收']]) {
    await click(action);
    if (web) await dialog.getByLabel('管理员密码').fill('fixture');
    else assert.equal(await dialog.locator('input[type=password]').count(), 0);
    await click('确认');
    await dialog.waitFor({ state: 'hidden' });
    await button(next).waitFor();
  }
  assert.deepEqual(priorities, ['priority_begin', 'priority_cancel'].map(kind => ({ kind, space: 'A', verification: web })));
  competing = false;
  await click('刷新空间列表');
  await button('本次优先接收').waitFor({ state: 'hidden' });

  if (web) {
    // Lose write access while a confirmation is open, then lose read access
    // between opening the confirmation and submitting a new operation.
    paths.add('笔记');
    await click('内容浏览');
    await button('关注空间').waitFor();
    await click('同步空间');
    await click('快扫');
    await dialog.getByLabel('管理员密码').fill('fixture');
    granted = 'read';
    await dialog.waitFor({ state: 'hidden' });
    assert.equal(await page.locator('.sp-focus').count(), 0);
    await click('内容浏览');
    await page.getByText('只读', { exact: true }).waitFor();
    assert.equal(await button('关注空间').count(), 0);
    granted = 'write';
    await click('同步空间');
    await click('取消关注');
    await dialog.getByLabel('管理员密码').fill('fixture');
    granted = 'hidden';
    await click('确认');
    await dialog.waitFor({ state: 'hidden' });
    await page.getByText('此空间已撤销访问权限。').waitFor();
    assert.equal(calls.length, 5);
    assert(paths.has('笔记'));
    await click('内容浏览');
    await page.getByText('此空间已关闭网页文件访问').waitFor();
    assert.equal(await button('关注目录').count(), 0);
  }
  assert.deepEqual(errors, []);
  await page.close();
}

try {
  if (dev) {
    const { createServer } = await import('vite');
    server = await createServer({ cacheDir: 'node_modules/.vite-focus', server: {
      host: '127.0.0.1', port: 14920, strictPort: false, hmr: false,
    } });
    await server.listen();
    origin = new URL(server.resolvedUrls.local[0]).origin;
  }
  await exercise(false);
  await exercise(true);
  console.log((dev ? 'Dev' : 'Production') + ' desktop and Web focus, permission loss, single-file checks, priority and navigation passed.');
} finally {
  await server?.close();
  await browser.close();
}
