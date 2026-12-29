// From src/frontend after both builds: node tests/selection.browser.mjs [dist-web] [dist]
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const [webDir = 'dist-web', desktopDir = 'dist'] = process.argv.slice(2);
const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });
const origin = 'https://fixture.invalid';
const snapshot = {
  engineState: 'ready', deviceName: '测试设备', deviceId: 'LOCAL', devices: [], invitations: [],
  spaces: [{ id: 'space', label: '测试空间', path: '/data/example', type: 'sendreceive', state: 'idle' }],
  error: '连接中断，请检查本机设置。',
};

async function exercise(web) {
  const page = await browser.newPage({ reducedMotion: 'reduce' });
  page.setDefaultTimeout(5000);
  const errors = [];
  let recovered = false;
  const read = () => recovered ? { ...snapshot, error: '' } : snapshot;
  page.on('pageerror', error => errors.push(error.message));
  await page.route('**/*', route => {
    const { origin: host, pathname } = new URL(route.request().url());
    if (host !== origin) return route.abort();
    if (/^\/(web\.html|index\.html|assets\/[\w.-]+)$/.test(pathname)) {
      return route.fulfill({ path: join(web ? webDir : desktopDir, pathname) });
    }
    return route.fulfill({ json: pathname.endsWith('/workspace') ? read() : { signedIn: true, items: [] } });
  });
  await page.exposeFunction('readSnapshot', read);
  await page.addInitScript(() => {
    window.copies = [];
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async text => window.copies.push(text) } });
  });
  if (!web) await page.addInitScript(() => {
    window.isTauri = true;
    window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener() {} };
    window.__TAURI_INTERNALS__ = { metadata: { currentWindow: { label: 'main' } }, transformCallback: fn => fn,
      invoke: async name => name === 'snapshot' ? window.readSnapshot() : name.startsWith('activity_') ? { items: [] } : null };
  });
  await page.goto(origin + (web ? '/web.html' : '/index.html'));

  const selection = locator => locator.evaluate(el => getComputedStyle(el).userSelect);
  // DOM selection APIs bypass user-select. Drag across the rendered text instead.
  async function drag(locator, expected) {
    const { start, end } = await locator.evaluate(el => {
      getSelection().removeAllRanges();
      const range = document.createRange();
      range.selectNodeContents(el);
      const lines = Array.from(range.getClientRects());
      const first = lines[0], last = lines.at(-1);
      return { start: [first.left + 1, first.y + first.height / 2], end: [last.right - 1, last.y + last.height / 2] };
    });
    await page.mouse.move(...start);
    await page.mouse.down();
    await page.mouse.move(...end, { steps: 8 });
    await page.mouse.up();
    assert.equal(await page.evaluate(() => getSelection().toString()), expected);
  }
  await page.locator('.space-path').first().waitFor();
  await drag(page.locator('.page-title-wrap h1'), '');
  assert.equal(await selection(page.locator('.nav-item').first()), 'none');
  assert.equal(await selection(page.locator('button.space-path').first()), 'none');
  const alert = page.locator('.notification-stack [role="alert"]');
  await drag(alert.locator('span'), snapshot.error);
  assert.equal(await selection(alert.getByRole('button')), 'none');
  recovered = true;
  await alert.getByRole('button').click();
  await alert.waitFor({ state: 'hidden' });

  const trigger = page.locator('.page-title-wrap .tip-icon').first();
  await trigger.focus();
  await trigger.hover();
  const tip = page.getByRole('tooltip');
  await tip.hover();
  await page.waitForTimeout(350); // Stay on the tooltip beyond the trigger's leave delay.
  await drag(tip, await tip.innerText());
  await page.keyboard.press('Escape');
  await tip.waitFor({ state: 'hidden' });
  await page.getByRole('button', { name: '快速检索' }).click();
  const dialog = page.locator('dialog[open]');
  await drag(dialog.locator('h2'), '搜索 SyncCat');
  assert.equal(await selection(dialog.getByRole('button', { name: '关闭弹窗' })), 'none');
  const search = page.getByLabel('搜索页面、空间、设备和文件活动');
  await search.fill('示例文本');
  await search.press('ControlOrMeta+a');
  assert.deepEqual(await search.evaluate(el => [el.selectionStart, el.selectionEnd]), [0, 4]);
  await drag(dialog.getByText('没有匹配结果'), '没有匹配结果');
  await page.getByRole('button', { name: '关闭弹窗' }).click();
  await page.locator('.table-link').filter({ hasText: '测试空间' }).click();
  await page.getByRole('button', { name: '复制本地路径' }).click();
  assert.deepEqual(await page.evaluate(() => window.copies), ['/data/example']);
  const toast = page.locator('.notification-stack [role="status"] > span').filter({ hasText: '已复制空间路径。' });
  await toast.waitFor();
  await drag(toast, '已复制空间路径。');
  const blocked = await page.evaluate(() => [...document.querySelectorAll('button')].filter(el => {
    const { x, y, width, height } = el.getBoundingClientRect();
    return width && document.elementFromPoint(x + width / 2, y + height / 2)?.closest('.notification-stack');
  }).map(el => el.getAttribute('aria-label') || el.innerText));
  assert.deepEqual(blocked, [], '短提示不应挡住空间操作');
  await page.getByRole('button', { name: '复制 Folder ID' }).click();
  assert.deepEqual(await page.evaluate(() => window.copies), ['/data/example', 'space']);
  await page.locator('.notification-stack > *').first().waitFor({ state: 'hidden' });
  await page.getByRole('button', { name: '重命名', exact: true }).click();
  assert.equal(await selection(dialog.locator('label')), 'text');
  const hint = dialog.locator('small').first();
  await drag(hint, await hint.innerText());
  await dialog.getByRole('button', { name: '取消' }).click();
  await page.locator('.nav-item').filter({ hasText: '系统设置' }).click();
  await page.getByRole('tab', { name: '同步与体验' }).click();
  const description = page.getByText('仅打开当前队列时查询');
  await drag(description, '');
  await page.keyboard.press('ControlOrMeta+a');
  assert.equal(await page.evaluate(() => getSelection().toString()), '');
  assert.deepEqual(errors, []);
  await page.close();
}

try {
  await exercise(true);
  await exercise(false);
  console.log('Web and desktop text selection passed');
} finally {
  await browser.close();
}
