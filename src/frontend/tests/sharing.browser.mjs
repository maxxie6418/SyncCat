// Run after both builds with node tests/sharing.browser.mjs [dist-web] [dist].
// The page never connects to a real device or provider. Even asset loads
// are intercepted and served from the specified build directories.
import worker, { trusted } from '../../deploy/oauth/worker.mjs';
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const [webDir = 'dist-web', desktopDir = 'dist'] = process.argv.slice(2);
const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });
const origin = 'https://fixture.invalid';
const empty = { items: [], recent: [], records: [], batches: [], partial: false, total: 0 };
const host = 'share.example.org';
const link = 'a'.repeat(43);

async function exercise(web) {
  const page = await browser.newPage({ viewport: { width: 1240, height: 820 } });
  page.setDefaultTimeout(8500);
  const errors = [], calls = [];
  page.on('pageerror', error => errors.push(error.message));
  const folder = { id: 'A', label: '项目空间', path: 'A', paused: false, state: 'idle', type: 'receiveonly',
    devices: [{ deviceID: 'LOCAL' }, { deviceID: 'NAS' }, { deviceID: 'CIPHER', encrypted: true }] };
  const snapshot = () => ({
    engineState: 'ready', deviceId: 'LOCAL', deviceName: '本机', networkState: 'online', observedAt: new Date().toISOString(),
    activityAvailable: true, invitations: [], pendingDevices: [], spaces: [folder],
    devices: [{ id: 'NAS', name: '飞牛', connected: true }, { id: 'CIPHER', name: '密文备份', connected: true }],
  });
  const view = {
    space: 'A', admin: false, hosted: false, device: web ? '' : 'NAS', route: 'tailnet', revision: 0, linkState: 'off',
    limit: 100_000_000, used: 0, read: [], ai: false, area: false, created: false,
    tunnel: { configured: true, enabled: true, running: true, connected: true, reachable: false,
      isolated: false, host, ingress: 'http://127.0.0.1:17681' },
  };
  let role = 'normal';
  let commits = 0;
  function nodeRole(job) {
    if (job.op === 'commit') {
      assert(job.accepted && job.ticket === 'fixture-ticket');
      role = job.target;
      commits++;
    }
    return { role, spaces: [], links: 0, clients: 0, writes: 0, tunnel: false,
      ticket: job.op === 'preview' ? 'fixture-ticket' : undefined };
  }
  function share(job) {
    if (job.op === 'node-role') return nodeRole(job.role);
    if (job.op === 'node-tunnel') return { admin: true, tunnel: { configured: false, clientId: 'fixture-app', redirect: 'http://127.0.0.1:17680/api/sharing/cloudflare/callback', ingress: 'http://127.0.0.1:17681' } };
    if (web && job.device === 'NAS' && job.op === 'status') return { ...view, device: 'NAS' };
    calls.push(job.op);
    assert.equal(job.space, 'A');
    assert.equal(job.device, web ? '' : 'NAS');
    if (job.op === 'login') {
      assert(!web);
      assert.equal(job.username, 'admin');
      assert.equal(job.adminPassword, 'fixture-only');
      view.admin = true;
    }
    if (job.op === 'status' || job.op === 'login') return view;
    assert(view.admin);
    assert.equal(job.revision, view.revision);
    if (job.op === 'directories' || job.op === 'local-directories') return {
      ...view, selected: job.path && 'picked-directory', entries: job.path ? [] : [{ path: '资料', directory: true }],
    };
    if (job.op === 'share') {
      assert.equal(job.path, '资料');
      assert.equal(job.password, 'guest-only');
      assert.equal(job.days, 7);
      assert.equal(job.pins['资料'], 'picked-directory');
      assert.equal(job.expected, web ? undefined : 'local');
      Object.assign(view, { linkState: 'waiting', linkId: link, directory: job.path, hosted: true });
    } else if (job.op === 'ai') {
      assert.deepEqual(job.read, ['资料']);
      assert.equal(job.ai, true);
      assert.equal(job.area, true);
      assert.equal(job.limitMB, 120);
      Object.assign(view, { ai: true, area: true, created: true, read: job.read, limit: 120_000_000 });
    } else if (job.op === 'files') return { ...view, entries: [] };
    else if (job.op === 'invite') {
      assert.equal(job.name, 'Codex');
      return { ...view, invitation: 'fixture-invitation' };
    } else if (job.op === 'revoke') {
      return { ...view, pending: 'revoke', offline: true };
    } else assert.fail('unexpected operation ' + job.op);
    view.revision++;
    return view;
  }
  const callback = 'https://auth.example.org/cloudflare/callback';
  const challenge = 'b'.repeat(43);
  let returned = false;
  let savedClient = '';
  assert(trusted(origin, origin));
  assert(!trusted(origin + '.bad.invalid', origin));
  assert(!trusted('https://two.labels.nodes.example.org', 'https://*.nodes.example.org'));
  await page.context().route('**/*', async route => {
    const { origin: site, pathname } = new URL(route.request().url());
    const req = route.request();
    if (site === 'https://auth.example.org') {
      const res = await worker.fetch(new Request(req.url(), {method: req.method(), headers: await req.allHeaders(), body: req.postData()}), {TRUSTED_ORIGINS: origin, BRIDGE_ORIGIN: site, CLIENT_ID: 'fixture-app'});
      return route.fulfill({status: res.status, headers: Object.fromEntries(res.headers), body: await res.text()});
    }
    if (site === 'https://dash.cloudflare.com' && pathname === '/oauth2/auth') {
      const params = new URL(req.url()).searchParams;
      assert.equal(params.get('redirect_uri'), callback);
      assert.equal(params.get('code_challenge'), challenge);
      assert.equal(params.get('state'), link);
      assert(!params.has('code_verifier'));
      return route.fulfill({contentType: 'text/html', body: '<script>location.replace("' + callback + '?state=' + link + '&code=fixture-code")</script>'});
    }
    if (site !== origin) return route.abort();
    if (pathname === '/') return route.fulfill({path: join(webDir, 'web.html'), contentType: 'text/html'});
    if (/^\/(web\.html|index\.html|assets\/[\w.-]+)$/.test(pathname)) {
      return route.fulfill({ path: join(web ? webDir : desktopDir, pathname) });
    }
    if (!web || !pathname.startsWith('/api/')) return route.abort();
    const send = json => route.fulfill({ json });
    if (pathname.startsWith('/api/auth/')) return send({ signedIn: true });
    if (pathname.endsWith('/tailnet')) return send({ state: 'off', enabled: false });
    if (pathname.endsWith('/workspace')) return send(snapshot());
    if (pathname.endsWith('/verify')) {
      assert.equal(route.request().postDataJSON().password, 'fixture-only');
      view.admin = true;
      return send({ verifiedUntil: Date.now() + 300000 });
    }
    if (pathname.endsWith('/node-tunnel')) {
      const job = req.postDataJSON();
      if (job.op === 'save-oauth') {
        assert.equal(job.authDomain, 'auth.example.org');
        assert.equal(job.clientId, 'fixture-app');
        savedClient = job.clientId;
      }
      if (job.op === 'bridge-callback') {
        assert.deepEqual(job, {op: 'bridge-callback', state: link, code: 'fixture-code'});
        returned = true;
      }
      const url = job.op === 'authorize' ? 'https://dash.cloudflare.com/oauth2/auth?' +
        new URLSearchParams({client_id: 'fixture-app', redirect_uri: callback, state: link, code_challenge: challenge}) : undefined;
      return send({admin: true, tunnel: {configured: false, clientId: savedClient, authDomain: savedClient ? 'auth.example.org' : '', redirect: savedClient ? callback : origin + '/api/sharing/cloudflare/callback', url}});
    }
    if (pathname.endsWith('/node-role')) return send(nodeRole(route.request().postDataJSON()));
    if (pathname.endsWith('/sharing')) return send(share(route.request().postDataJSON()));
    if (pathname.endsWith('/files/access')) return send({ mode: 'read' });
    if (pathname.endsWith('/native/query') && route.request().postDataJSON().kind === 'focus') return send({ paths: [] });
    return send(empty);
  });
  if (!web) {
    await page.exposeFunction('command', (command, args) => {
      if (command === 'sharing') return share(args.request);
      if (command === 'tailnet_status') return { state: 'off', enabled: false };
      if (command === 'snapshot') return snapshot();
      if (command === 'tray_state') return { ...snapshot(), queue: [], recent: [] };
      if (command === 'native_query') return args.query.kind === 'focus' ? { paths: [] } : empty;
      return command.startsWith('activity_') ? empty : null;
    });
    await page.addInitScript(() => {
      window.isTauri = true;
      window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener() {} };
      window.__TAURI_INTERNALS__ = { metadata: { currentWindow: { label: 'main' } }, transformCallback: f => f,
        invoke: (command, args) => window.command(command, ['native_query', 'sharing'].includes(command) ? args : null) };
    });
  }
  const access = page.locator('.share-access');
  const modal = page.locator('dialog[open]');
  const button = (name, scope = access) => scope.getByRole('button', { name, exact: true });
  const submit = name => button(name, modal).click();
  const tab = name => access.getByRole('tab', { name, exact: true }).click();
  const pick = async local => {
    if (local) await submit('本机目录');
    await modal.locator('.access-tree button').filter({ hasText: '资料' }).click();
    await modal.getByText('当前没有子目录', { exact: true }).waitFor();
    await submit('选择当前目录');
  };
  await page.goto(origin + (web ? '/web.html' : '/index.html'));
  await page.locator('.nav-item').filter({ hasText: '系统设置' }).click();
  const enable = '切换为服务节点';
  await button(enable, page).click();
  const box = modal.locator('input[type=checkbox]');
  const commit = modal.locator('button[type=submit]');
  await box.check();
  assert(await commit.isDisabled());
  await page.keyboard.press('Enter');
  await page.keyboard.press('Escape');
  await modal.waitFor({ state: 'hidden' });
  assert.equal(commits, 0);
  await button(enable, page).click();
  assert(!await box.isChecked());
  await page.waitForTimeout(3200);
  assert(await commit.isDisabled());
  await box.check();
  assert(await commit.isEnabled());
  await box.uncheck();
  assert(await commit.isDisabled());
  await box.check();
  await commit.click();
  await button('切换为普通节点', page).waitFor();
  assert.equal(commits, 1);
  assert.equal(await button('登录 Cloudflare', page).count(), 0);
  await page.locator('.nav-item').filter({ hasText: '设备管理' }).click();
  await page.getByText('Tailnet 授权', { exact: true }).waitFor();
  await button('登录 Cloudflare', page).waitFor();
  if (web) {
    assert(await button('登录 Cloudflare', page).isDisabled());
    await page.getByLabel('OAuth 客户端 ID').fill('fixture-app');
    await page.getByLabel('授权域名（可选）').fill('auth.example.org');
    await button('保存授权设置', page).click();
    await page.getByText('授权设置已保存到本机。').waitFor();
  }
  assert(await button('登录 Cloudflare', page).isEnabled());
  assert(await page.getByLabel('OAuth 客户端 ID').isHidden());
  if (web) {
    const popup = page.waitForEvent('popup');
    await button('登录 Cloudflare', page).click();
    const tab = await popup;
    await tab.getByText(/已将授权结果交给本机/).waitFor({timeout: 12500});
    assert.equal(tab.url(), origin + '/');
    assert(returned);
    await tab.close();
  }
  await page.locator('summary').filter({ hasText: '授权设置' }).click();
  await button('手动接入', page).click();
  await page.getByLabel('隧道运行令牌').waitFor();
  assert.equal(await page.getByLabel('固定域名').count(), 0);
  if (!web) {
    await page.locator('.nav-item').filter({ hasText: '系统设置' }).click();
    await button('切换为普通节点', page).click();
    await box.check();
    assert(await commit.isDisabled());
    await page.waitForTimeout(3200);
    assert.equal(commits, 1);
    await commit.click();
    await button(enable, page).waitFor();
    assert.equal(commits, 2);
  }
  await page.locator('.nav-item').filter({ hasText: '同步空间' }).click();
  await button('共享设置', page).click();
  if (!web) await access.locator('select').first().selectOption('NAS');
  await access.getByText('未分享', { exact: true }).waitFor();
  assert.equal(await button('创建分享').count(), 0);
  if (!web) assert.equal(await page.locator('.access-host select option[value=CIPHER]').count(), 0);
  await button('验证管理员', access.locator('.access-tools')).click();
  if (!web) await modal.getByLabel('服务节点账号').fill('admin');
  await modal.getByLabel('管理员密码').fill('fixture-only');
  await submit('验证');
  await button('创建分享').click();
  await modal.locator('.access-select').click();
  await pick(!web);
  assert(await button('生成链接', modal).isDisabled());
  await modal.getByLabel('分享密码').fill('guest-only');
  await submit('生成链接');
  await access.getByText('等待同步', { exact: true }).waitFor();
  assert.equal(await access.getByLabel('分享链接').inputValue(), 'https://' + host + '/s/' + link);
  await tab('AI 协作');
  await button('设置权限与容量').click();
  assert.equal(await modal.getByLabel('AI 区容量上限（MB）').inputValue(), '100');
  await modal.getByLabel('允许外部 AI 访问本空间').check();
  await modal.getByLabel('允许 AI 读写本空间的 AI 区').check();
  await modal.getByLabel('AI 区容量上限（MB）').fill('120');
  await submit('添加目录');
  await pick(false);
  await submit('保存');
  await button('绑定客户端').click();
  await submit('生成邀请码');
  await modal.getByLabel('一次性邀请码').waitFor();
  assert.equal(await modal.getByLabel('绑定页').inputValue(), 'https://' + host + '/bind');
  assert.equal(await modal.getByLabel('MCP 服务地址').inputValue(), 'https://' + host + '/mcp');
  await submit('已保存');
  await tab('AI 文件与回收');
  await button('回收站').click();
  await access.getByText('回收站为空').waitFor();
  await tab('域名');
  await access.getByText('入口待核对', { exact: true }).first().waitFor();
  await button('解除分配').waitFor();
  assert.equal(await button('停用整条隧道').count(), 0);
  await tab('普通分享');
  await button('撤销分享').click();
  await submit('确认');
  await access.getByText('待撤销', { exact: true }).waitFor();
  assert.equal(await access.getByLabel('分享链接').count(), 0);
  assert.equal(await page.evaluate(() => JSON.stringify([localStorage, sessionStorage]).includes('guest-only')), false);
  for (const theme of ['light', 'dark']) {
    await page.evaluate(value => { document.documentElement.dataset.theme = value; }, theme);
    assert(await access.evaluate(node => node.scrollWidth <= node.clientWidth + 2));
  }
  await button('空间详情').click();
  await button('共享设置', page).waitFor();
  assert(calls.includes('share') && calls.includes('ai') && calls.includes('invite') && calls.includes('revoke'));
  assert.deepEqual(errors, []);
  await page.close();
}

try {
  await exercise(true);
  await exercise(false);
} finally { await browser.close(); }
