import assert from 'node:assert/strict';
import test from 'node:test';
import { badge, publicURL, sizeText, tunnelBadge } from '../src/sharing/model.ts';

test('pending controls and unconfirmed host outrank earlier link states', () => {
  const active = { linkState: 'active' };
  assert.equal(badge(active).tone, 'good');
  assert.equal(badge({ ...active, offline: true }).label, '等待确认');
  assert.equal(badge({ ...active, pending: 'revoke', offline: true }).label, '待撤销');
  assert.equal(badge({ linkState: 'off', pending: 'share' }).label, '授权待送达');
  for (const linkState of ['waiting', 'expired', 'changed', 'off']) assert.notEqual(badge({ linkState }).tone, 'good');
});

test('external readiness requires an enabled, connected, reachable and isolated ingress', () => {
  const state = { configured: true, enabled: true, running: true, connected: true, reachable: true, isolated: true };
  assert.equal(tunnelBadge(state).tone, 'good');
  for (const key of Object.keys(state)) assert.notEqual(tunnelBadge({ ...state, [key]: false }).tone, 'good');
});

test('copyable URLs are confined to explicit public routes', () => {
  const view = { tunnel: { host: 'share.example.org' } };
  const path = '/s/' + 'a'.repeat(43);
  assert.equal(publicURL(view, path), 'https://share.example.org' + path);
  assert.equal(publicURL(view, '/mcp'), 'https://share.example.org/mcp');
  assert.equal(publicURL(view, '/bind'), 'https://share.example.org/bind');
  for (const route of ['/s/file.txt', '/s/token?password=p', '/bind?token=secret', '/api/console', '//external']) {
    assert.equal(publicURL(view, route), '');
  }
  for (const host of ['', 'localhost', 'host.name/sub', 'name:password@host.com', 'user.name:17680', 'name..example.com']) {
    assert.equal(publicURL({ tunnel: { host } }, path), '');
  }
  assert.equal(sizeText(100_000_000), '100 MB');
});
