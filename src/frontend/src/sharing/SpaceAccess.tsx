import { useNodeRole } from '../NodeRole';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { FormEvent, ReactNode } from 'react';
import type { Space } from '../model';
import type { Workspace } from '../useWorkspace';
import { Modal } from '../Modal';
import { send } from './transport';
import { Badge, Card, Icon, Tabs, Tip } from '../ui';
import { errorMessage, useAdministratorVerification } from '../web/consoleState';
import { RequestError } from '../web/requests';
import { dateText, publicURL, tunnelBadge } from './model';
import type { Job, Panel, View } from './model';
import { Ordinary, Collaboration, WorkFiles } from './SpacePanels';
import { CopyLine } from './Fields';
import { Connection } from './Connection';
import './sharing.css';

type Base = { ws: Workspace; space: Space };
type Confirmation = { title: string; message: ReactNode; job: Job };

export function SpaceAccess({ ws, space, close }: Base & { close: () => void }) {
  const { state } = useNodeRole(ws.web);
  const key = 'synccat.host.' + ws.snapshot?.deviceId + '.' + space.id;
  const [device, setDevice] = useState(() => localStorage.getItem(key) ?? '');
  useEffect(() => setDevice(localStorage.getItem(key) ?? ''), [key]);
  const [available, setAvailable] = useState<string[]>([]);
  const peers = (ws.snapshot?.devices ?? []).filter(peer => space.devices?.some(member =>
    member.deviceID === peer.id && !member.encrypted && peer.id !== ws.snapshot?.deviceId));
  const ids = peers.map(p => p.id).join(',');
  useEffect(() => {
    const controller = new AbortController();
    let probing = false;
    const probe = async () => {
      if (probing || document.hidden) return;
      probing = true;
      const confirmed: string[] = [];
      for (const id of ids.split(',').filter(Boolean)) {
        if (controller.signal.aborted) return;
        try {
          const response = await send(ws.web, space.id, id, 0, { op: 'status' }, controller.signal);
          if (!response.offline) confirmed.push(id);
        } catch { /* Unknown peers cannot host until verified. */ }
      }
      if (!controller.signal.aborted) setAvailable(confirmed);
      probing = false;
    };
    void probe();
    const timer = window.setInterval(probe, 30000);
    return () => { controller.abort(); window.clearInterval(timer); };
  }, [ids, ws.web, space.id]);
  const local = state?.role === 'service';
  const target = device || (local ? 'self' : '');
  const chosen = peers.find(peer => peer.id === target);
  const valid = target === 'self' ? local : !!chosen && available.includes(target);
  return <section className="sp-detail share-access" aria-label="共享设置">
    <header className="sp-head">
      <div className="sp-title"><button className="btn sp-back" type="button" onClick={close}><Icon name="next" />空间详情</button>
        <h1 title={space.label || space.id}>{space.label || space.id}</h1></div>
      <span className="access-caption">共享设置</span>
    </header>
    <div className="access-host">
      <label>托管节点<Tip text="选择已加入该空间的服务节点。管理员登录前请核对设备标识。连接需要应用内 Tailscale，或已启用的局域网设备通道。" />
        <select value={target} onChange={e => { setDevice(e.target.value); localStorage.setItem(key, e.target.value); }}>
          <option disabled value="">选择服务节点</option>
          {(local || target === 'self') && <option disabled={!local} value="self">本机{!local && ' · 未启用托管'}</option>}
          {target && target !== 'self' && !chosen && <option disabled value={target}>{target.slice(0, 7)} · 不可用</option>}
          {peers.map(peer => <option disabled={!available.includes(peer.id)} key={peer.id} value={peer.id}>{peer.name || peer.id} · {peer.id.slice(0, 7)}{!available.includes(peer.id) && ' · 离线或未确认'}</option>)}
        </select>
      </label>
      {chosen && <small className="mono" title={chosen.id}>{chosen.id}</small>}
    </div>
    {!valid ? <Card title="选择托管节点"><p className="muted">{target ? '所选节点暂不可用，已保留选择。' : '请选择服务节点，或邀请已有服务节点加入这个同步空间。'}</p>
      <button className="btn" onClick={() => window.dispatchEvent(new Event('synccat:role-settings'))}>前往节点身份设置</button>
      <button className="text-btn" onClick={close}>返回空间邀请设备</button></Card>
      : <AccessBody key={target + space.id} device={target === 'self' ? '' : target} space={space} ws={ws} />}
  </section>;
}

