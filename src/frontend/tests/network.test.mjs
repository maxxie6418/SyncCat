import assert from 'node:assert/strict';
import test from 'node:test';
import { nodeStatus, deviceEvidence, linkCounters, scopedTransfers, spaceStatus, isQueuedSpace, queueStates } from '../src/model.ts';

const at = Date.parse('2026-12-12T04:00:00Z');
const time = offset => new Date(at + offset).toISOString();
const link = (path, received = 0, sent = 0) => ({ path, startedAt: time(-60000), inBytesTotal: received, outBytesTotal: sent });
const device = {
  id: 'A', connected: true, paused: false, selectedRoute: 'native', path: 'tcp', tailnetBound: true, tailnetProbe: 'reachable',
  connections: [link('tcp', 100), link('tailnet', 0, 2500), link('relay', 2500)],
};
const snapshot = {
  observedAt: time(0), engineState: 'ready', traffic: { at: time(0) },
  observation: { at: at - 500, paths: [{ deviceId: 'A', channel: 'tailnet', path: 'derp' }] },
};
const sample = (offset, links) => ({ time: at + offset, peers: { A: { links: linkCounters(links) } } });
const before = sample(-5000, [link('tcp', 100), link('tailnet'), link('relay')]);
const current = sample(0, device.connections);
const history = [before, current];

test('Tailnet replies, sync connectivity, pause and selected route remain distinct', () => {
  for (const [changes, label] of [
    [{ connected: false }, '同步未连接'],
    [{ connected: undefined }, '同步状态未知'],
    [{ paused: true }, '同步已暂停'],
  ]) {
    const evidence = deviceEvidence({ ...device, ...changes }, snapshot, history);
    assert.equal(evidence.presence.label, 'Tailnet 有回应');
    assert.equal(evidence.sync.label, label);
    assert.equal(evidence.route, '原生');
    assert.equal(evidence.activity, '未知');
    assert.equal(evidence.trafficAt, undefined);
    assert.equal(evidence.speed, undefined);
    assert.equal(evidence.totals, undefined);
    assert.deepEqual(evidence.links, []);
  }
});

test('parallel paths report positive byte deltas independently of preference and primary connection', () => {
  const evidence = deviceEvidence(device, snapshot, history);
  assert.equal(evidence.route, '原生');
  assert.equal(evidence.paths, 'TCP 直连 / Tailnet · DERP / Syncthing 中继');
  assert.equal(evidence.activity, 'Tailnet · DERP / Syncthing 中继');
  assert.equal(evidence.pathAt, time(-500));
  assert.equal(evidence.trafficAt, time(0));
  assert.equal(evidence.links[1].rate.outgoing, 500);
  assert.equal(evidence.links[2].rate.incoming, 500);
  assert.equal(deviceEvidence(device, snapshot, [sample(-5000, device.connections), current]).activity, '无流量');
  const expired = deviceEvidence(device, { ...snapshot, observation: { ...snapshot.observation, at: at - 15000 } }, history);
  assert.equal(expired.activity, 'Tailnet · 路径未知 / Syncthing 中继');
});

test('peer rates require comparable counters for every live link', () => {
  const evidence = deviceEvidence(device, snapshot, history);
  assert.deepEqual(evidence.speed, { incoming: 500, outgoing: 500 });
  assert.deepEqual(evidence.totals, { incoming: 2600, outgoing: 2500 });
  const partial = sample(-5000, [link('tcp', 100), link('tailnet')]);
  assert.equal(deviceEvidence(device, snapshot, [partial, current]).speed, undefined);
  const stale = deviceEvidence(device, { ...snapshot, observedAt: time(15000) }, history);
  assert.equal(stale.speed, undefined);
  assert.equal(stale.totals, undefined);
});

