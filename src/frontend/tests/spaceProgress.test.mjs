import assert from 'node:assert/strict';
import test from 'node:test';
import { spaceMeter, pendingPeers, queueStatus, filePeerStatus, peerProgress, progressText, syncCheck } from '../src/spaceProgress.ts';

const at = '2026-12-12T01:00:00.000Z';
const peer = { deviceId: 'B', state: 'valid', completion: 100, needItems: 0, needDeletes: 0, observedAt: '2026-12-12T01:00:00.232Z' };
const device = { id: 'B', connected: true };
const folder = { id: 'work', state: 'idle', peers: [peer] };
const clear = { count: 0, partial: false };
const check = (s, p, d) => syncCheck({ ...folder, ...s, peers: [{ ...peer, ...p }] }, device.id, [{ ...device, ...d }], at, clear);

test('peer index requires current connection, observation, known counts and an idle space', () => {
  assert.equal(check().label, '对端索引已追平');
  for (const [s, p, d] of [
    [{ paused: true }], [{ state: 'unknown' }], [{ state: 'error', issue: '目录错误' }], [{ state: 'scan-waiting' }],
    [{ state: 'syncing' }], [{}, { state: 'paused' }], [{}, { state: 'notSharing' }], [{}, { stale: true }],
    [{}, { observedAt: undefined }], [{}, { observedAt: '2026-12-12T00:58:00Z' }], [{}, { needDeletes: undefined }],
    [{}, { needItems: 1 }], [{}, { needDeletes: 1 }], [{}, { needItems: -1 }], [{}, { completion: 99.99 }],
    [{}, {}, { paused: true }], [{}, {}, { connected: false, tailnetOnline: true, tailnetProbe: 'reachable' }],
  ]) {
    assert.notEqual(check(s, p, d).tone, 'good');
    assert.notEqual(peerProgress({ ...folder, ...s }, { ...peer, ...p }, { ...device, ...d }, at), 'complete');
  }
  assert.match(progressText({ ...peer, completion: 99.99 }), /^<100%/);
  assert.match(progressText({ ...peer, needDeletes: 2 }), /待删除 2 项/);
});

test('remote need is scoped to the exact space, path, direction and peer, never a version receipt', () => {
  const file = { space: 'work', path: 'draft/notes.md', device: 'B', direction: 'send' };
  const status = (patch = {}, p = {}, d = {}, s = {}, partial = false, time = at) =>
    filePeerStatus({ ...folder, ...s, peers: [{ ...peer, needItems: 1, ...p }] }, 'B', { ...device, ...d },
      time, file.path, { partial, items: [{ ...file, ...patch }] });
  assert.equal(status().label, '对端待接收');
  assert.equal(status({}, {}, {}, {}, true).label, '对端待接收');
  for (const patch of [{ space: 'other' }, { device: 'C' }, { device: undefined }, { direction: 'receive' }, { path: 'notes.md' }]) {
    assert.equal(status(patch).label, '当前队列未列出');
  }
  assert.equal(status({ device: 'C' }, {}, {}, {}, true).label, '队列不完整');
  assert.equal(status({}, { needItems: 0 }).label, '队列与索引待复核');
  assert.equal(status({}, { stale: true }).label, '对端进度未知');
  assert.equal(status({}, {}, { connected: false, tailnetOnline: true }).label, '同步未连接');
  assert.equal(status({}, {}, {}, { paused: true }).label, '本机空间已暂停');
  assert.equal(status({}, {}, {}, { type: 'receiveonly' }).label, '只接收，不发送本机修改');
  assert.equal(status({}, {}, {}, {}, false, '').label, '等待最新观测');
});

test('target removal, conflict evidence and receive-only mode stay explicit', () => {
  assert.equal(syncCheck(folder, 'C', [device], at, clear).label, '证据不足');
  for (const conflicts of [undefined, { count: 0, partial: true }, { count: 1, partial: false }]) {
    assert.notEqual(syncCheck(folder, device.id, [device], at, conflicts).tone, 'good');
  }
  assert.match(check({ type: 'receiveonly' }).reason, /本地修改不会发送/);
});

test('idle sender uses current peer observations even when the file queue is empty', () => {
  const pending = (p = {}, d = {}, s = {}) => pendingPeers({
    ...folder, ...s, peers: [{ ...peer, needItems: 23, ...p }],
  }, [{ ...device, ...d }], at);
  assert.match(pending()[0].text, /23 项待同步/);
  assert.match(pending({ needItems: 0, needDeletes: 3 })[0].text, /待删除 3 项/);
  assert.equal(queueStatus(folder, true, { label: '空闲' }).label, '对端待同步');
  for (const args of [[{ stale: true }], [{ needItems: 0 }], [{ observedAt: '' }], [{ state: 'paused' }],
    [{}, { connected: false }], [{}, {}, { paused: true }], [{}, {}, { issue: '错误' }]]) {
    assert.deepEqual(pending(...args), []);
  }
});

test('a partial peer observation cannot replace the local wait for a source', () => {
  const state = { state: 'source-waiting' };
  const snapshot = { deviceId: 'A', devices: [device], observedAt: at };
  const space = { ...folder, ...state, peers: [{ ...peer, completion: 73, needItems: 1 }] };
  assert.equal(spaceMeter(space, snapshot), undefined);
  assert.equal(pendingPeers(space, snapshot.devices, at).length, 1);
  assert.equal(check(state).label, '等待来源设备');
  assert.match(check(state, {}, { connected: false }).reason, /未建立同步连接/);
  assert.equal(check({ ...state, issue: '磁盘已满' }).tone, 'issue');
  assert.equal(check({ errorsPending: true }).label, '证据不足');
  assert.notEqual(spaceMeter({ ...folder, errorsPending: true }, snapshot)?.done, true);
  assert.equal(check().label, '对端索引已追平');
});

test('space meters ignore self, reject stale or missing peers and never count pending deletes as complete', () => {
  const snapshot = { deviceId: 'A', devices: [device, { id: 'C', connected: true }], observedAt: at };
  const space = { ...folder, devices: [{ deviceID: 'A' }, { deviceID: 'B' }] };
  assert.equal(spaceMeter(space, snapshot).done, true);
  const meter = patch => spaceMeter({ ...space, peers: [{ ...peer, ...patch }] }, snapshot);
  assert.equal(meter({ stale: true }), undefined);
  assert.equal(meter({ needDeletes: 1 }), undefined);
  assert.equal(spaceMeter({ ...space, peers: [] }, snapshot), undefined);
  const shared = { ...space, devices: [...space.devices, { deviceID: 'C' }] };
  assert.equal(spaceMeter(shared, snapshot), undefined);
  const slow = { ...peer, deviceId: 'C', needItems: 2, completion: 74 };
  assert.equal(spaceMeter({ ...shared, peers: [peer, slow] }, snapshot).value, 74);
});

test('换机核验不把只接收的本地差异当作可发送的更新', () => {
  assert.equal(check({ type: 'receiveonly', receiveOnlyChanged: 2 }).label, '仍在等待');
  assert.equal(check({ type: 'receiveonly' }).label, '证据不足');
  assert.equal(check({ type: 'receiveonly', receiveOnlyChanged: 0 }).label, '对端索引已追平');
});
