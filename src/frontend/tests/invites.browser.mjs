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

async function exercise(web) {
  const page = await browser.newPage();
  page.setDefaultTimeout(10000);
  const errors = [], requests = [];
  page.on('pageerror', error => errors.push(error.message));
  const snapshot = { nasStorage: web, nasHostRoot: '/vol1/1000/Sync', engineState: 'ready', deviceId: 'LOCAL', devices: [], invitations: [], spaces: [space('Old')] };
  const changes = [], focus = [];
  let following = true;
  function native(query) {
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
  const issued = { folderId: 'Old', label: 'Old', mode: 'receiveonly', requiresPassword: true,
    link: 'synccat://join/sample', code: 'sample', expiresAt: new Date(Date.now() + 900000).toISOString() };
  function invite(request) {
    requests.push(request);
    if (request.action === 'create') return issued;
    if (request.action === 'revoke') return null;
    if (request.action === 'join') return 'New';
    if (request.password && request.password !== '12345') throw new Error('邀请口令不正确。');
    return { ...issued, folderId: 'New', label: 'New', requiresPassword: request.link === issued.link };
  }
  await page.route('**/*', route => {
    const { origin: host, pathname } = new URL(route.request().url());
    if (host !== origin) return route.abort();
    if (/^\/(web\.html|index\.html|assets\/[\w.-]+)$/.test(pathname)) {
      return route.fulfill({ path: join(web ? webDir : desktopDir, pathname) });
    }
    if (pathname.endsWith('/nas/directories')) {
      const { directory } = route.request().postDataJSON();
      return route.fulfill({ json: { names: !directory ? ['资料'] : directory === '资料' ? ['收件箱'] : [], selectable: !!directory } });
    }
    if (pathname.includes('/native/')) return route.fulfill({ json: native(route.request().postDataJSON()) });
    if (pathname.endsWith('/file/availability')) return route.fulfill({ json: availability() });
    if (pathname.endsWith('/invites')) {
      try { return route.fulfill({ json: invite(route.request().postDataJSON()) }); }
      catch (error) { return route.fulfill({ status: 400, json: { error: error.message } }); }
    }
    if (pathname.endsWith('/workspace')) return route.fulfill({ json: workspace(route.request().postDataJSON()) });
    if (pathname.endsWith('/activity/conflicts')) return route.fulfill({ json: conflicts });
    return route.fulfill({ json: { signedIn: true, items: [] } });
  });
  if (!web) await page.exposeFunction('command', (name, args) => {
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
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: text => window.copies.push(text) } });
    if (web) return;
    window.isTauri = true;
    window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener() {} };
    window.__TAURI_INTERNALS__ = { metadata: { currentWindow: { label: 'main' } }, transformCallback: fn => fn,
      invoke: (name, args) => window.command(name, ['link_invite', 'peer_action', 'accept_space', 'scan', 'native_query'].includes(name) ? args : null) };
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
  await page.goto(origin + (web ? '/web.html' : '/index.html'));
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
  await field('邀请口令').fill('12345');
  await click('生成并复制');
  await dialog.locator('time').waitFor();
  // A completed submit may leave no focused control in the dialog.
  await page.evaluate(() => document.activeElement?.blur());
  await page.setViewportSize({ width: 1000, height: 700 });
  await page.locator('.spaces-view[data-compact="true"]').waitFor();
  assert.equal(await dialog.locator('time').getAttribute('datetime'), issued.expiresAt);
  assert.match(await dialog.innerText(), /接收端仅接收.*已设口令/);
  await click('再次复制');
  await page.setViewportSize({ width: 1280, height: 720 });
  await page.locator('.spaces-view[data-compact="false"]').waitFor();
  assert.deepEqual(requests, [{ action: 'create', folderId: 'Old', mode: 'sendreceive', password: '12345' }]);
  assert.deepEqual(await page.evaluate(() => window.copies), [issued.link, issued.link]);
  await click('撤销未使用链接');
  await click('取消');
  assert.equal(requests.length, 1);
  await click('撤销未使用链接');
  await click('确认撤销');
  await field('邀请口令').waitFor();
  assert.deepEqual(requests.at(-1), { action: 'revoke', folderId: 'Old' });
  await click('关闭弹窗');

  const filter = page.getByLabel('搜索空间名称或路径');
  await filter.fill('Old');
  await click('通过链接加入');
  await field('邀请链接').fill(issued.link);
  await click('查看邀请');
  await field('邀请口令').fill('9999');
  await click('验证口令');
  await dialog.getByText('邀请口令不正确。', { exact: false }).waitFor();
  assert.equal(await field('邀请口令').inputValue(), '');
  await field('邀请口令').fill('12345');
  await click('验证口令');
  if (web) await field('服务器目录名').fill('old-directory');
  await click('更换链接');
  await field('邀请链接').fill('synccat://join/second');
  await click('查看邀请');
  if (web) {
    assert.equal(await field('服务器目录名').inputValue(), '');
    await chooseNAS();
  }
  await click(web ? '确认加入' : '选择文件夹并加入');
  await page.getByText('已加入，正在读取空间').waitFor();
  if (web) {
    assert.equal(requests.at(-1).storage, 'nas');
    assert.equal(requests.at(-1).directory, '资料/收件箱');
  }
  assert.equal(requests.at(-1).password, '');
  assert.equal(requests.at(-1).link, 'synccat://join/second');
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
  await exercise(true);
  await exercise(false);
  console.log('Web and desktop invitations, sharing and sync checks passed.');
} finally {
  await browser.close();
}
