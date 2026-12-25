import { useLayoutEffect, useRef, useState } from 'react';
import './NoteEditor.css';

type Options = {
  initialText: string;
  readOnly: boolean;
  onChange: (text: string) => void;
  onFocus: () => void;
  onBlur: () => void;
  onSave: () => void;
};
type Revision = [string, number, number];
const formats = [['##', '标题', 'H'], ['*', '加粗', 'B'], ['`', '代码', '</>'], ['-', '无序列表', '☷'], ['--', '分割线', '―']];

function span(style: string, text = '') {
  const node = document.createElement('span');
  node.className = 'pn-' + style;
  node.textContent = text;
  return node;
}

// Plain text remains authoritative. Keep hidden delimiters in text nodes so
// selection offsets and undo never depend on serialized HTML or copied markup.
function decorate(parent: DocumentFragment, line: string) {
  if (/^--\s*$/.test(line)) return parent.append(span('divider', line));
  const prefix = line.match(/^(##\s+|-\s+)/)?.[0] ?? '';
  const body = prefix ? span(prefix.startsWith('#') ? 'heading' : 'item') : parent;
  if (prefix) {
    parent.append(body);
    body.append(span('mark', prefix));
  }
  for (const [i, part] of line.slice(prefix.length).split(/(`[^`]+`|\*[^*]+\*)/g).entries()) {
    if (!(i % 2)) {
      if (part) body.append(part);
      continue;
    }
    const code = part[0] === '`';
    const value = document.createElement(code ? 'code' : 'strong');
    value.textContent = part.slice(1, -1);
    const wrapper = code ? span('code') : body;
    wrapper.append(span('mark', part[0]), value, span('mark', part[0]));
    if (code) {
      const copy = document.createElement('button');
      copy.contentEditable = 'false';
      copy.type = 'button';
      copy.className = 'pn-copy';
      copy.title = '复制代码';
      copy.setAttribute('aria-label', copy.title);
      wrapper.append(copy);
      body.append(wrapper);
    }
  }
}

function attachEditor(area: HTMLDivElement, options: () => Options, notify: (message: string) => void) {
  const undo: Revision[] = [], redo: Revision[] = [];
  const n = { text: options().initialText };
  const changed = () => options().onChange(n.text);
  let from = 0, to = 0;
  function selected() {
    const sel = getSelection()!;
    if (!sel.rangeCount || !area.contains(sel.anchorNode) || !area.contains(sel.focusNode)) return;
    const range = sel.getRangeAt(0);
    const before = document.createRange();
    before.selectNodeContents(area);
    before.setEnd(range.startContainer, range.startOffset);
    from = before.toString().length;
    to = from + range.toString().length;
  }
  function point(offset: number): [Node, number] {
    const walk = document.createTreeWalker(area, NodeFilter.SHOW_TEXT);
    while (walk.nextNode()) {
      const node = walk.currentNode as Text;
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
    const content = document.createDocumentFragment();
    n.text.split('\n').forEach((line, i) => {
      if (i) content.append('\n');
      decorate(content, line);
    });
    if (extra) content.append('\n'.repeat(extra));
    content.append(document.createElement('br'));
    area.replaceChildren(content);
    area.classList.toggle('pn-empty', !n.text && !extra);
    const sel = getSelection()!;
    sel.setBaseAndExtent(...point(from), ...point(to));
  }
  function remember() {
    undo.push([n.text, Math.min(from, n.text.length), Math.min(to, n.text.length)]);
    if (undo.length > 60) undo.shift();
    redo.length = 0;
  }
  function replace(text: string, a = from + text.length, b = a) {
    remember();
    n.text = n.text.slice(0, from).padEnd(from, '\n') + text + n.text.slice(to);
    from = a; to = b;
    draw();
    changed();
    const rect = getSelection()!.getRangeAt(0).getBoundingClientRect();
    const box = area.getBoundingClientRect();
    if (rect.height && rect.bottom > box.bottom - 12) area.scrollTop += rect.bottom - box.bottom + 20;
  }
  function format(style: string) {
    const text = n.text.slice(from, to);
    if (style === '*' || style === '`') {
      const body = text || (style === '*' ? '加粗文字' : '代码');
      replace(style + body + style, from + 1, from + 1 + body.length);
    } else {
      if (from > n.text.length) return replace(style + (style === '--' ? '\n' : ' '));
      const start = n.text.slice(0, from).lastIndexOf('\n') + 1;
      if (style === '--') return replace((from === start ? '' : '\n') + '--\n');
      from = start;
      const end = n.text.indexOf('\n', to);
      to = end < 0 ? n.text.length : end;
      const lines = n.text.slice(from, to).split('\n');
      const prefix = style + ' ';
      const remove = lines.every(line => line.startsWith(prefix));
      replace(lines.map(line => remove ? line.slice(prefix.length) : prefix + line.replace(/^(## |- )/, '')).join('\n'));
    }
  }

  const abort = new AbortController();
  const signal = abort.signal;
  const history = (back: boolean) => {
    if (options().readOnly) return;
    const saved = (back ? undo : redo).pop();
    if (!saved) return;
    (back ? redo : undo).push([n.text, from, to]);
    [n.text, from, to] = saved;
    draw();
    changed();
  };
  area.addEventListener('keydown', e => {
    if (e.isComposing || options().readOnly || !(e.ctrlKey || e.metaKey)) return;
    const key = e.key.toLowerCase();
    if (!['b', 'z', 'y'].includes(key)) return;
    e.preventDefault();
    selected();
    if (key === 'b') format('*');
    else history(key === 'z' && !e.shiftKey);
  }, { signal });

  area.addEventListener('beforeinput', e => {
    if (e.isComposing || !e.cancelable) return;
    if (options().readOnly) return e.preventDefault();
    selected();
    const type = e.inputType;
    if (type.startsWith('history')) {
      e.preventDefault();
      history(type === 'historyUndo');
    } else if (type.startsWith('format')) {
      e.preventDefault();
    } else if (extra && type.startsWith('delete') && from >= n.text.length) {
      e.preventDefault();
      if (from === to && type.endsWith('Backward')) from = Math.max(n.text.length, from - 1);
      to = from;
      draw();
    } else if (type === 'insertParagraph' || type === 'insertLineBreak') {
      e.preventDefault();
      replace('\n');
    } else if (type === 'insertText' && e.data !== null) {
      e.preventDefault();
      replace(e.data);
    }
  }, { signal });
  area.addEventListener('paste', e => {
    e.preventDefault();
    if (options().readOnly) return;
    selected();
    const text = e.clipboardData?.getData('text/plain');
    if (text) replace(text.replace(/\r\n?/g, '\n'));
  }, { signal });
  area.addEventListener('drop', e => e.preventDefault(), { signal });
  function sync() {
    const value = area.textContent ?? '';
    if (value === n.text || options().readOnly) return;
    if (extra && value === n.text + '\n'.repeat(extra)) return;
    remember();
    selected();
    n.text = value;
    draw();
    changed();
  }
  area.addEventListener('input', e => { if (!(e as InputEvent).isComposing) sync(); }, { signal });
  area.addEventListener('compositionend', sync, { signal });
  area.addEventListener('mousedown', e => {
    if ((e.target as Element).closest('.pn-copy')) e.preventDefault();
  }, { signal });
  area.addEventListener('click', async e => {
    const copy = (e.target as Element).closest('.pn-copy');
    if (copy) {
      const code = copy.parentElement?.querySelector('code')?.textContent;
      if (!code) return;
      try {
        await navigator.clipboard.writeText(code);
        if (!signal.aborted) notify('已复制代码');
      } catch { if (!signal.aborted) notify('复制失败'); }
      return;
    }
    if (options().readOnly || e.detail !== 1 || !getSelection()?.isCollapsed) return;
    const end = area.lastElementChild!.getBoundingClientRect();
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
  }, { signal });
  let focused = false;
  function updateFocus() {
    const active = document.activeElement === area && !document.hidden && document.hasFocus();
    if (focused === active) return;
    focused = active;
    area.classList.toggle('pn-focused', active);
    if (active) options().onFocus();
    else options().onBlur();
  }
  for (const type of ['focus', 'blur']) {
    area.addEventListener(type, updateFocus, { signal });
    window.addEventListener(type, updateFocus, { signal });
  }
  document.addEventListener('visibilitychange', updateFocus, { signal });
  area.focus({ preventScroll: true });
  draw();
  updateFocus();
  return {
    dispose() {
      abort.abort();
      area.replaceChildren();
      undo.length = redo.length = 0;
      n.text = '';
    },
    format(style: string) {
      if (options().readOnly) return;
      selected();
      area.focus();
      format(style);
    },
    find(term: string) {
      if (!term) return;
      selected();
      let index = n.text.indexOf(term, to);
      if (index < 0) index = n.text.indexOf(term);
      if (index < 0) return notify('未找到匹配内容');
      area.focus();
      from = index;
      to = index + term.length;
      draw();
      const box = getSelection()!.getRangeAt(0).getBoundingClientRect();
      area.scrollTop += box.top - area.getBoundingClientRect().top - 40;
    },
  };
}

export function NoteEditor(props: Options) {
  const area = useRef<HTMLDivElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const options = useRef(props);
  const editor = useRef<ReturnType<typeof attachEditor> | null>(null);
  const [message, setMessage] = useState('');
  const timeout = useRef<number>(0);
  useLayoutEffect(() => { options.current = props; });
  useLayoutEffect(() => {
    editor.current = attachEditor(area.current!, () => options.current, text => {
      window.clearTimeout(timeout.current);
      setMessage(text);
      timeout.current = window.setTimeout(() => setMessage(''), 2000);
    });
    return () => {
      window.clearTimeout(timeout.current);
      editor.current?.dispose();
      editor.current = null;
    };
  }, []);
  const find = () => editor.current?.find(search.current!.value);
  return <div className="note-writing" onKeyDown={event => {
    if (event.nativeEvent.isComposing) return;
    if (event.ctrlKey || event.metaKey) {
      const key = event.key.toLowerCase();
      if (key !== 'f' && key !== 's') return;
      event.preventDefault();
      event.stopPropagation();
      if (key === 'f') search.current?.select();
      else if (!props.readOnly) props.onSave();
    } else if (event.target === search.current && event.key === 'Enter') {
      event.preventDefault();
      find();
    }
  }}>
    <div className="pn-bar">
      {formats.map(([style, label, icon]) => <button className="pn-format" type="button" title={label + '  ' + style}
        aria-label={label} disabled={props.readOnly} key={style} onMouseDown={e => e.preventDefault()}
        onClick={() => editor.current?.format(style)}>{icon}</button>)}
      <span role="status">{message}</span>
      <input ref={search} type="search" placeholder="查找笔记内容" aria-label="查找笔记内容" spellCheck={false} autoComplete="off" />
      <button type="button" className="text-btn" onClick={find}>下一个</button>
    </div>
    <div className="pn-editor" ref={area} role="textbox" aria-label="笔记正文" aria-multiline="true"
      aria-readonly={props.readOnly} tabIndex={0} contentEditable={!props.readOnly} spellCheck={false} translate="no" />
  </div>;
}