function AccessBody({ ws, space, device }: Base & { device: string }) {
  const [view, setView] = useState<View>();
  const [tab, setTab] = useState('share');
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState('');
  const [auth, setAuth] = useState(false);
  const [confirmation, setConfirmation] = useState<Confirmation>();
  const [invite, setInvite] = useState<string>();
  const active = useRef(false);
  const sequence = useRef(0);
  const locked = useRef(false);
  const { web } = ws;
  const id = space.id;

  const refresh = useCallback(async (signal?: AbortSignal) => {
    if (locked.current) return;
    const n = ++sequence.current;
    try {
      const current = await send(web, id, device, 0, { op: 'status' }, signal);
      if (active.current && n === sequence.current && !signal?.aborted) {
        setView(current);
        if (!current.admin) setInvite(undefined);
        setProblem('');
      }
    } catch (err) {
      if (active.current && n === sequence.current && !signal?.aborted) {
        setProblem(errorMessage(err));
        setView(undefined);
        setInvite(undefined);
      }
    }
  }, [web, id, device]);
  useEffect(() => {
    active.current = true;
    const controller = new AbortController();
    void refresh(controller.signal);
    return () => { active.current = false; controller.abort(); };
  }, [refresh]);
  const interval = view?.tunnel.phase ? 2400 : view?.pending ? 4500 : 15000;
  useEffect(() => {
    let stopped = false;
    let timer: number;
    const schedule = () => {
      timer = window.setTimeout(async () => {
        if (!document.hidden && !locked.current && !auth && !confirmation) await refresh();
        if (!stopped) schedule();
      }, interval);
    };
    schedule();
    return () => { stopped = true; window.clearTimeout(timer); };
  }, [refresh, interval, auth, confirmation]);

  async function run(job: Job) {
    if (locked.current) throw new Error('请等待当前操作完成。');
    locked.current = true;
    sequence.current++;
    setBusy(true);
    try {
      const result = await send(web, id, device, view?.revision ?? 0, job);
      if (!active.current) throw new Error('已离开共享设置。');
      if (job.op === 'open') return view!;
      if (!result.admin || result.invitation) setInvite(result.admin ? result.invitation : undefined);
      setView({ ...result, invitation: undefined });
      setProblem('');
      return result;
    } catch (err) {
      if (err instanceof RequestError && err.status === 428 || errorMessage(err).includes('请先验证服务节点')) {
        setView(previous => previous && { ...previous, admin: false, linkId: undefined, pendingLink: undefined,
          clients: undefined, trash: undefined, trashVersion: undefined, history: undefined, read: [], directory: undefined,
          tunnel: { ...previous.tunnel, clientId: undefined, zones: undefined, url: undefined, previewHost: undefined, previewName: undefined } });
        setInvite(undefined);
      }
      throw err;
    } finally {
      locked.current = false;
      setBusy(false);
    }
  }
  const verify = () => setAuth(true);
  const controls: Panel | undefined = view && {
    web, view, busy, run, copy: ws.copyValue, verify, tab: setTab,
    confirm: (title, message, job) => setConfirmation({ title, message, job }),
  };
  return <>
    <div className="access-tools">
      <div className="access-cluster">
        {view ? <>
          <Badge status={view.offline ? { tone: 'warning', label: '等待托管节点' } : tunnelBadge(view.tunnel)} />
          <span className="muted">{!device ? '本机托管' : view.route === 'lan' ? '局域网' : '应用内 Tailscale'}</span>
        </> : <span className="muted">{problem ? '未取得配置' : '正在读取共享设置…'}</span>}
      </div>
      <div className="access-cluster">
        {view?.admin ? <>
          <Badge status={{ tone: 'good', label: '已验证管理员' }} />
          {device && <button className="text-btn" disabled={busy} onClick={() => void run({ op: 'logout' }).catch(e => ws.reportError(errorMessage(e)))}>锁定</button>}
        </> : <button className="btn" disabled={busy || !view || !!view.offline} onClick={verify}>验证管理员</button>}
        <button className="btn sp-square" title="刷新共享状态" aria-label="刷新共享状态" disabled={busy} onClick={() => void refresh()}><Icon name="refresh" /></button>
      </div>
    </div>
    {problem && <p role="alert" className="app-modal-problem">{problem}</p>}
    {view?.needsReset && controls && <Card title={view.restored ? '已隔离恢复的授权' : '空间目录身份已变化'}>
      <div className="access-group">
        <p>共享已暂停。请核对这是原来的同步空间再重新绑定。原有 AI 文件和回收站保留，外链和 AI 客户端需重新授权。</p>
        {view.restored && <p className="muted">恢复的 Tunnel 已停用，需要重新配置。</p>}
        <div className="access-actions"><button className="btn primary" disabled={busy || !!view.offline}
          onClick={view.admin ? () => controls.confirm('重新绑定空间',
            '将保留的 AI 文件关联到当前空间。原有授权将清除，下一次开启 AI 区后，本空间的设备会收到这些文件。', { op: 'reset' }) : verify}>
          {view.admin ? '确认是原空间并重新绑定' : '验证管理员'}</button></div>
      </div>
    </Card>}
    {web && view?.webFilesHidden && <p className="access-warning">此空间未开放网页文件访问。仍可撤销已有授权。若要选择新目录、查看 AI 文件或管理回收站，请先开放网页读取。</p>}
    {view?.delivery && <p role="status" className="access-warning">{view.delivery}</p>}
    {view?.pending && <div className="access-warning" role="status">
      {view.pending === 'revoke' ? '待撤销，服务节点确认前原链接可能仍然有效。' : '授权待送达，分享尚未确认。'}
      <Tip text="新建请求只在本次运行中保留 10 分钟，待撤销记录可在重启后继续。登录过期或重启后需重新验证管理员。取消重试不会撤回已送达的操作。" />
      <button className="text-btn" disabled={busy || !view.admin} onClick={() => void run({ op: 'drop-pending' }).catch(e => ws.reportError(errorMessage(e)))}>取消重试</button>
    </div>}
    {view?.pendingLink && view.admin && view.tunnel.host &&
      <CopyLine label="待确认的分享链接" value={publicURL(view, '/s/' + view.pendingLink)} copy={ws.copyValue} />}
    {view && !view.needsReset && controls && <Tabs key={view.admin ? 'admin' : 'locked'} label="空间共享" className="access-tabs" selection={{ id: tab, change: setTab }} items={[
      { id: 'share', label: '普通分享', content: <Ordinary {...controls} /> },
      { id: 'ai', label: 'AI 协作', content: <Collaboration {...controls} /> },
      { id: 'files', label: 'AI 文件与回收', content: <WorkFiles {...controls} /> },
      { id: 'tunnel', label: '域名', content: <Connection {...controls} /> },
      { id: 'audit', label: '访问记录', content: <History {...controls} /> },
    ]} />}
    {auth && <Unlock web={web} device={device} close={() => setAuth(false)} run={run} />}
    {confirmation && <Confirm {...confirmation} run={run} close={() => setConfirmation(undefined)} />}
    {invite && view && <Modal title="一次性绑定邀请" size="medium" busy={false} onCancel={() => setInvite(undefined)}
      onSubmit={e => { e.preventDefault(); setInvite(undefined); }} actions={<button className="btn primary">已保存</button>}>
      <p>在准备接入的客户端所在设备打开绑定页。邀请码 15 分钟内有效，仅能成功绑定一次。</p>
      {view.tunnel.host && <CopyLine label="绑定页" value={publicURL(view, '/bind')} copy={ws.copyValue} />}
      <CopyLine label="一次性邀请码" value={invite} copy={ws.copyValue} />
      {view.tunnel.host && <CopyLine label="MCP 服务地址" value={publicURL(view, '/mcp')} copy={ws.copyValue} />}
      <small>绑定后，请将生成的凭据保存为客户端的 Bearer 凭据。不要放进对话、分享链接或同步目录。</small>
    </Modal>}
  </>;
}

