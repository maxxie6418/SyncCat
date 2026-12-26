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
spaces[0].peers = [{ deviceId: 'peer', state: 'valid', observedAt: stamp, completion: 64.2, needItems: 408, needDeletes: 0 }];
const snapshot = {
  networkState: 'online',
  localInterfaces: [
    { name: 'eth0', addresses: ['192.168.0.2', '192.168.0.3', '2001:db8::1', '2001:db8::2'] },
    { name: 'eth1', addresses: Array.from({ length: 12 }, (_, i) => 'fd00::' + (i + 1)) },
    { name: 'eth2', addresses: ['10.0.0.1'] },
  ],
  appVersion: '0.7.19', expectedEngineVersion: 'v2.1.7',
  engineVersion: 'v2.1.7', tailnetVersion: 'v1.104.7', dataPorts: ['TCP 61008', 'QUIC 61008'], configDirectory: 'private-config',
  nasStorage: true, nasHostRoot: '/vol1/1000/Sync',
  engineState: 'ready', deviceId: 'local', deviceName: '测试节点', observedAt: stamp,
  devices: [{ id: 'peer', name: '对端', connected: true }], onlineDeviceCount: 1, spaces, activityAvailable: true,
  invitations: [{ folderId: 'new', label: '接收测试', deviceId: 'peer', receivedAt: stamp }],
};
const items = spaces.map(({ id: space }, id) => ({
  id, space, action: 'modified', device: 'peer', path: '文件' + id + '.md', at: Date.now() - id * 60000,
}));
const responses = {
  tailnet: { state: 'connected', address: '100.64.0.9' },
  workspace: snapshot, 'activity/queue': { items: [], partial: false }, 'activity/conflicts': { items: [], partial: false }, activity: { items },
  'files/access': { mode: 'read' }, files: { items: ['Setup.EXE', 'desktop.ini', '说明.html', '脚本.js', '照片.jpg', '资料.zip', '未知.xyz', '无扩展名', '首页.HTM']
    .map(name => ({ name, path: name, size: 1200 })) },
  backups: { restic: true, webdav: true, tasks: [{ id: '1', name: '冷备', backend: 'local', space: spaces[0].id, enabled: true, everyHours: 24, keep: 7 },
    { id: '2', name: '资料归档', backend: 's3', space: spaces[1].id, enabled: false, everyHours: 12, keep: 3 }] },
};
const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });
try {
  const page = await browser.newPage({ viewport: { width: 1000, height: 700 } });
  page.setDefaultTimeout(5000);
  const errors = [];
  let lookups = 0;
  page.on('pageerror', error => errors.push(error.message));
  await page.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    if (url.pathname.startsWith('/api/auth/')) return route.fulfill({ json: { signedIn: true } });
    if (url.pathname.startsWith('/api/console/')) {
      const key = url.pathname.slice('/api/console/'.length);
      if (key === 'workspace') snapshot.observedAt = spaces[0].peers[0].observedAt = new Date().toISOString();
      if (key === 'file/availability') {
        lookups++;
        assert.equal(url.searchParams.get('space'), 'space-0');
        return route.fulfill({ json: { at: Date.now(), state: 'matched', size: 1200,
          event: items.find(item => String(item.id) === url.searchParams.get('eventId')),
          related: ['peer','unshared'].map((device, id) => ({ id, device, state:'complete', initial:1, bytes:1200, started:Date.now()-10000, at:Date.now() })),
          devices: { peer: lookups === 1 ? 'temporary' : 'available' } } });
      }
      if (key === 'activity' && url.searchParams.has('batches')) {
        return route.fulfill({ json: { batches: [{ space: 'space-0', device: 'peer', state: 'complete',
          id: 10, initial: 33, remaining: 0, deletes: 0, bytes: 4003695, at: Date.now(), started: Date.now() - 51000 }] } });
      }
      if (key === 'nas/directories') {
        const { directory, create } = route.request().postDataJSON();
        if (create) assert.deepEqual([directory, create], ['资料', '项目']);
        return route.fulfill({ json: { names: directory ? [] : ['资料'], selectable: Boolean(directory) } });
      }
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
  await page.locator('.overview-table tbody tr').first().waitFor();
  const logo = page.locator('.app-logo');
  for (const [state, label, stroke] of [
    ['online', '正常', 'rgb(37, 99, 235)'],
    ['offline', '网络已断开', 'rgb(220, 38, 38)'],
    ['engine', '引擎不可用', 'rgb(220, 38, 38)'],
    ['issue', '1 异常', 'rgb(242, 120, 24)'],
    ['waiting', '等待连接', 'rgb(166, 188, 216)'],
    ['limited', '外网异常', 'rgb(242, 120, 24)'],
    ['unknown', '状态未知', 'rgb(148, 163, 184)'],
    ['online', '正常', 'rgb(37, 99, 235)'],
  ]) {
    snapshot.networkState = ['engine', 'issue', 'waiting'].includes(state) ? 'online' : state;
    snapshot.engineState = state === 'engine' ? 'unavailable' : 'ready';
    snapshot.devices[0].connected = state !== 'waiting';
    spaces[0].issue = state === 'issue' ? '读取失败' : undefined;
    if (state !== 'online') await button('刷新').first().click();
    await page.locator('.metric .badge').filter({ hasText: label }).first().waitFor({ timeout: 10000 });
    assert.equal(await logo.getAttribute('title'), label);
    assert.equal(await logo.locator('path').last().evaluate(el => getComputedStyle(el).stroke), stroke);
    assert.ok((await page.locator('.nav-item[aria-current]').innerText()).includes(label));
    if (state === 'offline') assert.ok((await page.locator('.metric').allInnerTexts()).some(text => text.includes('0 / 2')));
    if (state === 'offline' || state === 'waiting') {
      const theme = await page.evaluate(() => document.documentElement.dataset.theme);
      await page.evaluate(() => { document.documentElement.dataset.theme = 'dark'; });
      assert.deepEqual(await logo.locator('path').evaluateAll(paths => paths.map(el => getComputedStyle(el).stroke)),
        ['rgb(235, 235, 235)', stroke]);
      await page.evaluate(value => {
        if (value) document.documentElement.dataset.theme = value;
        else delete document.documentElement.dataset.theme;
      }, theme);
    }
  }
  const sending = page.locator('.task-row').filter({ hasText: '对端待同步' });
  await sending.waitFor();
  assert.match(await sending.innerText(), /对端 · 64.2% · 408 项待同步/);
  for (const width of [2552, 1280, 1000, 390]) {
    await page.setViewportSize({ width, height: width === 2552 ? 1274 : 800 });
    const boxes = await page.locator('.row-activity .slot, .row-details .slot').evaluateAll(nodes =>
      nodes.map(node => node.getBoundingClientRect().toJSON()));
    assert.equal(boxes.length, 4);
    assert.ok(await page.locator('.overview-table .space-path').first().isVisible());
    if (width > 940) {
      assert.equal(boxes[0].y, boxes[1].y);
      assert.equal(boxes[2].y, boxes[3].y);
      assert.equal(boxes[0].width, boxes[2].width);
      assert.ok(boxes[0].width > boxes[1].width);
      assert.ok(boxes[2].bottom >= (width === 2552 ? 1240 : 765));
    } else assert.ok(boxes[1].top >= boxes[0].bottom);
    assert.ok(boxes.every(box => box.right <= width));
  }
  await page.setViewportSize({ width: 1280, height: 800 });
  await navigate('同步空间');
  const syncCard = page.locator('.sp-detail .card').filter({ has: page.locator('.share-table') });
  await syncCard.locator('.space-event-row').first().waitFor();
  assert.equal(await syncCard.locator('.share-columns[aria-hidden] > span').count(), 5);
  assert.equal(await syncCard.locator('.space-event-row[aria-hidden] > span').count(), 5);
  assert(await syncCard.locator('.share-columns[aria-hidden]').isVisible());
  await button('新建同步空间').click();
  const dialog = page.locator('dialog[open]');
  await dialog.getByLabel('存储位置').selectOption('nas');
  await button('资料').click();
  await button('＋ 新建文件夹').click();
  await dialog.getByLabel('新文件夹名称').fill('项目');
  await button('创建').click();
  await dialog.getByText('/vol1/1000/Sync/资料/项目', { exact: true }).waitFor();
  await button('选择此目录').click();
  assert.ok(await button('创建空间').isEnabled());
  await button('更改目录').click();
  assert.ok(await button('创建空间').isDisabled());
  await button('上一级').click();
  await dialog.getByText('/vol1/1000/Sync/资料', { exact: true }).waitFor();
  await dialog.getByLabel('存储位置').selectOption('default');
  assert.equal(await dialog.getByLabel('服务器目录名').inputValue(), '');
  await button('取消').click();
  const entry = page.locator('.sp-entry').first();
  await entry.getByText('对端 64%').waitFor();
  const folderColors = await page.locator('.sp-entry .sp-name svg').evaluateAll(icons => icons.map(icon => getComputedStyle(icon).color));
  assert.equal(new Set(folderColors).size, 4);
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
  assert.equal(lookups, 0);
  await page.getByRole('tab', { name: '同步记录' }).click();
  await page.locator('.batch-row').getByText('已追平').waitFor();
  await page.getByLabel('批次目标设备').selectOption('peer');
  await page.locator('.batch-row').getByText(/初始待同步 33/).waitFor();
  assert.equal(lookups, 0);
  assert.ok(await page.locator('.activity-view').evaluate(el => el.scrollWidth <= el.clientWidth));
  await page.getByRole('tab', { name: '历史活动' }).click();
  await button('查看同步情况').first().click();
  await page.getByText('仅有临时块').waitFor();
  await page.locator('.sync-detail').getByText(/修改/).waitFor();
  assert.equal(await page.locator('.sync-batch').count(), 1);
  await page.locator('.sync-batch').getByText('已追平').waitFor();
  await button('重新核验').click();
  await page.getByText('持有当前版本').waitFor();
  await button('关闭弹窗').click();
  assert.equal(lookups, 2);
  const fillsLog = () => page.locator('.records-card').evaluate(card => {
    const main = card.closest('.main-content');
    const bottom = main.getBoundingClientRect().bottom - parseFloat(getComputedStyle(main).paddingBottom);
    const bounds = card.getBoundingClientRect();
    const footer = card.querySelector('.records-foot').getBoundingClientRect();
    return Math.abs(bounds.bottom - bottom) <= 1 && bounds.bottom - footer.bottom < 24;
  });
  await page.locator('.records-foot').scrollIntoViewIfNeeded();
  await page.locator('.records-foot').waitFor();
  await page.locator('.main-content').evaluate(main => { main.scrollTop = 0; });
  await page.setViewportSize({ width: 1280, height: 800 });
  assert(await fillsLog(), '宽屏活动日志页脚应靠近外框底部');
  await page.setViewportSize({ width: 390, height: 844 });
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
  await page.locator('.browser-panes.wide').waitFor();
  await page.getByText('无扩展名', { exact: true }).waitFor();
  const glyphs = await page.locator('.browser-panes .console-list-button svg path').evaluateAll(paths => paths.map(p => p.getAttribute('d')));
  assert.equal(new Set(glyphs).size, 7);
  assert.notEqual(glyphs[2], glyphs[3], 'HTML 网页与 JS 源码应使用不同图标');
  assert.equal(glyphs[2], glyphs[8], 'HTM 与 HTML 应使用相同网页图标');
  assert.equal(glyphs[6], glyphs[7]);
  assert(await page.locator('.browser-panes').evaluate(el => {
    const panes = [...el.querySelectorAll(':scope > .card')].map(card => card.getBoundingClientRect());
    return panes.length === 3 && panes.every((pane, index) =>
      pane.top === panes[0].top && (!index || Math.abs(pane.left - panes[index - 1].right) < 1));
  }));
  const tree = page.locator('.folder-tree');
  assert.equal(await tree.locator('.folder-toggle').count(), 0, '仅有文件的根目录不应显示展开按钮');
  await page.route('**/api/console/files?*', route => {
    const path = new URL(route.request().url()).searchParams.get('path');
    const items = !path ? [{ name: 'Agent', path: 'Agent', directory: true },
      { name: 'ZLibrary', path: 'ZLibrary', directory: true, hasDirectories: true }]
      : path === 'ZLibrary' ? [{ name: 'Books', path: 'ZLibrary/Books', directory: true }]
      : [{ name: 'test.txt', path: 'Agent/test.txt', size: 12 }];
    return route.fulfill({ json: { items } });
  });
  await button('刷新目录').click();
  await button('展开 ZLibrary').click();
  await tree.getByText('Books').waitFor();
  assert.equal(await tree.locator('.folder-toggle').count(), 2, '只有根目录和 ZLibrary 可以折叠');
  await tree.getByText('Agent').click();
  await page.getByText('test.txt', { exact: true }).waitFor();
  assert.equal(await tree.getByText('无子目录').count(), 0);
  assert.equal(await tree.locator('.folder-line[data-current] .folder-toggle').count(), 0);
  await button('收起 ZLibrary').click();
  await button('展开 ZLibrary').click();
  await tree.getByText('Books').waitFor();
  await page.setViewportSize({ width: 960, height: 720 });
  await button('目录树').waitFor();
  await page.setViewportSize({ width: 1440, height: 900 });
  await navigate('容灾与备份');
  await page.locator('.backup-split .console-list-button').last().click();
  await page.locator('.backup-detail h2', { hasText: '资料归档' }).waitFor();
  await page.getByRole('tab', { name: '配置快照' }).click();
  await page.getByText('当前节点配置摘要').waitFor();
  await page.getByRole('tab', { name: '备份任务' }).click();
  await button('维护').click();
  await button('验证仓库').waitFor();
  await navigate('功能拓展');
  await button('筛选').click();
  await page.getByLabel('拓展分类').selectOption('storage');
  assert.equal(await page.locator('.extension-group').count(), 1);
  await button('清空筛选').click();
  assert.equal(await page.locator('.extension-group').count(), 2);
  await navigate('设备管理');
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 800 });
    const trigger = page.locator('.net-toggle').first();
    await trigger.scrollIntoViewIfNeeded();
    const positions = () => page.locator('.net-row').evaluateAll(rows =>
      rows.map(row => [row.offsetTop, row.offsetHeight, row.getBoundingClientRect().top]));
    const before = await positions();
    await trigger.click();
    const panel = page.locator('.net-pop:popover-open');
    await panel.waitFor();
    assert.deepEqual(await positions(), before);
    assert.deepEqual(await panel.locator('.net-copy').allTextContents(), ['2001:db8::1', '2001:db8::2']);
    const box = await panel.boundingBox();
    assert.ok(box.x >= 0 && box.y >= 0 && box.x + box.width <= width && box.y + box.height <= 800);
    await page.keyboard.press('Escape');
    await panel.waitFor({ state: 'hidden' });
    await button('查看全部 IPv6').click();
    assert.equal(await panel.locator('.net-copy').count(), 14);
    assert.ok(await panel.evaluate(el => el.clientHeight < el.scrollHeight));
    await panel.evaluate(el => { el.scrollTop = 30; });
    await button('关闭地址列表').click();
    await panel.waitFor({ state: 'hidden' });
    assert.deepEqual(await positions(), before);
  }
  await navigate('网络状态');
  const graph = page.locator('.network-graph');
  const metrics = page.locator('.network-metrics > .card');
  const records = page.locator('.network-records');
  assert.equal(await page.locator('.chrome-engine').innerText(), 'ST v2.1.7');
  assert.equal(await page.locator('.chrome-engine').evaluate(el => getComputedStyle(el).borderTopWidth), '1px');
  for (const width of [1392, 1060, 960, 390]) {
    await page.setViewportSize({ width, height: 760 });
    if (width === 390) await button('展开拓扑').waitFor();
    else await page.locator('.network-workspace:not(.is-collapsed)').waitFor();
    const map = await graph.boundingBox();
    const rate = await metrics.first().boundingBox();
    const paths = await metrics.last().boundingBox();
    const table = await records.boundingBox();
    if (width >= 1060) {
      assert.ok(map.x + map.width < rate.x && map.y === rate.y && rate.y < paths.y);
    } else {
      assert.ok(map.y + map.height < rate.y);
      assert.equal(rate.y === paths.y, width > 780);
    }
    assert.ok(table.y > paths.y + paths.height);
    assert.ok(await page.locator('.network-view').evaluate(el => el.scrollWidth <= el.clientWidth));
    if (width === 1392) {
      await page.locator('.topo-peers button').click();
      await page.locator('.network-node-facts').getByText('对端', { exact: true }).waitFor();
      await page.getByRole('dialog', { name: '对端 节点详情' }).waitFor();
      await button('收起拓扑').click();
      await page.locator('.topo-details').waitFor({ state: 'hidden' });
      await button('展开拓扑').click();
    }
  }
  await button('展开拓扑').click();
  assert.ok((await metrics.last().boundingBox()).y > (await metrics.first().boundingBox()).y);
  await page.locator('.topo-local button').click();
  const nodeTip = page.locator('.topo-details');
  await nodeTip.waitFor();
  const tipBox = await nodeTip.boundingBox();
  assert.ok(tipBox.x >= 0 && tipBox.x + tipBox.width <= 390 && tipBox.y >= 0 && tipBox.y + tipBox.height <= 760);
  await page.locator('.network-view h1').click();
  await nodeTip.waitFor({ state: 'hidden' });
  await page.evaluate(() => Object.defineProperty(navigator, 'clipboard', {
    value: { async writeText(text) { window.copied = text; } },
  }));
  await page.setViewportSize({ width: 1392, height: 760 });
  await page.locator('.identity').getByText('100.64.0.9').waitFor();
  for (const width of [1392, 390]) {
    await page.setViewportSize({ width, height: 760 });
    await button('本机身份详情').click();
    const identity = page.locator('#identity-popover');
    await identity.waitFor();
    const bounds = await identity.boundingBox();
    assert.ok(bounds.x >= 0 && bounds.x + bounds.width <= width && bounds.y >= 0 && bounds.y + bounds.height <= 760);
    assert.doesNotMatch(await identity.innerText(), /配置目录|锁定引擎版本/);
    await identity.getByText('本地 IP', { exact: true }).click();
    assert.equal(await page.evaluate(() => window.copied), snapshot.localInterfaces.flatMap(row => row.addresses).join('、'));
    await button('复制全部').click();
    const copied = await page.evaluate(() => window.copied);
    assert.match(copied, /Tailscale IP：100\.64\.0\.9/);
    assert.doesNotMatch(copied, /private-config|配置目录/);
    await page.keyboard.press('Escape');
    await identity.waitFor({ state: 'hidden' });
  }
  assert.deepEqual(errors, []);
  console.log('布局与筛选回归通过');
} finally {
  await browser.close();
}
