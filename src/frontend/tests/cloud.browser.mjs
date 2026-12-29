// After npm run build and npm run build:web, run node tests/cloud.browser.mjs [dist-web] [dist].
// The fixture handles all requests locally. No network service or user profile is used.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });
const origin = 'https://fixture.invalid';
const [webDir = 'dist-web', desktopDir = 'dist'] = process.argv.slice(2);
const snapshot = { engineState: 'ready', deviceId: 'local', deviceName: 'test', spaces: [], devices: [],
  onlineDeviceCount: 0, pendingDevices: [], invitations: [], observedAt: new Date().toISOString() };
const errors = [];
const at = '2026-12-26T02:30:00Z';
const status = { available: false, accounts: [], tasks: [] };
const requests = [];
const root = [
  { name: '图册', path: '图册', folder: true, size: -1, modified: at, objectId: 'dir' },
  { name: '项目.txt', path: '项目.txt', folder: false, size: 6, modified: at, objectId: 'txt' },
  { name: 'A.txt', path: 'A.txt', folder: false, size: 6, modified: at, duplicate: true },
  { name: 'a.txt', path: 'a.txt', folder: false, size: 6, modified: at, duplicate: true },
  { name: '文件', path: '文件', unsupported: '请在网盘网页访问此项目。' },
  { name: '本机不能显示的长文件名'.repeat(10), path: 'long' },
];
let delayed;
let cancelPicker = true;
let failGuide = false;
const button = (page, name) => page.getByRole('button', { name, exact: true });
const latest = action => requests.findLast(request => request.action === action);
const task = { id: 'up', account: 'a', name: '项目.txt', action: 'upload', path: '图册', target: 'X:\\项目.txt',
  state: 'running', at, total: 6, bytes: 3 };

