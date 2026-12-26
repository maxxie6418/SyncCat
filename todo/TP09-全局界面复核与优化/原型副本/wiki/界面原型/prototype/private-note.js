// Interactive mock only. All sample edits disappear on reload.
(() => {
  const ui = window.SyncCatUI;
  const icon = (path, size = 16) => '<svg width="'+size+'" height="'+size+'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">'+path+'</svg>';
  const lock = '<rect x="4.5" y="10" width="15" height="11" rx="2.5"/><path d="M8 10V7a4 4 0 0 1 8 0v3M12 14v3"/>';
  const checkIcon = icon('<circle cx="12" cy="12" r="9"/><path d="m8 12 3 3 5-6"/>', 14);
  const clock = '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>';
  const notes = new Map();
  let initial = location.hash.slice(6);
  const button = '<button type="button" class="pn-trigger" data-br-note aria-pressed="false">'+icon(lock, 15)+'加密笔记</button>';
  let active;
  function detach() {
    active?.dispose();
    active = null;
  }
  function lockAll() {
    for (const n of notes.values()) n.deadline = 0;
    active?.expire();
  }
  document.addEventListener('visibilitychange', () => active?.focusChanged());
  window.addEventListener('blur', () => active?.leave());
  window.addEventListener('focus', () => active?.focusChanged());
  const sample = '## 测试环境\n\n*服务名称*    SyncCat Demo\n*访问密钥*    `DEMO-ONLY-0000-0000`\n\n--\n\n## 使用说明\n\n- 仅用于原型演示\n- 请勿在此输入真实密钥或密码';
  function textEditor(area, n, changed) {
    const undo = [], redo = [];
    let from = 0, to = 0;
    const copyIcon = icon('<rect x="8" y="8" width="12" height="13" rx="2"/><path d="M15 5V3H4v13h2"/>', 14);
    const mark = value => '<span class="pn-mark">'+value+'</span>';
    function decorate(line) {
      if (/^--\s*$/.test(line)) return '<span class="pn-divider">'+ui.esc(line)+'</span>';
      const prefix = line.match(/^(##\s*|-\s+)/)?.[0] || '';
      const heading = prefix.startsWith('#');
      const parts = line.slice(prefix.length).split(/(`[^`]+`|\*[^*]+\*)/g);
      const text = parts.map((part, index) => {
        if (index % 2 === 0) return ui.esc(part);
        const middle = ui.esc(part.slice(1,-1));
        if (part[0] === '*') return mark('*')+'<strong>'+middle+'</strong>'+mark('*');
        return '<span class="pn-code">'+mark('`')+'<code>'+middle+'</code>'+mark('`')+
          '<button type="button" contenteditable="false" class="pn-copy" aria-label="复制代码" title="复制代码">'+copyIcon+'</button></span>';
      }).join('');
      if (!prefix) return text;
      return '<span class="'+(heading?'pn-heading':'pn-item')+'">'+mark(ui.esc(prefix))+text+'</span>';
    }
    function selected() {
      const sel = getSelection();
      if (!sel.rangeCount || !area.contains(sel.anchorNode) || !area.contains(sel.focusNode)) return;
      const range = sel.getRangeAt(0);
      const before = document.createRange();
      before.selectNodeContents(area);
      before.setEnd(range.startContainer,range.startOffset);
      from = before.toString().length;
      to = from + range.toString().length;
    }
    function point(offset) {
      const walk = document.createTreeWalker(area, NodeFilter.SHOW_TEXT);
      while (walk.nextNode()) {
        const node = walk.currentNode;
        if (offset <= node.length) return [node, offset];
        offset -= node.length;
      }
      return [area, area.childNodes.length];
    }
    // The trailing break gives the last visual line a measurable caret even
    // after a final newline. Extra rows exist only in the editor until typing.
    let extra = 0;
    function draw() {
      extra = Math.max(0, to - n.text.length);
      area.innerHTML = n.text.split('\n').map(decorate).join('\n') + '\n'.repeat(extra) + '<br>';
      const sel = getSelection();
      sel.setBaseAndExtent(...point(from), ...point(to));
    }
    function remember() {
      undo.push([n.text,Math.min(from,n.text.length),Math.min(to,n.text.length)]);
      if (undo.length > 60) undo.shift();
      redo.length = 0;
    }
    function replace(text, a=from+text.length, b=a) {
      remember();
      n.text = n.text.slice(0,from).padEnd(from,'\n')+text+n.text.slice(to);
      from=a; to=b; draw(); changed();
      const rect = getSelection().getRangeAt(0).getBoundingClientRect();
      const box = area.getBoundingClientRect();
      if (rect.height && rect.bottom > box.bottom - 12) area.scrollTop += rect.bottom-box.bottom+20;
    }
    function format(style) {
      const text = n.text.slice(from,to);
      if (style === '*' || style === '`') {
        const body = text || (style === '*' ? '加粗文字' : '代码');
        replace(style+body+style,from+1,from+1+body.length);
      } else {
        if (from > n.text.length) return replace(style + (style === '--' ? '\n' : ' '));
        const start = n.text.slice(0,from).lastIndexOf('\n')+1;
        if (style === '--') return replace((from===start?'':'\n')+'--\n');
        from=start;
        const end = n.text.indexOf('\n',to);
        to=end<0?n.text.length:end;
        const lines = n.text.slice(from,to).split('\n');
        const prefix = style+' ';
        const remove = lines.every(line=>line.startsWith(prefix));
        replace(lines.map(line=>remove?line.slice(prefix.length):prefix+line.replace(/^(## |- )/,'')).join('\n'));
      }
    }
    area.onkeydown = e => {
      if (e.isComposing) return;
      selected();
      if (e.ctrlKey || e.metaKey) {
        const key = e.key.toLowerCase();
        if (key==='b') { e.preventDefault(); format('*'); }
        if (key==='z'||key==='y') {
          e.preventDefault();
          const back=key==='z'&&!e.shiftKey;
          const saved=(back?undo:redo).pop();
          if (!saved) return;
          (back?redo:undo).push([n.text,from,to]);
          [n.text,from,to]=saved;
          draw(); changed();
        }
      }
    };
    area.onbeforeinput = e => {
      if (e.isComposing || !e.cancelable) return;
      selected();
      if (extra && e.inputType.startsWith('delete') && from >= n.text.length) {
        e.preventDefault();
        if (from === to && e.inputType.endsWith('Backward')) from = Math.max(n.text.length,from-1);
        to = from;
        draw();
        return;
      }
      if (e.inputType==='insertParagraph'||e.inputType==='insertLineBreak') {
        e.preventDefault(); replace('\n');
      } else if (e.inputType==='insertText' && e.data!=null) {
        e.preventDefault(); replace(e.data);
      }
    };
    area.onpaste = e => {
      e.preventDefault(); selected();
      replace(e.clipboardData.getData('text/plain').replace(/\r\n?/g,'\n'));
    };
    area.ondrop = e => e.preventDefault();
    function sync() {
      if (area.textContent===n.text) return;
      remember(); selected(); n.text=area.textContent; draw(); changed();
    }
    area.oninput = e => { if (!e.isComposing) sync(); };
    area.oncompositionend = sync;
    area.onmousedown = e => { if (e.target.closest('.pn-copy')) e.preventDefault(); };
    area.onclick = e => {
      const copy = e.target.closest('.pn-copy');
      if (copy) return ui.copyRawText(copy.parentElement.querySelector('code').textContent,'已复制代码');
      if (e.detail !== 1 || !getSelection().isCollapsed) return;
      const end = area.lastElementChild.getBoundingClientRect();
      const height = parseFloat(getComputedStyle(area).lineHeight);
      const rows = Math.round((e.clientY - end.top - end.height / 2) / height) + extra;
      if (rows > 0) {
        from = to = n.text.length + rows;
        draw();
      } else if (extra) {
        selected();
        from = to = Math.min(from, n.text.length);
        draw();
      }
    };
    area.focus({preventScroll:true});
    draw();
    return {
      format(style) { area.focus(); selected(); format(style); },
      find(term) {
        selected();
        let index=n.text.indexOf(term,to);
        if(index<0) index=n.text.indexOf(term);
        if(index<0) return ui.pushToast('未找到匹配内容');
        area.focus(); from=index; to=index+term.length; draw();
        const box=getSelection().getRangeAt(0).getBoundingClientRect();
        area.scrollTop+=box.top-area.getBoundingClientRect().top-40;
      }
    };
  }
  function open(space, split) {
    if (active) { active.check(); return; }
    if (!notes.has(space.id)) notes.set(space.id, {
      password: space.id === 'syncCat' && initial !== 'create' ? '123456' : '',
      text: space.id === 'syncCat' && initial !== 'create' ? sample : '',
      failures: [], until: initial === 'locked' ? Date.now() + 300000 : 0
    });
    const n = notes.get(space.id);
    const dialog = document.createElement('section');
    dialog.className = 'pn-dialog';
    dialog.setAttribute('aria-label', '加密笔记');
    dialog.innerHTML = '<form class="preview-dialog-frame"><header><h2></h2><div class="pn-controls"></div></header><div class="preview-dialog-body"></div><footer></footer></form>';
    split.classList.add('pn-open');
    split.querySelector('[data-br-note]').setAttribute('aria-pressed','true');
    split.append(dialog);
    const $ = sel => dialog.querySelector(sel);
    const form = $('form'), body = $('.preview-dialog-body'), foot = $('footer');
    form.autocomplete = 'off';
    $('h2').innerHTML = icon(lock)+'加密笔记<small>'+ui.esc(space.name)+'</small>';
    const field = (label, name, type = 'password') =>
      '<label class="pn-field">'+label+'<input type="'+type+'" name="'+name+'" autocomplete="new-password" spellcheck="false" required></label>';
    const btn = (text, action, cls = 'btn') =>
      '<button class="'+cls+'" type="button" data-pn="'+action+'">'+text+'</button>';
    const submit = (label, danger) => '<button class="btn '+(danger ? 'pn-remove' : 'btn-primary')+'" type="submit">'+label+'</button>';
    const hint = '<small>至少 6 位，可使用数字、字母和符号。忘记密码只能清除笔记。</small>';
    const confirm = field('再次输入密码', 'repeat');
    const demo = '<small class="pn-demo">原型演示 · 刷新后重置，请勿输入真实密钥</small>';
    const title = (name, symbol) => '<div class="pn-title"><span class="pn-symbol">'+icon(symbol, 23)+'</span><h3>'+name+'</h3></div>';
    let mode, idle, saving, tick, editor;
    function expire() {
      n.deadline = 0;
      render(unlockMode());
    }
    function check() {
      clearTimeout(idle);
      if (!['edit','change'].includes(mode) || n.deadline === Infinity) return;
      const left = n.deadline - Date.now();
      if (left <= 0) expire();
      else idle = setTimeout(check, left);
    }
    function leave() {
      $('.pn-editor')?.classList.remove('pn-focused');
      if (n.deadline === Infinity) n.deadline = Date.now()+300000;
      check();
    }
    function focusChanged() {
      const area = $('.pn-editor');
      if (!area || document.hidden || !document.hasFocus() || document.activeElement !== area) return leave();
      if (n.deadline <= Date.now()) return expire();
      clearTimeout(idle);
      n.deadline = Infinity;
      area.classList.add('pn-focused');
    }
    active = { expire, check, leave, focusChanged, dispose() {
      if (n.deadline === Infinity) n.deadline = Date.now()+300000;
      mode = 'disposed';
      clearInterval(tick); clearTimeout(saving); clearTimeout(idle);
      split.classList.remove('pn-open');
      split.querySelector('[data-br-note]').setAttribute('aria-pressed','false');
      dialog.remove();
    }};
    function unlockMode() { return n.until > Date.now() ? 'locked' : n.password ? 'unlock' : 'create'; }
    function render(next, error = '') {
      mode = next;
      clearInterval(tick);
      clearTimeout(saving);
      clearTimeout(idle);
      editor = null;
      const writing = mode === 'edit';
      $('.pn-controls').innerHTML = writing ? btn('修改密码','change','pn-link') : '';
      if (mode === 'change' && n.deadline === Infinity) n.deadline = Date.now()+300000;
      check();
      const forget = btn('忘记密码，清除笔记', 'clear', 'pn-link');
      const cancel = btn('返回目录', 'close');
      body.classList.toggle('pn-writing', writing);
      let content;
      if (writing) {
        const formats = [['##','标题'],['*','加粗'],['`','代码'],['-','无序列表'],['--','分割线']];
        const tools = formats.map(([style,name])=>'<button type="button" class="pn-format" data-format="'+style+'" title="'+name+'  '+style+'" aria-label="'+name+'">'+
          ({'##':'H','*':'<b>B</b>','`':'&lt;/&gt;','-':icon('<path d="M9 6h12M9 12h12M9 18h12M3 6h1M3 12h1M3 18h1"/>'),'--':'―'})[style]+'</button>').join('');
        body.innerHTML = '<div class="pn-line"><div class="pn-formats">'+tools+'</div><div class="pn-tools"><input type="search" placeholder="查找笔记内容" aria-label="查找笔记内容" spellcheck="false">'+btn('下一个','find','pn-link')+'</div></div>'+
          '<div class="pn-editor" role="textbox" aria-label="笔记正文" aria-multiline="true" contenteditable="true" spellcheck="false"></div><div class="pn-line"><span class="pn-status">'+checkIcon+'<span>已加密保存 · 演示</span></span>'+demo+'</div>';
        foot.innerHTML = cancel + submit('保存');
        const area = $('.pn-editor');
        area.onfocus = focusChanged;
        area.onblur = leave;
        editor = textEditor(area,n,() => {
          $('.pn-status span').textContent = '正在保存…';
          clearTimeout(saving);
          saving = setTimeout(saved, 650);
        });
        focusChanged();
        return;
      }
      if (mode === 'unlock') {
        content = title('解锁空间笔记', lock) + field('笔记密码', 'password') +
          '<div class="pn-line"><small>5 分钟内输错 5 次，锁定 5 分钟</small>'+
          (n.password === '123456' ? btn('填入演示密码 123456','fill','pn-link') : '')+'</div>';
        foot.innerHTML = forget+cancel+submit('解锁');
      } else if (mode === 'locked') {
        content = title('尝试次数过多', clock)+'<div class="pn-title"><strong class="pn-time"></strong><small>5 分钟内输错 5 次，请在倒计时结束后再试。</small></div>';
        foot.innerHTML = forget+btn('关闭','close');
      } else if (mode === 'clear') {
        content = '<h3 class="pn-danger">清除此空间的笔记？</h3><small>清除会同步到其他设备，无法找回原密码或正文。历史版本与冷备中可能保留旧密文。</small>'+
          field('输入空间名称「'+ui.esc(space.name)+'」确认', 'space', 'text');
        foot.innerHTML = btn('返回','back')+submit('确认清除',true);
      } else {
        const change = mode === 'change';
        content = '<h3>'+(change ? '修改笔记密码' : '创建空间笔记')+'</h3>'+hint+
          (change ? field('原密码', 'old') : '')+'<div class="pn-row">'+field(change ? '新密码' : '设置笔记密码', 'password')+confirm+'</div>';
        foot.innerHTML = (change ? btn('返回','edit') : cancel)+submit(change ? '确认修改' : '创建笔记');
      }
      body.innerHTML = '<div class="pn-panel">'+content+'<div class="pn-error" role="alert"></div>'+demo+'</div>';
      $('.pn-error').textContent = error;
      if (!dialog.closest('.hidden')) body.querySelector('input')?.focus({ preventScroll: true });
      if (mode === 'locked') {
        function countdown() {
          const s = Math.ceil((n.until - Date.now())/1000);
          if (s <= 0) return render(unlockMode());
          $('.pn-time').textContent = [Math.floor(s/60), s%60].map(x => String(x).padStart(2,'0')).join(':');
        }
        tick = setInterval(countdown, 500);
        countdown();
      }
    }
    function saved() { $('.pn-status span').textContent = '已加密保存 · 演示'; }
    function find() {
      const term = $('.pn-tools input').value;
      if (term) editor.find(term);
    }
    form.onmousedown = e => {
      if (e.target.closest('[data-format]')) e.preventDefault();
    };
    form.onclick = e => {
      const format = e.target.closest('[data-format]');
      if (format) return editor.format(format.dataset.format);
      const action = e.target.closest('[data-pn]')?.dataset.pn;
      if (!action) return;
      if (action === 'close') return detach();
      if (action === 'fill') { $('input').value = '123456'; $('input').focus(); return; }
      if (action === 'find') return find();
      render(action === 'back' ? unlockMode() : action);
    };
    form.onsubmit = e => {
      e.preventDefault();
      if (mode === 'locked') return;
      if (mode === 'edit') { saved(); ui.pushToast('演示笔记已保存至本页'); return; }
      const v = Object.fromEntries(new FormData(form));
      const fail = msg => { $('.pn-error').textContent = msg; };
      if (mode === 'clear') {
        if (v.space !== space.name) return fail('请输入完整的空间名称');
        n.text = n.password = ''; n.failures = []; n.until = 0;
        return render('create');
      }
      if (mode !== 'create' && (mode === 'change' ? v.old : v.password) !== n.password) {
        const now = Date.now();
        n.failures = n.failures.filter(t => now - t < 300000);
        n.failures.push(now);
        if (n.failures.length >= 5) { n.deadline = 0; n.until = now + 300000; return render('locked'); }
        return render(mode, '密码错误，5 分钟内已失败 '+n.failures.length+' 次。');
      }
      if (mode !== 'unlock') {
        if ([...v.password].length < 6 || !v.password.trim()) return fail('请设置至少 6 位的密码');
        if (v.password !== v.repeat) return fail('两次输入的密码不一致');
        n.password = v.password;
      }
      n.failures = [];
      n.deadline = Date.now() + 300000;
      render('edit');
    };
    dialog.onkeydown = e => {
      if (mode !== 'edit') return;
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'f') { e.preventDefault(); $('input').focus(); }
      if (e.key === 'Enter' && e.target.type === 'search') { e.preventDefault(); find(); }
    };
    if (initial === 'edit') n.deadline = Date.now() + 300000;
    render(initial === 'edit' || initial === 'clear' ? initial : n.deadline > Date.now() ? 'edit' : unlockMode());
    initial = '';
  }
  window.notePreview = { button, open, detach, lockAll };
})();
