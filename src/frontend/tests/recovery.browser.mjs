// Run node tests/recovery.browser.mjs [dist-web] [dist] after building both targets.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });
const origin = 'https://fixture.invalid';
const [webDir = 'dist-web', desktopDir = 'dist'] = process.argv.slice(2);
const at = Date.now();
const spaces = ['A', 'B'].map(id => ({ id, label: '资料' + id, path: id, state: 'idle', devices: [] }));
const snapshot = { engineState: 'ready', deviceId: 'local', deviceName: 'test', spaces, devices: [],
  onlineDeviceCount: 0, pendingDevices: [], invitations: [], observedAt: new Date().toISOString() };
const errors = [];
const conflict = (dir, i, original = 'note.txt') => ({ original: dir + '/' + original,
  path: dir + '/note.sync-conflict-20261226-12345' + i + '-ABCDEFG.txt', modifiedAt: at });
const items = [conflict('a', 1), conflict('b', 2), conflict('b', 3)];
const button = (page, name) => page.getByRole('button', { name, exact: true });

async function fixture(web) {
  const page = await browser.newPage({ viewport: { width: 960, height: 670 } });
  page.setDefaultTimeout(5000);
  page.on('pageerror', reason => errors.push(reason.message));
  const events = [];
  const version = { id: 'old', reason: 'sync', path: 'note.txt', archivedAt: at, modifiedAt: at, size: 12 };
  const state = { stale: false, verified: false, readOnly: false, cancelOnce: true, changed: false };
  const created = [];
  async function recover(request) {
    const { action, space, path } = request;
    events.push(request);
    if (action === 'versions') return { versions: [{ ...version, space }, ...created], writable: !state.readOnly, policy: 'simple' };
    if (action === 'conflicts') return { conflicts: items };
    if (action === 'review') return {
      source: state.changed && path === items[1].path ? 'changed' : 'other', target: 'current',
      targetSize: 44, sourceSize: 9, sourceModified: at, targetModified: at,
    };
    if (action === 'preview') return { text: request.revision };
    if (action === 'export') {
      if (state.cancelOnce) { state.cancelOnce = false; return false; }
      return true;
    }
    if (action === 'export_conflicts') return true;
    if (action === 'resolve' || action === 'restore') {
      if (state.stale) throw new Error('版本不匹配');
      if (path === items[0].path && state.pending) { state.started.resolve(); await state.pending.promise; }
      const archive = { ...version, id: 'app-' + created.length, space, reason: action === 'restore' ? 'restore' : 'conflict' };
      created.push(archive);
      return { archives: [archive] };
    }
    throw new Error('Unexpected operation ' + action);
  }
  await page.route('**/*', async route => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname;
    if (url.origin !== origin) return route.abort();
    if (path.startsWith('/api/')) {
      if (!web) { errors.push('Desktop called HTTP ' + path); return route.abort(); }
      const answer = json => route.fulfill({ json });
      if (path.startsWith('/api/auth/')) return answer({ signedIn: true });
      if (path.endsWith('/workspace')) return answer(snapshot);
      const opts = Object.fromEntries(url.searchParams);
      if (path.endsWith('/versions')) return answer(await recover({ action: opts.review ? 'review' : opts.view, ...opts }));
      if (path.endsWith('/file')) return route.fulfill({ body: opts.revision || 'unknown' });
      if (path.endsWith('/verify')) {
        state.verified = true;
        assert.equal(req.postDataJSON().password, 'fixture');
        return answer({});
      }
      if (path.endsWith('/conflict/export')) {
        await recover({ action: 'export_conflicts', ...opts, ...req.postDataJSON() });
        return route.fulfill({ body: 'fixture', contentType: 'application/zip' });
      }
      if (path.endsWith('/conflict')) {
        assert(state.verified);
        return answer(await recover({ action: 'resolve', ...opts, ...req.postDataJSON() }));
      }
      return answer({ items: [], records: [], total: 0 });
    }
    if (/^\/(web\.html|index\.html|assets\/[\w.-]+)$/.test(path)) {
      return route.fulfill({ path: join(web ? webDir : desktopDir, path) });
    }
    return route.abort();
  });
  if (!web) {
    await page.exposeFunction('recoveryStub', recover);
    await page.addInitScript(data => {
      window.isTauri = true;
      window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener() {} };
      window.__TAURI_INTERNALS__ = {
        metadata: { currentWindow: { label: 'main' } }, transformCallback: fn => fn,
        async invoke(command, args) {
          if (command === 'local_recovery') return window.recoveryStub(args.request);
          if (command === 'snapshot') return data;
          if (command === 'tailnet_status') return { state: 'disabled' };
          if (command === 'activity_queue' || command === 'activity_query') return { items: [] };
          if (command === 'update_status') return { phase: 'idle' };
          return null;
        },
      };
    }, snapshot);
  }
  await page.goto(origin + (web ? '/web.html' : '/index.html'));
  await button(page, '恢复管理').click();
  await button(page, '逐行对比').waitFor();
  return { page, events, state };
}