async function cloud(request) {
  const { action, id, path } = request;
  if (action === 'status') return status;
  requests.push(request);
  if (action === 'open_guide' && failGuide) throw new Error('无法打开默认浏览器，请复制网址手动访问。\nhttps://console.cloud.google.com/auth/clients');
  if (action === 'list') {
    if (id === 'a' && delayed) return delayed.promise;
    if (path === '图册') return Array.from({ length: 110 }, (_, i) => ({
      name: i + '.png', path: '图册/' + i + '.png', folder: false, modified: at, size: 50,
    }));
    return id === 'a' ? root : [...root, { name: 'Drive.txt', path: 'Drive.txt', folder: false, size: 20, modified: at }];
  }
  if (action === 'preview') {
    if (path === 'Drive.txt') throw new Error('文件超限，请下载后打开。');
    if (path.endsWith('.png')) return { image: 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=' };
    return { text: '<script>unsafe()</script>' };
  }
  if (action === 'save' && !id) {
    status.accounts.push({ id: request.kind === 'drive' ? 'b' : 'a', name: request.name, kind: request.kind,
      state: 'ready', checked: at, url: request.url, user: request.user, revision: 'one' });
  }
  if (action === 'remove') status.accounts = status.accounts.filter(account => account.id !== id);
  if (action === 'upload' || action === 'download') {
    if (cancelPicker) { cancelPicker = false; return false; }
    status.tasks = [task];
  }
  if (action === 'cancel') status.tasks = [{ ...task, state: 'cancelled', retryable: true, error: '中断，请核对已完成文件。' }];
  if (action === 'retry') status.tasks = [{ ...task, state: 'done', bytes: 6 }];
  return true;
}

async function fixture(web) {
  const page = await browser.newPage({ viewport: { width: 1160, height: 760 } });
  page.on('pageerror', reason => errors.push(reason.message));
  page.setDefaultTimeout(5000);
  await page.route('**/*', route => {
    const { pathname, origin: current } = new URL(route.request().url());
    if (current !== origin) return route.abort();
    if (web && pathname.startsWith('/api/')) return route.fulfill({ json: pathname.startsWith('/api/auth/')
      ? { signedIn: true } : pathname.endsWith('/workspace') ? snapshot : { items: [], records: [], total: 0 } });
    if (/^\/(web\.html|index\.html|assets\/[\w.-]+)$/.test(pathname)) {
      return route.fulfill({ path: join(web ? webDir : desktopDir, pathname) });
    }
    return route.abort();
  });
  if (!web) {
    await page.exposeFunction('cloudStub', cloud);
    await page.addInitScript(data => {
      Object.defineProperty(navigator, 'clipboard', { value: { async writeText(text) { window.copied = text; } } });
      window.isTauri = true;
      window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener() {} };
      window.__TAURI_INTERNALS__ = {
        metadata: { currentWindow: { label: 'main' } }, transformCallback: fn => fn,
        async invoke(command, args) {
          if (command === 'cloud') return window.cloudStub(args.request);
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
  await button(page, '内容浏览').waitFor();
  return page;
}

async function verify() {
  const web = await fixture(true);
  assert.equal(await button(web, '云端存储').count(), 0);
  await web.keyboard.press('Control+k');
  await web.getByRole('dialog').waitFor();
  assert.equal(await web.getByText('云端存储').count(), 0);
  await web.close();

  const page = await fixture(false);
  const dialog = page.getByRole('dialog');
  const click = name => button(page, name).click();
  const submit = name => button(dialog, name).click();
  const row = name => page.locator('.cloud-row').filter({ hasText: name });
  const visible = text => page.getByText(text, { exact: true }).first().waitFor();
  const refresh = () => page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await click('云端存储');
  await visible('云端组件不可用');
  assert(await button(page, '添加账号').isDisabled());
  status.available = true;
  await click('重新检查');
  await visible('连接你的第一个网盘');
  await click('添加账号');
  assert.equal(await dialog.locator('option[value=dropbox]').count(), 0);
  assert.equal(await button(dialog, '如何获取？').count(), 0);
  await page.getByLabel('账号名称').fill('飞牛');
  await page.getByLabel('WebDAV 地址').fill('http://fixture.invalid/dav');
  await page.getByLabel('用户名').fill('fixture');
  await page.getByLabel('密码', { exact: true }).fill('test-only');
  await submit('验证并保存');
  await dialog.getByRole('alert').waitFor();
  assert(!latest('save'));
  await page.getByLabel('WebDAV 地址').fill('https://fixture.invalid/dav');
  await submit('验证并保存');
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(latest('save').kind, 'webdav');
  assert.equal(latest('save').password, 'test-only');
  await click('网盘文件');
  await visible('已用 未知 · 剩余 未知');
  await click('编辑账号');
  assert.equal(await dialog.locator('input[name=password]').inputValue(), '');
  await submit('验证并保存');
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(latest('save').id, 'a');
  assert.equal(latest('save').accountRevision, 'one');
  assert.equal(latest('save').password, '');
  await click('网盘文件');

  status.dropbox = true;
  await refresh();
  await click('添加账号');
  await dialog.locator('select').selectOption('dropbox');
  await dialog.getByText(/53682/).waitFor();
  await page.getByLabel('App Secret').fill('other-app');
  const guide = page.locator('.cloud-guide');
  async function checkGuide(title, ids) {
    const before = requests.length;
    await submit('如何获取？');
    await guide.getByRole('heading', { name: title }).waitFor();
    const body = guide.locator('.app-modal-body');
    assert(await body.evaluate(el => el.scrollWidth <= el.clientWidth && el.clientHeight > 150));
    assert.equal(await guide.locator('li').count(), 4);
    assert.equal(await guide.locator('p').first().evaluate(el => getComputedStyle(el).userSelect), 'text');
    if (process.env.SYNCCAT_SCREENSHOTS) await guide.screenshot({ path: join(process.env.SYNCCAT_SCREENSHOTS, ids[0] + '.png') });
    for (const link of await guide.getByRole('link').all()) await link.click();
    assert.deepEqual(requests.slice(before), ids.map(id => ({ action: 'open_guide', id })));
    assert.equal(page.url(), origin + '/index.html');
  }
  await page.setViewportSize({ width: 760, height: 540 });
  await checkGuide('如何获取 Dropbox 凭据？', ['dropbox-create', 'dropbox-apps']);
  assert.deepEqual(await guide.locator('.cloud-guide-scopes code').allTextContents(),
    ['account_info.read', 'files.metadata.read', 'files.metadata.write', 'files.content.read', 'files.content.write']);
  await button(guide, '复制回调地址').click();
  assert.equal(await page.evaluate(() => window.copied), 'http://127.0.0.1:53682/');
  await page.keyboard.press('Escape');
  await guide.waitFor({ state: 'hidden' });
  assert.equal(await page.getByLabel('App Secret').inputValue(), 'other-app');
  await dialog.locator('select').selectOption('drive');
  assert.equal(await page.getByLabel('Client Secret').inputValue(), '');
  await page.getByLabel('Client ID').fill('test-client');
  await page.getByLabel('Client Secret').fill('test-app');
  await page.getByLabel('账号名称').fill('工作盘');
  if (process.env.SYNCCAT_SCREENSHOTS) await dialog.screenshot({ path: join(process.env.SYNCCAT_SCREENSHOTS, 'cloud-credentials.png') });
  await checkGuide('如何获取 Google Drive 凭据？', ['google-personal', 'google-clients', 'google-drive-api']);
  assert.equal(await guide.getByText(/Dropbox/).count(), 0);
  failGuide = true;
  await guide.getByRole('link', { name: '客户端列表' }).click();
  await guide.getByRole('alert').filter({ hasText: 'https://console.cloud.google.com/auth/clients' }).waitFor();
  failGuide = false;
  await button(guide, '返回填写').click();
  await guide.waitFor({ state: 'hidden' });
  assert.equal(await page.getByLabel('账号名称').inputValue(), '工作盘');
  assert.equal(await page.getByLabel('Client ID').inputValue(), 'test-client');
  assert.equal(await page.getByLabel('Client Secret').inputValue(), 'test-app');
  await page.setViewportSize({ width: 1160, height: 760 });
  await submit('前往浏览器授权');
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(latest('save').clientSecret, 'test-app');
  assert(!('password' in latest('save')));
  assert(!(await page.evaluate(() => JSON.stringify(localStorage) + JSON.stringify(sessionStorage))).includes('test-app'));

  status.accounts[1].used = 0;
  status.accounts[1].free = 12000000;
  status.accounts[1].total = 12000000;
  await refresh();
  delayed = Promise.withResolvers();
  await click('网盘文件');
  await click('工作盘');
  await visible('Drive.txt');
  delayed.resolve([{ name: 'late.txt', path: 'late.txt' }]);
  delayed = undefined;
  await visible('已用 0 B · 剩余 12 MB');
  assert.equal(await page.getByText('late.txt').count(), 0);
  assert(await row('A.txt').first().locator('.cloud-item').isDisabled());
  for (const width of [1440, 760]) {
    await page.setViewportSize({ width, height: width === 760 ? 540 : 960 });
    assert(await page.locator('.cloud-rows').evaluate(node => node.scrollWidth <= node.clientWidth && node.clientHeight > 120));
    if (process.env.SYNCCAT_SCREENSHOTS) await page.screenshot({ path: join(process.env.SYNCCAT_SCREENSHOTS, 'cloud-' + width + '.png') });
  }
  await click('Drive.txt');
  await dialog.getByRole('alert').waitFor();
  assert(await button(dialog, '下载').isEnabled());
  await submit('关闭');
  await click('项目.txt');
  await dialog.locator('pre').waitFor();
  assert.equal(await dialog.locator('pre').textContent(), '<script>unsafe()</script>');
  assert.equal(await dialog.locator('script').count(), 0);
  await submit('下载');
  await submit('选择保存目录');
  assert.equal(latest('download').overwrite, false);
  await submit('取消');
  await button(row('图册'), '删除').click();
  await dialog.getByText(/Google 原生文档/).waitFor();
  await submit('取消');
  assert(!latest('delete'));
  await button(row('图册'), '下载').click();
  assert.equal(await dialog.getByRole('checkbox').count(), 0);
  await submit('取消');

  await click('目录树');
  await button(page.locator('.folder-tree'), '图册').click();
  await page.getByText(/加载更多/).waitFor();
  await page.getByText(/加载更多/).click();
  await visible('109.png');
  await page.getByLabel('筛选当前目录').fill('108.');
  await page.waitForFunction(() => document.querySelectorAll('.cloud-item').length === 1);
  assert.equal(await page.locator('.cloud-item').count(), 1);
  await click('108.png');
  await dialog.getByRole('img').waitFor();
  await submit('关闭');
  await click('新建文件夹');
  await dialog.getByLabel('文件夹名称').fill('../越界');
  await submit('创建');
  await dialog.getByRole('alert').waitFor();
  assert(!latest('mkdir'));
  await dialog.getByLabel('文件夹名称').fill('假期');
  await submit('创建');
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(latest('mkdir').path, '图册');
  await button(row('108.png'), '改名').click();
  await dialog.getByLabel('新名称').fill('新图.png');
  await submit('确认改名');
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(latest('rename').name, '新图.png');
  await button(row('108.png'), '删除').click();
  await dialog.getByText(/工作盘 · \/图册\/108.png/).waitFor();
  await submit('删除');
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(latest('delete').path, '图册/108.png');
  assert.equal(latest('delete').id, 'b');

  await click('上传文件夹');
  assert.equal(await dialog.getByRole('checkbox').count(), 0);
  await submit('取消');
  await click('上传文件');
  await dialog.getByRole('checkbox').check();
  await submit('选择文件');
  await visible('进行中');
  assert.equal(latest('upload').overwrite, true);
  await click('取消任务');
  await submit('确认取消');
  await visible('已取消');
  await click('重试');
  assert.equal(await dialog.getByRole('checkbox').isChecked(), false);
  await submit('确认重试');
  await visible('已完成');
  assert.equal(latest('retry').overwrite, false);
  await click('网盘文件');
  await visible('1.png');
  await button(row('1.png').first(), '删除').click();
  status.accounts[1].revision = 'two';
  await refresh();
  await dialog.waitFor({ state: 'hidden' });
  await visible('Drive.txt');
  assert.equal(latest('list').path, '');
  assert.equal(latest('list').accountRevision, 'two');
  assert(requests.filter(request => ['list','preview','mkdir','rename','delete','upload','download'].includes(request.action))
    .every(request => request.accountRevision));
  await click('重新授权');
  await submit('前往浏览器授权');
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(latest('reauth').id, 'b');
  assert.equal(latest('reauth').accountRevision, 'two');
  await click('网盘文件');
  await click('移除');
  await submit('移除本机关联');
  await visible('飞牛');
  assert.equal(latest('remove').id, 'b');
  assert.equal(latest('remove').accountRevision, 'two');
  await click('检查连接');
  assert.equal(latest('check').id, 'a');
  await page.close();
}

try {
  await verify();
  assert.deepEqual(errors, []);
  console.log('Desktop cloud accounts, task controls, stale scope guards, file actions and Web isolation passed.');
} finally {
  await browser.close();
}