function Unlock({ web, device, close, run }: { web: boolean; device: string; close: () => void; run: Panel['run'] }) {
  const verify = useAdministratorVerification();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState('');
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (busy) return;
    const data = new FormData(e.currentTarget);
    setBusy(true);
    setProblem('');
    try {
      if (web && !await verify(data.get(device ? 'localPassword' : 'password'))) return;
      const result = await run(!device ? { op: 'status' } : {
        op: 'login', username: String(data.get('username')), adminPassword: String(data.get('password')),
      });
      if (!result.admin || result.offline) throw new Error('管理员身份尚未确认，请重试。');
      close();
    } catch (err) { setProblem(errorMessage(err)); } finally { setBusy(false); }
  }
  return <Modal title="验证托管节点管理员" size={web ? 'small' : 'medium'} busy={busy} onSubmit={submit} onCancel={close}
    actions={<><button type="button" className="btn" disabled={busy} onClick={close}>取消</button><button disabled={busy} className="btn primary">验证</button></>}>
    {web && device && <label className="app-modal-field">本机管理密码<input type="password" name="localPassword" required /></label>}
    {device && <><div>请核对服务节点 Device ID<code className="access-device">{device}</code></div>
      <label className="app-modal-field">服务节点账号<input data-dialog-focus name="username" autoComplete="username" required /></label></>}
    <label className="app-modal-field">管理员密码<input name="password" autoComplete="current-password" type="password" required /></label>
    {problem && <p role="alert" className="app-modal-problem">{problem}</p>}
  </Modal>;
}

