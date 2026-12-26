// From src/frontend after npm run build:web and npm run build, with Chrome installed:
// node tests/drafts.browser.mjs [dist-web] [dist]
import assert from 'node:assert/strict';
import { chromium } from 'playwright-core';
import { join } from 'node:path';

const [webDir = 'dist-web', desktopDir = 'dist'] = process.argv.slice(2);
const origin = 'https://fixture.invalid';
const entry = { name: 'sample.txt', path: 'sample.txt', size: 3, preview: 'text', modifiedAt: Date.now() };
const snapshot = {
  engineState: 'ready', deviceId: 'LOCAL', deviceName: 'test', onlineDeviceCount: 1,
  devices: [], pendingDevices: [], invitations: [], observedAt: new Date().toISOString(),
  spaces: ['A', 'B'].map(id => ({ id, label: id, path: id, type: 'sendreceive', state: 'idle', paused: false, devices: [] })),
};
const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME, headless: true }
  : { channel: 'chrome', headless: true });
const errors = [];

async function fixture(dist, api) {
  const page = await browser.newPage({ viewport: { width: 1440, height: 960 } });
  page.setDefaultTimeout(15000);
  page.on('pageerror', error => errors.push(error.message));
  await page.route('**/*', route => {
    const url = new URL(route.request().url());
    if (url.origin !== origin) return route.abort();
    if (url.pathname.startsWith('/api/')) return api(route, url);
    if (/^\/(web\.html|index\.html|tray\.html|assets\/[\w.-]+)$/.test(url.pathname)) {
      return route.fulfill({ path: join(dist, url.pathname) });
    }
    return route.abort();
  });
  const button = name => page.getByRole('button', { name, exact: true });
  const browse = () => button('内容浏览').click();
  const select = () => page.locator('.console-list-button').filter({ hasText: entry.name }).first().click();
  const editor = page.locator('textarea.file-editor');
  async function edit(text) {
    await select();
    await button('编辑文本').click();
    await editor.fill(text);
  }
  return { page, button, browse, select, editor, edit };
}

async function networkServices() {
  const writes = [];
  const base = { mode: 'public', revision: 'ready', servers: [], healthy: 0, failed: 1 };
  const config = { relay: base, discovery: base, local: true, checked: Date.now() };
  const { page, button } = await fixture(webDir, (route, url) => {
    const path = url.pathname;
    const answer = json => route.fulfill({ json });
    if (path.startsWith('/api/auth/')) return answer({ signedIn: true });
    if (path.endsWith('/workspace')) return answer(snapshot);
    if (path.endsWith('/native/query')) return answer(config);
    if (path.endsWith('/native/apply')) {
      const body = route.request().postDataJSON().network;
      writes.push(body);
      config[body.service] = body.mode === 'undo' ? base : { ...base, ...body, canUndo: true };
      return answer(config);
    }
    return answer({ items: [], records: [], total: 0 });
  });
  await page.goto(origin + '/web.html');
  await button('系统设置').click();
  await page.getByRole('tab', { name: '引擎与运行' }).click();
  const dialog = page.locator('dialog[open]').last();
  for (const [name, service, mode, input] of [
    ['同步中继', 'relay', 'private', 'relay://relay.example.invalid:22067/?id=ITZRNXE-YNROGBZ-HXTH5P7-VK5NYE5-QHRQGE2-7JQ6VNJ-KZUEDIU-5PPR5AM'],
    ['同步中继', 'relay', 'undo', ''],
    ['全局发现', 'discovery', 'mixed', 'https://disco.example.invalid/'],
  ]) {
    await button('配置' + name).click();
    await dialog.locator('select').selectOption(mode);
    if (input) {
      assert(await dialog.getByRole('button', { name: '确认' }).isDisabled());
      await dialog.locator('textarea').fill(input);
    }
    await dialog.locator('[name=password]').fill('fixture');
    await dialog.getByRole('button', { name: '确认' }).click();
    await dialog.waitFor({ state: 'hidden' });
    assert.deepEqual(writes.at(-1), { service, revision: 'ready', mode, servers: input ? [input] : [] });
  }
  await page.close();
}

async function nativeTools() {
  const writes = [], queries = [];
  const space = { ...snapshot.spaces[0], type: 'receiveonly', errorCount: 1, watchFailed: true, rescanIntervalS: 3600 };
  const { page, button } = await fixture(webDir, (route, url) => {
    const path = url.pathname;
    const body = route.request().postDataJSON();
    const answer = json => route.fulfill({ json });
    if (path.startsWith('/api/auth/')) return answer({ signedIn: true });
    if (path.endsWith('/workspace')) return answer({ ...snapshot, spaces: [space] });
    if (path.endsWith('/files/access')) return answer({ mode: 'read' });
    if (path.endsWith('/native/query')) {
      queries.push(body.kind);
      if (body.kind === 'revert') return answer({ items: [{ path: 'new.txt', action: '删除' }], revision: 'rev', bytes: 5 });
      if (body.kind === 'policy') return answer({ values: { order: 'random', minDiskFree: '1%', blockPullOrder: 'standard', copyRangeMethod: 'standard' } });
      if (body.kind === 'browse') return answer({ items: body.path ? [{ path: 'index/preview.jpg', size: 42 }] : [{ path: 'index', directory: true }] });
      return answer({ items: [{ path: body.kind + '.txt' }] });
    }
    if (path.endsWith('/native/apply')) {
      writes.push(body);
      return answer(body.kind === 'revert' ? { backup: 'revert-backups/sample', verified: true } : {});
    }
    if (path.endsWith('/space/version-settings')) {
      if (body) writes.push(body);
      return answer({ strategy: 'off', count: 0, days: 0, previous: 'revision', editable: true });
    }
    if (path.endsWith('/activity/queue')) return answer({ items: [
      { direction: 'receive', space: 'A', path: 'local.mov', state: 'sync-waiting', reason: 'queued' },
      { direction: 'send', space: 'A', path: 'remote.mov', state: 'syncing', device: 'p', remoteBlocks: 3, reason: 'remote-progress' },
    ] });
    if (path.endsWith('/versions')) return answer({ versions: [], conflicts: [], writable: true });
    if (path.endsWith('/backups')) return answer({ tasks: [{ id: 'one', space: 'A', name: 'current-plan' }, { id: 'two', space: 'B', name: 'other-plan' }] });
    return answer({ items: [], records: [], total: 0 });
  });
  const dialog = page.locator('dialog[open]').last();
  const confirm = async () => {
    await dialog.locator('[name=password]').fill('fixture');
    await dialog.getByRole('button', { name: '确认' }).click();
  };
  await page.goto(origin + '/web.html');
  await button('同步空间').click();
  await button('查看 1 项文件错误').click();
  await dialog.getByText('errors.txt').waitFor();
  await dialog.getByRole('button', { name: '关闭', exact: true }).click();
  await button('检查本地改动').click();
  await dialog.getByText('changes.txt').waitFor();
  await button('预览整空间撤销').click();
  const backup = dialog.getByLabel(/撤销前备份/);
  await backup.waitFor();
  assert(await backup.isChecked());
  await backup.uncheck();
  assert(await button('继续确认').isDisabled());
  await dialog.getByLabel(/我了解可能永久/).check();
  assert(await button('继续确认').isEnabled());
  await backup.check();
  await button('继续确认').click();
  await dialog.getByLabel(/输入空间名称/).fill('A');
  await confirm();
  await dialog.getByText(/已核验，本地/).waitFor();
  await dialog.getByText('revert-backups/sample/files').waitFor();
  assert.deepEqual(writes.pop().revert, { revision: 'rev', confirm: 'A', skipBackup: false, acceptLoss: false });
  await dialog.getByRole('button', { name: '关闭', exact: true }).click();
  await button('编辑策略').click();
  await dialog.getByRole('combobox', { name: '下载顺序', exact: true }).selectOption('smallestFirst');
  await confirm();
  await dialog.waitFor({ state: 'hidden' });
  assert.deepEqual(writes[0].change, { key: 'order', previous: 'random', value: 'smallestFirst' });
  await button('编辑保留策略').click();
  await dialog.getByLabel('版本策略').selectOption('staggered');
  await confirm();
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(writes[1].strategy, 'staggered');
  await button('内容浏览').click();
  assert(!queries.includes('browse'));
  assert.equal(await button('加密笔记').count(), 0);
  await button('全局索引').click();
  await dialog.getByText('index/').click();
  await dialog.getByText('index/preview.jpg').waitFor();
  await page.setViewportSize({ width: 390, height: 844 });
  assert(await dialog.evaluate(node => node.scrollWidth <= node.clientWidth && node.getBoundingClientRect().right <= innerWidth));
  await dialog.getByRole('button', { name: '关闭', exact: true }).click();
  await page.setViewportSize({ width: 1440, height: 960 });
  await button('活动日志').click();
  await page.getByRole('tab', { name: '当前队列' }).click();
  await page.getByText('对端下载中', { exact: true }).waitFor();
  await button('查看任务 local.mov').click();
  await button('优先下载').click();
  await confirm();
  await page.locator('dialog[open]').nth(1).waitFor({ state: 'hidden' });
  assert.equal(writes[2].kind, 'priority');
  await dialog.getByRole('button', { name: '关闭', exact: true }).click();
  await button('恢复管理').click();
  await page.getByRole('tab', { name: '冷备快照' }).click();
  await page.getByText('current-plan').waitFor();
  assert.equal(await page.getByText('other-plan').count(), 0);
  await page.close();
}

