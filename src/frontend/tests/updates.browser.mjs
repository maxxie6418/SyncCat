// After building both targets: node tests/updates.browser.mjs [dist-web] [dist]
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const [webDir = 'dist-web', desktopDir = 'dist'] = process.argv.slice(2);
const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });
const origin = 'https://fixture.invalid';
const empty = { items: [], recent: [], records: [], invitations: [], devices: [], total: 0 };
const snapshot = { ...empty, engineState: 'ready', deviceId: 'Local', observedAt: new Date().toISOString(),
  spaces: [{ id: 'A', path: 'A', label: '工作', state: 'idle', type: 'sendreceive' }], pendingDevices: [] };
const entry = { name: 'note.txt', path: 'note.txt', size: 3, preview: 'text', modifiedAt: Date.now() };
const version = 'v1.2.3';
const validPackage = 'SyncCat-' + version + '-linux-amd64-docker.tar.gz';
const limited = 'GitHub 暂时限流，请在 14:55:23 后重试。';

async function fixture(kind) {
  const web = kind === 'web' || kind === 'legacy';
  const page = await browser.newPage({ viewport: { width: 1120, height: 768 } });
  const errors = [];
  const state = { supported: true, available: true, canCheck: true, canInstall: true,
    pinnedUpdate: kind !== 'legacy', offlineImport: kind !== 'legacy', phase: 'idle', kind };
  const checks = [], uploads = [], installs = [], imports = [];
  const release = Promise.withResolvers();
  page.setDefaultTimeout(7000);
  page.on('pageerror', error => errors.push(error.message));
  await page.route('**/*', async route => {
    const req = route.request();
    const { origin: host, pathname, search } = new URL(req.url());
    if (host !== origin) { errors.push('external request ' + host); return route.abort(); }
    if (/^\/(web\.html|index\.html|assets\/[\w.-]+)$/.test(pathname)) {
      return route.fulfill({ path: join(web ? webDir : desktopDir, pathname) });
    }
    if (!web) return route.abort();
    const send = json => route.fulfill({ json });
    if (pathname.startsWith('/api/auth/')) return send({ signedIn: true });
    if (pathname.endsWith('/workspace')) return send(snapshot);
    if (pathname.endsWith('/tailnet')) return send({ enabled: false, state: 'off' });
    if (pathname.endsWith('/files/access')) return send({ mode: 'write' });
    if (pathname.endsWith('/files')) return send({ items: [entry] });
    if (pathname.endsWith('/file')) return search.includes('view=info') ? send(entry) : route.fulfill({ body: 'abc', headers: { ETag: '"v1"', 'Content-Type': 'text/plain' } });
    if (pathname === '/api/console/update/credential') return send(req.method() === 'POST' ? 'saved' : 'none');
    if (pathname === '/api/console/update/check') {
      checks.push(search);
      if (checks.length === 3) return route.fulfill({ status: 429, json: {
        error: limited, retryAt: Math.floor(Date.now() / 1000) + 60,
      } });
      return send({ ...state, phase: 'available', version, localCheck: true, retryAt: 0, error: '' });
    }
    if (pathname === '/api/console/update/offline') {
      const headers = req.headers();
      uploads.push({ type: headers['content-type'], data: req.postDataBuffer()?.toString() });
      if (uploads.length === 1) return route.fulfill({ status: 422, json: { error: '管理员密码有误。' } });
      await release.promise;
      Object.assign(state, { phase: 'waiting', version });
      return send({ ...state, phase: 'checking' });
    }
    if (pathname === '/api/console/update') {
      if (req.method() === 'POST') {
        installs.push(req.postDataJSON());
        return route.fulfill({ status: 409, json: { error: '版本暂时不可用。' } });
      }
      return send(state);
    }
    return send(empty);
  });
  if (!web) {
    await page.exposeFunction('updater', (command, args) => {
      if (command === 'snapshot') return snapshot;
      if (command === 'update_status') return state;
      if (command === 'update_start') {
        checks.push(args.refresh);
        if (checks.length === 1) return Object.assign(state, { phase: 'current' });
        return Object.assign(state, { phase: 'idle', retryAt: Math.floor(Date.now() / 1000) + 60, error: limited });
      }
      if (command === 'update_import') {
        imports.push(args);
        if (imports.length === 1) return state; // native cancellation
        if (imports.length === 2) return '更新清单验签失败';
        return Object.assign(state, { phase: 'waiting', version, error: '' });
      }
      if (command === 'tailnet_status') return { enabled: false, state: 'off' };
      return command.startsWith('activity_') ? empty : null;
    });
    await page.addInitScript(() => {
      window.isTauri = true;
      window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener() {} };
      window.__TAURI_INTERNALS__ = { metadata: { currentWindow: { label: 'main' } }, transformCallback: fn => fn,
        async invoke(command, args) {
          const result = await window.updater(command, command.startsWith('update_') ? args : null);
          if (typeof result === 'string') throw result;
          return result;
        } };
    });
  }
  await page.goto(origin + (web ? '/web.html' : '/index.html'));
  const button = name => page.getByRole('button', { name, exact: true });
  async function settings() {
    await button('系统设置').click();
    await page.getByRole('tab', { name: '引擎与运行' }).click();
    await page.locator('.about-update').waitFor();
  }
  await settings();
  const dialog = page.getByRole('dialog');
  const close = async () => {
    assert.deepEqual(errors, []);
    await page.close();
  };
  return { page, state, settings, button, dialog, checks, installs, uploads, imports, release, close };
}