function Confirm({ title, message, job, run, close }: Confirmation & { run: Panel['run']; close: () => void }) {
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  return <Modal title={title} busy={busy} onCancel={close} onSubmit={event => {
    event.preventDefault();
    setBusy(true);
    void run(job).then(close, e => { setBusy(false); setError(errorMessage(e)); });
  }} actions={<><button className="btn" type="button" disabled={busy} onClick={close}>取消</button>
    <button className="btn primary" disabled={busy}>确认</button></>}>
    <div>{message}</div>{error && <p role="alert" className="app-modal-problem">{error}</p>}
  </Modal>;
}

const descriptions: Record<string, string> = {
  reset: '重新绑定原空间', login: '管理员验证', logout: '锁定管理', share: '创建分享', revoke: '撤销分享', ai: '修改 AI 权限和容量',
  invite: '创建应用邀请', bind: '绑定客户端', unbind: '撤销应用', restore: '恢复文件', purge: '彻底删除',
  empty: '清空回收站', 'visitor-login': '访客验证', 'visitor-denied': '拒绝访客访问', 'visitor-list': '访客浏览',
  'visitor-preview': '访客预览', 'visitor-download': '访客下载', 'ai-read': 'AI 读取', 'ai-list': 'AI 浏览',
  'ai-copy': 'AI 复制', 'ai-write': 'AI 写入', 'ai-delete': 'AI 移入回收站', 'ai-denied': '拒绝 AI 访问',
  'device-move': '设备移动文件', 'device-write': '设备回传', 'device-delete': '设备删除', 'check-domain': '核对域名', authorize: '发起授权', callback: '完成授权回调',
  manual: '手动接入隧道', create: '提交创建隧道', start: '启动隧道', stop: '停止隧道', cancel: '取消配置', discard: '清除配置进度',
};
function History({ view, verify }: Panel) {
  return <Card title="最近访问" tip="当前空间最近 30 条记录。日志仅保留时间、操作类型和结果。">
    {!view.admin ? <button className="btn" onClick={verify}>验证后查看</button>
      : !view.history?.length ? <p className="muted">还没有记录</p> : <ul className="access-list">
        {view.history.map((event, i) => <li key={i}>
          <span>{descriptions[event.action] ?? '共享设置'}</span><time className="mono">{dateText(event.at)}</time>
          <Badge status={event.ok ? { label: '成功', tone: 'good' } : { label: '未通过', tone: 'error' }} />
        </li>)}
      </ul>}
  </Card>;
}