async function resourceSettings() {
  const initial = { fsWatcherDelayS: 10, fsWatcherTimeoutS: 0, copiers: 0, hashers: 0, pullerMaxPendingKiB: 0 };
  const state = { A: { current: initial }, node: { current: { maxFolderConcurrency: 0 } } };
  const writes = [];
  const { page, button } = await fixture(webDir, (route, url) => {
    const path = url.pathname;
    if (path.startsWith('/api/auth/')) return route.fulfill({ json: { signedIn: true } });
    if (path.endsWith('/workspace')) return route.fulfill({ json: snapshot });
    if (path.endsWith('/files/access')) return route.fulfill({ json: { mode: 'write' } });
    if (path.endsWith('/files')) return route.fulfill({ json: { items: url.searchParams.get('path')
      ? [{ ...entry, path: 'photos/sample.txt' }] : [{ name: 'photos', path: 'photos', directory: true }] } });
    if (path.endsWith('/file')) return route.fulfill(url.searchParams.get('view') === 'info'
      ? { json: { ...entry, path: 'photos/sample.txt' } } : { body: 'abc' });
    if (path.endsWith('/resources')) {
      const scope = url.searchParams.get('space') ?? 'node';
      if (route.request().method() === 'POST') {
        const { previous, next } = route.request().postDataJSON();
        assert.deepEqual(previous, state[scope].current);
        writes.push(scope);
        state[scope] = { current: next, undo: previous };
      }
      return route.fulfill({ json: state[scope] });
    }
    return route.fulfill({ json: { items: [], records: [], total: 0 } });
  });
  const dialog = page.locator('dialog');
  const save = async () => {
    await dialog.locator('[name=password]').fill('fixture');
    await dialog.getByRole('button', { name: '保存' }).click();
    await dialog.waitFor({ state: 'hidden' });
  };
  await page.goto(origin + '/web.html');
  await button('同步空间').click();
  await button('编辑资源策略').click();
  assert.equal(await dialog.locator('select').inputValue(), '均衡');
  await dialog.locator('select').selectOption('高性能');
  assert.equal(await dialog.getByLabel('复制并发').inputValue(), '8');
  await dialog.locator('select').selectOption('自定义');
  await dialog.getByLabel('最长等待').fill('1');
  assert(await dialog.getByRole('button', { name: '保存' }).isDisabled());
  await dialog.locator('select').selectOption('节能');
  assert.equal(writes.length, 0);
  await save();
  assert.equal(state.A.current.copiers, 1);
  await button('编辑资源策略').click();
  await button('恢复上次设置').click();
  await save();
  assert.deepEqual(state.A.current, initial);
  await button('系统设置').click();
  await page.getByRole('tab', { name: '引擎与运行' }).click();
  await button('设置并发').click();
  await dialog.getByLabel('同时处理的空间数').fill('1');
  await save();
  assert.deepEqual(state.node.current, { maxFolderConcurrency: 1 });
  assert.deepEqual(writes, ['A', 'A', 'node']);
  await button('内容浏览').click();
  assert.equal(await button('扫描此目录').count(), 0);
  await page.locator('.console-list-button').filter({ hasText: 'photos' }).first().click();
  const scan = async (label, sub) => {
    const request = page.waitForRequest(req => req.url().endsWith('/workspace') && req.method() === 'POST');
    await button(label).click();
    assert.deepEqual((await request).postDataJSON(), { action: 'scan_path', id: 'A', sub });
  };
  await scan('扫描此目录', 'photos');
  await page.locator('.console-list-button').filter({ hasText: entry.name }).first().click();
  await scan('扫描此文件', 'photos/sample.txt');
  await page.close();
}

async function connectionAndHistory() {
  const writes = [];
  let strategy;
  const peer = { id: 'Home', name: 'Home', connected: false, paused: false, selectedRoute: 'native', tailnetBound: true };
  const { page, button } = await fixture(webDir, (route, url) => {
    const path = url.pathname;
    if (path.startsWith('/api/auth/')) return route.fulfill({ json: { signedIn: true } });
    if (path.endsWith('/workspace')) return route.fulfill({ json: { ...snapshot, observedAt: new Date().toISOString(), devices: [peer] } });
    if (path.endsWith('/activity/queue')) return route.fulfill({ json: { items: [], recent: ['A','B','removed'].map(space =>
      ({ space, path: space + '/sample.txt', at: new Date().toISOString() })) } });
    if (path.endsWith('/tailnet')) return route.fulfill({ json: { state: 'off', enabled: false } });
    if (path.endsWith('/diagnostics/query')) {
      const query = route.request().postDataJSON();
      assert.equal(query.deviceId, 'Home');
      assert.equal(query.connectionsOnly, true);
      return route.fulfill({ json: { records: [{ kind: 'engine_disconnected', at: Date.now() - 1000 }, { kind: 'engine_connected', at: Date.now() - 2000 }] } });
    }
    if (path.endsWith('/devices/network')) {
      const request = route.request().postDataJSON();
      if (request) writes.push(request);
      if (request?.action === 'device_route') strategy = request.route.startsWith('auto-') ? request.route : undefined;
      return route.fulfill({ json: { authorized: true, bound: true, route: 'native', node: 'home', peers: [],
        strategy, strategyState: '首选', strategyReason: '首选通道已稳定', lanEvidence: '未知，宿主网卡不可见',
        ...(request?.action === 'device_probe' ? { discovery: 2, probe: 'reachable' } : {}) } });
    }
    return route.fulfill({ json: { items: [], records: [], total: 0 } });
  });
  await page.goto(origin + '/web.html');
  const recent = page.locator('.recent-transfers');
  await recent.getByText('A/sample.txt').waitFor();
  assert.equal(await recent.locator('li').count(), 2);
  await button('活动日志').click();
  await page.getByRole('tab', { name: '当前队列' }).click();
  await page.getByLabel('按队列空间筛选').selectOption('B');
  await recent.getByText('B/sample.txt').waitFor();
  assert.equal(await recent.locator('li').count(), 1);
  await button('设备管理').click();
  await button('已配对设备').click();
  await button('管理策略').click();
  await page.getByText('连接历史 · 近 24 小时').click();
  await page.getByText('引擎已断开').waitFor();
  await page.setViewportSize({width: 390, height: 844});
  assert(await page.locator('.device-policy-body').evaluate(el => el.scrollWidth <= el.clientWidth));
  const check = async name => {
    await button(name).click();
    await page.locator('dialog [name=password]').fill('test');
    await button('确认').click();
    await page.locator('dialog').waitFor({ state: 'hidden' });
  };
  await check('探寻设备');
  await page.getByText(/2 个候选地址.*探测有回应/).waitFor();
  await check('立即连接');
  await page.getByText(/已请求连接，等待引擎确认/).waitFor();
  assert(await button('立即连接').isDisabled());
  assert.deepEqual(writes.map(r => r.action), ['device_probe','device_connect']);
  peer.connected = true;
  peer.path = 'relay';
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await page.locator('#device-policy-panel').getByText(/^同步已连接 · /).waitFor();
  assert(await button('立即连接').isDisabled());
  await page.getByText('未知，宿主网卡不可见').waitFor();
  await page.getByText('自动选路 · 关闭').click();
  const choice = page.getByLabel('首选与备用通道');
  assert.equal(await choice.locator('option[value^="lan-"]').count(), 0);
  assert(await button('启用自动选路').isDisabled());
  await choice.selectOption('auto-tailnet');
  await button('启用自动选路').click();
  await page.locator('dialog').getByText(/Tailnet 优先，原生备用/).waitFor();
  await button('取消').click();
  assert.equal(writes.length, 2);
  await choice.selectOption('auto-native');
  await check('启用自动选路');
  await page.getByText('首选 · 首选通道已稳定').waitFor();
  assert.equal(await page.locator('[name=address]').count(), 0);
  assert(await page.locator('.device-policy-body').evaluate(el => el.scrollWidth <= el.clientWidth));
  // Manual override is meaningful even if it keeps the current route.
  await check('原生通道');
  await page.getByText('自动选路 · 关闭').waitFor();
  assert.deepEqual(writes.slice(2), [
    { action: 'device_route', deviceId: 'Home', route: 'auto-native' },
    { action: 'device_route', deviceId: 'Home', route: 'native' },
  ]);
  await choice.selectOption('auto-native');
  await button('启用自动选路').click();
  await page.locator('dialog [name=password]').waitFor();
  peer.connected = false;
  peer.paused = true;
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await page.getByText('设备已暂停，请先恢复。').waitFor();
  await page.locator('dialog').waitFor({ state: 'hidden' });
  assert.equal(writes.length, 4);
  assert.equal(await choice.count(), 0);
  assert(await button('立即连接').isDisabled() && await button('探寻设备').isDisabled());
  await page.close();
}

