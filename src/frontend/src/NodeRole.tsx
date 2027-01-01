import { useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { desktop } from './runtime';
import { api } from './web/requests';
import { consoleURL, errorMessage } from './web/consoleState';
import { Modal } from './Modal';
import { Card } from './ui';

type Role = {
  role: 'normal' | 'service' | 'blocked';
  spaces: string[];
  links: number;
  clients: number;
  writes: number;
  tunnel: boolean;
  needsAccount?: boolean;
  problem?: string;
  ticket?: string;
};

function requestRole(web: boolean, role: object) {
  return web ? api<Role>(consoleURL('node-role'), role) : desktop.sharing<Role>({ op: 'node-role', role });
}
const changed = 'synccat:node-role';
export function useNodeRole(web: boolean, enabled = true) {
  const [state, setState] = useState<Role>();
  const [error, setError] = useState('');
  useEffect(() => {
    if (!enabled) return;
    let revision = 0;
    const load = () => {
      const id = ++revision;
      void requestRole(web, { op: 'status' }).then(r => {
        if (revision === id) { setState(r); setError(''); }
      }).catch(e => { if (revision === id) { setState(undefined); setError(errorMessage(e)); } });
    };
    load();
    window.addEventListener(changed, load);
    window.addEventListener('focus', load);
    const timer = window.setInterval(() => { if (!document.hidden) load(); }, 30000);
    return () => { revision++; window.clearInterval(timer); window.removeEventListener(changed, load); window.removeEventListener('focus', load); };
  }, [web, enabled]);
  const label = state?.role === 'service' ? '服务节点' : state?.role === 'normal' ? '普通节点' : state?.role === 'blocked' ? '托管已暂停' : '身份未确认';
  return { state, label, error };
}

const reload = () => window.dispatchEvent(new Event(changed));
export function NodeRole({ web }: { web: boolean }) {
  const { state, label, error } = useNodeRole(web);
  const [preview, setPreview] = useState<Role>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState('');
  const service = state?.role === 'service';
  const target = service ? 'normal' : 'service';
  async function prepare() {
    setBusy(true);
    setProblem('');
    try {
      if (state?.role === 'blocked') { await requestRole(web, { op: 'retry' }); reload(); }
      else setPreview(await requestRole(web, { op: 'preview', target }));
    } catch (e) { setProblem(errorMessage(e)); reload(); }
    finally { setBusy(false); }
  }
  return <Card title="节点身份">
    <div className="setting-row">
      <div><strong>{label}</strong><small>{service ? '可为已加入的空间提供文件分享和 AI 协作。' : '可参与文件同步，也可使用其他节点提供的共享服务。'}</small></div>
      <button className="btn" type="button" disabled={busy || (!state && !error)} onClick={state ? prepare : reload}>
        {!state ? '重新读取' : state.role === 'blocked' ? '重试关闭' : service ? '切换为普通节点' : '切换为服务节点'}
      </button>
    </div>
    <div className="setting-row"><div><strong>运行环境</strong></div><span className="muted">{web ? 'Docker' : 'Windows'}</span></div>
    {service && state && <div className="setting-row"><div><strong>托管概况</strong>
      <small>空间 {state.spaces.length} · 有效分享 {state.links} · AI 授权 {state.clients} · Tunnel {state.tunnel ? '已启用' : '未启用'}</small></div>
      <button type="button" className="text-btn" onClick={() => window.dispatchEvent(new Event('synccat:role-spaces'))}>管理空间</button></div>}
    {(problem || error || state?.problem) && <p role="alert" className="app-modal-problem">{problem || error || state?.problem}</p>}
    {preview && <RoleConfirmation web={web} preview={preview} close={(message = '') => { setPreview(undefined); setProblem(message); reload(); }} />}
  </Card>;
}

function RoleConfirmation({ web, preview, close }: { web: boolean; preview: Role; close: (message?: string) => void }) {
  const enable = preview.role === 'normal';
  const title = enable ? '切换为服务节点' : '切换为普通节点';
  const [seconds, setSeconds] = useState(3);
  const [checked, setChecked] = useState(false);
  const [busy, setBusy] = useState(false);
  const submitted = useRef(false);
  useEffect(() => {
    const deadline = performance.now() + 3000;
    const timer = window.setInterval(() => {
      const left = Math.max(0, Math.ceil((deadline - performance.now()) / 1000));
      setSeconds(left);
      if (!left) window.clearInterval(timer);
    }, 80);
    return () => window.clearInterval(timer);
  }, []);
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (seconds || !checked || submitted.current) return;
    submitted.current = true;
    setBusy(true);
    const data = new FormData(event.currentTarget);
    try {
      await requestRole(web, { op: 'commit', target: enable ? 'service' : 'normal', accepted: true, ticket: preview.ticket,
        username: data.get('username') ?? '', password: data.get('password') ?? '' });
      close();
    } catch (e) { close(errorMessage(e)); }
  }
  return <Modal size="medium" title={title + '？'} busy={busy} onCancel={() => close()} onSubmit={submit}
    actions={<><button className="btn" type="button" disabled={busy} onClick={() => close()}>取消</button>
      <button type="submit" className="btn primary" disabled={busy || seconds > 0 || !checked}>
        {busy ? '正在切换…' : seconds ? '确认切换（' + seconds + ' 秒）' : title}</button></>}>
    {enable ? <>
      <p>本机将可以托管文件分享和 AI 协作。切换后不会自动公开文件或开启公网访问。</p>
      <p>提供服务期间请保持 SyncCat 在线。休眠、关机或退出应用会中断服务。</p>
      {preview.needsAccount && <>
        <label className="app-modal-field">设置远程管理账号<input required name="username" autoComplete="off" maxLength={64} /></label>
        <label className="app-modal-field">管理密码（至少 8 位，含字母和数字）<input required type="password" name="password" minLength={8} autoComplete="new-password" /></label>
      </>}
    </> : <>
      {preview.spaces.length || preview.tunnel || preview.writes ? <>
        <p>受影响的空间 {preview.spaces.length} 个 · 分享链接 {preview.links} 个 · AI 授权 {preview.clients} 个</p>
        {preview.spaces.length > 0 && <p style={{ overflowWrap: 'anywhere' }}>{preview.spaces.join('、')}</p>}
        <p>Cloudflare Tunnel {preview.tunnel ? '将停止' : '未启用'} · 进行中的写入 {preview.writes} 项</p>
      </> : <p>当前没有对外服务会中断。</p>}
      <p>旧分享链接和 AI 授权将失效，重新开启后需重新授权。本地文件、同步关系和备份任务保留。</p>
    </>}
    <label className="access-cluster"><input type="checkbox" checked={checked} disabled={busy} onChange={e => setChecked(e.currentTarget.checked)} /> 我已阅读并了解以上注意事项</label>
  </Modal>;
}
