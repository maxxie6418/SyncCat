import assert from 'node:assert/strict';
import test from 'node:test';
import { canReviewExit, currentNetworkLinks, directAddressRule, exitLabel, exitTarget, isCurrentExitObservation } from '../src/model.ts';

const startedAt = '2026-12-08T01:00:00Z';
const sample = {
  exit: 'unknown', channel: 'tcp', target: '192.168.1.2:22001', targetIp: '192.168.1.2',
  executable: 'C:\\Apps\\SyncCat\\syncthing.exe', pid: 1234, connectionStarted: startedAt,
  systemProxy: true, routeInterface: 'TUN', observedAt: '2026-12-08T01:03:00Z',
};
const peer = { id: 'remote', connected: true, address: sample.target, path: 'tcp', connections: [{ path: 'tcp', startedAt }] };

test('system proxy, TUN and explicit proxy ingress do not prove final egress', () => {
  assert.equal(exitLabel(sample), '出口未知');
  assert.equal(exitLabel({ ...sample, exit: 'explicit-proxy', proxySocketMatched: true }), '出口未知');
  assert.equal(exitLabel({ ...sample, exit: 'loopback' }), '本机环回');
  assert.equal(exitLabel({ ...sample, manual: 'proxied' }), '经代理转发（人工核对）');
  assert.equal(exitLabel({ ...sample, manual: 'direct' }), '本机直出（人工核对）');
});

test('only a verified single IP can be offered as the destination', () => {
  assert.equal(directAddressRule(exitTarget(sample)), 'IP-CIDR,192.168.1.2/32,DIRECT,no-resolve');
  const ipv6 = { ...sample, targetIp: '2001:db8::8', target: '[2001:db8::8]:22001' };
  assert.equal(directAddressRule(exitTarget(ipv6)), 'IP-CIDR6,2001:db8::8/128,DIRECT,no-resolve');
  for (const override of [
    { target: '', targetIp: undefined }, { targetIp: '192.168.1.3' }, { target: '192.168.1.2:0' },
    { explicitProxy: sample.target }, { ...ipv6, explicitProxy: '[2001:db8::8]:7890' },
    { targetIp: '127.0.0.1', target: '127.0.0.1:7890', explicitProxy: 'localhost:7890' },
    { targetIp: '::1', target: '[::1]:22000' }, { targetIp: 'fe80::1', target: '[fe80::1%3]:22001' },
  ]) assert.equal(exitTarget({ ...sample, ...override }), undefined);
});

test('manual review is bound to the original primary connection and requires evidence', () => {
  const reviewed = { ...sample, manual: 'direct' };
  assert.ok(isCurrentExitObservation(reviewed, peer));
  assert.ok(!canReviewExit({ ...sample, pid: 0 }, peer));
  assert.ok(!canReviewExit(sample, peer, { gap: 'sample_boundary' }));
  for (const change of [
    { connected: false }, { address: '192.168.1.2:22002' }, { connections: [] },
    { connections: [{ path: 'tcp', startedAt: sample.observedAt }] }, { path: 'quic' },
  ]) assert.ok(!isCurrentExitObservation(reviewed, { ...peer, ...change }));
});

test('a changed or ambiguous Tailnet path invalidates the previous review', () => {
  const result = { ...sample, channel: 'tailnet', manual: 'proxied', tailnetTransport: 'direct' };
  const device = { ...peer, path: 'tailnet', address: undefined, connections: [{ path: 'tailnet', startedAt }] };
  const verify = (...paths) => isCurrentExitObservation(result, device, {
    at: Date.parse(sample.observedAt) + 1000,
    paths: paths.map(path => ({ deviceId: peer.id, channel: 'tailnet', path })),
  });
  assert.ok(verify('direct'));
  assert.ok(!verify('derp'));
  assert.ok(!verify('direct', 'peer-relay'));
  assert.ok(!verify());
});

test('network distribution follows current links and rejects stale or unassignable Tailnet samples', () => {
  const at = Date.parse(sample.observedAt);
  const link = { path: 'tailnet', startedAt };
  const ts = { ...peer, path: 'tailnet', connections: [link] };
  const path = { deviceId: peer.id, channel: 'tailnet', path: 'direct' };
  const obs = { at, paths: [path] };
  const links = (device, changes = {}) => currentNetworkLinks(device, { ...obs, ...changes }, sample.observedAt);
  assert.equal(links(ts)[0].transport, 'direct');
  for (const route of ['derp', 'peer-relay']) {
    assert.equal(links(ts, { paths: [{ ...path, path: route }] })[0].transport, route);
  }
  for (const change of [{ at: at - 15000 }, { at: at + 1 }, { paths: [] }, { gap: 'source_unavailable' }]) {
    assert.equal(links(ts, change)[0].transport, undefined);
  }
  assert.equal(links({ ...ts, connections: [{ ...link, startedAt: new Date(at + 1).toISOString() }] })[0].transport, undefined);
  assert.deepEqual(links({ ...ts, connections: [link, link] }, { paths: [path, { ...path, path: 'derp' }] })
    .map(item => item.transport), [undefined, undefined]);
  assert.deepEqual(links({ ...peer, connections: [...peer.connections, ...peer.connections] }).map(item => item.path), ['tcp', 'tcp']);
  assert.equal(links(peer)[0].transport, undefined);
  assert.deepEqual(links({ ...ts, connected: false }), []);
});