async function runWeb(legacy) {
  const { page, button, dialog, checks, installs, uploads, release, close } = await fixture(legacy ? 'legacy' : 'web');
  const password = dialog.getByLabel('管理员密码');
  if (legacy) {
    await button('升级说明').click();
    await dialog.getByText(/更新容器不会替换/).waitFor();
    assert.equal(await dialog.getByText(/install-updater.py/).count(), 0);
    await button('关闭').click();
    assert.equal(await button('离线导入').count(), 0);
  }
  await button('检查更新').click();
  await page.getByText('发现新版 ' + version).waitFor();
  await page.getByLabel('跳过缓存').check();
  await button('检查更新').click();
  await button('安装更新').click();
  assert.deepEqual(checks, ['', '?refresh=1']);
  assert.match(await dialog.innerText(), legacy ? /可能与本次检查结果不同/ : /安装 v1\.2\.3/);
  await password.fill('test-input');
  await button('验证并安装').click();
  await dialog.getByText('版本暂时不可用。').waitFor();
  assert.deepEqual(installs, [{ password: 'test-input', version, ...(legacy ? {} : { requirePinned: true }) }]);
  assert.equal(await password.inputValue(), '');
  await button('取消').click();
  if (legacy) return close();

  await button('检查更新').click();
  await page.getByText(limited).waitFor();
  assert(await button('检查更新').isDisabled());
  assert(await button('安装更新').isDisabled());
  await button('离线导入').click();
  await page.setViewportSize({ width: 375, height: 690 });
  assert(await dialog.evaluate(node => node.scrollWidth <= node.clientWidth));
  const manifest = dialog.locator('input[name=manifest]');
  const archive = dialog.locator('input[name=package]');
  const send = async () => { await password.fill('test-input'); await button('上传并安装').click(); };
  const file = (name, buffer) => ({ name, mimeType: 'application/octet-stream', buffer });
  await manifest.setInputFiles(file('synccat-update.json', Buffer.alloc(32769)));
  await archive.setInputFiles(file('wrong.tar.gz', Buffer.from('fixture archive')));
  await send();
  await dialog.getByText(/不超过 32 KiB/).waitFor();
  await manifest.setInputFiles(file('synccat-update.json', Buffer.from('fixture manifest')));
  await send();
  await dialog.getByText(/不超过 256 MiB/).waitFor();
  assert.equal(uploads.length, 0);
  await archive.setInputFiles(file(validPackage, Buffer.from('fixture archive')));
  await send();
  const alert = dialog.getByRole('alert');
  await dialog.getByText('管理员密码有误。').waitFor();
  assert.equal(await alert.evaluate(el => getComputedStyle(el).userSelect), 'text');
  assert.equal(await password.inputValue(), '');
  assert.match(uploads[0].type, /^multipart\/form-data; boundary=/);
  assert.match(uploads[0].data, /name="password"[^]*test-input[^]*name="manifest"; filename="synccat-update.json"[^]*name="package"; filename="SyncCat-v1.2.3-linux-amd64-docker.tar.gz"/);
  await send();
  await button('正在上传并验证…').waitFor();
  assert(await button('取消').isDisabled());
  assert(await archive.isDisabled());
  await page.keyboard.press('Escape');
  assert(await dialog.isVisible());
  await dialog.locator('form').evaluate(form => form.requestSubmit());
  release.resolve();
  await button('等待同步空闲').waitFor();
  assert.equal(uploads.length, 2);
  assert(await button('离线导入').isDisabled());
  await page.setViewportSize({ width: 1120, height: 768 });
  await close();
}

