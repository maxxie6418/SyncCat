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
