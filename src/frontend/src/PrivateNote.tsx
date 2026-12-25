import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { NoteEditor } from './NoteEditor';
import { desktop } from './runtime';
import { useDrafts } from './FileDrafts';


type Props = { space: string; label: string; report: (message: string) => void };
type Result = { expiresAt?: number; exists: boolean; readOnly: boolean; revision: string; text?: string; token?: string; wait?: number; wrong?: number };
type Mode = 'status' | 'unlock' | 'create' | 'edit' | 'change' | 'clear';
const idle = 300_000;

// Order the last write on navigation before any subsequent status/read.
let queue = Promise.resolve();
function enqueue<T>(work: () => Promise<T>) {
  const result = queue.then(work);
  queue = result.then(() => {}, () => {});
  return result;
}

// Only the mounted desktop editor can delay a navigation. No draft leaves it.
let beforeLeave: ((next: () => void) => void) | undefined;
export function leaveNote(next: () => void) {
  if (beforeLeave) beforeLeave(next);
  else next();
}

export function PrivateNote({ space, label, report, dismiss }: Props & { dismiss: () => void }) {
  const { setNoteGuard, protected: guarded } = useDrafts();
  const [mode, setMode] = useState<Mode>('status');
  const [readOnly, setReadOnly] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState('');
  const [dirty, setDirty] = useState(false);
  const [until, setUntil] = useState(0);
  const [seconds, setSeconds] = useState(0);
  const data = useRef({ token: '', revision: '', text: '', saved: '', active: true, busy: false, deadline: 0, focused:false });
  const d = data.current;
  const debounce = useRef<number | undefined>(undefined);
  const request = (op: string, fields = {}) => desktop.privateNote<Result>({ op, space, revision: d.revision, token: d.token, ...fields });
  const call = (op:string, fields = {}) => enqueue(() => request(op,fields));
  const blocked = until > Date.now();
  function wait(ms = 0) {
    setSeconds(Math.ceil(ms / 1000));
    setUntil(ms ? Date.now() + ms : 0);
  }
  useEffect(() => {
    if (!until) return;
    const tick = window.setInterval(() => {
      const left = Math.ceil((until - Date.now()) / 1000);
      if (left <= 0) { wait(); setProblem(''); } else setSeconds(left);
    }, 500);
    return () => clearInterval(tick);
  }, [until]);

  function save(): Promise<boolean> {
    window.clearTimeout(debounce.current);
    const text = d.text, token = d.token;
    return enqueue(async () => {
      if (!token || d.token !== token || text === d.saved) return true;
      try {
        const result = await request('save', { text });
        if (result.wait || !result.revision) throw new Error('笔记已锁定，未保存。');
        d.saved = text;
        d.revision = result.revision;
        if (d.active) { setDirty(d.text !== text); setProblem(''); }
        return true;
      } catch(error) {
        if (d.active) setProblem(String(error));
        return false;
      }
    });
  }
  function release() {
    if (d.token) void call('lock',{token:d.token}).catch(() => {});
    d.text = d.saved = d.token = '';
    d.deadline = 0;
    d.focused = false;
  }
  function expire() {
    if (!d.active || !d.token) return;
    if (d.text !== d.saved) report('笔记已锁定，最后的修改未能保存。');
    release(); setMode('status'); setDirty(false); setProblem('');
    void call('status').then(result => {
      if (!d.active) return;
      d.revision = result.revision;
      setReadOnly(result.readOnly); wait(result.wait);
      setMode(result.exists ? 'unlock' : 'create');
    }).catch(error => { if (d.active) setProblem(String(error)); });
  }
  function focus(value:boolean) {
    if (!d.active || !d.token) return;
    if (d.deadline && Date.now() >= d.deadline) { expire(); return; }
    if (d.focused === value) return;
    d.focused = value;
    if (!value) d.deadline ||= Date.now() + idle;
    const token = d.token;
    if (!value && d.text !== d.saved) void save();
    void call(value ? 'focus' : 'blur',{token}).then(result => {
      if (!d.active || token !== d.token || value !== d.focused) return;
      if (value) d.deadline = 0;
      else if (result.expiresAt) d.deadline = Math.min(d.deadline, result.expiresAt);
    }).catch(error => {
      if (!d.active || token !== d.token) return;
      if (d.text === d.saved) expire();
      else {
        d.focused = false;
        d.deadline ||= Date.now() + idle;
        setProblem(String(error) + ' 未保存，请先复制修改。');
      }
    });
  }
  useLayoutEffect(() => {
    let active = true;
    d.active = true;
    beforeLeave = next => {
      if (d.busy) return;
      if (d.text === d.saved) { next(); return; }
      d.busy = true; setBusy(true);
      void save().then(ok => {
        if (!active) return;
        d.busy = false; setBusy(false);
        if (ok || window.confirm('保存失败。离开将丢弃本次修改。确定放弃吗？取消后可复制正文。')) {
          if (!ok) d.text = d.saved;
          next();
        }
      });
    };
    setNoteGuard(async () => {
      if (d.busy) return false;
      d.busy = true; setBusy(true);
      if (!await save() && !window.confirm('笔记保存失败。仍要丢弃未保存的修改并关闭吗？')) {
        d.busy = false; setBusy(false); return false;
      }
      release(); dismiss(); return true;
    });
    void call('status').then(result => {
      if (!active) return;
      d.revision = result.revision;
      setReadOnly(result.readOnly);
      wait(result.wait);
      if (result.token) {
        d.token = result.token;
        d.text = d.saved = result.text ?? '';
        d.deadline = result.expiresAt || Date.now() + idle;
        setMode('edit');
      } else setMode(result.exists ? 'unlock' : 'create');
    }).catch(error => { if (active) setProblem(String(error)); });
    const check = () => { if (d.deadline && Date.now() >= d.deadline) expire(); };
    const tick = window.setInterval(check, 500);
    const background = () => focus(false);
    const foreground = () => {
      check();
      if (!document.hidden && document.activeElement?.getAttribute('aria-label') === '笔记正文') focus(true);
    };
    const visibility = () => document.hidden ? background() : foreground();
    document.addEventListener('visibilitychange', visibility);
    window.addEventListener('blur', background);
    window.addEventListener('focus', foreground);
    return () => {
      beforeLeave = undefined;
      active = d.active = false;
      window.clearInterval(tick); window.clearTimeout(debounce.current);
      document.removeEventListener('visibilitychange', visibility);
      window.removeEventListener('blur', background);
      window.removeEventListener('focus', foreground);
      setNoteGuard();
      if (d.token) {
        void call('blur',{token:d.token}).catch(() => {});
        void save().then(ok => {
          if (!ok) report('笔记已关闭，最后的修改未能保存。');
          d.text = d.saved = d.token = '';
        });
      }
    };
  }, [space, setNoteGuard]);

  async function submit(form: HTMLFormElement) {
    if (d.busy || mode === 'status' || mode !== 'clear' && blocked) return;
    if (mode === 'edit') { await save(); return; }
    const fields = new FormData(form);
    const password = String(fields.get('password') ?? '');
    const newPassword = String(fields.get('newPassword') ?? '');
    if ((mode === 'create' || mode === 'change') && fields.get('repeat') !== (mode === 'create' ? password : newPassword)) {
      setProblem('两次输入的密码不一致。'); return;
    }
    if (mode === 'clear' && fields.get('confirm') !== label) { setProblem('请输入完整的空间名称。'); return; }
    d.busy = true; setBusy(true); setProblem('');
    try {
      const result = await call(mode, { password, newPassword, confirm: mode === 'clear' ? space : '' });
      if (!d.active) {
        if (result.token) void call('lock', { token: result.token }).catch(() => {});
        return;
      }
      if (mode === 'clear') { release(); dismiss(); return; }
      form.reset();
      if (result.wrong || result.wait) {
        if (result.wait && d.token) {
          release();
          setMode('unlock');
        }
        wait(result.wait);
        setProblem(result.wait ? '' : '密码错误或笔记已损坏。5 分钟内已失败 ' + result.wrong + ' 次。');
        return;
      }
      if (!result.token) throw new Error('未能解锁笔记。');
      d.token = result.token; d.revision = result.revision;
      d.text = d.saved = result.text ?? '';
      d.deadline = Date.now() + idle; d.focused = false;
      setMode('edit'); setDirty(false);
    } catch (error) { setProblem(String(error)); }
    finally { d.busy = false; setBusy(false); }
  }

  const action = { create: '创建笔记', unlock: '解锁', change: '确认修改', edit: '保存', clear: '确认清除', status: '' }[mode];
  const empty = mode === 'create' && readOnly;
  const passwordInput = (name: string, caption: string) => <label className="app-modal-field">{caption}
    <input type="password" name={name} required minLength={6} autoComplete="new-password" spellCheck={false} /></label>;
  const lockIcon = <svg width="16" height="16" viewBox="0 0 20 20" fill="none" stroke="currentColor" aria-hidden="true">
    <rect x="4" y="8" width="12" height="10" rx="2"/><path d="M7 8V5a3 3 0 0 1 6 0v3M10 12v2"/>
  </svg>;
  return <section className="private-pane" aria-label="加密笔记">
    <header>
      {lockIcon}<strong>加密笔记</strong><small title={label}>{label}</small>
      {mode === 'edit' && !readOnly && <button type="button" className="text-btn" disabled={dirty || busy}
        onClick={() => setMode('change')}>修改密码</button>}
    </header>
    {problem && <div role="alert" className="app-modal-problem">{problem}</div>}
    {mode === 'edit' ? <NoteEditor initialText={d.text} readOnly={readOnly || busy || !guarded}
      onFocus={() => focus(true)} onBlur={() => focus(false)} onSave={() => void save()}
      onChange={text => {
        if (!d.token || d.busy || readOnly) return;
        d.text = text; setDirty(text !== d.saved);
        if (new TextEncoder().encode(text).length > 256 * 1024) setProblem('笔记上限为 256 KiB，请缩短后保存。');
        window.clearTimeout(debounce.current);
        debounce.current = window.setTimeout(() => void save(), 650);
      }} /> :
      <form id="private-note-form" key={mode} className="note-body" autoComplete="off" onSubmit={e => { e.preventDefault(); void submit(e.currentTarget); }}>
        {mode === 'unlock' && <div className="note-unlock">{lockIcon}</div>}
        <h3>{{create:'创建空间笔记', unlock:'解锁空间笔记', change:'修改笔记密码', clear:'清除此空间的笔记？', status:'正在检查笔记…'}[mode]}</h3>
        {empty ? <p>此空间只接收，尚未收到加密笔记。</p> : mode === 'clear' ? <>
          <p>清除会同步到其他设备。历史版本和冷备可能留有旧密文。无法通过此操作找回密码。</p>
          <label className="app-modal-field">输入空间名称「{label}」确认清除<input required name="confirm" autoComplete="off" /></label>
        </> : mode !== 'status' && <>
          {mode === 'unlock' ? <>
            {passwordInput('password', '笔记密码')}
            <small>5 分钟内输错 5 次，锁定 5 分钟。</small>
          </> : <>
            <small>至少 6 位，允许纯数字。建议使用独立长密码。忘记密码只能清除笔记。</small>
            {mode === 'change' && passwordInput('password', '原密码')}
            <div className="note-password-row">
              {mode === 'change' ? passwordInput('newPassword', '新密码') : passwordInput('password', '设置笔记密码')}
              {passwordInput('repeat', '再次输入密码')}
            </div>
          </>}
        </>}
        {blocked && mode !== 'clear' && <div role="alert" className="app-modal-problem">尝试次数过多，请在 {seconds} 秒后重试。</div>}
      </form>}
    {mode === 'edit' && <div className="note-save-state" data-saved={!dirty && !readOnly} role="status">
      {readOnly ? '只接收 · 只读' : dirty ? '未保存' : '✓  本机已加密保存'}
    </div>}
    <footer>
      {mode === 'unlock' && !readOnly && <button className="text-btn" type="button" disabled={busy}
        onClick={() => { setProblem(''); setMode('clear'); }}>忘记密码，清除笔记</button>}
      {mode === 'clear' || mode === 'change'
        ? <button type="button" className="btn" disabled={busy}
          onClick={() => { setProblem(''); setMode(mode === 'clear' ? 'unlock' : 'edit'); }}>返回</button>
        : <button type="button" className="btn" disabled={busy} onClick={() => leaveNote(dismiss)}>返回目录</button>}
      {mode === 'edit' ? !readOnly && <button type="button" className="btn primary"
        disabled={busy || !guarded} onClick={() => void save()}>保存</button>
        : !empty && mode !== 'status' && <button type="submit" form="private-note-form"
          className={'btn ' + (mode === 'clear' ? 'confirm-danger' : 'primary')}
          disabled={busy || !guarded || mode !== 'clear' && blocked}>{action}</button>}
    </footer>
  </section>;
}
