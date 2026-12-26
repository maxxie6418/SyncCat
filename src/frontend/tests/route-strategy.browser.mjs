// node tests/route-strategy.browser.mjs [dist-web] [dist] after building both targets.
// Simulate the device service on the desktop IPC and Docker Web transports.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const [webDir = 'dist-web', desktopDir = 'dist'] = process.argv.slice(2);
const origin = 'https://fixture.invalid';
const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });

async function exercise(web) {
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  page.setDefaultTimeout(6000);
  const faults = [], writes = [];
  page.on('pageerror', error => faults.push(error.message));
  const deviceId = 'peer';
  const state = { authorized: false, bound: false, route: 'native', peers: [] };
  let paused = false, verified = false, failRead = false;
  const snapshot = () => ({ engineState: 'ready', deviceId: 'local', deviceName: 'Local', observedAt: new Date().toISOString(),
    spaces: [], pendingDevices: [], invitations: [], onlineDeviceCount: 1, devices: [{
      id: deviceId, name: 'Laptop', selectedRoute: state.route, connected: true, paused,
      path: 'tcp', tailnetBound: state.bound,
    }] });
  function network(query) {
    if (query.deviceId !== deviceId) faults.push('Wrong peer ID');
    if (query.action === 'device_network') return state;
    if (web && !verified) faults.push('Network write without administrator verification');
    verified = false;
    writes.push(query);
    if (query.action === 'tailnet_unbind') {
      Object.assign(state, { node: undefined, route: 'native', strategy: undefined, bound: false, tailnetAutoBlocked: true });
    } else if (query.route === 'tailnet' || query.route === 'native') {
      Object.assign(state, { route: query.route, strategy: undefined });
    } else {
      Object.assign(state, { route: query.route === 'auto-tailnet' ? 'tailnet' : 'native',
        strategy: query.route, strategyState: '观察连接中断', strategyReason: '等待核对实际连接。' });
    }
    return state;
  }
  const empty = { items: [], records: [], recent: [], total: 0 };
  await page.route('**/*', route => {
    const { origin: host, pathname, searchParams } = new URL(route.request().url());
    if (host !== origin) return route.abort();
    if (/^\/(web\.html|index\.html|assets\/[\w.-]+)$/.test(pathname)) {
      return route.fulfill({ path: join(web ? webDir : desktopDir, pathname) });
    }
    if (!web) { if (pathname.startsWith('/api/')) faults.push('Desktop used HTTP'); return route.abort(); }
    const send = json => route.fulfill({ json });
    if (pathname.startsWith('/api/auth/')) return send({ signedIn: true });
    if (pathname.endsWith('/workspace')) return send(snapshot());
    if (pathname.endsWith('/tailnet')) return send({ enabled: true, state: 'connected' });
    if (pathname.endsWith('/verify')) {
      verified = route.request().postDataJSON().password === 'fixture';
      return verified ? send({}) : route.fulfill({ status: 403, json: { error: '验证已拒绝' } });
    }
    if (pathname.endsWith('/devices/network')) {
      if (route.request().method() === 'POST') return send(network(route.request().postDataJSON()));
      if (failRead) return route.fulfill({ status: 503, json: { error: '未能更新' } });
      return send(network({ action: 'device_network', deviceId: searchParams.get('device') }));
    }
    if (pathname.endsWith('/devices/policy') || pathname.endsWith('/settings/limits')) {
      return send({ address: '', maxSendKbps: 0, maxRecvKbps: 0 });
    }
    return send(empty);
  });
  if (!web) {
    await page.exposeFunction('command', (command, query) => {
      if (command === 'snapshot') return snapshot();
      if (command === 'peer_action') {
        if (query.action === 'device_network' && failRead) throw new Error('未能更新');
        return network(query);
      }
      if (command === 'tailnet_status') return { enabled: true, state: 'connected' };
      if (command === 'transfer_limits') return { maxSendKbps: 0, maxRecvKbps: 0 };
      return command.startsWith('activity_') ? empty : null;
    });
    await page.addInitScript(() => {
      window.isTauri = true;
      window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener() {} };
      window.__TAURI_INTERNALS__ = { metadata: { currentWindow: { label: 'main' } }, transformCallback: fn => fn,
        invoke: (command, args) => window.command(command, command === 'peer_action' ? args.request : null) };
    });
  }
  await page.goto(origin + (web ? '/web.html' : '/index.html'));
  const button = name => page.getByRole('button', { name, exact: true });
  const click = name => button(name).click();
  const panel = page.locator('#device-policy-panel');
  const choice = panel.getByLabel('首选与备用通道');
  const options = panel.locator('details').filter({ has: page.locator('summary').filter({ hasText: '自动选路' }) });
  const confirmation = page.getByRole('dialog', { name: '确认设备网络操作' });
  async function expand() {
    await options.waitFor();
    if (!await options.evaluate(el => el.open)) await options.locator('summary').click();
  }
  async function confirm() {
    await confirmation.waitFor();
    if (web) await confirmation.getByLabel('管理员密码').fill('fixture');
    else assert.equal(await confirmation.locator('input[type=password]').count(), 0);
    await click('确认');
    await confirmation.waitFor({ state: 'hidden' });
  }
  const poll = () => page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await click('设备管理');
  await click('已配对设备');
  await click('管理策略');
  await page.setViewportSize(web ? { width: 390, height: 844 } : { width: 760, height: 540 });
  await expand();
  await panel.getByText(/请先完成本机授权并绑定/).waitFor();
  assert(await button('Tailnet 通道').isDisabled());
  assert.equal(await choice.count(), 0);
  Object.assign(state, { authorized: true, bound: true, node: 'one', name: 'Target',
    peers: [{ id: 'one', name: 'Target' }, { id: 'two', name: 'Other' }] });
  await poll();
  await panel.getByText('Target', { exact: true }).waitFor();
  await expand();
  await panel.getByText(/不能阻止对端经其他通道连入/).waitFor();
  const values = await choice.locator('option').evaluateAll(options => options.map(option => option.value).filter(Boolean));
  assert.deepEqual(values, ['auto-native', 'auto-tailnet', ...(web ? [] : ['lan-native', 'lan-tailnet'])]);
  if (!web) {
    await panel.getByText(/等待本机核实路径/).waitFor();
    assert(await choice.locator('[value="lan-tailnet"]').isDisabled());
    await choice.selectOption('lan-native');
    await click('启用自动选路');
    await confirmation.getByText(/物理网卡/).waitFor();
    await click('取消');
  }
  await choice.selectOption('auto-tailnet');
  await click('启用自动选路');
  await confirmation.getByText(/30 秒.*60 秒.*120 秒/).waitFor();
  if (web) {
    await confirmation.getByLabel('管理员密码').fill('wrong');
    await click('确认');
    await confirmation.getByText('验证已拒绝').waitFor();
  }
  assert.deepEqual(writes, []);
  await confirm();
  await panel.getByText('观察连接中断 · 等待核对实际连接。').waitFor();
  await panel.getByText(/手动选择任一通道可关闭/).waitFor();
  await panel.getByText(/解绑会关闭自动选路/).waitFor();
  assert.equal(await button('Tailnet 通道').getAttribute('aria-pressed'), 'true');
  assert.equal(await button('重试连接').count(), 0);
  // Selecting Tailnet does not turn an observed TCP link into a Tailnet connection.
  await panel.getByText(/TCP 直连/).first().waitFor();
  await panel.getByLabel('显示全部可见 Tailnet 节点').check();
  assert(await panel.getByLabel('Tailnet 对端节点').isDisabled());
  await expand();
  assert(await button('更改自动选路').isDisabled());
  assert(await panel.locator('.device-policy-body').evaluate(el => el.scrollWidth <= el.clientWidth));
  failRead = true;
  await panel.getByText(/未能更新通道状态/).waitFor({ timeout: 16000 });
  assert(await choice.isDisabled());
  failRead = false;
  state.strategyState = '观察首选通道恢复';
  await click('刷新节点');
  await panel.getByText(/观察首选通道恢复/).waitFor();
  await choice.selectOption('auto-native');
  await click('更改自动选路');
  await confirm();
  await panel.getByText('自动选路 · 原生优先，Tailnet 备用').waitFor();
  // A manual override of the already-selected route must still stop the strategy.
  await click('原生通道');
  if (web) { await confirmation.getByText(/关闭自动选路并使用原生通道/).waitFor(); await confirm(); }
  await panel.getByText('自动选路 · 关闭').waitFor();
  await expand();
  await choice.selectOption('auto-native');
  await click('启用自动选路');
  await confirmation.waitFor();
  paused = true;
  await poll();
  await confirmation.waitFor({ state: 'hidden' });
  await expand();
  await panel.getByText('恢复设备后可设置自动选路。').waitFor();
  assert.equal(await choice.count(), 0);
  assert(await button('探寻设备').isDisabled());
  paused = false;
  state.strategy = 'auto-native';
  await poll();
  await panel.getByText('自动选路 · 原生优先，Tailnet 备用').waitFor();
  await click('解除绑定');
  if (web) await confirm();
  await panel.getByText(/已手动解除绑定/).waitFor();
  await panel.getByText('自动选路 · 关闭').waitFor();
  assert(await button('Tailnet 通道').isDisabled());
  assert.deepEqual(writes, [
    ...['auto-tailnet', 'auto-native', 'native'].map(route => ({ action: 'device_route', route, deviceId })),
    { action: 'tailnet_unbind', deviceId },
  ]);
  assert.deepEqual(faults, []);
  await page.close();
}

try {
  await Promise.all([exercise(false), exercise(true)]);
  console.log('Desktop and Docker Web route selection, authorization, stale evidence, overrides and unbinding passed.');
} finally { await browser.close(); }
