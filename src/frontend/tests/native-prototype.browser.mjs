// Run from src/frontend. All operations use the offline prototype.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';
import { chromium } from 'playwright-core';

const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });
try {
  const page = await browser.newPage({viewport:{width:1440,height:900}});
  page.setDefaultTimeout(5000);
  const issues = [];
  page.on('pageerror', e => issues.push(e.message));
  page.on('requestfailed', req => issues.push(req.url()));
  const url = pathToFileURL('../../wiki/界面原型-main.html').href;
  const nav = name => page.locator('[data-main-view="' + name + '"]').click();
  const click = name => page.getByRole('button',{name,exact:true}).click();
  await page.goto(url);
  assert.equal(await page.locator('#appVersionChip').textContent(), 'v'+readFileSync('../VERSION','utf8').trim());
  for (const [platform,other] of [['pc','HomeLab-Hub'],['web','Office-PC-A']]) {
    if (platform === 'web') await page.locator('[data-platform=web]').click();
    await nav('activity');
    await page.locator('#activity-tab-batches').click();
    await page.getByLabel('批次目标设备').selectOption(other);
    const rows = page.locator('[data-batch-list] tbody tr');
    assert.equal(await rows.count(),3);
    assert.match(await rows.first().innerText(),/15:07:41/);
    assert.match(await rows.last().innerText(),/已追平/);
    await page.locator('#activity-tab-history').click();
    const history = page.locator('#activity-pane-history');
    for (const [type, file, result] of [['变动','参考目录.txt','缺少此前'], ['修改','架构日志.md','仍是旧版本'], ['新增','科学与工程的艺术.pdf','持有当前版本']]) {
      await history.getByRole('button',{name:type,exact:true}).click();
      await history.locator('[data-check$="' + file + '"]').click();
      const detail = await page.locator('dialog').innerText();
      assert.ok(detail.includes(result) && detail.includes('离线，无法核验'));
      assert.ok(detail.includes(type === '新增' ? '15:07:41' : '未找到匹配批次'));
      await page.keyboard.press('Escape');
    }
    await history.getByRole('button',{name:'全部',exact:true}).click();
    await page.locator('[data-check]').first().click();
    assert.ok((await page.locator('dialog').innerText()).includes(other));
    await page.keyboard.press('Escape');
    await page.locator('#activity-tab-queue').click();
    await click('优先下载');
    await click('确认优先');
    await page.getByText('已请求优先',{exact:true}).waitFor();
    await nav('browser');
    if (platform === 'web') {
      assert.equal(await page.locator('[data-br-note]').count(),0);
      continue;
    }
    await click('全局索引');
    await page.locator('dialog [data-branch]:not([data-branch=root])').first().click();
    await click('上一级');
    await page.keyboard.press('Escape');
    await page.locator('[data-check-current]').click();
    await click('重新核验');
    await page.keyboard.press('Escape');
  }
  await page.goto(url+'#note-edit');
  await page.reload();
  await page.locator('.pn-editor').waitFor();
  assert.deepEqual(issues,[]);
  console.log('Prototype version, batches, availability, priority, index and desktop-only note passed.');
} finally { await browser.close(); }