async function dailyActions() {
  const json = { ...entry, name: 'test.json', path: 'test.json' };
  const conflict = { id: 12, at: Date.now(), space: 'A', path: 'same.txt', action: 'conflict-detected' };
  const state = { ...snapshot, activityAvailable: true, spaces: snapshot.spaces.map(item => ({ ...item, paused: item.id === 'B' })) };
  state.devices = ['Laptop', 'Office'].map(id => ({ id, connected: true, name: id }));
  state.spaces[0].peers = state.devices.map(device => ({ deviceId: device.id, state: 'valid', completion: 90,
    needItems: 1, needDeletes: 0, observedAt: state.observedAt }));
  let showFile = false, hideActive = false;
  let writes = 0;
  const { page, button, editor } = await fixture(webDir, (route, url) => {
    const path = url.pathname;
    if (path.startsWith('/api/auth/')) return route.fulfill({ json: { signedIn: true } });
    if (path.endsWith('/workspace')) return route.fulfill({ json: state });
    if (path.endsWith('/activity/conflicts')) return route.fulfill({ json: { items: [conflict] } });
    if (path.endsWith('/activity')) return route.fulfill({ json: { items: [conflict, { ...conflict, id: 10, at: conflict.at - 60000 }] } });
    if (path.endsWith('/activity/queue') && showFile) return route.fulfill({ json: { partial: false, items: [
      { space: 'A', path: json.path, state: 'sync-waiting', direction: 'send', device: 'Laptop' },
    ] } });
    if (path.endsWith('/activity/queue')) return route.fulfill({ json: { partial: true, items: [
      { space: 'A', path: 'waiting', state: 'sync-waiting', direction: 'receive' },
      ...(hideActive ? [] : [{ space: 'A', path: 'active', state: 'syncing', direction: 'receive' }]),
    ] } });
    if (path.endsWith('/files/access')) return route.fulfill({ json: { mode: 'write' } });
    if (path.endsWith('/files')) return route.fulfill({ json: { items: [json] } });
    if (path.endsWith('/file')) {
      if (route.request().method() === 'PUT') writes++;
      if (url.searchParams.get('view') === 'info') return route.fulfill({ json });
      return route.fulfill({ body: '{}', headers: { ETag: '"v1"', 'Content-Type': 'text/plain' } });
    }
    return route.fulfill({ json: { items: [], records: [], total: 0 } });
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(origin + '/web.html');
  await button('快速检索').waitFor();
  for (const width of [320, 390]) {
    await page.setViewportSize({ width, height: 844 });
    const header = page.locator('.overview .page-header');
    assert(await header.evaluate(node => node.scrollWidth <= node.clientWidth));
  }
  await button('快速检索').click();
  await page.locator('.search-results').getByText('活动日志', { exact: true }).click();
  await page.getByText('未匹配当前冲突').waitFor();
  assert.equal(await button('查看恢复管理').count(), 1);
  await page.getByRole('tab', { name: '当前队列' }).click();
  const filter = page.getByLabel('按队列状态筛选');
  await filter.selectOption('syncing');
  await page.getByText('文件 1 / 2 项 · 部分队列未读取').waitFor();
  await button('查看任务 active').click();
  hideActive = true;
  const task = page.getByRole('dialog', { name: '队列任务详情' });
  await task.getByText('当前队列未列出，完成状态未知').waitFor();
  await task.getByRole('button', { name: '关闭', exact: true }).last().click();
  await filter.selectOption('paused');
  await page.getByText('已暂停 1 个空间').waitFor();
  assert.equal(await page.locator('.activity-queue-file').count(), 0);
  assert.equal(await page.locator('.transfer-queue li').count(), 1);
  showFile = true;
  await page.setViewportSize({ width: 1200, height: 900 });
  await button('内容浏览').click();
  await page.locator('.console-list-button').filter({ hasText: json.name }).first().click();
  const target = page.getByLabel('文件目标设备');
  const facts = page.locator('.file-facts');
  const poll = () => page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await facts.getByText('对端待接收').waitFor();
  await target.selectOption('Office');
  await facts.getByText('当前队列未列出').waitFor();
  state.devices[1].connected = false;
  await poll();
  await facts.getByText('同步未连接').waitFor();
  state.spaces[0].peers.pop();
  await poll();
  await facts.getByText('目标已移出分享列表').waitFor();
  assert.equal(await target.inputValue(), 'Office');
  await target.selectOption('Laptop');
  await facts.getByText('对端待接收').waitFor();
  await button('编辑文本').click();
  assert.equal(await button('复制完整路径').count(), 0);
  await editor.fill('{"n":9007199254740993,"n":[{},true,"a, b"]}');
  await button('格式化 JSON').click();
  assert.equal(await editor.inputValue(), '{\n  "n": 9007199254740993,\n  "n": [\n    {},\n    true,\n    "a, b"\n  ]\n}');
  await editor.fill('{"bad":}');
  await button('格式化 JSON').click();
  await page.getByText(/草稿已保留/).waitFor();
  await facts.getByText('草稿尚未保存').waitFor();
  assert.equal(await editor.inputValue(), '{"bad":}');
  assert.equal(writes, 0);
  await page.close();
}

async function trayReturn() {
  const { page, button } = await fixture(desktopDir, route => route.abort());
  await page.setViewportSize({ width: 310, height: 460 });
  await page.addInitScript(state => {
    window.__TAURI_INTERNALS__ = { invoke: async command => command === 'tray_state' ? state : null };
  }, { ...snapshot, queue: Array.from({ length: 12 }, (_, i) => ({ space: 'A', path: i + '.txt', state: 'syncing' })), recent: [] });
  await page.goto(origin + '/tray.html');
  await button('当前队列 · 12').waitFor();
  const list = page.locator('.tray-queue');
  await list.evaluate(node => { node.scrollTop = 105; });
  await button('关于 SyncCat').click();
  await button('返回托盘菜单').click();
  assert.equal(await list.evaluate(node => node.scrollTop), 105);
  await page.close();
}

async function web() {
  let failures = 0, mode = 'write', tag = '"v1"', body = 'abc', signedIn = true;
  let accessFailure = 0;
  let delayVerification;
  const writes = [];
  const { page, button, browse, select, editor, edit } = await fixture(webDir, async (route, url) => {
    const path = url.pathname;
    if (path === '/api/auth/login') signedIn = true;
    if (path === '/api/auth/logout') signedIn = false;
    if (path.startsWith('/api/auth/')) return route.fulfill({ json: { signedIn } });
    if (path.endsWith('/workspace')) {
      if (failures > 0) {
        failures--;
        return route.fulfill({ status: 503, json: { error: 'offline' } });
      }
      return route.fulfill({ json: snapshot });
    }
    if (path.endsWith('/files/access')) return accessFailure
      ? route.fulfill({ status: accessFailure, json: { error: 'access unavailable' } }) : route.fulfill({ json: { mode } });
    if (path.endsWith('/files')) return route.fulfill({ json: { items: [entry] } });
    if (path.endsWith('/verify')) await delayVerification;
    if (path.endsWith('/file')) {
      if (route.request().method() === 'PUT') {
        body = route.request().postData();
        writes.push([url.searchParams.get('space'), route.request().headers()['if-match'], body]);
        return route.fulfill({ json: {} });
      }
      if (url.searchParams.get('view') === 'info') return route.fulfill({ json: entry });
      return route.fulfill({ body, headers: { ETag: tag, 'Content-Type': 'text/plain; charset=utf-8' } });
    }
    return route.fulfill({ json: { items: [], records: [], total: 0 } });
  });
  const check = async text => {
    await editor.waitFor();
    assert.equal(await editor.inputValue(), text);
  };
  const poll = () => page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  const offline = page.getByText('草稿已暂存', { exact: false });
  const switchTo = id => page.locator('.browser-tabs').getByText(id, { exact: true }).click();
  const submit = async () => {
    await button('保存修改').click();
    await page.locator('dialog [name=password]').fill('fixture');
    await button('确认').click();
  };
  await page.goto(origin + '/web.html');
  await browse();
  await edit('draft A');
  await button('预览').click();
  assert.equal(await page.locator('.file-preview-text').innerText(), 'draft A');
  await button('编辑文本').click();
  await check('draft A');
  assert.equal(await page.evaluate(() => JSON.stringify([localStorage, sessionStorage]).includes('draft A')), false);
  failures = 1;
  await poll();
  await offline.waitFor();
  assert.equal(await button('保存修改').count(), 0);
  await check('draft A');
  for (const status of [404, 503]) {
    accessFailure = status;
    await switchTo('B');
    await switchTo('A');
    await page.getByText('当前会话已保留草稿', { exact: false }).waitFor();
    assert.equal(await editor.count(), 0);
    assert.equal(await button('保存修改').count(), 0);
    accessFailure = 0;
    await button('重试读取权限').click();
    await check('draft A');
  }
  await switchTo('B');
  await edit('draft B');
  await switchTo('A');
  await check('draft A');
  await page.locator('.nav-item').filter({ hasText: '总概览' }).click();
  await browse();
  await check('draft A');
  let release;
  delayVerification = new Promise(resolve => { release = resolve; });
  await submit();
  failures = Infinity;
  await poll();
  await offline.waitFor();
  release();
  await button('重试连接').click();
  await offline.waitFor();
  assert.deepEqual(writes, []);
  failures = 0;
  tag = '"v2"';
  await poll();
  await check('draft A');
  await page.getByText('文件已变化。', { exact: false }).waitFor();
  assert.equal(await button('保存修改').isDisabled(), true);
  await button('取消编辑').click();
  await switchTo('B');
  await check('draft B');
  await switchTo('A');
  await page.evaluate(() => new BroadcastChannel('synccat-revoked').postMessage('B'));
  await switchTo('B');
  await edit('draft B again');
  mode = 'read';
  await switchTo('A');
  await switchTo('B');
  await page.getByText('只读', { exact: true }).waitFor();
  mode = 'write';
  await switchTo('A');
  await switchTo('B');
  await select();
  await button('编辑文本').click();
  await check('abc');
  await editor.fill('changed\ntext');
  await submit();
  await editor.waitFor({ state: 'hidden' });
  assert.deepEqual(writes, [['B', '"v2"', 'changed\ntext']]);
  await edit('discard after logout');
  const unload = page.waitForEvent('dialog').then(async dialog => {
    assert.equal(dialog.type(), 'beforeunload');
    await dialog.dismiss();
  });
  // A cancelled navigation may reject immediately or remain pending until its timeout.
  await Promise.all([unload, page.reload({ timeout: 3000 }).catch(() => {})]);
  await check('discard after logout');
  assert.equal(await button('退出登录').count(), 0);
  await button('系统设置').click();
  await page.locator('.settings-view .page-header').getByText('退出登录').waitFor();
  page.once('dialog', dialog => dialog.dismiss());
  await button('退出登录').click();
  await browse();
  await switchTo('B');
  await check('discard after logout');
  await button('系统设置').click();
  page.once('dialog', dialog => dialog.accept());
  await button('退出登录').click();
  await page.locator('#username').fill('fixture');
  await page.locator('#password').fill('fixture');
  await button('登录').click();
  await browse();
  await switchTo('B');
  await select();
  await button('编辑文本').click();
  await check('changed\ntext');
  await editor.fill('another session');
  await page.evaluate(() => new BroadcastChannel('synccat-session').postMessage('changed'));
  await page.locator('#username').waitFor();
  assert.equal(await editor.count(), 0);
  await page.close();
}

async function recovery() {
  let review = { source: 'archived-v1', target: 'current-v1' };
  let status = 409, offline = false, verification;
  const version = { ...entry, id: '1', space: 'A', archivedAt: 1, reason: 'restore' };
  const conflict = { path: 'sample.sync-conflict-20261212-123456-ABCDEFG.txt', original: entry.path, modifiedAt: 1 };
  const posts = [];
  const { page, button } = await fixture(webDir, async (route, url) => {
    const path = url.pathname;
    if (path === '/api/auth/session') return route.fulfill({ json: { signedIn: true } });
    if (path.endsWith('/workspace')) return offline
      ? route.fulfill({ status: 503, json: { error: 'offline' } }) : route.fulfill({ json: snapshot });
    if (path.endsWith('/versions')) return route.fulfill({ json: url.searchParams.has('review')
      ? review : { versions: [version], conflicts: [conflict], writable: true, policyEditable: true } });
    if (path.endsWith('/verify')) await verification;
    if (path.endsWith('/version') || path.endsWith('/file')) return route.fulfill({ body: url.searchParams.get('revision') ?? '' });
    if (path.endsWith('/version/restore') || path.endsWith('/conflict')) {
      posts.push(route.request().postDataJSON());
      return route.fulfill({ status, json: { error: 'stale reference' } });
    }
    return route.fulfill({ json: { items: [], records: [], total: 0 } });
  });
  const confirm = async () => {
    await page.locator('dialog [name=password]').fill('fixture');
    await button('确认').click();
  };
  const show = text => page.getByText(text, { exact: true }).waitFor();
  const restore = button('恢复到原位置'), current = button('保留当前文件'), replace = button('保留冲突副本'), refresh = button('重新核对');
  await page.goto(origin + '/web.html');
  await button('恢复管理').click();
  await show(review.source);
  await show(review.target);
  await button('逐行对比').click();
  await page.locator('.archive-diff .added').getByText('+ ' + review.source).waitFor();
  await page.locator('.archive-diff .removed').getByText('− ' + review.target).waitFor();
  await button('逐行对比').click();
  await current.click();
  await button('取消').click();
  assert.equal(posts.length, 0);
  await replace.click();
  await confirm();
  await refresh.waitFor();
  assert.deepEqual(posts.at(-1), { review, path: conflict.path, keep: 'conflict' });
  assert(await current.isDisabled() && await replace.isDisabled());
  review = { source: 'archived-v2', target: 'missing' };
  await refresh.click();
  await show('当前文件已不存在。');
  assert(await current.isDisabled() && await replace.isEnabled());
  await page.getByRole('tab', { name: '历史版本' }).click();
  await show(review.source);
  await restore.click();
  await page.getByText('将新建文件', { exact: false }).waitFor();
  await confirm();
  await refresh.waitFor();
  assert.deepEqual(posts.at(-1), { review, id: '1' });
  assert(await restore.isDisabled());
  status = 428;
  review = { source: 'archived-v3', target: 'new-file' };
  await refresh.click();
  await show(review.source);
  await restore.click();
  await confirm();
  await refresh.waitFor();
  assert.deepEqual(posts.at(-1), { review, id: '1' });
  assert(await restore.isDisabled());
  const valid = review;
  review = {};
  await refresh.click();
  await show('请刷新页面后重新核对文件。');
  assert(await restore.isDisabled());
  review = valid;
  await refresh.click();
  await show(review.source);
  let release;
  verification = new Promise(resolve => { release = resolve; });
  await restore.click();
  await confirm();
  offline = true;
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await show('offline');
  const verified = page.waitForResponse(response => response.url().endsWith('/verify'));
  release();
  await verified;
  offline = false;
  await button('重试连接').click();
  await show(review.source);
  assert.equal(posts.length, 3);
  await page.close();
}

async function storage() {
  const pdf = '%PDF-1.4\n%%EOF';
  const extra = ['table.csv', 'paper.pdf'].map((path, i) => ({ id: String(i), space: 'B', path,
    archivedAt: Date.now(), modifiedAt: 1, size: pdf.length, reason: 'edit' }));
  const probes = [];
  const versions = Array.from({ length: 23 }, (_, id) => ({ id: String(id), space: 'A', size: 42, reason: 'edit',
    path: id < 2 ? 'work/file.md' : 'other/' + id + '.txt', archivedAt: Date.now() - id * 1000, modifiedAt: 1 }));
  const plan = { id: 'A1', name: 'Photos', target: 'private-target', credential: 'private-key', backend: 'local', space: 'A', everyHours: 24, keep: 3, enabled: true,
    lastAttempt: Date.now(), lastStatus: 'failed' };
  const snapshots = ['a', 'b'].map((letter, i) => ({ id: letter.repeat(64), summary: { total_bytes_processed: 123 }, time: new Date(1000 + i * 1000).toISOString() }));
  const actions = [];
  const state = structuredClone(snapshot);
  let restic = true;
  const { page, button } = await fixture(webDir, (route, url) => {
    const path = url.pathname;
    if (path.startsWith('/api/auth/')) return route.fulfill({ json: { signedIn: true } });
    if (path.endsWith('/workspace')) return route.fulfill({ json: state });
    if (path.endsWith('/backups/preflight')) {
      probes.push(route.request().postDataJSON());
      return route.fulfill({ json: { status: 'new' } });
    }
    if (path.endsWith('/version') && url.searchParams.get('space') === 'B') {
      return route.fulfill({ body: url.searchParams.get('id') === '0' ? '"a,b","c""d"\r\n"<script>",x' : pdf });
    }
    if (path.endsWith('/versions')) return route.fulfill({ json: { versions: url.searchParams.get('space') === 'B' ? extra : versions, conflicts: [], writable: false, policyEditable: true, policy: '' } });
    if (path.endsWith('/version')) return route.fulfill({ body: 'preview-' + url.searchParams.get('id') });
    if (path.endsWith('/backups/action')) actions.push(route.request().postDataJSON());
    if (path.endsWith('/backups')) return route.fulfill({ json: { tasks: [plan], restic } });
    if (path.endsWith('/backups/snapshots')) return route.fulfill({ json: snapshots });
    return route.fulfill({ json: { items: [] } });
  });
  await page.goto(origin + '/web.html');
  await button('恢复管理').click();
  await page.getByRole('tab', { name: '历史版本' }).click();
  await page.getByText('22 个文件 · 23 个版本').waitFor();
  await button('下一页').click();
  await page.getByText('2 / 2', { exact: true }).waitFor();
  await button('上一页').click();
  await page.getByLabel('所选文件的版本').selectOption('1');
  for (const mode of ['timeline', 'directories', 'files']) {
    await page.getByLabel('历史版本布局').selectOption(mode);
    assert.equal(await page.getByLabel('所选文件的版本').inputValue(), '1');
    await page.getByText('preview-1', { exact: true }).waitFor();
  }
  assert(await button('恢复到原位置').isDisabled());
  await page.getByLabel('文件格式').selectOption('.md');
  await page.getByText('1 个文件 · 2 个版本').waitFor();
  await page.getByLabel('搜索归档路径').fill('not-here');
  await page.getByText('没有符合筛选条件的版本').waitFor();
  await button('清空筛选').click();
  await page.getByLabel('历史版本布局').selectOption('directories');
  await page.getByLabel('所选文件的版本').selectOption('1');
  versions.splice(0, 2);
  await page.locator('.page-header').getByRole('button', { name: '刷新', exact: true }).click();
  await page.getByText('原选版本已不可用，请重新选择。').waitFor();
  assert.equal(await page.getByLabel('归档目录').inputValue(), 'other/');
  assert.equal(await page.locator('.archive-row').count(), 20);
  assert.equal(await button('恢复到原位置').count(), 0);
  await button('跨空间检索').click();
  await page.getByLabel('文件格式').selectOption('.csv');
  await page.getByText(/B .*table.csv/).click();
  assert.equal(await page.getByLabel('恢复来源空间').inputValue(), 'B');
  await button('表格预览').click();
  assert.deepEqual(await page.locator('td').allTextContents(), ['a,b', 'c"d', '<script>', 'x']);
  await button('跨空间检索').click();
  await page.getByText(/B .*paper.pdf/).click();
  await button('准备 PDF 预览').click();
  await page.getByRole('link', { name: '在新标签页查看 PDF' }).waitFor();
  await page.getByLabel('恢复来源空间').selectOption('A');
  await button('版本保留设置').click();
  await page.getByRole('spinbutton').fill('88');
  state.spaces.shift();
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await page.getByText('原空间已不可用，请重新选择').waitFor();
  await page.locator('dialog').waitFor({ state: 'hidden' });
  assert.equal(await page.getByLabel('恢复来源空间').inputValue(), '');
  await page.getByLabel('恢复来源空间').selectOption('B');
  await button('版本保留设置').click();
  assert.equal(await page.getByRole('spinbutton').inputValue(), '0');
  await button('取消').click();
  await button('容灾与备份').click();
  await button('重试备份').click();
  plan.lastAttempt = plan.lastSuccess = Date.now();
  plan.lastStatus = 'success';
  await page.locator('dialog [name=password]').fill('fixture');
  await button('确认').click();
  await page.getByText('已有新的备份记录，请关闭后核对结果。').waitFor();
  assert.equal(actions.length, 0);
  await button('取消').click();
  await button('查看快照').click();
  await page.getByLabel('按快照 ID 筛选').fill('bbb');
  await page.getByText('1 / 2 个快照').waitFor();
  const restore = button('恢复到隔离目录');
  const confirm = async () => {
    await page.locator('dialog [name=password]').fill('fixture');
    await button('确认').click();
  };
  await restore.click();
  await page.getByText(snapshots[1].id, { exact: false }).waitFor();
  plan.keep = 2;
  await confirm();
  await page.getByText('备份计划已变化，请关闭后重新核对。').waitFor();
  assert.equal(actions.length, 0);
  await button('取消').click();
  await page.getByText(/保留 2 份快照/).waitFor();
  await restore.click();
  await confirm();
  await page.locator('dialog').waitFor({ state: 'hidden' });
  assert.deepEqual(actions, [{ id: 'A1', snapshot: snapshots[1].id, action: 'restore' }]);
  await page.getByText(/123 B/).first().waitFor();
  await button('校验快照').click();
  await confirm();
  await page.locator('dialog').waitFor({ state: 'hidden' });
  assert.deepEqual(actions[1], { id: 'A1', snapshot: snapshots[1].id, action: 'verify-snapshot' });
  const download = page.waitForEvent('download');
  await button('导出脱敏配置').click();
  let report = '';
  for await (const chunk of await (await download).createReadStream()) report += chunk;
  assert(!/Photos|private-target|private-key|LOCAL/.test(report));
  assert.deepEqual(JSON.parse(report).plans, [{ backend: 'local', everyHours: 24, keep: 2, enabled: true }]);
  await button('新建备份计划').click();
  await page.locator('dialog [name=target]').fill('shared');
  await page.locator('dialog [name=credential]').fill('main');
  await page.locator('dialog [name=password]').fill('fixture');
  await button('预检备份目标').click();
  const result = page.getByText('目标尚未初始化，未测试写入。');
  await result.waitFor();
  assert.deepEqual(probes, [{ target: 'shared', credential: 'main', backend: 'local' }]);
  await page.locator('dialog [name=target]').fill('changed');
  await result.waitFor({ state: 'hidden' });
  await button('取消').click();
  restic = false;
  await page.getByText('此节点未安装 Restic').waitFor();
  assert(await button('立即备份').isDisabled());
  assert(await button('查看快照').isDisabled());
  await page.close();
}

async function network() {
  const startedAt = new Date(Date.now() - 60000).toISOString();
  let tick = 0, expired = false, paused = false, autoBound = false;
  let release;
  const verification = new Promise(resolve => { release = resolve; });
  const policyWrites = [];
  const { page, button } = await fixture(webDir, async (route, url) => {
    const path = url.pathname;
    if (path === '/api/auth/session') return route.fulfill({ json: { signedIn: true } });
    if (path.endsWith('/workspace')) {
      const now = Date.now();
      const observedAt = new Date(now).toISOString();
      const outBytesTotal = ++tick * 1000;
      const devices = [
        { id: 'Alpha', name: 'Alpha', selectedRoute: 'tailnet', connected: false, tailnetBound: true, tailnetProbe: 'reachable' },
        { id: 'Beta', name: 'Beta', selectedRoute: 'native', paused, connected: true, path: 'tcp',
          tailnetBound: autoBound, tailnetAutoBound: autoBound,
          connections: [{ path: 'tcp', startedAt, inBytesTotal: 100, outBytesTotal: 0 },
            { path: 'tailnet', startedAt, inBytesTotal: 0, outBytesTotal }] },
      ];
      return route.fulfill({ json: { ...snapshot, observedAt, devices, onlineDeviceCount: 2,
        traffic: { at: observedAt, inBytesTotal: 100, outBytesTotal },
        observation: { at: now - (expired ? 16000 : 500), paths: [{ deviceId: 'Beta', channel: 'tailnet', path: 'derp' }] } } });
    }
    if (path.endsWith('/activity/queue')) return route.fulfill({ json: {
      items: ['Alpha', 'Beta', undefined].map(device => ({ space: 'A', path: (device ?? 'unknown') + '.txt', device, direction: 'send', state: 'sync-waiting' })),
      recent: [{ space: 'A', path: 'local.txt', at: startedAt }],
    } });
    if (path.endsWith('/devices/network')) {
      if (route.request().method() === 'POST') policyWrites.push(route.request().postDataJSON());
      return route.fulfill({ json: { authorized: true, bound: autoBound, tailnetAutoBound: autoBound,
        route: 'native', node: autoBound ? 'beta' : undefined,
        peers: [{ id: 'beta', name: 'Beta', address: '100.64.1.3', online: true }] } });
    }
    if (path.endsWith('/devices/policy')) {
      if (route.request().method() === 'POST') policyWrites.push(route.request().postDataJSON());
      return route.fulfill({ json: { address: '', maxSendKbps: 0, maxRecvKbps: 0 } });
    }
    if (path.endsWith('/verify')) await verification;
    if (path.endsWith('/tailnet')) return route.fulfill({ json: { state: 'off', enabled: false } });
    return route.fulfill({ json: { items: [], records: [], total: 0 } });
  });
  const poll = () => page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await page.goto(origin + '/web.html');
  const alpha = page.locator('.topo-node').filter({ hasText: 'Alpha' });
  await alpha.getByText('同步未连接', { exact: false }).waitFor();
  await alpha.getByText('Tailnet 有回应').waitFor();
  await poll();
  await page.locator('.topo-node').getByText('活跃 Tailnet · DERP', { exact: false }).waitFor();
  const betaNode = page.locator('.topo-node').filter({ hasText: 'Beta' });
  const original = await betaNode.boundingBox();
  const tip = page.locator('.topo-details');
  await betaNode.hover();
  await tip.getByText('累计上传').waitFor();
  assert.match(await tip.innerText(), /100 B/);
  assert.doesNotMatch(await tip.locator('dd').nth(1).innerText(), /未知/);
  await betaNode.click();
  await page.mouse.move(5, 5);
  await page.getByRole('dialog', { name: 'Beta 节点详情' }).waitFor();
  assert.deepEqual(await betaNode.boundingBox(), original);
  await page.keyboard.press('Escape');
  await tip.waitFor({ state: 'hidden' });
  await alpha.hover();
  await tip.getByText('同步未连接').waitFor();
  assert.equal(await tip.locator('.incoming').innerText(), '未知');
  await page.mouse.move(5, 5);
  await tip.waitFor({ state: 'hidden' });
  const localNode = page.locator('.topo-local button');
  await localNode.focus();
  await localNode.press('Enter');
  await tip.getByText('复制 ID').waitFor();
  await localNode.press('Enter');
  await tip.waitFor({ state: 'hidden' });
  await button('设备管理').click();
  await button('已配对设备').click();
  const beta = page.locator('.peer-rows li').filter({ hasText: 'Beta' });
  await beta.getByText('活跃 Tailnet · DERP', { exact: false }).waitFor();
  await beta.getByRole('button', { name: 'Beta', exact: true }).click();
  const details = page.getByRole('dialog', { name: 'Beta' });
  await details.getByText(/↓ .*\/s · ↑ .*\/s/).waitFor();
  await details.getByRole('button', { name: '关闭', exact: true }).last().click();
  await beta.getByRole('button', { name: '管理策略' }).click();
  const policy = page.locator('#device-policy-panel');
  await policy.getByText('TCP 直连 / Tailnet · DERP', { exact: false }).waitFor();
  await policy.getByText(/^Tailnet · DERP · /).first().waitFor();
  await policy.getByText('收发限速与固定地址').click();
  await policy.locator('[name=address]').fill('tcp://192.0.2.2:22000');
  await policy.getByLabel('显示全部可见 Tailnet 节点').check();
  await policy.getByRole('combobox').selectOption('beta');
  await button('确认绑定').click();
  const confirmation = page.getByRole('dialog', { name: '确认设备网络操作' });
  await confirmation.waitFor();
  autoBound = true;
  await poll();
  await confirmation.waitFor({ state: 'hidden' });
  await policy.getByText('Tailnet 已自动关联', { exact: false }).waitFor();
  assert.equal(await button('确认绑定').count(), 0);
  assert.equal(await policy.locator('[name=address]').inputValue(), 'tcp://192.0.2.2:22000');
  await policy.locator('[name=currentPassword]').fill('fixture');
  const verified = page.waitForResponse(response => response.url().endsWith('/verify'));
  await button('保存策略').click();
  await button('网络状态').click();
  release();
  await verified;
  const table = page.locator('.network-table');
  await table.getByText('local.txt').waitFor();
  await page.locator('.network-scopes').getByText('Beta').click();
  await table.getByText('Beta.txt').waitFor();
  assert.equal(await table.locator('tbody tr').count(), 1);
  await page.getByRole('tab', { name: '节点状态' }).click();
  await table.getByText(/↓ .*\/s · ↑ .*\/s/).waitFor();
  await table.getByRole('button', { name: 'Beta', exact: true }).click();
  await page.getByRole('tab', { name: '链路明细', selected: true }).waitFor();
  await table.locator('tr').filter({ hasText: 'Tailnet · DERP' }).getByText('活跃').waitFor();
  await table.locator('tr').filter({ hasText: 'TCP 直连' }).getByText('无流量').waitFor();
  expired = true;
  await poll();
  await table.getByText('Tailnet · 路径未知').waitFor();
  paused = true;
  await poll();
  await table.getByText('设备已暂停 · 暂无已连接链路').waitFor();
  await page.getByRole('tab', { name: '节点状态' }).click();
  await table.getByText('同步已暂停').waitFor();
  assert.deepEqual(policyWrites, []);
  await page.close();
}

async function assertStaleDeviceForm(page, title, reason, submit = title) {
  const dialog = page.getByRole('dialog', { name: title, exact: true });
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await dialog.getByText(reason).waitFor();
  assert.equal(await dialog.getByRole('button', { name: submit, exact: true }).isDisabled(), true);
  // Cover submitting the form itself, independently of the button's disabled state.
  await dialog.locator('form').evaluate(form => form.requestSubmit());
  await dialog.getByRole('button', { name: '取消', exact: true }).click();
}

async function peerAction(row, name) {
  await row.getByRole('button', { name: '更多', exact: true }).click();
  await row.getByRole('button', { name, exact: true }).click();
}

async function checkDeviceLayout(page, web) {
  const last = page.locator('.device-peers li').nth(19);
  const strategy = last.getByRole('button', { name: '管理策略' });
  const more = last.getByRole('button', { name: '更多', exact: true });
  const viewport = async locator => assert(await locator.evaluate(element => {
    const rect = element.getBoundingClientRect();
    return rect.height > 0 && rect.top >= 0 && rect.left >= 0 && rect.bottom <= innerHeight && rect.right <= innerWidth;
  }), 'Device action outside viewport: ' + locator);
  const sizes = [[1440, 900], [1000, 700], ...(web ? [[390, 844], [640, 360], [320, 568]] : [])];
  for (const [width, height] of sizes) {
    await page.setViewportSize({ width, height });
    await strategy.click();
    const policy = page.locator('#device-policy-panel');
    await policy.getByText('原生通道').waitFor();
    const close = policy.getByRole('button', { name: '关闭策略面板' });
    assert(await close.evaluate(element => element === document.activeElement));
    await viewport(policy);
    await policy.locator('.device-policy-body').evaluate(body => { body.scrollTop = body.scrollHeight; });
    await viewport(close);
    await page.keyboard.press('Escape');
    await policy.waitFor({ state: 'hidden' });
    assert(await strategy.evaluate(element => element === document.activeElement));
    await viewport(strategy);
    assert.equal((await strategy.boundingBox()).y, (await more.boundingBox()).y);
    await more.click();
    await viewport(last.getByRole('button', { name: '移除', exact: true }));
    await page.keyboard.press('Escape');
    assert(await more.evaluate(element => element === document.activeElement));
    assert(await page.locator('.main-content').evaluate(element => element.scrollWidth <= element.clientWidth));
  }
}

const longDeviceList = Array.from({ length: 20 }, (_, index) => ({
  id: 'PEER-' + index, name: '设备' + index + '-LongDeviceName'.repeat(5), paused: false, connected: false, selectedRoute: 'native',
}));

async function webDevices() {
  const state = structuredClone(snapshot);
  state.devices = [{ id: 'TARGET', name: 'Target', paused: false, connected: false }];
  state.pendingDevices = [{ id: 'INBOUND', name: 'Inbound' }];
  state.pairingClosesAt = Date.now() + 600000;
  const writes = [];
  const { page, button } = await fixture(webDir, async (route, url) => {
    const path = url.pathname;
    if (path === '/api/auth/session') return route.fulfill({ json: { signedIn: true } });
    if (path.endsWith('/workspace')) {
      if (route.request().method() === 'POST') {
        const request = route.request().postDataJSON();
        writes.push(request);
        if (request.action === 'remove_device') state.devices = [];
      }
      return route.fulfill({ json: state });
    }
    if (path.endsWith('/tailnet')) return route.fulfill({ json: { state: 'off', enabled: false } });
    if (path.endsWith('/devices/network')) return route.fulfill({ json: { authorized: true, bound: false, route: 'native', peers: [] } });
    return route.fulfill({ json: { items: [], records: [], total: 0 } });
  });
  await page.goto(origin + '/web.html');
  await button('设备管理').click();
  await button('已配对设备').click();
  await button('确认设备').click();
  state.pairingClosesAt += 60000;
  await assertStaleDeviceForm(page, '确认配对', '配对窗口已关闭或已更换');
  await button('确认设备').click();
  state.pendingDevices = [{ id: 'OTHER', name: 'Inbound' }];
  await assertStaleDeviceForm(page, '确认配对', '配对请求已变化');
  const row = page.locator('.device-peers li');
  await peerAction(row, '修改备注');
  const alias = page.getByLabel('本机备注', { exact: true });
  // A legacy name remains editable as an alias, but a concurrent change invalidates this form.
  assert.equal(await alias.inputValue(), 'Target');
  await alias.fill('Local remark');
  state.devices[0].name = 'Concurrent';
  await assertStaleDeviceForm(page, '修改本机备注', '设备信息已变化', '保存');
  await peerAction(row, '移除');
  state.devices[0].name = 'Renamed';
  await assertStaleDeviceForm(page, '移除设备', '设备已变化');
  await peerAction(row, '移除');
  state.spaces[0].peers = [{ deviceId: 'TARGET', state: 'notSharing' }];
  await assertStaleDeviceForm(page, '移除设备', '设备关联的空间已变化');
  assert.deepEqual(writes, []);
  await peerAction(row, '移除');
  await button('移除设备').click();
  await page.getByText('尚无对端设备').waitFor();
  assert.deepEqual(writes, [{ action: 'remove_device', deviceId: 'TARGET' }]);
  state.devices = longDeviceList;
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await checkDeviceLayout(page, true);
  await page.close();
}

async function desktopDevices() {
  const { page, button } = await fixture(desktopDir, route => route.abort());
  const local = Array(8).fill('LOCAL01').join('-');
  const target = Array(8).fill('TARGET1').join('-');
  const incoming = Array(8).fill('INBOUND').join('-');
  await page.addInitScript(({ snapshot, local, target, incoming }) => {
    window.isTauri = true;
    window.actions = [];
    window.deviceSnapshot = snapshot;
    // Keep the real clipboard and running nodes out of this test.
    Object.defineProperty(navigator, 'clipboard', { value: {
      async writeText(value) { window.copied = value; },
    } });
    snapshot.deviceId = local;
    snapshot.configDirectory = 'fixture-config';
    snapshot.engineVersion = 'v2.1.6';
    snapshot.expectedEngineVersion = 'v2.1.7';
    snapshot.spaces.push({ ...snapshot.spaces[0], id: 'C', label: 'Unrelated' });
    window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener() {} };
    window.__TAURI_INTERNALS__ = {
      metadata: { currentWindow: { label: 'main' } }, transformCallback: fn => fn,
      async invoke(command, args) {
        if (command === 'snapshot') return structuredClone(snapshot);
        if (command === 'tailnet_status') return { state: 'off', enabled: false };
        if (command === 'transfer_limits') return { maxSendKbps: 0, maxRecvKbps: 0 };
        if (command.startsWith('activity_')) return { items: [], recent: [], total: 0 };
        if (command !== 'peer_action') return null;
        const request = args.request;
        if (request.action !== 'device_network') window.actions.push(request);
        if (['device_network', 'device_route', 'tailnet_unbind', 'tailnet_bind'].includes(request.action)) {
          const peer = snapshot.devices.find(item => item.id === request.deviceId);
          if (request.action === 'device_route') {
            peer.strategy = request.route.startsWith('lan-') ? request.route : undefined;
          } else if (request.action !== 'device_network') {
            peer.tailnetBound = request.action === 'tailnet_bind';
            peer.tailnetAutoBound = false;
            peer.tailnetAutoBlocked = !peer.tailnetBound;
          }
          return { authorized: true, bound: peer.tailnetBound, route: peer.selectedRoute,
            strategy: peer.strategy, strategyState: '局域网优先', strategyReason: '等待可用地址',
            lanVerified: peer.lanVerified, lanEvidence: peer.lanVerified ? '已核对 TCP 流量' : '未知，未观察到局域网流量',
            node: peer.tailnetBound ? 'node-target' : undefined,
            tailnetAutoBound: peer.tailnetAutoBound, tailnetAutoBlocked: peer.tailnetAutoBlocked,
            peers: [{ id: 'node-target', name: 'Laptop Tailnet', address: '100.64.1.2', online: true }] };
        }
        if (request.action === 'open_pairing') {
          snapshot.pairingClosesAt = Date.now() + 600000;
          snapshot.pendingDevices = [{ id: incoming, name: 'Inbound' }];
        } else if (request.action === 'close_pairing') {
          delete snapshot.pairingClosesAt;
        } else if (request.action === 'add_device' || request.action === 'confirm_device') {
          const reportedName = request.deviceId === incoming ? 'Inbound' : 'Reported-Laptop';
          snapshot.devices.push({ id: request.deviceId, name: request.label || reportedName, alias: request.label,
            reportedName, paused: false, connected: false, selectedRoute: 'native',
            tailnetBound: true, tailnetAutoBound: request.deviceId === target, tailnetProbe: 'reachable' });
          if (request.deviceId === target) {
            const observedAt = snapshot.observedAt;
            snapshot.spaces[0].peers = [{ deviceId: target, state: 'valid', stale: true, observedAt }];
            snapshot.spaces[1].peers = [{ deviceId: target, state: 'notSharing', observedAt }];
          }
        } else if (request.action === 'rename_device') {
          if (request.deviceId === local) snapshot.deviceName = request.label;
          else {
            const peer = snapshot.devices.find(item => item.id === request.deviceId);
            peer.alias = request.label;
            peer.name = request.label || peer.reportedName;
          }
        } else if (request.action === 'set_device_paused') {
          snapshot.devices.find(item => item.id === request.deviceId).paused = request.paused;
        }
        return structuredClone(snapshot);
      },
    };
  }, { snapshot, local, target, incoming });
  const actions = () => page.evaluate(() => window.actions);
  const dialog = name => page.getByRole('dialog', { name, exact: true });
  const modalButton = (title, name) => dialog(title).getByRole('button', { name, exact: true });
  await page.goto(origin + '/index.html');
  await button('本机身份详情').click();
  const identity = dialog('本机身份详情');
  const deviceId = identity.getByText(local, { exact: true });
  assert.ok(await deviceId.evaluate(el => el.scrollWidth > el.clientWidth && getComputedStyle(el).whiteSpace === 'nowrap'));
  await deviceId.click();
  assert.equal(await page.evaluate(() => window.copied), local);
  await identity.getByText('锁定引擎版本').waitFor();
  await identity.getByText('Tailscale IP').waitFor();
  await button('复制全部').click();
  assert.match(await page.evaluate(() => window.copied), /配置目录：fixture-config/);
  await button('关闭本机身份详情').click();
  await button('设备管理').click();
  await button('添加设备').click();
  const adding = dialog('添加设备');
  const peerId = adding.getByLabel('对端设备 ID');
  await peerId.fill(target);
  await adding.getByLabel('本机备注（可选）').fill('Target');
  await modalButton('添加设备', '复制本机设备 ID').click();
  await adding.getByText('已复制', { exact: true }).waitFor();
  assert.equal(await page.evaluate(() => window.copied), local);
  assert.equal(await peerId.inputValue(), target);
  assert.deepEqual(await actions(), []);
  await modalButton('添加设备', '添加').click();
  const row = page.locator('.device-peers li').filter({ has: page.getByRole('button', { name: /^(Target|Reported-Laptop|My office)$/ }) });
  await row.getByText('同步未连接').waitFor();
  await button('Target').click();
  await dialog('Target').getByText('Tailnet 有回应').waitFor();
  await dialog('Target').getByText('Tailnet 已自动关联').waitFor();
  await dialog('Target').getByText('所选通道').waitFor();
  await modalButton('Target', '关闭').click();
  await peerAction(row, '复制设备 ID');
  assert.equal(await page.evaluate(() => window.copied), target);
  await button('允许配对 10 分钟').click();
  await button('确认设备').click();
  assert.equal(await dialog('确认配对').getByLabel('对端设备 ID').inputValue(), incoming);
  await page.evaluate(() => { window.deviceSnapshot.pendingDevices = []; });
  await assertStaleDeviceForm(page, '确认配对', '配对请求已变化');
  await page.evaluate(id => {
    window.deviceSnapshot.pendingDevices = [{ id, name: 'Inbound' }];
    document.dispatchEvent(new Event('visibilitychange'));
  }, incoming);
  await button('确认设备').click();
  await dialog('确认配对').getByText(/对端上报名称\s+Inbound/).waitFor();
  assert.equal(await dialog('确认配对').getByLabel('本机备注（可选）').inputValue(), '');
  await modalButton('确认配对', '确认配对').click();
  await button('Inbound').waitFor();
  assert.equal(await button('确认设备').count(), 0);
  await button('关闭配对').click();
  await button('允许配对 10 分钟').waitFor();
  const expected = [
    { action: 'add_device', deviceId: target, label: 'Target' },
    { action: 'open_pairing' },
    { action: 'confirm_device', deviceId: incoming, label: '' },
    { action: 'close_pairing' },
  ];
  assert.deepEqual(await actions(), expected);
  for (const [label, paused] of [['暂停', true], ['恢复', false]]) {
    const title = label + '同步';
    await peerAction(row, label);
    await dialog(title).getByText(target, { exact: true }).waitFor();
    await modalButton(title, '取消').click();
    assert.deepEqual(await actions(), expected);
    await peerAction(row, label);
    await modalButton(title, title).click();
    await row.getByText(paused ? '同步已暂停' : '同步未连接').waitFor();
    expected.push({ action: 'set_device_paused', deviceId: target, paused });
    assert.deepEqual(await actions(), expected);
  }
  await button('Target').click();
  const detail = dialog('Target');
  await detail.getByText('同步未连接').waitFor();
  await detail.locator('dd').filter({ hasText: /^Reported-Laptop$/ }).waitFor();
  await detail.locator('dd').filter({ hasText: /^Target$/ }).waitFor();
  await detail.getByText('上次观测 · 已共享').waitFor();
  await detail.getByText('等待对端共享').waitFor();
  assert.equal(await detail.getByText('Unrelated').count(), 0);
  await modalButton('Target', 'B').click();
  await page.locator('.sp-detail').getByRole('heading', { name: 'B', exact: true }).waitFor();
  await page.locator('.sp-detail').getByRole('button', { name: 'Target', exact: true }).click();
  await modalButton('Target', 'A').click();
  await page.locator('.sp-detail').getByRole('heading', { name: 'A', exact: true }).waitFor();
  await button('设备管理').click();
  await button('已配对设备').click();
  const search = async (query, result) => {
    await page.keyboard.press('Control+k');
    const searchBox = dialog('搜索 SyncCat');
    await searchBox.getByRole('searchbox').fill(query);
    await searchBox.getByText(result, { exact: true }).click();
  };
  for (const query of ['Reported-Laptop', 'Target']) {
    await search(query, 'Target');
    await modalButton('Target', '关闭').click();
  }
  await peerAction(row, '修改备注');
  const alias = dialog('修改本机备注').getByLabel('本机备注', { exact: true });
  assert.equal(await alias.inputValue(), 'Target');
  await alias.fill('');
  await modalButton('修改本机备注', '保存').click();
  expected.push({ action: 'rename_device', deviceId: target, label: '' });
  await button('Reported-Laptop').waitFor();
  await peerAction(row, '修改备注');
  assert.equal(await alias.inputValue(), '');
  await alias.fill(' My office ');
  await modalButton('修改本机备注', '保存').click();
  expected.push({ action: 'rename_device', deviceId: target, label: 'My office' });
  await button('My office').waitFor();
  await search('office', 'My office');
  await modalButton('My office', '关闭').click();
  await row.getByRole('button', { name: '管理策略' }).click();
  const panel = page.locator('#device-policy-panel');
  await panel.getByText('Tailnet 已自动关联', { exact: false }).waitFor();
  await panel.getByText('未知，未观察到局域网流量').waitFor();
  await panel.getByText('自动选路 · 关闭').click();
  const routeChoice = panel.getByLabel('首选与备用通道');
  assert.equal(await routeChoice.locator('option[value^="lan-"]').count(), 2);
  assert(await routeChoice.locator('option[value="lan-tailnet"]').isDisabled());
  await page.evaluate(id => { window.deviceSnapshot.devices.find(item => item.id === id).lanVerified = true; }, target);
  await button('刷新节点').click();
  await panel.getByText('已核对 TCP 流量').waitFor();
  await routeChoice.selectOption('lan-tailnet');
  await button('启用自动选路').click();
  const verifyRoute = dialog('确认设备网络操作');
  await verifyRoute.getByText(/物理网卡/).waitFor();
  assert.equal(await verifyRoute.locator('input[type=password]').count(), 0);
  await verifyRoute.getByRole('button', { name: '确认', exact: true }).click();
  await panel.getByText('局域网优先 · 等待可用地址').waitFor();
  await button('原生通道').click();
  await panel.getByText('自动选路 · 关闭').click();
  expected.push({ action: 'device_route', deviceId: target, route: 'lan-tailnet' },
    { action: 'device_route', deviceId: target, route: 'native' });
  assert.deepEqual(await actions(), expected);
  assert.equal(await button('原生通道').getAttribute('aria-pressed'), 'true');
  await button('解除绑定').click();
  await panel.getByText('已手动解除绑定', { exact: false }).waitFor();
  await button('刷新节点').click();
  await panel.getByText('已手动解除绑定', { exact: false }).waitFor();
  expected.push({ action: 'tailnet_unbind', deviceId: target });
  assert.deepEqual(await actions(), expected);
  await panel.getByLabel('显示全部可见 Tailnet 节点').check();
  await panel.getByRole('combobox').selectOption('node-target');
  await button('确认绑定').click();
  await button('解除绑定').waitFor();
  expected.push({ action: 'tailnet_bind', deviceId: target, node: 'node-target' });
  assert.equal(await button('原生通道').getAttribute('aria-pressed'), 'true');
  await button('关闭策略面板').click();
  await button('My office').click();
  assert.equal(await dialog('My office').getByText('Tailnet 已自动关联').count(), 0);
  assert.equal(await dialog('My office').getByText('Tailnet 已手动解绑').count(), 0);
  await modalButton('My office', '关闭').click();
  await button('本机').click();
  await button('修改本机名称').click();
  await dialog('修改本机名称').getByLabel('本机名称', { exact: true }).fill('Local-Laptop');
  await modalButton('修改本机名称', '保存').click();
  expected.push({ action: 'rename_device', deviceId: local, label: 'Local-Laptop' });
  await page.locator('.node-name').filter({ hasText: 'Local-Laptop' }).waitFor();
  await button('已配对设备').click();
  await search('Local-Laptop', 'Local-Laptop');
  await button('本机资料').waitFor();
  await button('已配对设备').click();
  await peerAction(row, '移除');
  await page.evaluate(() => { window.deviceSnapshot.devices = []; });
  await assertStaleDeviceForm(page, '移除设备', '设备已变化');
  assert.deepEqual(await actions(), expected);
  await page.evaluate(devices => {
    window.deviceSnapshot.devices = devices;
    document.dispatchEvent(new Event('visibilitychange'));
  }, longDeviceList);
  await checkDeviceLayout(page, false);
  await page.close();
}

// Exercise the actual desktop bundle. Mock native IPC only, including Tauri's
// veto of close while a close-requested listener is registered.
async function desktop() {
  const { page, button, browse, editor, edit, select } = await fixture(desktopDir, route => route.abort());
  await page.addInitScript(({ snapshot, entry }) => {
    window.isTauri = true;
    snapshot.spaces[0].path = 'C:\\Sync\\';
    snapshot.devices = [{ id: 'remote', connected: true, name: 'Office' }];
    snapshot.spaces[0].peers = [{ deviceId: 'remote', state: 'valid', observedAt: snapshot.observedAt,
      completion: 100, needItems: 0, needDeletes: 0 }];
    Object.defineProperty(navigator, 'clipboard', { value: { async writeText(text) { window.copied = text; } } });
    window.destroyed = false;
    window.cancelled = 0;
    const events = new Map();
    window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener() {} };
    window.__TAURI_INTERNALS__ = {
      metadata: { currentWindow: { label: 'main' } }, transformCallback: fn => fn,
      async invoke(command, args) {
        if (command === 'plugin:event|listen') events.set(args.event, args.handler);
        if (command === 'plugin:event|unlisten') events.delete(args.event);
        if (command === 'plugin:window|close') {
          const handler = events.get('tauri://close-requested');
          if (handler) await handler({});
          else window.destroyed = true;
        }
        if (command === 'plugin:window|destroy') throw new Error('Unexpected destroy capability');
        if (command === 'snapshot') {
          snapshot.observedAt = snapshot.spaces[0].peers[0].observedAt = new Date().toISOString();
          return structuredClone(snapshot);
        }
        if (command === 'activity_queue') return { partial: false, items: [
          { space: 'A', path: entry.path, direction: 'receive', state: 'syncing', done: 50, size: 100, rate: 200 },
        ] };
        if (command === 'activity_query') return { items: ['.git/HEAD', 'vault/.obsidian/config.json', 'vault/.env', 'sample.txt']
          .map((path, id) => ({ path, id, at: Date.now(), space: 'A', action: 'applied' })) };
        if (command === 'update_status') return { phase: window.updating ? 'downloading' : 'idle', supported: true };
        if (command === 'autostart_status') return false;
        if (command === 'tray_status_enabled') return window.trayEnabled ?? true;
        if (command === 'set_tray_status_enabled') {
          if (window.traySaveError) throw new Error('无法写入');
          return window.trayEnabled = args.enabled;
        }
        if (command === 'private_note') {
          const n = args.note;
          const state = { exists: window.noteText != null, revision: 'rev', readOnly: false };
          if (n.op === 'create') window.noteText = '';
          if (n.op === 'save' && window.noteConflict) throw new Error('远端已修改，未保存');
          if (n.op === 'save') window.noteText = n.text;
          if (n.op === 'clear') delete window.noteText;
          if (n.op === 'unlock' && n.password !== '123456') return { ...state, wrong: 5, wait: 300000 };
          if (n.op === 'lock' || n.op === 'lock_all') window.noteLocked = true;
          if (n.op === 'create' || n.op === 'unlock') window.noteLocked = false;
          if (n.op === 'focus' || n.op === 'blur') window.noteFocus = n.op;
          return { ...state, token: n.op === 'status' && (!state.exists || window.noteLocked) ? undefined : 'session', text: window.noteText };
        }
        if (command === 'uninstall_directories') return ['app-data', 'cache'];
        if (command === 'export_local_file') {
          if (window.exportError) throw new Error('测试磁盘已满');
          return new Promise(resolve => { window.exportJob = { tag: args.tag, resolve }; });
        }
        if (command === 'local_file') {
          if (args.request.action === 'availability') {
            window.versionChecks = (window.versionChecks || 0) + 1;
            return { at: Date.now(), state: 'matched', devices: { remote: 'available' } };
          }
          if (args.request.action === 'export_cancel' && args.request.tag === window.exportJob?.tag) {
            window.cancelled++;
            window.exportJob.resolve(false);
            window.exportJob = null;
          }
          if (args.request.action === 'list') return { items: [entry] };
          if (args.request.action === 'info') return entry;
          if (args.request.action === 'preview') return { text: 'abc', tag: '"v1"' };
        }
        return null;
      },
    };
  }, { snapshot, entry });
  await page.goto(origin + '/index.html');
  await button('活动日志').click();
  for (const path of ['.git/HEAD', 'vault/.obsidian/config.json', 'vault/.env']) {
    await page.locator('.activity-path').filter({ hasText: path }).waitFor();
    assert.equal(await button(path).count(), 0);
  }
  await button('sample.txt').waitFor();
  assert.equal(await page.locator('.activity-table-heading > span').count(), 5);
  await browse();
  await button('加密笔记').click();
  await page.getByLabel('设置笔记密码').fill('123456');
  await page.getByLabel('再次输入密码').fill('123456');
  await button('创建笔记').click();
  await page.getByLabel('笔记正文').fill('test-only');
  await page.waitForFunction(() => window.noteText === 'test-only');
  assert.equal(await button('立即锁定').count(),0);
  await page.waitForFunction(() => window.noteFocus === 'focus');
  await page.locator('.private-pane footer').getByRole('button',{name:'返回目录'}).click();
  await page.waitForFunction(() => window.noteFocus === 'blur');
  assert.equal(await page.getByLabel('笔记正文').count(), 0);
  await button('加密笔记').click();
  const body = page.getByLabel('笔记正文');
  await body.waitFor();
  assert.equal(await body.evaluate(e => e.value ?? e.innerText.trim()), 'test-only');
  await page.evaluate(() => { window.noteConflict = true; });
  await body.fill('keep-unsaved');
  const rejected = page.waitForEvent('dialog').then(dialog => dialog.dismiss());
  await page.locator('.folder-name').first().click();
  await rejected;
  assert.equal(await body.textContent(), 'keep-unsaved');
  await page.evaluate(() => { window.noteConflict = false; });
  await body.fill('saved-on-hide');
  await page.evaluate(() => {
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    document.dispatchEvent(new Event('visibilitychange'));
    delete document.hidden;
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await page.waitForFunction(() => window.noteText === 'saved-on-hide');
  assert.equal(await body.count(), 1);
  assert.equal(await page.evaluate(() => !!window.noteLocked),false);
  await page.evaluate(() => {
    window.dispatchEvent(new Event('blur'));
    const now = Date.now();
    Date.now = () => now + 301000;
  });
  await page.waitForFunction(() => window.noteLocked);
  await body.waitFor({state:'detached'});
  await page.getByLabel('笔记密码', {exact:true}).fill('123456');
  await button('解锁').click();
  await body.waitFor();
  await page.locator('.folder-name').first().click();
  await page.evaluate(() => {window.noteLocked = true;});
  await button('加密笔记').click();
  await page.getByLabel('笔记密码', {exact:true}).fill('000000');
  await button('解锁').click();
  await page.getByText(/尝试次数过多/).waitFor();
  assert(await button('解锁').isDisabled());
  await button('忘记密码，清除笔记').click();
  await page.getByLabel(/输入空间名称/).fill(snapshot.spaces[0].label);
  await button('确认清除').click();
  await page.waitForFunction(() => window.noteText == null);
  // Reset observation freshness after simulating a hidden window.
  await page.reload();
  await browse();
  await page.evaluate(() => { window.updating = true; });
  await select();
  await page.locator('.file-facts').getByText('接收中 · 50% · 约 200 B/s').waitFor();
  await page.locator('.file-facts').getByText('当前队列未列出').waitFor();
  await page.locator('.file-facts').getByText('100% · 0 项待同步', { exact: false }).waitFor();
  assert.equal(await page.evaluate(() => window.versionChecks ?? 0), 0);
  const syncButton = page.locator('.file-facts .btn.sync-check');
  assert.equal(await syncButton.innerText(), '查看同步情况');
  assert.ok(await syncButton.evaluate(el => el.scrollWidth <= el.clientWidth && getComputedStyle(el).borderRadius !== '0px'));
  await syncButton.click();
  await page.getByText(/未找到匹配批次/).waitFor();
  await page.getByText('持有当前版本').waitFor();
  assert.equal(await page.evaluate(() => window.versionChecks), 1);
  await button('关闭弹窗').click();
  await button('复制完整路径').click();
  assert.equal(await page.evaluate(() => window.copied), 'C:\\Sync\\sample.txt');
  await button('复制相对路径').click();
  assert.equal(await page.evaluate(() => window.copied), 'sample.txt');
  await page.getByText('更新可能自动退出应用', { exact: false }).waitFor();
  assert.equal(await button('编辑文本').count(), 0);
  await page.evaluate(() => { window.updating = false; });
  await button('刷新目录').click();
  await edit('draft');
  await button('系统设置').click();
  const traySwitch = page.getByRole('switch', { name: '托盘图标显示状态' });
  await page.locator('input[aria-label="托盘图标显示状态"]:checked').waitFor();
  await traySwitch.uncheck();
  await page.waitForFunction(() => window.trayEnabled === false);
  assert.equal(await page.getByRole('switch', { name: '登录后静默自启' }).isChecked(), false);
  await browse();
  await button('系统设置').click();
  await page.locator('input[aria-label="托盘图标显示状态"]:enabled').waitFor();
  assert.equal(await traySwitch.isChecked(), false);
  await page.evaluate(() => { window.traySaveError = true; });
  await traySwitch.click();
  await page.getByText('无法保存该设置，请重试').waitFor();
  assert.equal(await traySwitch.isChecked(), false);
  await page.evaluate(() => { window.traySaveError = false; });
  await traySwitch.check();
  await page.waitForFunction(() => window.trayEnabled === true);
  await page.getByRole('tab', { name: '引擎与运行' }).click();
  await page.getByText('安装更新前', { exact: false }).waitFor();
  assert(await button('检查并更新').isDisabled());
  assert(await button('卸载选项').isDisabled());
  await browse();
  await button('导出文件').click();
  await button('最小化到托盘').click();
  await button('继续编辑').click();
  assert.equal(await editor.inputValue(), 'draft');
  assert.equal(await page.evaluate(() => window.destroyed), false);
  assert.equal(await page.evaluate(() => window.cancelled), 0);
  await button('取消导出').click();
  await page.waitForFunction(() => window.cancelled === 1);
  await page.evaluate(() => { window.exportError = true; });
  await button('导出文件').click();
  await page.getByText('测试磁盘已满').waitFor();
  await page.evaluate(() => { window.exportError = false; });
  await button('导出文件').click();
  await button('系统设置').click();
  await page.waitForFunction(() => window.cancelled === 2);
  await browse();
  assert.equal(await editor.inputValue(), 'draft');
  await button('关闭至托盘').click();
  await button('丢弃草稿并关闭').click();
  await page.waitForFunction(() => window.destroyed);
  await page.reload();
  await browse();
  await select();
  await button('编辑文本').waitFor();
  assert.equal(await editor.count(), 0);
  await button('关闭至托盘').click();
  await page.waitForFunction(() => window.destroyed);
  await page.close();
}

try {
  await networkServices();
  await nativeTools();
  await resourceSettings();
  await connectionAndHistory();
  await dailyActions();
  await trayReturn();
  await web();
  await recovery();
  await storage();
  await network();
  await webDevices();
  await desktopDevices();
  await desktop();
  assert.deepEqual(errors, []);
  console.log('Drafts, recovery, network evidence, device names, pairing, Tailnet bindings, export cancellation and desktop close guard passed.');
} finally {
  await browser.close();
}
