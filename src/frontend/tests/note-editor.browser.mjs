// Run from src/frontend with node tests/note-editor.browser.mjs.
import assert from 'node:assert/strict';
import { build } from 'esbuild';
import { chromium } from 'playwright-core';

const { outputFiles } = await build({
  stdin: {
    contents: `import {createRoot} from 'react-dom/client';
      import {NoteEditor} from './src/NoteEditor';
      Object.defineProperty(navigator, 'clipboard', {value:{writeText: async text => window.copied = text}});
      const root = createRoot(document.getElementById('root'));
      window.values = [];
      window.render = (initialText, readOnly = false) => root.render(<NoteEditor key={initialText} initialText={initialText}
        readOnly={readOnly} onFocus={()=>window.active=true} onBlur={()=>window.active=false}
        onChange={text => window.values.push(text)} onSave={()=>window.saved=true}/>);
      window.render('');
    `,
    loader: 'tsx', resolveDir: process.cwd(),
  },
  jsx: 'automatic', bundle: true, write: false, outdir: 'fixture',
});
const browser = await chromium.launch(process.env.SYNCCAT_TEST_CHROME
  ? { executablePath: process.env.SYNCCAT_TEST_CHROME } : { channel: 'chrome' });
try {
  const page = await browser.newPage({ viewport: { width: 640, height: 560 } });
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  await page.setContent('<style>*{box-sizing:border-box}#root{display:flex;flex-direction:column;height:520px;--brand:blue;--border:gray}</style><div id="root"></div>');
  await page.addStyleTag({ content: outputFiles.find(file => file.path.endsWith('.css')).text });
  await page.addScriptTag({ content: outputFiles.find(file => file.path.endsWith('.js')).text });
  const area = page.getByLabel('笔记正文');
  const key = value => page.keyboard.press(value);
  const last = () => page.evaluate(() => window.values.at(-1));
  await area.waitFor();
  assert.equal(await page.evaluate(() => window.active), true);
  await area.click({ position: { x: 80, y: 130 } });
  assert.equal(await last(), undefined);
  await page.keyboard.insertText('甲');
  assert.equal(await last(), '\n\n\n\n甲');
  await key('Control+z');
  assert.equal(await last(), '');
  await key('Control+y');
  assert.equal(await last(), '\n\n\n\n甲');
  await key('ControlOrMeta+a');
  const text = '## 标题\n*加粗*\n--\n- 测试\n`code-only`\n<img src=x>';
  await page.keyboard.insertText(text);
  assert.equal(await last(), text);
  assert.equal(await area.locator('img').count(), 0);
  for (const selector of ['.pn-heading', 'strong', '.pn-divider', '.pn-item', 'code']) assert.equal(await area.locator(selector).count(), 1);
  await page.getByLabel('复制代码').click();
  assert.equal(await page.evaluate(() => window.copied), 'code-only');
  await key('Control+f');
  assert.equal(await page.evaluate(() => window.active), false);
  await page.keyboard.insertText('测试');
  await key('Enter');
  assert.equal(await page.evaluate(() => window.getSelection().toString()), '测试');
  await key('Control+s');
  assert.equal(await page.evaluate(() => window.saved), true);
  const session = await page.context().newCDPSession(page);
  await session.send('Input.imeSetComposition', { text: 'zhong', selectionStart: 5, selectionEnd: 5 });
  assert.equal(await last(), text);
  await session.send('Input.insertText', { text: '中' });
  assert.equal(await last(), text.replace('测试', '中'));
  await key('ControlOrMeta+a');
  const wrapped = '甲'.repeat(360) + '\n' + '长文\n'.repeat(60) + '末行';
  await area.evaluate((el, text) => {
    const data = new DataTransfer();
    data.setData('text/plain', text.replaceAll('\n', '\r\n'));
    data.setData('text/html', '<img src=x>');
    el.dispatchEvent(new ClipboardEvent('paste', { cancelable: true, bubbles: true, clipboardData: data }));
  }, wrapped);
  assert.equal(await last(), wrapped);
  assert(await area.evaluate(el => el.scrollTop > 0 && el.scrollWidth === el.clientWidth));
  const mac = process.platform === 'darwin';
  await key(mac ? 'Meta+ArrowUp' : 'Control+Home');
  await key(mac ? 'Alt+Shift+ArrowDown' : 'Control+Shift+ArrowDown');
  await key(mac ? 'Alt+Shift+ArrowDown' : 'Control+Shift+ArrowDown');
  const selected = await page.evaluate(() => window.getSelection().toString());
  assert(selected.includes('\n'));
  await page.keyboard.insertText('替换');
  assert.equal(await last(), '替换' + wrapped.slice(selected.length));
  await key('Control+z');
  assert.equal(await last(), wrapped);
  await key('ControlOrMeta+a');
  await key('Backspace');
  assert.equal(await last(), '');
  await page.keyboard.insertText('内容');
  await page.getByLabel('标题').click();
  assert.equal(await last(), '## 内容');
  await key('Control+z');
  assert.equal(await last(), '内容');
  await page.evaluate(() => window.render('只读内容', true));
  await page.getByText('只读内容').waitFor({ timeout: 2000 });
  await page.keyboard.insertText('改写');
  assert.equal(await area.textContent(), '只读内容');
  assert.deepEqual(errors, []);
  console.log('Note editor interaction checks passed.');
} finally {
  await browser.close();
}
