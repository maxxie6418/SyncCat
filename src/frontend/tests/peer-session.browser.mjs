// From src/frontend, node tests/peer-session.browser.mjs
import assert from 'node:assert/strict';
import { chromium } from 'playwright-core';
import { pathToFileURL } from 'node:url';
const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });
try {
  const page = await browser.newPage();
  page.setDefaultTimeout(5000);
  const url = pathToFileURL('prototypes/peer-session.html').href;
  const issues = [];
  page.on('pageerror', e=>issues.push(e.message));
  page.on('request', request=>{ if (request.url()!==url) issues.push(request.url()); });
  await page.goto(url);
  const field = id=>page.locator('#'+id);
  const click = id=>field(id).click();
  const choose = (id,index)=>field(id).selectOption({index});
  const disabled = async id=>assert(await field(id).isDisabled(),id);
  const status = async pattern=>assert.match(await field('status').innerText(),pattern);
  await disabled('send');
  await choose('peer',1);
  await click('sender');
  await disabled('send');
  await choose('peer',0);
  for (const end of ['reject','revoke','expire','invalidate','accept']) {
    await click('sender');
    await click('send');
    assert(!/工作笔记/.test(await field('right').innerText()));
    await disabled('accept');
    await click('receiver');
    await click('accept');
    await click('pair');
    await choose('folder',1);
    await click('share');
    await disabled('accept');
    await choose('folder',2);
    await click(end);
    await status(/拒绝|撤销|过期|授权已变化|领取成功/);
    assert.equal(await field('accept').count(),0);
    await click('again');
  }
  await click('speed');
  for (const index of [1,2,3,4]) {
    await choose('state',index);
    await click('allowA');
    await disabled('ask');
  }
  await choose('state',0);
  for (const index of [2,3]) {
    await choose('path',index);
    await click('allowA');
    await disabled('ask');
  }
  for (const end of ['deny','cancelA','cancelB','finish']) {
    await choose('path',end==='finish'?1:0);
    await click('allowA');
    await click('ask');
    await disabled('begin');
    await choose('routeB',1);
    await click('allowB');
    await disabled('begin');
    await choose('routeB',0);
    await choose('bsize',1);
    await choose('btime',1);
    if (end==='deny') { await click('deny'); await status(/拒绝/); }
    else {
      await click('allowB');
      await click('begin');
      if (end==='finish') {
        await page.getByText(/以下均为预设示例/).waitFor();
        const text = await field('left').innerText();
        for (const word of ['Tailnet','33,554,432 B','20,971,520 B','8 MiB/s','4 MiB/s']) assert(text.includes(word),word);
      } else { await click(end); await status(/已取消测速/); }
    }
    await click('again');
  }
  for (const width of [390,760,1280]) {
    await page.setViewportSize({width,height:720});
    assert(await page.evaluate(()=>document.body.scrollWidth<=window.innerWidth));
  }
  assert.deepEqual(issues,[]);
  console.log('Offline invitation, authorization, expiry, cancellation and simulated rates passed.');
} finally { await browser.close(); }
