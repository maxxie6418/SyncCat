// From src/frontend after npm run build:web and npm run build, with Chrome installed:
// node tests/invites.browser.mjs [dist-web] [dist]
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const [webDir = 'dist-web', desktopDir = 'dist'] = process.argv.slice(2);
const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });
const origin = 'https://fixture.invalid';
const space = id => ({ id, label: id, path: id, type: 'sendreceive', state: 'idle', paused: false });

async function exercise(web, timeoutOnly = false) {
  const page = await browser.newPage();
  page.setDefaultTimeout(10000);
  if (timeoutOnly) {
    await page.setViewportSize({ width: 320, height: 568 });
    await page.clock.install();
  }
  const errors = [], requests = [];
  page.on('pageerror', error => errors.push(error.message));
  const snapshot = { nasStorage: web, nasHostRoot: '/vol1/1000/Sync', engineState: 'ready', deviceId: 'LOCAL', devices: [], invitations: [], spaces: [space('Old')] };
  const changes = [], focus = [];
  let following = true, discovery = 'public', networkReads = 0;
  function native(query) {
    if (query.kind === 'network') {
      networkReads++;
      if (!discovery) throw new Error('读取设置失败');
      return { discovery: { mode: discovery } };
    }
    if (query.kind === 'focus') return { paths: following && query.space === 'Old' ? ['笔记'] : [] };
    if (query.kind?.startsWith('focus_')) {
      focus.push(JSON.parse(JSON.stringify(query)));
      if (query.kind === 'focus_remove') following = false;
      return true;
    }
    return { items: [] };
  }
  const availability = () => ({ devices: { A: 'temporary' }, at: Date.now(), state: 'matched' });
  const conflicts = { partial: false, items: [] };
  function workspace(input) {
    if (input) {
      changes.push(input);
      if (input.action === 'scan') snapshot.spaces.find(item => item.id === input.id).state = 'scan-waiting';
      if (input.action === 'reject_space') snapshot.invitations = [];
      if (input.action === 'share_space') snapshot.spaces[1].peers.push({ deviceId: input.deviceId, state: 'notSharing', observedAt: snapshot.observedAt });
      if (input.action === 'stop_sharing') {
        const current = snapshot.spaces.find(item => item.id === input.id);
        current.peers = current.peers.filter(peer => peer.deviceId !== input.deviceId);
      }
      if (input.action === 'accept_space') {
        snapshot.invitations = [];
        snapshot.spaces.push(space(input.id));
      }
    }
    return snapshot;
  }
  const issued = { folderId: 'Old', label: 'Old', mode: 'receiveonly', requiresPassword: true, channel: 'lan',
    link: 'synccat://join/sample', code: 'sample', expiresAt: new Date(Date.now() + 7200000).toISOString() };
  const details = { ...issued, folderId: 'New', label: 'New', channel: 'syncthing',
    sourceName: '办公室电脑', sourceOnline: true, sourceDeviceId: 'SOURCE-'.repeat(8) + 'ABC' };
  const longDirectory = 'C:\\' + 'very-long-name-'.repeat(12) + '\\空文件夹';
  const released = [], picks = [];
  const second = 'synccat://join/second';
  const cancelling = Promise.withResolvers();
  let initial = issued.link, joinAttempts = 0, inspections = 0, failNASRead = false;
  function invite(request) {
    requests.push(request);
    if (request.action === 'create') {
      if (request.channel === 'lan') return issued;
      return { ...issued, channel: request.channel, code: request.channel, link: 'synccat://join/' + request.channel };
    }
    if (request.action === 'revoke') return null;
    if (request.action === 'cancel_inspect') { cancelling.resolve(); return null; }
    if (request.action === 'poll') {
      if (request.pendingId === 'timeout') return { pendingId: 'timeout', phase: 'verifying' };
      if (request.pendingId === 'cancel') { cancelling.resolve(); return { pendingId: 'cancel' }; }
      if (request.pendingId === 'inspect') return ++inspections === 1 ? { pendingId: 'inspect' } : details;
      if (request.pendingId === 'join') return 'New';
      throw new Error('暂时无法连接发送方。');
    }
    if (request.password !== '0007') throw new Error('邀请识别码不正确。');
    if (request.action === 'inspect' && /\/(refused|slow)$/.test(request.link)) {
      const inviteFailure = { stage: 'connect', reason: request.link.endsWith('/slow') ? 'timeout' : 'refused', channel: 'lan' };
      if (web) throw Object.assign(new Error('暂时无法连接发送方。'), { inviteFailure });
      throw new Error(JSON.stringify({ inviteFailure }));
    }
    if (timeoutOnly && request.action === 'inspect') return ++inspections === 1 ? { pendingId: 'timeout', phase: 'connecting' } : details;
    if (request.action === 'join') return { pendingId: ++joinAttempts === 1 ? 'offline' : 'join' };
    if (request.link.endsWith('/expired')) return { ...details, expiresAt: new Date(Date.now() + 700).toISOString() };
    if (request.link.endsWith('/pending')) return { pendingId: 'cancel' };
    if (request.link.endsWith('/lan')) return { ...details, channel: 'lan' };
    return request.link === second ? { pendingId: 'inspect' } : details;
  }
  await page.route('**/*', route => {
    const { origin: host, pathname } = new URL(route.request().url());
    if (host !== origin) return route.abort();
    if (/^\/(web\.html|index\.html|assets\/[\w.-]+)$/.test(pathname)) {
      return route.fulfill({ path: join(web ? webDir : desktopDir, pathname) });
    }
    if (pathname.endsWith('/nas/directories')) {
      if (failNASRead) {
        failNASRead = false;
        return route.fulfill({ status: 400, json: { error: 'NAS error /vol1/1000/Sync/资料/收件箱' } });
      }
      const { directory, create } = route.request().postDataJSON();
      if (create) return route.fulfill({ status: 400, json: { error: '该名称已存在。' } });
      return route.fulfill({ json: { names: !directory ? ['资料'] : directory === '资料' ? ['收件箱'] : [], selectable: !!directory } });
    }
    if (pathname.includes('/native/')) {
      try { return route.fulfill({ json: native(route.request().postDataJSON()) }); }
      catch (error) { return route.fulfill({ status: 503, json: { error: error.message } }); }
    }
    if (pathname.endsWith('/file/availability')) return route.fulfill({ json: availability() });
    if (pathname.endsWith('/invites')) {
      try { return route.fulfill({ json: invite(route.request().postDataJSON()) }); }
      catch ({ message: error, inviteFailure }) { return route.fulfill({ status: 400, json: { error, inviteFailure } }); }
    }
    if (pathname.endsWith('/workspace')) return route.fulfill({ json: workspace(route.request().postDataJSON()) });
    if (pathname.endsWith('/activity/conflicts')) return route.fulfill({ json: conflicts });
    return route.fulfill({ json: { signedIn: true, items: [] } });
  });
  if (!web) await page.exposeFunction('command', (name, args) => {
    if (name === 'take_invite_link') { const link = initial; initial = null; return link; }
    if (name === 'pick_invite_folder') {
      picks.push(args.link);
      return picks.length === 3 ? null : { selectionId: picks.length, path: picks.length === 2 ? longDirectory : 'C:\\同步目录' };
    }
    if (name === 'release_invite_folder') { released.push(args.selectionId); return; }
    if (name === 'native_query') return native(args.query);
    if (name === 'local_file') return availability();
    if (name === 'link_invite') return invite(args.request);
    if (name === 'activity_conflicts') return conflicts;
    if (name === 'activity_query') return { items: [] };
    if (name === 'peer_action') return workspace(args.request);
    if (name === 'accept_space') return workspace({ action: name, ...args });
    if (name === 'scan') return workspace({ action: 'scan', id: args.id });
    return name === 'snapshot' ? snapshot : null;
  });
  await page.addInitScript(web => {
    window.copies = [];
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async text => {
      if (window.refuseClipboard) throw new Error('clipboard unavailable');
      window.copies.push(text);
    } } });
    if (web) return;
    window.isTauri = true;
    window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener() {} };
    window.__TAURI_INTERNALS__ = { metadata: { currentWindow: { label: 'main' } }, transformCallback: fn => fn,
      invoke: (name, args) => window.command(name, ['link_invite', 'peer_action', 'accept_space', 'scan', 'native_query',
        'pick_invite_folder', 'release_invite_folder'].includes(name) ? args : null) };
  }, web);
  const click = name => page.getByRole('button', { name, exact: true }).click();
  const dialog = page.locator('dialog[open]');
  const field = label => dialog.getByLabel(label);
  const chooseNAS = async () => {
    await field('存储位置').selectOption('nas');
    await click('资料');
    await click('收件箱');
    await dialog.getByText('/vol1/1000/Sync/资料/收件箱').waitFor();
    await click('选择此目录');
  };
  const disabled = name => dialog.getByRole('button', { name, exact: true }).isDisabled();
  const failure = dialog.locator('.invite-failure-log');
  const log = dialog.getByRole('log');
  const logButton = name => dialog.getByRole('button', { name, exact: true });
  const selection = locator => locator.evaluate(el => getComputedStyle(el).userSelect);
  const failureCleared = async () => {
    await failure.waitFor({ state: 'hidden' });
    assert.equal(await dialog.getByRole('button', { name: /^(查看|收起|复制)日志$/ }).count(), 0);
  };
  const checkFailure = async (...expected) => {
    const show = logButton('查看日志'), hide = logButton('收起日志'), copy = logButton('复制日志');
    assert.equal(await show.getAttribute('aria-expanded'), 'false');
    const count = requests.length;
    assert.equal(await selection(dialog.getByRole('alert')), 'text');
    assert.equal(await selection(show), 'none');
    assert(!await failure.isVisible());
    await show.click();
    assert.equal(await hide.getAttribute('aria-expanded'), 'true');
    await failure.waitFor();
    assert.equal(await selection(log), 'text');
    assert.equal(await selection(copy), 'none');
    const timestamps = text => text.match(/\b(?:[01]\d|2[0-3]):[0-5]\d:[0-5]\d\.\d{3}\b/g) ?? [];
    const times = timestamps(await log.innerText());
    assert(times.length >= 2, '日志须包含带时间戳的过程和结果');
    // Equal timestamps are valid for a fast reply. Allow a run across midnight.
    const milliseconds = times.map(time => Date.parse('1970-01-01T' + time + 'Z'));
    const offsets = milliseconds.map(time => (time - milliseconds[0] + 86400000) % 86400000);
    assert.deepEqual(offsets, offsets.toSorted((a, b) => a - b));
    assert(offsets.at(-1) <= 100000);
    const before = await page.evaluate(() => window.copies.length);
    if (timeoutOnly) {
      assert.equal(offsets.at(-1), 90000);
      await page.evaluate(() => { window.refuseClipboard = true; });
      await copy.click();
      await dialog.getByText('请手动选中日志复制。').waitFor();
      assert.equal(await page.evaluate(() => window.copies.length), before);
      assert(await log.evaluate(el => [el, el.closest('.invite-failure-log'), el.closest('.app-modal-body')]
        .every(node => node.scrollWidth <= node.clientWidth + 1 && node.getBoundingClientRect().right <= innerWidth + 1)));
      const selected = await log.evaluate(el => {
        const selection = getSelection();
        selection.selectAllChildren(el);
        const text = selection.toString();
        selection.removeAllRanges();
        return text;
      });
      assert.match(selected, /双向通信/);
      await page.evaluate(() => { window.refuseClipboard = false; });
    }
    await copy.click();
    await dialog.getByText('已复制', { exact: true }).waitFor();
    const copies = await page.evaluate(start => window.copies.splice(start), before);
    assert.equal(copies.length, 1);
    for (const text of [await failure.innerText(), copies[0]]) {
      assert.deepEqual(timestamps(text), times);
      for (const pattern of [/用时/, /建议/, ...expected]) assert.match(text, pattern);
      for (const secret of ['synccat://', '0007', '9999', details.sourceDeviceId, details.sourceName, 'C:\\同步目录', '资料/收件箱', '/vol1/1000/Sync', 'NAS error']) {
        assert(!text.includes(secret), '邀请失败日志包含敏感信息');
      }
    }
    await hide.click();
    await failure.waitFor({ state: 'hidden' });
    assert.equal(await show.getAttribute('aria-expanded'), 'false');
    await show.click(); // The next edit or explicit retry must clear the expanded log.
    await failure.waitFor();
    assert.equal(requests.length, count, '展开、复制或收起日志不应重新提交邀请');
  };
  const invalidCodes = async action => {
    for (const invalid of ['', '007', '00076', 'a0*7', '１２３４']) {
      await field('识别码').fill(invalid);
      assert(await disabled(action));
    }
  };
  await page.goto(origin + (web ? '/web.html#join=sample' : '/index.html'));
  await field('识别码').waitFor();
  assert.equal(await field('邀请链接').inputValue(), issued.link);
  assert(await disabled('核验邀请'));
  assert.equal(await selection(field('邀请链接')), 'text');
  assert.equal(await selection(field('识别码')), 'text');
  assert.equal(await selection(dialog.getByText('检查格式', { exact: true })), 'none');
  assert.equal(await selection(dialog.getByRole('button', { name: '取消', exact: true })), 'none');
  assert.equal(requests.length, 0);
  if (timeoutOnly) {
    // Keep virtual time out of the later expiry and sync freshness checks.
    const progress = async (step, seconds) => {
      const bar = dialog.getByRole('progressbar', { name: '邀请核验进度', exact: true });
      await bar.and(page.locator(`[aria-valuenow="${step}"]`)).waitFor();
      assert.equal(await bar.getAttribute('aria-valuemax'), '3');
      assert((await dialog.getByRole('status').innerText()).trim());
      const text = await dialog.innerText();
      assert.doesNotMatch(text, /请向发送方单独获取|正在联系发送方，请保持双方在线/);
      assert.match(text, new RegExp(`${step ? '剩余' : '最长'}\\s*${seconds}\\s*秒`));
      assert(await dialog.evaluate(el => el.getBoundingClientRect().left >= 0 && el.getBoundingClientRect().right <= innerWidth &&
        [el, ...el.querySelectorAll('.app-modal-body, footer, [role="progressbar"]')].every(node => node.scrollWidth <= node.clientWidth + 1)));
    };
    await field('识别码').fill('0007');
    await progress(0, 90);
    await field('邀请链接').fill(second);
    assert.equal(await field('识别码').inputValue(), '');
    assert(await disabled('核验邀请'));
    await field('邀请链接').fill(issued.link);
    await field('识别码').fill('0007');
    await page.clock.pauseAt(new Date(Date.now() + 1000));
    await click('核验邀请');
    await progress(2, 90);
    // The first IPC/HTTP response runs on a real clock. Allow it to arrive
    // before requiring a poll on the page's virtual 750 ms timer.
    let elapsed = 0;
    do {
      await page.clock.runFor(1000);
      elapsed++;
    } while (!requests.some(request => request.action === 'poll') && elapsed < 5);
    await progress(3, 90 - elapsed);
    await page.clock.runFor((89 - elapsed) * 1000);
    await progress(3, 1);
    await page.clock.runFor(1000);
    await dialog.getByText(/核验超时/).waitFor();
    await Promise.race([cancelling.promise, page.waitForTimeout(2000)]);
    assert.equal(await field('邀请链接').inputValue(), issued.link);
    assert.equal(await field('识别码').inputValue(), '0007');
    assert(!await disabled('核验邀请'));
    const polls = requests.filter(item => item.action === 'poll');
    assert(polls.length && polls.every(item => item.pendingId === 'timeout'));
    await page.clock.runFor(3000);
    assert.equal(requests.filter(item => item.action === 'poll').length, polls.length);
    assert.deepEqual(requests.filter(item => item.action !== 'poll'), [
      { action: 'inspect', link: issued.link, password: '0007' }, { action: 'cancel_inspect', pendingId: 'timeout' },
    ]);
    await checkFailure(/核验邀请/, /双向通信/);
    await click('核验邀请');
    await dialog.getByText('办公室电脑').waitFor();
    await failureCleared();
    assert.equal(inspections, 2);
    assert.equal(joinAttempts, 0);
    assert.equal(await dialog.getByRole('progressbar').count(), 0);
    assert.deepEqual(errors, []);
    await page.close();
    return;
  }
  await click('取消');
  const buttonShare = () => page.getByRole('button', { name: '分享', exact: true }).isVisible();
  await click('同步空间');
  for (const [text, kind] of [['快扫', 'focus_scan'], ['取消关注', 'focus_remove']]) {
    await click(text);
    if (web) {
      await field('管理员密码').fill('fixture');
      await click('确认');
      await dialog.waitFor({ state: 'hidden' });
    }
    if (kind === 'focus_remove') await page.locator('.sp-focus').waitFor({ state: 'hidden' });
    assert.deepEqual(focus.at(-1), { kind, space: 'Old', path: '笔记' });
  }
  if (await buttonShare()) await click('分享');
  await click('邀请链接');
  assert.equal(requests.length, 0);
  assert.deepEqual(await field('邀请方式').locator('option').allTextContents(),
    ['本地网络', 'Syncthing', 'Tailscale', ...(web ? ['已配置的 HTTPS 入口'] : [])]);
  assert.match(await dialog.innerText(), /2 小时内有效/);
  await invalidCodes('生成并复制');
  await field('邀请方式').selectOption('lan');
  await field('同步模式').selectOption('receiveonly');
  await field('识别码').fill('0007');
  await click('生成并复制');
  await dialog.locator('time').waitFor();
  // A completed submit may leave no focused control in the dialog.
  await page.evaluate(() => document.activeElement?.blur());
  await page.setViewportSize({ width: 1000, height: 700 });
  await page.locator('.spaces-view[data-compact="true"]').waitFor();
  assert.equal(await dialog.locator('time').getAttribute('datetime'), issued.expiresAt);
  assert.match(await dialog.innerText(), /接收端仅接收/);
  assert.match(await dialog.innerText(), /另行告知/);
  assert(!((await dialog.innerText()).includes('0007')));
  await click('再次复制');
  await page.setViewportSize({ width: 1280, height: 720 });
  await page.locator('.spaces-view[data-compact="false"]').waitFor();
  assert.deepEqual(requests, [{ action: 'create', folderId: 'Old', mode: 'receiveonly', channel: 'lan', password: '0007' }]);
  assert.deepEqual(await page.evaluate(() => window.copies), [issued.link, issued.link]);
  assert.equal(await dialog.locator('time').getAttribute('datetime'), issued.expiresAt);
  await click('撤销未使用链接');
  await click('取消');
  assert.equal(requests.length, 1);
  for (const channel of ['syncthing', 'tailscale', ...(web ? ['https'] : [])]) {
    await click('新建链接');
    assert.equal(await field('识别码').inputValue(), '');
    await field('邀请方式').selectOption(channel);
    await field('识别码').fill('0007');
    await field('接收方 Docker 管理地址').fill('https://receiver.invalid');
    await page.evaluate(() => { window.refuseClipboard = true; });
    await click('生成并复制');
    await field('已生成的链接').waitFor();
    assert.equal((await dialog.innerText()).includes('更改全局发现、同步中继设置'), channel === 'syncthing');
    assert.equal(await field('已生成的链接').inputValue(), 'https://receiver.invalid/#join=' + channel);
    await page.evaluate(() => { window.refuseClipboard = false; });
    await click('再次复制');
    await dialog.getByText(/已复制邀请链接/).waitFor();
    assert.equal(await page.evaluate(() => window.copies.at(-1)), 'https://receiver.invalid/#join=' + channel);
    assert.equal(requests.at(-1).channel, channel);
  }
  assert(requests.every(request => request.action === 'create'));
  if (web) {
    await page.setViewportSize({ width: 320, height: 568 });
    assert(await dialog.locator('footer').evaluate(el => el.scrollWidth <= el.clientWidth));
    await page.setViewportSize({ width: 1280, height: 720 });
  }
  await click('撤销未使用链接');
  await click('确认撤销');
  await field('识别码').waitFor();
  assert.deepEqual(requests.at(-1), { action: 'revoke', folderId: 'Old' });
  await click('关闭弹窗');

  const filter = page.getByLabel('搜索空间名称或路径');
  await filter.fill('Old');
  await click('通过链接加入');
  await field('邀请链接').fill(issued.link);
  await invalidCodes('核验邀请');
  assert.equal(requests.at(-1).action, 'revoke');
  await field('识别码').fill('9999');
  await click('核验邀请');
  await dialog.getByText('邀请识别码不正确。', { exact: false }).waitFor();
  assert.equal(await field('识别码').inputValue(), '');
  assert.equal(await dialog.locator('time').count(), 0);
  await checkFailure(/核验邀请/, /识别码不正确/);
  await field('识别码').fill('1');
  await failureCleared();
  assert.deepEqual(requests.filter(item => item.action === 'inspect'), [{ action: 'inspect', link: issued.link, password: '9999' }]);
  const inspect = async link => {
    await field('邀请链接').fill(link);
    await field('识别码').fill('0007');
    await click('核验邀请');
  };
  await inspect('synccat://join/refused');
  await checkFailure(/本地网络/, /联系发送方/, /拒绝/);
  await inspect('synccat://join/slow');
  await dialog.getByRole('alert').filter({ hasText: '核验超时' }).waitFor();
  assert.equal(await field('识别码').inputValue(), '0007');
  await checkFailure(/本地网络/, /时限/);
  await field('邀请链接').fill('');
  assert.equal(await field('识别码').inputValue(), '');
  await failureCleared();
  await inspect('synccat://join/pending');
  await dialog.getByRole('status').waitFor();
  await Promise.race([cancelling.promise, page.waitForTimeout(3000)]);
  await click('取消');
  await click('通过链接加入');
  await inspect('synccat://join/expired');
  await dialog.locator('time').waitFor();
  if (web) await field('服务器目录名').fill('expired');
  await dialog.getByText(/邀请已到期/).waitFor();
  assert(await disabled('确认加入'));
  const warning = dialog.getByText(/本机已关闭全局发现/);
  assert.equal(await warning.count(), 0);
  assert.deepEqual(requests.filter(request => request.pendingId === 'cancel'),
    [{ action: 'poll', pendingId: 'cancel' }, { action: 'cancel_inspect', pendingId: 'cancel' }]);
  const reads = networkReads;
  discovery = 'off';
  await click('更换链接');
  await inspect('synccat://join/lan');
  await dialog.getByText('办公室电脑').waitFor();
  assert.equal(networkReads, reads);
  assert.equal(await warning.count(), 0);
  await click('更换链接');
  await inspect(issued.link);
  await dialog.getByText('办公室电脑').waitFor();
  await warning.waitFor();
  assert.match(await warning.innerText(), web ? /管理策略 → 收发限速与固定地址/ : /请与发送方核对全局发现设置/);
  assert.equal(networkReads, reads + 1);
  assert.match(await dialog.innerText(), /核验时在线/);
  assert.match(await dialog.innerText(), /接收端仅接收/);
  assert.equal(await field('邀请方式').count(), 0);
  assert(await disabled('确认加入'));
  if (web) {
    for (const invalid of ['../escape', '/root', 'a\\b', 'space ', '.hidden']) {
      await field('服务器目录名').fill(invalid);
      assert(await disabled('确认加入'));
    }
    const longName = 'long'.repeat(29);
    await field('服务器目录名').fill(longName);
    await page.setViewportSize({ width: 320, height: 568 });
    const preview = dialog.locator('.storage-preview');
    assert((await preview.innerText()).includes('/spaces/' + longName));
    assert(await preview.evaluate(el => el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight));
    assert(await dialog.locator('footer').evaluate(el => el.scrollWidth <= el.clientWidth));
    await field('服务器目录名').press('Enter');
    assert.equal(joinAttempts, 0);
    await page.setViewportSize({ width: 1280, height: 720 });
  } else {
    await click('选择目录');
    await dialog.getByText('C:\\同步目录').waitFor();
  }
  await click('更换链接');
  discovery = null; // A failed settings query must not prevent a verified join.
  assert.equal(await field('识别码').inputValue(), '');
  assert.equal(await field('邀请链接').inputValue(), '');
  await inspect(second);
  await dialog.getByText('办公室电脑').waitFor();
  await dialog.getByText(details.sourceDeviceId).waitFor();
  assert.match(await dialog.innerText(), /Syncthing/);
  assert(await disabled('确认加入'));
  assert.equal(inspections, 2);
  if (web) {
    assert.equal(await field('服务器目录名').inputValue(), '');
    failNASRead = true;
    await field('存储位置').selectOption('nas');
    await checkFailure(/读取 NAS 目录/, /读取权限/);
    await dialog.getByRole('button', { name: '刷新', exact: true }).click();
    await failureCleared();
    await click('＋ 新建文件夹');
    await field('新文件夹名称').fill('资料');
    await click('创建');
    await checkFailure(/新建 NAS 文件夹/, /该名称已存在/);
    await field('新文件夹名称').fill('另一个目录');
    await failureCleared();
    await click('取消新建');
    await chooseNAS();
    await click('更改目录');
    assert(await disabled('确认加入'));
    await click('选择此目录');
  } else {
    assert.deepEqual(released, [1]);
    await click('选择目录');
    const preview = dialog.locator('.link-folder code');
    await preview.waitFor();
    assert.equal(await preview.textContent(), longDirectory);
    assert(await preview.evaluate(el => el.clientHeight > 25 && el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight));
    await click('重新选择'); // native cancellation keeps the prior selection
    await dialog.getByRole('button', { name: '重新选择', disabled: false }).waitFor();
    assert.equal(await preview.textContent(), longDirectory);
    await click('重新选择');
    await dialog.getByText('C:\\同步目录').waitFor();
    assert.deepEqual(picks, [issued.link, second, second, second]);
    assert.deepEqual(released, [1, 2]);
  }
  assert.equal(requests.filter(item => item.action === 'join').length, 0);
  assert.equal(networkReads, reads + 2);
  assert.equal(await warning.count(), 0);
  await click('确认加入');
  await dialog.getByText(/暂时无法连接发送方/).waitFor();
  await dialog.getByText(web ? '/vol1/1000/Sync/资料/收件箱' : 'C:\\同步目录').waitFor();
  assert.match(await dialog.innerText(), /接收端仅接收/);
  assert.match(await dialog.innerText(), /在线状态待核实/);
  assert.equal(joinAttempts, 1);
  await checkFailure(/确认加入|加入空间/, /暂时无法连接发送方/);
  await click('确认加入');
  await failureCleared();
  await page.getByText('已加入，正在读取空间').waitFor();
  const joinRequest = { action: 'join', link: second, password: '0007',
    ...(web ? { storage: 'nas', directory: '资料/收件箱' } : { selectionId: 4 }) };
  assert.deepEqual(requests.filter(item => item.action === 'join'), [joinRequest, joinRequest]);
  assert.deepEqual(requests.filter(item => item.action === 'poll'),
    ['cancel', 'inspect', 'inspect', 'offline', 'join'].map(pendingId => ({ action: 'poll', pendingId })));
  if (!web) assert.deepEqual(released, [1, 2, 4]);
  assert.equal(await filter.inputValue(), '');
  assert.equal(await page.locator('.sp-entry[aria-current="true"]').count(), 0);
  snapshot.spaces.push(space('New'));
  await click('刷新空间列表');
  await page.locator('.sp-entry[aria-current="true"]').filter({ hasText: 'New' }).waitFor();

  const observedAt = new Date().toISOString();
  const current = snapshot.spaces[1];
  const poll = () => page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  const visible = text => dialog.getByText(text, { exact: true }).waitFor();
  Object.assign(snapshot, { observedAt, activityAvailable: true,
    devices: ['A', 'B', 'C'].map(id => ({ id, name: 'Office-' + id, connected: id !== 'B', tailnetOnline: true })),
    invitations: [{ folderId: 'other', label: 'Other', deviceId: 'A' }],
  });
  current.peers = ['A', 'B'].map(deviceId => ({ deviceId, state: 'valid', observedAt, completion: 100, needItems: 0, needDeletes: 0 }));
  await click('刷新空间列表');
  await click('拒绝');
  await dialog.getByText(/持续忽略/).waitFor();
  await click('取消');
  assert.deepEqual(changes, []);
  await click('拒绝');
  await click('拒绝分享');
  await dialog.waitFor({ state: 'hidden' });
  assert.deepEqual(changes.pop(), { action: 'reject_space', id: 'other', deviceId: 'A' });
  if (await buttonShare()) await click('分享');
  await click('邀请设备');
  await field('已配对设备').selectOption('C');
  await click('发出邀请');
  await dialog.waitFor({ state: 'hidden' });
  assert.deepEqual(changes.pop(), { action: 'share_space', id: 'New', deviceId: 'C' });
  await click('撤回邀请');
  current.peers[2].state = 'valid';
  await poll();
  await dialog.getByText(/分享状态已变化/).waitFor();
  assert(await dialog.getByRole('button', { name: '撤回邀请' }).isDisabled());
  current.peers[2].state = 'notSharing';
  await poll();
  await page.locator('.share-table').getByText('等待接受').waitFor();
  assert(await dialog.getByRole('button', { name: '撤回邀请' }).isDisabled());
  await click('取消');
  current.peers[2].state = 'valid';

  await click('同步检测');
  await visible('对端索引已追平');
  await field('文件相对路径').fill('笔记/计划.md');
  await click('核验单个文件');
  await dialog.getByText('仅有临时块').waitFor();
  await click('关闭');
  await field('目标设备').selectOption('B');
  await visible('证据不足');
  current.peers.splice(1, 1);
  await poll();
  await visible('目标设备已不在此空间的分享列表中。');
  await field('目标设备').selectOption('A');
  await visible('对端索引已追平');
  await click('扫描并复检');
  await visible('仍在等待');
  assert.deepEqual(changes.pop(), { action: 'scan', id: 'New' });
  conflicts.items.push({ space: current.id, id: 1, path: 'example.txt', at: Date.now() });
  current.state = 'idle';
  await poll();
  await visible('查看冲突（1）');
  await visible('仍在等待');
  conflicts.items = [];
  conflicts.partial = true;
  await click('重新检测');
  await visible('证据不足');
  conflicts.partial = false;
  await click('重新检测');
  await visible('对端索引已追平');
  await click('关闭弹窗');
  snapshot.spaces[0].paused = true;
  await click('刷新空间列表');
  await click('扫描全部空间');
  await page.locator('.sp-detail .sp-title').getByText('等待扫描').waitFor();
  assert.deepEqual(changes.splice(0), [{ action: 'scan', id: 'New' }]);
  const peerC = page.locator('.share-table li').filter({ hasText: 'Office-C' });
  await peerC.getByRole('button', { name: '停止分享' }).click();
  await dialog.getByText(/保留双方已有文件/).waitFor();
  await dialog.getByRole('button', { name: '停止分享' }).click();
  await peerC.waitFor({ state: 'hidden' });
  assert.deepEqual(changes.pop(), { action: 'stop_sharing', id: 'New', deviceId: 'C' });
  assert.deepEqual(current.peers.map(peer => peer.deviceId), ['A']);
  await page.locator('.share-name').getByRole('button', { name: 'Office-A' }).click();
  await dialog.locator('.peer-spaces').getByRole('button', { name: 'New' }).click();
  await page.locator('.sp-entry[aria-current="true"]').filter({ hasText: 'New' }).waitFor();
  snapshot.invitations = [{ folderId: 'inbox', label: 'Inbox', deviceId: 'A' }];
  await click('刷新空间列表');
  await click('接受');
  if (web) await chooseNAS();
  await click(web ? '接受分享' : '选择文件夹');
  await page.locator('.sp-entry[aria-current="true"]').filter({ hasText: 'inbox' }).waitFor();
  assert.deepEqual(changes, [{ action: 'accept_space', id: 'inbox', deviceId: 'A', mode: 'sendreceive',
    ...(web ? { storage: 'nas', directory: '资料/收件箱' } : {}) }]);

  snapshot.spaces.push(...Array.from({ length: 20 }, (_, i) => space('long-name-'.repeat(6) + i)));
  snapshot.invitations = ['first', 'second', 'third'].map(folderId => ({ folderId, label: folderId, deviceId: 'A' }));
  await click('刷新空间列表');
  const last = page.locator('.sp-entry').filter({ hasText: snapshot.spaces.at(-1).label });
  await last.click();
  await page.locator('.sp-entry[aria-current="true"]').filter({ hasText: snapshot.spaces.at(-1).label }).waitFor();
  const invitation = page.locator('.space-invitations');
  await invitation.waitFor();
  const box = await last.boundingBox();
  assert(box.y + box.height <= (await invitation.boundingBox()).y + 1);
  for (const [width, height] of web ? [[1000, 700], [390, 844], [640, 360], [320, 568]] : [[1000, 700]]) {
    await page.setViewportSize({ width, height });
    await click('返回目录');
    assert(await last.evaluate(entry => {
      const row = entry.getBoundingClientRect();
      const list = entry.parentElement.getBoundingClientRect();
      return document.activeElement === entry && row.top >= list.top - 1 && row.bottom <= list.bottom + 1 && row.bottom <= innerHeight;
    }));
    assert.equal(await invitation.count(), 0);
    await page.getByRole('button', { name: /待接收分享/ }).click();
    await dialog.getByRole('button', { name: '接受', exact: true }).first().click();
    await click('取消');
    await dialog.getByText('third', { exact: false }).waitFor();
    await click('关闭');
    await last.click();
    if (await buttonShare()) {
      await click('分享');
      await page.keyboard.press('Escape');
      assert.equal(await page.getByRole('button', { name: '邀请链接', exact: true }).count(), 0);
    } else {
      await page.getByRole('button', { name: '邀请链接', exact: true }).waitFor();
    }
    assert(await page.locator('.sp-detail').evaluate(el => el.scrollWidth <= el.clientWidth));
  }
  assert.equal(changes.length, 1);
  assert.deepEqual(errors, []);
  await page.close();
}

try {
  await exercise(true, true);
  await exercise(false, true);
  await exercise(true);
  await exercise(false);
  console.log('Web and desktop invitations, sharing and sync checks passed.');
} finally {
  await browser.close();
}