async function runCredential() {
  const { page, state, button, dialog, close } = await fixture('web');
  for (let i = 0; i < 3; i++) await button('检查更新').click();
  await page.getByText(limited).waitFor();
  assert(await button('检查更新').isDisabled());
  Object.assign(state, { retryAt: Math.floor(Date.now() / 1000) + 60, error: limited });
  await button('更新凭据').click();
  await dialog.getByLabel('GitHub 细粒度令牌').fill('test-input');
  await button('验证并保存').click();
  await page.getByText('更新凭据已验证并保存').waitFor();
  await button('检查更新').click();
  await page.getByText('发现新版 ' + version).waitFor();
  await close();
}

async function runDraft() {
  const { page, state, settings, button, close } = await fixture('web');
  await button('检查更新').click();
  await page.getByText('发现新版 ' + version).waitFor();
  Object.assign(state, { phase: 'available', version });
  await button('内容浏览').click();
  await page.locator('.console-list-button').filter({ hasText: entry.name }).first().click();
  await button('编辑文本').click();
  await page.locator('textarea.file-editor').fill('edited');
  await settings();
  await page.getByText(/安装更新前，请先/).waitFor();
  await page.getByText('发现新版 ' + version).waitFor();
  assert(await button('检查更新').isEnabled());
  assert(await button('离线导入').isDisabled());
  assert(await button('安装更新').isDisabled());
  await close();
}

async function runDesktop(kind) {
  const { page, button, dialog, checks, imports, close } = await fixture(kind);
  await button('检查并更新').click();
  await page.getByText('已是最新版本').waitFor();
  await page.getByLabel('跳过缓存').check();
  await button('检查并更新').click();
  await page.getByText(limited).waitFor();
  assert.deepEqual(checks, [false, true]);
  assert(await button('检查并更新').isDisabled());
  await button('离线导入').click();
  assert.match(await dialog.innerText(), kind === 'installer' ? /安装版 .exe/ : /免安装版 .zip/);
  assert.equal(await dialog.locator('input').count(), 0);
  await button('选择文件并安装').click();
  await dialog.waitFor({ state: 'hidden' });
  await button('离线导入').click();
  await button('选择文件并安装').click();
  await dialog.getByText('更新清单验签失败').waitFor();
  await button('选择文件并安装').click();
  await button('等待同步空闲').waitFor();
  assert(await button('离线导入').isDisabled());
  assert.equal(imports.length, 3);
  assert(imports.every(args => !args || Object.keys(args).length === 0));
  await close();
}

try {
  await Promise.all([runWeb(true), runWeb(false), runDraft(), runCredential(), runDesktop('installer'), runDesktop('portable')]);
  console.log('Version pinning, cooldown, refresh, legacy host, drafts, Web upload and Windows offline import passed.');
} finally { await browser.close(); }