async function single() {
  const { page, state, events } = await fixture(false);
  const dialog = page.getByRole('dialog');
  const click = name => button(page, name).click();
  assert.equal(await page.getByText(/冷备快照|管理员密码/).count(), 0);
  await click('逐行对比');
  await page.locator('.archive-diff .added').getByText('+ other').waitFor();
  await button(page, '导出').first().click();
  assert.equal(events.at(-1).revision, 'current');
  await button(page, '导出').last().click();
  await page.getByText('已导出').waitFor();
  assert.equal(events.at(-1).revision, 'other');
  state.stale = true;
  await click('保留当前文件');
  assert.equal(await dialog.locator('input[type=password]').count(), 0);
  await click('确认');
  await page.getByText('版本不匹配').waitFor();
  assert(await button(page, '保留冲突副本').isDisabled());
  state.stale = false;
  await click('重新核对');
  await click('保留冲突副本');
  await click('确认');
  await page.getByText(/查看本次归档/).click();
  await page.locator('.archive-detail').waitFor();
  await click('跨空间检索');
  await page.getByLabel('搜索归档路径').fill('note');
  await page.locator('.archive-row').filter({ hasText: '资料B' }).first().click();
  assert.equal(await page.getByLabel('恢复来源空间').inputValue(), 'B');
  await click('导出版本');
  await page.getByText('已导出', { exact: true }).waitFor();
  assert.equal(events.at(-1).path, 'note.txt');
  assert.equal(events.at(-1).space, 'B');
  assert.equal(events.at(-1).revision, 'other');
  await click('恢复到原位置');
  await dialog.getByText(/恢复会进入同步/).waitFor();
  await click('确认');
  await page.getByText(/查看本次归档/).waitFor();
  const saved = events.find(entry => entry.action === 'restore');
  assert.deepEqual(saved.review, { source: 'other', target: 'current' });
  assert.equal(saved.space, 'B');
  await page.close();
}

async function batch(web) {
  const { page, state, events } = await fixture(web);
  const dialog = page.getByRole('dialog');
  const click = name => button(page, name).click();
  const writes = () => events.filter(entry => entry.action === 'resolve');
  const operation = page.getByLabel('批量操作', { exact: true });
  await click('全选');
  await click('批量预览（3）');
  await operation.selectOption('conflict');
  assert.equal(await dialog.getByText(/当前 · 44 B/).count(), 3);
  assert.equal(await dialog.getByText(/副本 · 9 B/).count(), 3);
  assert(await button(page, '确认处理（3 项）').isDisabled());
  await operation.selectOption('export');
  await click('导出 ZIP（3 项）');
  await click('完成');
  const zip = events.find(entry => entry.action === 'export_conflicts');
  assert.equal(zip.items.length, 3);
  assert.deepEqual(zip.items[0].review, { source: 'other', target: 'current' });
  assert.equal(writes().length, 0);
  await click('批量预览（3）');
  await operation.selectOption('original');
  if (web) await dialog.locator('[name=password]').fill('fixture');
  state.pending = Promise.withResolvers();
  state.started = Promise.withResolvers();
  await click('确认处理（3 项）');
  const timeout = setTimeout(() => state.started.reject(new Error('批量处置未按预期开始')), 5000);
  try { await state.started.promise; } finally { clearTimeout(timeout); }
  await click('停止后续操作');
  state.pending.resolve();
  await click('重新预览未完成项');
  assert.equal(writes().length, 1);
  await button(page, '确认处理（2 项）').waitFor();
  state.changed = true;
  if (web) await dialog.locator('[name=password]').fill('fixture');
  await click('确认处理（2 项）');
  await dialog.getByText(/预览后文件已改变/).waitFor();
  assert.equal(writes().length, 2);
  await click('重新预览未完成项');
  await button(page, '确认处理（1 项）').waitFor();
  if (web) await dialog.locator('[name=password]').fill('fixture');
  await click('确认处理（1 项）');
  await click('完成');
  assert.equal(writes().length, 3);
  assert.equal(writes()[2].review.source, 'changed');
  assert.equal(new Set(writes().map(row => row.path)).size, 3);
  await page.close();
}

try {
  await single();
  await batch(false);
  await batch(true);
  assert.deepEqual(errors, []);
  console.log('Desktop recovery, stale write guards, Web and desktop batch export, cancellation and reviewed retry passed.');
} finally {
  await browser.close();
}
