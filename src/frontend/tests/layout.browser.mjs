// After npm run build:web, run node tests/layout.browser.mjs [dist-web].
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const dist = process.argv[2] || 'dist-web';
const origin = 'https://fixture.invalid';
const spaces = ['设计资料', '工作文档', '照片', '笔记'].map((label, i) => ({
  label, id: 'space-' + i, state: 'idle', type: 'sendreceive', path: '/data/' + label, peers: [],
}));
const stamp = new Date().toISOString();
const snapshot = {
  engineState: 'ready', deviceId: 'local', deviceName: '测试节点', observedAt: stamp,
  devices: [{ id: 'peer', name: '对端', connected: true }], onlineDeviceCount: 1, spaces, activityAvailable: true,
  invitations: [{ folderId: 'new', label: '接收测试', deviceId: 'peer', receivedAt: stamp }],
};
const items = spaces.map(({ id: space }, id) => ({
  id, space, action: 'modified', device: 'peer', path: '文件' + id + '.md', at: Date.now() - id * 60000,
}));
const responses = {
  workspace: snapshot, 'activity/conflicts': { items: [], partial: false }, activity: { items },
  'files/access': { mode: 'read' }, files: { items: [] },
  backups: { restic: true, webdav: true, tasks: [{ id: '1', name: '冷备', backend: 'local', space: spaces[0].id, enabled: true }] },
};
const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });
try {
  const page = await browser.newPage({ viewport: { width: 1000, height: 700 } });
  page.setDefaultTimeout(5000);
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  await page.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    if (url.pathname.startsWith('/api/auth/')) return route.fulfill({ json: { signedIn: true } });
    if (url.pathname.startsWith('/api/console/')) {
      const key = url.pathname.slice('/api/console/'.length);
      return key in responses ? route.fulfill({ json: responses[key] }) : route.fulfill({ status: 404, json: {} });
    }
    return /^\/(web\.html|assets\/[\w.-]+)$/.test(url.pathname)
      ? route.fulfill({ path: join(dist, url.pathname) }) : route.abort();
  });
  const button = name => page.getByRole('button', { name, exact: true });
  async function navigate(label) {
    const toggle = page.locator('.mobile-nav-toggle');
    if (await toggle.isVisible()) await toggle.click();
    await page.locator('.nav-item').filter({ hasText: label }).click();
  }
  await page.goto(origin + '/web.html');
  await navigate('同步空间');
  const entry = page.locator('.sp-entry').first();
  for (const [width, height] of [[1000, 700], [390, 844], [640, 360]]) {
    await page.setViewportSize({ width, height });
    await entry.waitFor();
    await entry.click({ trial: true });
    const list = await page.locator('.sp-list').boundingBox();
    const row = await entry.boundingBox();
    assert.ok(list.height >= row.height - 1, '目录应至少有一行可用高度 ' + width);
    assert.ok(row.y >= 0 && row.y + row.height <= height + 1, '首行应可见 ' + width);
  }
  await entry.click();
  await button('返回目录').click();
  await entry.waitFor();
  await page.setViewportSize({ width: 390, height: 844 });
  await navigate('活动日志');
  const second = page.locator('.activity-event').nth(1);
  await second.waitFor();
  const rect = await second.boundingBox();
  assert.ok(rect.y + rect.height <= 844);
  await page.getByLabel('按活动筛选').selectOption('modified');
  await button('筛选').click();
  await page.getByLabel('按同步空间筛选').selectOption(spaces[0].id);
  await page.getByLabel('按关联设备筛选').selectOption('peer');
  await page.getByLabel('起始日期').fill('2025-01-01');
  await page.getByRole('button', { name: /收起.*3/ }).click();
  const params = new URL(await page.getByText('导出当前筛选').getAttribute('href'), origin).searchParams;
  assert.equal(params.get('action'), 'modified');
  assert.equal(params.get('space'), spaces[0].id);
  assert.equal(params.get('device'), 'peer');
  assert.ok(Number(params.get('from')) > 0);
  await button('清空筛选').click();
  assert.equal(await page.getByLabel('按活动筛选').inputValue(), '');
  await navigate('内容浏览');
  await page.locator('.browser-view .page-header select').waitFor();
  assert.equal(await page.locator('.browser-tabs').isVisible(), false);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.locator('.browser-tabs').waitFor();
  assert.equal(await page.locator('.browser-view .page-header select').isVisible(), false);
  await navigate('容灾与备份');
  await button('维护').click();
  await button('验证仓库').waitFor();
  await navigate('功能拓展');
  await button('筛选').click();
  await page.getByLabel('拓展分类').selectOption('storage');
  assert.equal(await page.locator('.extension-group').count(), 1);
  await button('清空筛选').click();
  assert.equal(await page.locator('.extension-group').count(), 2);
  assert.deepEqual(errors, []);
  console.log('布局与筛选回归通过');
} finally {
  await browser.close();
}
