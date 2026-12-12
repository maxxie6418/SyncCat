import assert from 'node:assert/strict';
import test from 'node:test';
import { peerProgress, progressText, syncCheck } from '../src/spaceProgress.ts';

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

test('target removal, conflict evidence and receive-only mode stay explicit', () => {
  assert.equal(syncCheck(folder, 'C', [device], at, clear).label, '证据不足');
  for (const conflicts of [undefined, { count: 0, partial: true }, { count: 1, partial: false }]) {
    assert.notEqual(syncCheck(folder, device.id, [device], at, conflicts).tone, 'good');
  }
  assert.match(check({ type: 'receiveonly' }).reason, /本地修改不会发送/);
});
