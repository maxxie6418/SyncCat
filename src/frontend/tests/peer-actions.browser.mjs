// node tests/peer-actions.browser.mjs [dist-web] [dist] after both builds.
// Fixture responses only. No actual pairing, directory selection or speed measurement.
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const [webDir = 'dist-web', desktopDir = 'dist'] = process.argv.slice(2);
const origin = 'https://fixture.invalid';
const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });

async function exercise(web) {
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  page.setDefaultTimeout(6500);
  const faults = [], writes = [];
  page.on('pageerror', error => faults.push(error.message));
  const deviceId = Array(8).fill('AAAAAAA').join('-');
  const newcomer = Array(8).fill('BBBBBBB').join('-');
  const space = { id: 'work', label: '工作', path: 'work', type: 'sendreceive', state: 'idle', paused: false };
  const device = { id: deviceId, name: 'Laptop', selectedRoute: 'native', connected: true, path: 'tcp', tailnetBound: true };
  const network = { authorized: true, bound: true, route: 'native', node: 'one', name: 'Laptop', peers: [] };
  let enabled = false, calls = 0, picker = 0, session = null;
  const targets = [{ node: 'two', name: 'Studio' }, { node: 'three', name: 'Studio' }];
  const snapshot = () => ({ engineState: 'ready', deviceId: 'LOCAL', deviceName: 'Local', observedAt: new Date().toISOString(),
    spaces: [space], pendingDevices: [], invitations: [], nasStorage: web, devices: [device],
    peerSessions: enabled || undefined, peerRequests: session?.incoming && session.state === 'waiting' ? 1 : 0 });
  function offer(kind, incoming, fields = {}) {
    session = { sessionId: 'id-' + calls, state: 'waiting', expiresAt: new Date(Date.now() + 120000).toISOString(),
      incoming, kind, ...(kind === 'invite' ? { deviceId: newcomer, name: 'Studio', folderId: 'shared', label: '相册', mode: 'receiveonly' } :
        { deviceId, name: 'Laptop', path: 'tailnet', direction: 'both', maxMiB: 15, seconds: 6 }), ...fields };
    return session;
  }
  function invoke(request) {
    calls++;
    if (!enabled && request.action !== 'peer_status') faults.push('Legacy endpoint received peer request');
    if (request.action === 'peer_status') return { available: enabled, targets, sessions: session ? [session] : [] };
    writes.push(request);
    const { action, ...fields } = request;
    if (action === 'peer_invite') {
      if (request.node === 'two') throw new Error('设备版本不支持。');
      return offer('invite', false, { ...fields, label: space.label });
    }
    if (action === 'peer_probe') return offer('probe', false, fields);
    if (request.sessionId !== session?.sessionId) throw new Error('请求已失效');
    if (action === 'peer_cancel') Object.assign(session, { state: 'cancelled', name: '', deviceId: '', folderId: '', label: '', mode: '' });
    if (action === 'peer_dismiss') { const result = session; session = null; return result; }
    if (action === 'peer_allow') Object.assign(session, fields, { state: 'running' });
    if (action === 'peer_join') {
      if (!web && picker++ === 0) return null;
      if (web && request.storage !== 'nas' || !web && picker === 2) throw new Error('请使用空目录。');
      session.state = 'running';
    }
    return session;
  }

  const empty = { items: [], records: [], recent: [], total: 0 };
  await page.route('**/*', route => {
    const { origin: host, pathname } = new URL(route.request().url());
    if (host !== origin) return route.abort();
    if (/^\/(web\.html|index\.html|assets\/[\w.-]+)$/.test(pathname)) return route.fulfill({ path: join(web ? webDir : desktopDir, pathname) });
    if (!web) { if (pathname.startsWith('/api/')) faults.push('Desktop used HTTP'); return route.abort(); }
    const send = json => route.fulfill({ json });
    if (pathname.startsWith('/api/auth/')) return send({ signedIn: true });
    if (pathname.endsWith('/workspace')) return send(snapshot());
    if (pathname.endsWith('/tailnet')) return send({ enabled: true, state: 'connected' });
    if (pathname.endsWith('/devices/network')) return send(network);
    if (pathname.endsWith('/nas/directories')) {
      const { directory } = route.request().postDataJSON();
      return send({ names: directory ? [] : ['新目录'], selectable: !!directory });
    }
    if (pathname.endsWith('/invites')) {
      try { return send(invoke(route.request().postDataJSON())); }
      catch (error) { return route.fulfill({ status: 400, json: { error: error.message } }); }
    }
    if (pathname.endsWith('/devices/policy') || pathname.endsWith('/settings/limits')) return send({ address: '', maxSendKbps: 0, maxRecvKbps: 0 });
    return send(empty);
  });
  if (!web) {
    await page.exposeFunction('command', (name, query) => {
      if (name === 'snapshot') return snapshot();
      if (name === 'link_invite') return invoke(query);
      if (name === 'peer_action' && query?.action === 'device_network') return network;
      if (name === 'tailnet_status') return { enabled: true, state: 'connected' };
      if (name === 'transfer_limits') return { maxSendKbps: 0, maxRecvKbps: 0 };
      return name === 'native_query' || name.startsWith('activity_') ? empty : null;
    });
    await page.addInitScript(() => {
      window.isTauri = true;
      window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener() {} };
      window.__TAURI_INTERNALS__ = { metadata: { currentWindow: { label: 'main' } }, transformCallback: fn => fn,
        invoke: (name, args) => window.command(name, ['link_invite', 'peer_action'].includes(name) ? args.request : null) };
    });
  }
  await page.goto(origin + (web ? '/web.html' : '/index.html'));
  const dialog = page.locator('dialog.peer-session[open]');
  const field = label => dialog.getByLabel(label);
  const button = name => page.getByRole('button', { name, exact: true });
  const click = name => button(name).click();
  const poll = () => page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  const visible = text => dialog.getByText(text, { exact: false }).first().waitFor();
  const small = () => page.setViewportSize(web ? { width: 390, height: 844 } : { width: 760, height: 540 });
  const large = () => page.setViewportSize({ width: 1280, height: 800 });
  async function fits() {
    assert(await dialog.evaluate(el => ['.app-modal-body', 'footer'].every(selector => {
      const section = el.querySelector(selector);
      return section.scrollWidth <= section.clientWidth && (selector !== 'footer' || section.scrollHeight <= section.clientHeight);
    })), 'dialog overflow');
  }
  async function viewIncoming() {
    await poll();
    await click('设备请求 · 1');
    await click('查看请求');
  }
  async function dismiss() {
    await click('清除记录');
    await visible('暂无定向邀请');
    await click('关闭');
  }

  await click('同步空间');
  await button('邀请链接').waitFor();
  assert.equal(await button('邀请新设备').count(), 0);
  await click('设备管理');
  await click('已配对设备');
  await click('管理策略');
  await button('探寻设备').waitFor();
  assert.equal(await button('主动测速').count(), 0);
  assert.equal(calls, 0);
  enabled = true;
  await poll();
  await button('主动测速').waitFor();
  await click('同步空间');
  await click('邀请新设备');
  await field('目标设备').waitFor();
  assert.deepEqual(writes, []);
  assert(await button('发送定向邀请').isDisabled());
  await field('目标设备').selectOption('two');
  await click('发送定向邀请');
  await visible('可改用邀请链接');
  assert.equal(session, null);
  await field('目标设备').selectOption('three');
  await visible('节点 ID · three');
  await field('同步模式').selectOption('receiveonly');
  await click('发送定向邀请');
  await visible('等待对方确认');
  assert.deepEqual(writes.at(-1), { action: 'peer_invite', node: 'three', folderId: 'work', mode: 'receiveonly' });
  await visible(newcomer);
  await click('撤销邀请');
  await visible('已取消');
  await visible('对端设备');
  assert(!await dialog.innerText().then(text => text.includes(newcomer)));
  assert.deepEqual(writes.at(-1), { action: 'peer_cancel', sessionId: session.sessionId });
  await dismiss();
  space.type = 'sendonly';
  await click('刷新空间列表');
  await small();
  await page.locator('.spaces-view[data-compact="true"]').waitFor();
  if (await button('分享').isVisible()) await click('分享');
  await click('邀请新设备');
  assert(await field('同步模式').isDisabled());
  assert.equal(await field('同步模式').inputValue(), 'receiveonly');
  await field('目标设备').selectOption('three');
  targets.pop();
  await click('刷新设备');
  await visible('原节点已不可用');
  assert(await button('发送定向邀请').isDisabled());
  await fits();
  await click('关闭');
  await large();

  offer('invite', true);
  await page.locator('.nav-item').filter({ hasText: '总概览' }).click();
  await poll();
  await click('待处理通知，1 项');
  await click('查看请求');
  await click('查看请求');
  await visible('相册');
  await click('拒绝');
  await visible('已取消');
  await dismiss();

  await click('设备管理');
  offer('invite', true);
  await viewIncoming();
  const accept = web ? '确认加入' : '选择空目录并加入';
  const pair = field('已核对设备 ID');
  const share = field('同意加入');
  await pair.check();
  assert(await button(accept).isDisabled());
  assert.equal(await field('服务器目录名').count(), 0);
  await share.check();
  session.deviceId = 'changed';
  await poll();
  await visible('设备 ID · changed');
  assert(!await pair.isChecked() && !await share.isChecked());
  await click('稍后处理');
  offer('invite', true, { expiresAt: new Date(Date.now() - 100).toISOString() });
  await viewIncoming();
  await visible('请求已到期');
  assert.equal(await button(accept).count(), 0);
  await click('关闭');
  offer('invite', true);
  await viewIncoming();
  await pair.check();
  await share.check();
  await small();
  await fits();
  if (web) {
    assert(await button(accept).isDisabled());
    await field('服务器目录名').fill('已有文件夹');
  } else {
    await click(accept);
    await button(accept).waitFor();
    assert.equal(await pair.isChecked(), true);
  }
  await click(accept);
  await visible('请使用空目录');
  if (web) {
    await field('存储位置').selectOption('nas');
    await click('新目录');
    await click('选择此目录');
  }
  await click(accept);
  await visible('正在登记共享');
  assert.deepEqual(writes.at(-1), { action: 'peer_join', sessionId: session.sessionId, share: true, pair: true,
    ...(web ? { storage: 'nas', directory: '新目录' } : {}) });
  assert.equal(await button('撤销邀请').count(), 0);
  Object.assign(session, { state: 'complete', name: '', folderId: '', label: '', mode: '' });
  await visible('已加入空间');
  await fits();
  await dismiss();

  await large();
  await click('已配对设备');
  await click('管理策略');
  device.paused = true;
  await poll();
  await page.locator('#device-policy-panel button:disabled').filter({ hasText: '主动测速' }).waitFor();
  assert(await button('主动测速').isDisabled());
  device.paused = false;
  await poll();
  await click('主动测速');
  await small();
  const path = field('测速路径');
  const direction = field('方向（发起方视角）');
  const consent = field('同意本次内存流量测试');
  await consent.waitFor();
  assert(await button('请求测速').isDisabled());
  assert.equal(await path.locator('[value="lan-tcp"]').isDisabled(), web);
  if (!web) {
    await path.selectOption('lan-tcp');
    await visible('物理网卡直连');
  } else await visible('仅支持两台 Windows');
  await direction.selectOption('download');
  await consent.check();
  await field('每向最多 64 MiB').fill('65');
  assert(!await consent.isChecked() && await consent.isDisabled());
  await field('每向最多 64 MiB').fill('16');
  await field('每向最多 10 秒').fill('5');
  await consent.check();
  await fits();
  await click('请求测速');
  await visible('等待对方确认');
  assert.deepEqual(writes.at(-1), { action: 'peer_probe', deviceId, path: web ? 'tailnet' : 'lan-tcp',
    direction: 'download', maxMiB: 16, seconds: 5, consent: true });
  await click('取消测速');
  await visible('已取消');
  await dismiss();

  offer('probe', true, { direction: 'upload' });
  await viewIncoming();
  assert(await path.isDisabled() && await direction.isDisabled());
  assert.equal(await direction.inputValue(), 'upload');
  await click('拒绝');
  await visible('已取消');
  await dismiss();
  offer('probe', true);
  await viewIncoming();
  await consent.check();
  await field('每向最多 6 秒').fill('7');
  assert(await consent.isDisabled());
  await field('每向最多 6 秒').fill('4');
  await field('每向最多 15 MiB').fill('12');
  await direction.selectOption('upload');
  await consent.check();
  await click('同意并测速');
  await visible('正在测速');
  assert.deepEqual(writes.at(-1), { action: 'peer_allow', sessionId: session.sessionId,
    direction: 'upload', maxMiB: 12, seconds: 4, consent: true });
  await click('取消测速');
  await visible('已取消');
  await dismiss();

  offer('probe', true);
  await viewIncoming();
  await consent.check();
  await click('同意并测速');
  await visible('正在测速');
  assert.equal(await button('清除记录').count(), 0);
  Object.assign(session, { state: 'complete', name: '', report: { path: 'tailnet', direction: 'both', latencyMs: 1.25999,
    upload: { bytes: 123456, bytesPerSecond: 1234560, elapsedMs: 100 },
    download: { bytes: 654321, bytesPerSecond: 6543210, elapsedMs: 100 } } });
  await visible('测速完成');
  for (const text of ['发起方上传', '发起方下载', '1.26 ms', '123,456 B', '654,321 B', '1.2 MB/s', '6.5 MB/s']) await visible(text);
  await fits();
  await dismiss();
  offer('invite', true);
  await viewIncoming();
  await pair.check();
  await share.check();
  const previous = writes.length;
  enabled = false;
  session = null;
  await poll();
  await visible('设备请求暂不可用');
  assert.equal(await button(accept).count(), 0);
  assert.equal(previous, writes.length);
  await click('关闭');
  assert.deepEqual(faults, []);
  await page.close();
  console.log((web ? 'Docker Web' : 'Desktop') + ' peer invitations, consent, limits, cancel, results and fallback passed');
}

try {
  await Promise.all([exercise(false), exercise(true)]);
} finally { await browser.close(); }
