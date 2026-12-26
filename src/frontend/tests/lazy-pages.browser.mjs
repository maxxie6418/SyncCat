// node tests/lazy-pages.browser.mjs [dist-web] [dist] after building both targets.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const [webDir = 'dist-web', desktopDir = 'dist'] = process.argv.slice(2);
const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });
const entry = { name: 'note.txt', path: 'note.txt', size: 3, preview: 'text', modifiedAt: Date.now() };
const empty = { items: [], recent: [], versions: [], conflicts: [], records: [], total: 0 };
const snapshot = { engineState: 'ready', deviceId: 'Local', observedAt: new Date().toISOString(), devices: [],
  spaces: [{ id: 'A', path: 'A', label: '工作', state: 'idle', type: 'sendreceive' }], pendingDevices: [], invitations: [] };

async function exercise(web) {
  const page = await browser.newPage();
  const origin = web ? 'https://fixture.invalid' : 'http://tauri.localhost';
  const scripts = [], errors = [];
  let missing = true;
  const release = Promise.withResolvers();
  page.setDefaultTimeout(6000);
  page.on('pageerror', error => errors.push(error.message));
  const csp = web ? "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"
    : "default-src 'self'; connect-src 'self' ipc: http://ipc.localhost; img-src 'self' data:; style-src 'self' 'unsafe-inline'; object-src 'none'; frame-src 'none'";
  await page.route('**/*', async route => {
    const { origin: host, pathname, searchParams } = new URL(route.request().url());
    if (host !== origin) { errors.push('External dependency ' + host); return route.abort(); }
    if (/^\/(web\.html|index\.html|assets\/[\w.-]+)$/.test(pathname)) {
      if (pathname.endsWith('.js')) scripts.push(pathname);
      if (missing && pathname.includes('/RecoveryPage-')) return route.abort('failed');
      if (pathname.includes('/DevicesView-')) await release.promise;
      return route.fulfill({ path: join(web ? webDir : desktopDir, pathname), headers: { 'Content-Security-Policy': csp } });
    }
    if (!web) { if (pathname.startsWith('/api/')) errors.push('Desktop used HTTP'); return route.abort(); }
    const send = json => route.fulfill({ json });
    if (pathname.startsWith('/api/auth/')) return send({ signedIn: true });
    if (pathname.endsWith('/workspace')) return send(snapshot);
    if (pathname.endsWith('/tailnet')) return send({ enabled: false, state: 'off' });
    if (pathname.endsWith('/files/access')) return send({ mode: 'write' });
    if (pathname.endsWith('/files')) return send({ items: [entry] });
    if (pathname.endsWith('/file')) return searchParams.get('view') === 'info' ? send(entry)
      : route.fulfill({ body: 'abc', headers: { ETag: '"v1"', 'Content-Type': 'text/plain; charset=utf-8' } });
    return send(empty);
  });
  if (!web) await page.addInitScript(({ snapshot, entry, empty }) => {
    window.isTauri = true;
    window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener() {} };
    window.__TAURI_INTERNALS__ = { metadata: { currentWindow: { label: 'main' } }, transformCallback: fn => fn,
      async invoke(command, args) {
        if (command === 'snapshot') return structuredClone(snapshot);
        if (command === 'tailnet_status') return { enabled: false, state: 'off' };
        if (command === 'update_status') return { phase: 'idle' };
        if (command === 'cloud') return { available: true, accounts: [], tasks: [] };
        if (command === 'local_file') {
          if (args.request.action === 'list') return { items: [entry] };
          if (args.request.action === 'info') return entry;
          if (args.request.action === 'preview') return { text: 'abc', tag: '"v1"' };
        }
        return command.startsWith('activity_') || command === 'local_recovery' ? empty : null;
      } };
  }, { snapshot, entry, empty });
  const click = name => page.getByRole('navigation', { name: '主导航' }).getByRole('button', { name, exact: true }).click();
  const editor = page.locator('textarea.file-editor');
  await page.goto(origin + (web ? '/web.html' : '/index.html'));
  await page.getByRole('button', { name: '内容浏览', exact: true }).waitFor();
  assert(!scripts.some(path => /\/(BrowserView|RecoveryPage|CloudView|SpacesView|DevicesView)-/.test(path)));
  await click('内容浏览');
  await page.locator('.console-list-button').filter({ hasText: entry.name }).first().click();
  await page.getByRole('button', { name: '编辑文本' }).click();
  await editor.fill('未保存的修改');
  await click('设备管理');
  await page.getByText('正在加载页面…').waitFor();
  await click('同步空间');
  await page.locator('.spaces-view').waitFor();
  release.resolve();
  await click('设备管理');
  await page.locator('.devices-view').waitFor();
  if (!web) {
    await click('云端存储');
    await page.locator('.cloud-view').waitFor();
  }
  await click('恢复管理');
  await page.getByText('无法加载此页面').waitFor();
  await page.getByText(web ? /请检查与服务节点的连接/ : /请检查本机安装文件是否完整/).waitFor();
  missing = false;
  await page.getByRole('button', { name: '重试加载' }).click();
  await page.getByRole('heading', { name: '恢复管理' }).waitFor();
  await click('内容浏览');
  await editor.waitFor();
  assert.equal(await editor.inputValue(), '未保存的修改');
  assert.equal(scripts.some(path => path.includes('/CloudView-')), !web);
  assert.deepEqual(errors, []);
  await page.close();
}

try {
  await Promise.all([exercise(false), exercise(true)]);
  console.log('Local page loading, delayed navigation, failed chunk recovery and draft retention passed.');
} finally { await browser.close(); }
