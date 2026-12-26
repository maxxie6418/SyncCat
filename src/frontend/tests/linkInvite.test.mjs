import assert from 'node:assert/strict';
import test from 'node:test';
import { setImmediate as turn } from 'node:timers/promises';
import { resolveInvite } from '../src/linkInvite.ts';

const inspect = { action: 'inspect', link: 'synccat://join/sample', password: '0007' };
const join = { ...inspect, action: 'join', selectionId: 1 };
const pending = { pendingId: 'first' };

test('a pending inspection polls only the handle, never the code, and never retries a failure', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const actions = [];
  const result = resolveInvite(async request => {
    actions.push(request);
    if (request.action === 'inspect') return pending;
    throw new Error('邀请识别码不正确。');
  }, inspect, new AbortController().signal);
  await turn();
  t.mock.timers.tick(749);
  await turn();
  assert.deepEqual(actions, [inspect]);
  t.mock.timers.tick(1);
  await assert.rejects(result, /识别码不正确/);
  t.mock.timers.tick(100_000);
  assert.deepEqual(actions, [inspect, { action: 'poll', ...pending }]);
});

test('closing cancels a known pending inspection only, without replaying or cancelling a claim', async () => {
  for (const request of [inspect, join]) {
    for (const received of [false, true]) {
      const actions = [];
      const control = new AbortController();
      const result = resolveInvite(async action => {
        actions.push(action);
        return received ? pending : new Promise(() => {});
      }, request, control.signal);
      await turn();
      control.abort();
      await assert.rejects(result, /关闭/);
      assert.deepEqual(actions, received && request === inspect
        ? [inspect, { action: 'cancel_inspect', ...pending }] : [request]);
    }
  }
});

test('100 s deadline bounds a stuck poll without resending the original join', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const actions = [];
  const result = resolveInvite(async request => {
    actions.push(request);
    return request.action === 'poll' ? new Promise(() => {}) : pending;
  }, join, new AbortController().signal);
  await turn();
  t.mock.timers.tick(750);
  await turn();
  t.mock.timers.tick(99_250);
  await assert.rejects(result, /先检查空间列表/);
  assert.deepEqual(actions, [join, { action: 'poll', ...pending }]);
});

test('accept only the final result type for the submitted operation', async () => {
  for (const [action, result] of [[inspect, null], [inspect, 'folder'], [join, { folderId: 'folder' }], [join, { pendingId: '' }]]) {
    await assert.rejects(resolveInvite(async () => result, action, new AbortController().signal));
  }
  assert.equal(await resolveInvite(async () => 'folder', join, new AbortController().signal), 'folder');
});

test('inspection uses connection evidence, including disconnects, without resetting its deadline', async t => {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'] });
  const phases = [], deadlines = [];
  const replies = [pending, { ...pending, phase: 'verifying' }, { ...pending, phase: 'connecting' }, { folderId: 'New' }];
  const result = resolveInvite(async () => replies.shift(), inspect, new AbortController().signal, ({ phase, deadline }) => {
    phases.push(phase);
    deadlines.push(deadline);
  });
  await turn();
  assert.equal(phases.at(-1), 'connecting');
  for (const phase of ['verifying', 'connecting', 'verifying']) {
    t.mock.timers.tick(750);
    await turn();
    assert.equal(phases.at(-1), phase);
  }
  assert.equal((await result).folderId, 'New');
  assert.deepEqual([...new Set(deadlines)], [90_000]);
});

test('90 s covers the first response and blocked polls, and a late handle is cancelled once', async t => {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'] });
  for (const blocked of ['inspect', 'poll']) {
    const actions = [], late = Promise.withResolvers();
    let pollSignal;
    const result = resolveInvite(async (request, signal) => {
      actions.push(request);
      if (request.action === 'poll') pollSignal = signal;
      return request.action === blocked ? late.promise : pending;
    }, inspect, new AbortController().signal);
    await turn();
    t.mock.timers.tick(750);
    await turn();
    t.mock.timers.tick(89_249);
    await turn();
    assert.deepEqual(actions, blocked === 'inspect' ? [inspect] : [inspect, { action: 'poll', ...pending }]);
    t.mock.timers.tick(1);
    await assert.rejects(result, /核验超时/);
    if (blocked === 'poll') assert(pollSignal.aborted);
    late.resolve(blocked === 'inspect' ? pending : { folderId: 'stale' });
    await turn();
    assert.deepEqual(actions.filter(a => a.action !== 'poll'), [inspect, { action: 'cancel_inspect', ...pending }]);
  }
});

test('a delayed inspection after closing cannot open a preview or keep a pending job', async () => {
  const control = new AbortController(), late = Promise.withResolvers(), actions = [];
  const result = resolveInvite(async request => {
    actions.push(request);
    return late.promise;
  }, inspect, control.signal);
  control.abort();
  await assert.rejects(result, /关闭/);
  late.resolve(pending);
  await turn();
  assert.deepEqual(actions, [inspect, { action: 'cancel_inspect', ...pending }]);
});

test('format check accepts both link forms without sending malformed input to the owner', async () => {
  const send = async () => ({ folderId: 'ok' });
  for (const link of ['https://sync.example.com/#invite=sample', 'https://sync.example.com/#join=sample', inspect.link]) {
    assert.equal((await resolveInvite(send, { ...inspect, link }, new AbortController().signal)).folderId, 'ok');
  }
  for (const link of ['broken', 'synccat://join/', 'https://sync.example.com/#join=']) {
    await assert.rejects(resolveInvite(async () => assert.fail('unexpected inspect'),
      { ...inspect, link }, new AbortController().signal), /有效的 SyncCat 空间邀请链接/);
  }
});
