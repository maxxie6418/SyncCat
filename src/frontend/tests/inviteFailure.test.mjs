import assert from 'node:assert/strict';
import test from 'node:test';
import { describeInviteFailure } from '../src/inviteFailure.ts';
import { InspectionTimeout, resolveInvite } from '../src/linkInvite.ts';

const inspect = { action: 'inspect', started: 1000, ended: 5000 };
const join = { ...inspect, action: 'join', channel: 'tailscale' };
const secret = 'synccat://join/private-ABC 1234 172.16.0.1 /private/data';
const failure = (stage, reason, channel) => ({ error: secret, inviteFailure: { stage, reason, channel } });

test('desktop and web show the same evidence and reject unrecognized diagnostic strings', () => {
  const desktop = JSON.stringify(failure('connect', 'refused', 'lan'));
  const web = Object.assign(new Error(secret), failure('connect', 'refused', 'lan'));
  const detail = describeInviteFailure(desktop, inspect);
  assert.deepEqual(describeInviteFailure(web, inspect), detail);
  assert.equal(detail.elapsed, 4000);
  assert.equal(detail.channel, 'lan');
  assert.match(detail.cause, /拒绝/);
  assert.equal(detail.phase, 'connecting');
  for (const input of [desktop, web, secret, '{' + secret, new Error(secret),
    failure(secret, 'wrong_pin', secret), failure('constructor', '__proto__', 'toString'),
    failure('verify', secret, secret), failure('destination', 'directory', secret)]) {
    const result = describeInviteFailure(input, inspect);
    assert.doesNotMatch(JSON.stringify(result), /synccat:|private|1234|172\.16|constructor|__proto__|toString/);
  }
});

test('inspection distinguishes link validity, the code check and the receiving service', () => {
  assert.equal(describeInviteFailure(failure('link', 'expired', 'https'), inspect).phase, 'format');
  for (const reason of ['wrong_pin', 'used', 'expired', 'limited', 'proof']) {
    const detail = describeInviteFailure(failure('verify', reason, 'lan'), inspect);
    assert.equal(detail.phase, 'verifying');
    assert.equal(detail.reason, reason);
  }
  assert.equal(describeInviteFailure(new Error('邀请识别码不正确。'), inspect).phase, 'verifying');
  assert.equal(describeInviteFailure('后台通信中断：' + secret, inspect).reason, 'service');
  assert.match(describeInviteFailure(new InspectionTimeout(), inspect).cause, /无法确认是否已联系/);
  assert.match(describeInviteFailure(failure('verify', 'timeout', 'https'), inspect).cause, /读完核验结果/);
});

test('a Syncthing deadline describes the last observed connection evidence without inferring an offline sender', async t => {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'] });
  for (const [phases, expected] of [
    [['connecting'], /未确认.*双向通信/],
    [['connecting', 'verifying'], /未及时收到核验结果/],
    [['verifying', 'connecting'], /随后未能再次确认/],
    [['verifying', 'connecting', 'verifying'], /未及时收到核验结果/],
  ]) {
    const attempt = { action: 'inspect', started: Date.now() };
    const result = resolveInvite(async request => request.action === 'cancel_inspect' ? null
      : phases.length ? { pendingId: 'private-handle', phase: phases.shift() } : new Promise(() => {}),
    { action: 'inspect', link: 'synccat://join/private', password: '1234' }, new AbortController().signal,
    progress => { attempt.progress = progress; });
    for (let i = 0; i < 3; i++) {
      await new Promise(resolve => setImmediate(resolve));
      t.mock.timers.tick(750);
    }
    t.mock.timers.tick(90_000 - 3 * 750);
    await assert.rejects(result, error => {
      const detail = describeInviteFailure(error, attempt);
      assert.equal(detail.elapsed, 90_000);
      assert.equal(detail.channel, 'syncthing');
      assert.match(detail.cause, expected);
      assert.doesNotMatch(JSON.stringify(detail), /离线|private|1234/);
      return true;
    });
  }
});

test('join diagnostics distinguish directory, claim, local registration and binding', () => {
  const directory = { ...failure('destination', 'directory'), error: '首次接收请选择空文件夹或新建文件夹。' };
  const result = describeInviteFailure(JSON.stringify(directory), join);
  assert.equal(result.cause, directory.error);
  assert.match(result.stage, /存储目录/);
  const unavailable = { ...directory, error: '引擎尚未就绪，请刷新或重试启动。' };
  assert.match(describeInviteFailure(JSON.stringify(unavailable), join).advice, /引擎/);
  assert.match(describeInviteFailure(failure('local_join', 'registration'), join).stage, /本机登记/);
  const binding = describeInviteFailure(failure('bind', 'binding'), join);
  assert.match(binding.summary, /空间已登记/);
  assert.match(binding.advice, /原设备/);
  for (const error of [failure('claim', 'timeout'), failure('verify', 'ended'), '暂时无法连接发送方。', secret]) {
    const detail = describeInviteFailure(error, join);
    assert.match(detail.advice, /先检查空间列表/);
    assert.doesNotMatch(detail.stage, /核验邀请/);
  }
});

test('the failure log timestamps only observed transitions and keeps a failed join separate', async t => {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'], now: 1_000_000 });
  const attempt = { action: 'inspect', started: Date.now(), events: [] };
  const phases = ['connecting', 'connecting', 'verifying', 'verifying', 'connecting', 'verifying'];
  const result = resolveInvite(async () => {
    if (!phases.length) throw new Error('邀请识别码不正确。');
    return { pendingId: secret, phase: phases.shift() };
  }, { action: 'inspect', link: 'synccat://join/private', password: '1234' }, new AbortController().signal,
  progress => { attempt.progress = progress; }, attempt.events);
  const rejected = assert.rejects(result, error => {
    const { log } = describeInviteFailure(error, attempt);
    assert.deepEqual(log.map(line => line.level), ['信息', '信息', '信息', '信息', '警告', '信息', '失败']);
    assert.match(log.at(-1).message, /核验邀请.*识别码不正确/);
    assert.doesNotMatch(JSON.stringify(log), /private|1234|172\.16/);
    return true;
  });
  for (let i = 0; i < 6; i++) {
    await new Promise(resolve => setImmediate(resolve));
    t.mock.timers.tick(750);
  }
  await rejected;
  assert.deepEqual(attempt.events.map(({ at, kind }) => [at - attempt.started, kind]),
    [[0, 'submitted'], [0, 'waiting'], [1500, 'connected'], [3000, 'interrupted'], [3750, 'connected']]);
  const fresh = describeInviteFailure(failure('destination', 'directory'), join);
  assert.equal(fresh.log.length, 2);
  assert.match(fresh.log[0].message, /加入空间/);
  assert.doesNotMatch(JSON.stringify(fresh.log), /双向通信|识别码/);
});