test('stale, reset, ambiguous or missing counters cannot establish live paths', () => {
  assert.equal(deviceEvidence(device, { ...snapshot, observedAt: time(15000) }, history).activity, '未知');
  for (const samples of [[], [current], [{ ...before, time: at - 15000 }, current], [current, before]]) {
    assert.equal(deviceEvidence(device, snapshot, samples).activity, '未知');
  }
  const tcp = { ...device, connections: [link('tcp', 100)] };
  for (const connections of [[link('tcp', 200)], [link('tcp'), link('tcp')], [{ ...link('tcp'), startedAt: time(-10000) }]]) {
    assert.equal(deviceEvidence(tcp, snapshot, [sample(-5000, connections), current]).activity, '未知');
  }
});

test('a selected peer only includes attributable queue items, never local application records', () => {
  const queued = [{ device: 'A' }, { device: 'B' }, { path: 'only-local' }];
  const applied = [{ path: 'applied' }];
  assert.deepEqual(scopedTransfers(queued, applied, 'A'), { items: [queued[0]], recent: [], localCount: 2 });
  assert.deepEqual(scopedTransfers(queued, applied), { items: queued, recent: applied, localCount: 2 });
});

test('waiting for a source keeps the receive queue visible without declaring a space or node failure', () => {
  const space = { state: 'source-waiting', errorsPending: true };
  const offline = { id: 'B', connected: false, tailnetOnline: true };
  const state = { ...snapshot, networkState: 'online', spaces: [space], devices: [offline] };
  assert.deepEqual(spaceStatus(space), { label: '等待来源设备', tone: 'waiting' });
  assert.deepEqual(queueStates[space.state], spaceStatus(space));
  assert.equal(isQueuedSpace(space), true);
  assert.equal(nodeStatus(state, '', true).label, '等待连接');
  const mixed = { ...state, devices: [device, offline] };
  assert.deepEqual(nodeStatus(mixed, '', true), { label: '等待连接', tone: 'waiting', accent: 'waiting' });
  assert.equal(nodeStatus({ ...mixed, spaces: [space, { issue: '目录不可读' }] }, '', true).label, '1 异常');
  assert.equal(nodeStatus({ ...mixed, transferPaused: true }, '', true).label, '部分传输暂停');
  assert.equal(nodeStatus({ ...mixed, spaces: [{ ...space, paused: true }] }, '', true).label, '正常');
  assert.equal(nodeStatus({ ...mixed, spaces: [{ ...space, state: 'syncing' }] }, '', true).label, '正常');
  assert.equal(spaceStatus({ ...space, paused: true }).label, '已暂停');
  assert.equal(spaceStatus({ ...space, issue: '目录不可读' }).tone, 'issue');
  assert.equal(spaceStatus({ ...space, state: 'sync-waiting' }).label, '等待同步');
});

test('node health separates local connectivity, engine readiness and peers', () => {
  const ready = { ...snapshot, spaces: [], networkState: 'online', devices: [device] };
  for (const [patch, label, accent] of [
    [{}, '正常', 'blue'],
    [{ networkState: 'offline', transferPaused: true }, '网络已断开', 'red'],
    [{ networkState: 'limited' }, '外网异常', 'orange'],
    [{ networkState: undefined }, '状态未知', 'gray'],
    [{ devices: [{ connected: false }] }, '等待连接', 'waiting'],
    [{ devices: [{ paused: true, connected: false }] }, '正常', 'blue'],
    [{ devices: [{}] }, '状态未知', 'gray'],
    [{ spaces: [{ issue: '读取失败' }], devices: [{ connected: false }] }, '1 异常', 'orange'],
    [{ devices: [] }, '正常', 'blue'],
    [{ engineState: 'unavailable' }, '引擎不可用', 'red'],
  ]) {
    const status = nodeStatus({ ...ready, ...patch }, '', true);
    assert.equal(status.label, label);
    assert.equal(status.accent, accent);
  }
  assert.equal(nodeStatus(ready, '', true, false).label, '状态未知');
  assert.equal(nodeStatus(ready, 'timeout', true).label, '后台不可用');
});
