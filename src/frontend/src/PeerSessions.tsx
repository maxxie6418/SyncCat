import { createContext, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import type { LinkInviteInfo, PeerAction, PeerSession, PeerStatus, ProbeDirection, ProbePath } from './linkInvite';
import { formatBytes, type SpaceStorage } from './model';
import { Modal } from './Modal';
import { SpaceStorageSelect } from './SpaceStorageSelect';
import type { Workspace } from './useWorkspace';
import './peer-sessions.css';

export type PeerView = { kind: 'list' } | { kind: 'invite'; folderId: string } | { kind: 'probe'; deviceId: string };
export const PeerActions = createContext<((view: PeerView) => void) | null>(null);
export const usePeerActions = () => useContext(PeerActions);

type View = PeerView | { kind: 'detail'; sessionId: string };
type Flow = {
  ws: Workspace;
  busy: boolean;
  error: string;
  close: () => void;
  visit: (view: View) => void;
  send: (action: PeerAction) => void;
  refresh: () => void;
};

const paths = { tailnet: '内嵌 Tailnet', 'lan-tcp': '局域网 TCP' };
const directions = { both: '双向', upload: '发起方上传', download: '发起方下载' };
const modeLabels = { sendreceive: '双向同步', receiveonly: '接收端仅接收' };
const milliseconds = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 2 });
const unavailable = '设备请求暂不可用。请检查内嵌 Tailnet 授权。仍可使用邀请链接或查看同步流量。';
const message = (reason: unknown) => reason instanceof Error ? reason.message : String(reason);

function stateText(session: PeerSession) {
  switch (session.state) {
    case 'waiting': return session.incoming ? '待本机确认' : '等待对方确认';
    case 'running': return session.kind === 'probe' ? '正在测速' : '正在登记共享';
    case 'complete': return session.kind === 'probe' ? '测速完成' : '已加入空间';
    case 'cancelled': return '已取消';
    case 'expired': return '已过期';
    case 'failed': return '请求失败';
  }
}

function active(session: PeerSession) {
  return session.state === 'waiting' || session.state === 'running';
}

function Frame({ flow, title, children, submit, button, actions }: {
  flow: Flow; title: string; children: ReactNode; submit?: PeerAction; button?: string; actions?: ReactNode;
}) {
  const { busy, close, error, send } = flow;
  const problem = useRef<HTMLParagraphElement>(null);
  useEffect(() => { if (error) problem.current?.scrollIntoView({ block: 'nearest' }); }, [error, busy]);
  return <Modal title={title} size="medium" className="peer-session" busy={busy} onCancel={close}
    onSubmit={event => { event.preventDefault(); if (!busy && submit) send(submit); }}
    actions={<>
      {actions ?? <button type="button" className="btn" disabled={busy} onClick={close}>关闭</button>}
      {button && <button type="submit" className="btn primary" disabled={busy || !submit}>{busy ? '处理中…' : button}</button>}
    </>}>
    {children}
    {error && <p ref={problem} role="alert" className="app-modal-problem">{error}</p>}
  </Modal>;
}

function NewInvite({ flow, folderId, targets }: { flow: Flow; folderId: string; targets: PeerStatus['targets'] }) {
  const [choiceOfDevice, setChoiceOfDevice] = useState<PeerStatus['targets'][number]>();
  const [mode, setMode] = useState<LinkInviteInfo['mode']>('sendreceive');
  const { ws, busy, refresh } = flow;
  const space = ws.snapshot?.spaces.find(item => item.id === folderId);
  const enabled = space && !space.paused && space.type !== 'receiveencrypted';
  const locked = !!space?.type && space.type !== 'sendreceive';
  const choice = locked ? 'receiveonly' : mode;
  const selected = targets.find(item => item.node === choiceOfDevice?.node && item.name === choiceOfDevice.name);
  return <Frame flow={flow} title="邀请新设备" button="发送定向邀请"
    submit={enabled && selected ? { action: 'peer_invite', folderId, node: selected.node, mode: choice } : undefined}>
    <p><strong>{space?.label || folderId}</strong> · 仅显示内嵌 Tailnet 核实的同账号新设备。已配对设备请用「邀请设备」。</p>
    {!enabled && <p role="alert">此空间已暂停或不再可分享。</p>}
    <div className="peer-target">
      <label className="app-modal-field">目标设备
        <select data-dialog-focus disabled={busy || !targets.length} value={selected?.node ?? ''}
          onChange={e => setChoiceOfDevice(targets.find(item => item.node === e.target.value))}>
          <option value="">{targets.length ? '请核对设备名称与节点 ID' : '暂无可用的新设备'}</option>
          {targets.map(item => <option key={item.node} value={item.node}>{item.name} · {item.node}</option>)}
        </select>
      </label>
      <button type="button" className="btn" disabled={busy} onClick={refresh}>刷新设备</button>
    </div>
    {choiceOfDevice && !selected && <small role="alert">原节点已不可用，请重新选择。</small>}
    {selected && <code>节点 ID · {selected.node}</code>}
    <label className="app-modal-field">同步模式
      <select value={choice} onChange={e => setMode(e.target.value as LinkInviteInfo['mode'])} disabled={busy || locked}>
        <option value="sendreceive">双向同步</option>
        <option value="receiveonly">接收端仅接收</option>
      </select>
    </label>
    {choice === 'receiveonly' && <small>接收端将锁定为仅接收，本地修改不会发回。</small>}
    <small>对方须分别确认配对与共享。未找到设备或对方版本较早时，可改用「邀请链接」。</small>
  </Frame>;
}

function Identity({ name, id, session }: { name: string; id: string; session?: PeerSession }) {
  return <div className="peer-summary">
    <p><strong>{name || id?.split('-')[0] || '对端设备'}</strong>{session && <> · {session.incoming ? '发给本机' : '本机发起'} · <span role="status">{stateText(session)}</span></>}</p>
    {id && <code>设备 ID · {id}</code>}
    {session?.state === 'waiting' && <small>有效期至 <time className="mono" dateTime={session.expiresAt}>{new Date(session.expiresAt).toLocaleString('zh-CN', { hour12: false })}</time></small>}
  </div>;
}

function Decline({ flow, sessionId }: { flow: Flow; sessionId: string }) {
  return <>
    <button type="button" className="btn" disabled={flow.busy} onClick={flow.close}>稍后处理</button>
    <button type="button" className="btn danger" disabled={flow.busy} onClick={() => flow.send({ action: 'peer_cancel', sessionId })}>拒绝</button>
  </>;
}

function JoinInvite({ flow, session }: { flow: Flow; session: PeerSession }) {
  const [pair, setPair] = useState(false);
  const [share, setShare] = useState(false);
  const [storage, setStorage] = useState<SpaceStorage>('default');
  const [directory, setDirectory] = useState('');
  const { ws, busy } = flow;
  const { sessionId, name, deviceId, folderId, label, mode } = session;
  const permitted = deviceId && folderId && mode && modeLabels[mode] && pair && share &&
    (!ws.web || directory.trim() && (storage !== 'nas' || ws.snapshot?.nasStorage));
  return <Frame flow={flow} title="确认定向邀请" button={ws.web ? '确认加入' : '选择空目录并加入'}
    actions={<Decline flow={flow} sessionId={sessionId} />}
    submit={permitted ? { action: 'peer_join', sessionId, pair: true, share: true, ...(ws.web ? { directory, storage } : {}) } : undefined}>
    <Identity name={name} id={deviceId} session={session} />
    <label className="peer-consent"><input type="checkbox" checked={pair} disabled={busy} onChange={e => setPair(e.target.checked)} />
      已核对设备 ID，同意与此设备配对</label>
    <label className="peer-consent"><input type="checkbox" checked={share} disabled={busy} onChange={e => setShare(e.target.checked)} />
      同意加入「{label || folderId}」 · {mode && modeLabels[mode]}{mode === 'receiveonly' && '（模式锁定）'}</label>
    <small>请选择空目录或新建文件夹。确认后会登记该设备并开始同步。</small>
    {ws.web && pair && share && <SpaceStorageSelect value={storage} onChange={setStorage} snapshot={ws.snapshot} disabled={busy}
      directory={directory} select={setDirectory} />}
  </Frame>;
}

function Probe({ flow, deviceId, session }: { flow: Flow; deviceId: string; session?: PeerSession }) {
  const { ws, busy } = flow;
  const device = ws.snapshot?.devices?.find(item => item.id === deviceId);
  const max = session ? Math.min(session.maxMiB ?? 0, 64) : 64;
  const limit = session ? Math.min(session.seconds ?? 0, 10) : 10;
  const [path, setPath] = useState<ProbePath>(session?.path ?? 'tailnet');
  const [direction, setDirection] = useState<ProbeDirection>(session?.direction ?? 'both');
  const [size, setSize] = useState(String(max));
  const [time, setTime] = useState(String(limit));
  const [consent, setConsent] = useState(false);
  const maxMiB = Number(size);
  const seconds = Number(time);
  const ready = device && !device.paused && device.tailnetBound !== false && !device.tailnetAutoBlocked;
  const valid = ready && !(ws.web && path === 'lan-tcp') && (!session || session.path === path && (session.direction === 'both' || session.direction === direction)) &&
    paths[path] && directions[direction] && Number.isInteger(seconds) && seconds > 0 && seconds <= limit &&
    Number.isInteger(maxMiB) && maxMiB > 0 && maxMiB <= max;
  const grant = { direction, maxMiB, seconds, consent: true } as const;
  return <Frame flow={flow} title={session ? '确认主动测速' : '主动测速'} button={session ? '同意并测速' : '请求测速'}
    actions={session && <Decline flow={flow} sessionId={session.sessionId} />}
    submit={!valid || !consent ? undefined : session ? { action: 'peer_allow', sessionId: session.sessionId, ...grant }
      : { action: 'peer_probe', deviceId, path, ...grant }}>
    <Identity name={device?.name || session?.name || ''} id={deviceId} session={session} />
    {!ready && <p role="alert">设备已暂停或绑定不可用，请先检查设备策略。</p>}
    <div className="peer-limits" onChange={() => setConsent(false)}>
      <label className="app-modal-field">测速路径
        <select disabled={busy || !!session} value={path} onChange={e => setPath(e.target.value as ProbePath)}>
          <option value="tailnet">内嵌 Tailnet</option><option value="lan-tcp" disabled={ws.web}>局域网 TCP</option>
        </select>
      </label>
      <label className="app-modal-field">方向（发起方视角）
        <select disabled={busy || !!session && session.direction !== 'both'} value={direction} onChange={e => setDirection(e.target.value as ProbeDirection)}>
          {Object.entries(directions).filter(([id]) => !session || session.direction === 'both' || session.direction === id)
            .map(([id, label]) => <option key={id} value={id}>{label}</option>)}
        </select>
      </label>
      <label className="app-modal-field">每向最多 {max} MiB
        <input type="number" min="1" max={max} required value={size} disabled={busy} onChange={e => setSize(e.target.value)} />
      </label>
      <label className="app-modal-field">每向最多 {limit} 秒
        <input type="number" min="1" max={limit} required value={time} disabled={busy} onChange={e => setTime(e.target.value)} />
      </label>
    </div>
    <small>每向先达到任一上限即停。{ws.web ? '局域网 TCP 仅支持两台 Windows 设备。' :
      path === 'lan-tcp' ? '需两台 Windows 设备已通过物理网卡直连，双方同意后仅临时监听核实的内网地址。' : '同步引擎的中继与 QUIC 仅展示已有流量。'}对端需支持主动测速。</small>
    <label className="peer-consent"><input type="checkbox" checked={consent} disabled={busy || !valid} onChange={e => setConsent(e.target.checked)} />
      同意本次内存流量测试，双方授权后开始，不写入文件</label>
  </Frame>;
}

function Results({ report }: { report: NonNullable<PeerSession['report']> }) {
  return <>
    <p>实际路径 · {paths[report.path] || '未知'} · {directions[report.direction]} · 往返时延 <span className="mono">{milliseconds.format(report.latencyMs)} ms</span></p>
    <dl className="peer-results">{(['upload', 'download'] as const).map(key => {
      const sample = report[key];
      return sample && <div key={key}>
        <dt>{directions[key]}</dt><dd className="mono">{formatBytes(sample.bytesPerSecond)}/s</dd>
        <dd className="mono">收端确认 {sample.bytes.toLocaleString('zh-CN')} B · {milliseconds.format(sample.elapsedMs)} ms</dd>
      </div>;
    })}</dl>
    <small>结果按发起方视角显示，仅反映本次内存传输。</small>
  </>;
}

function Details({ session, flow, expired }: { session: PeerSession; flow: Flow; expired: boolean }) {
  const { name, deviceId, sessionId, mode, path, direction, report } = session;
  const invite = session.kind === 'invite';
  const waiting = session.state === 'waiting';
  if (waiting && session.incoming && !expired && deviceId && (!invite || session.folderId && mode)) {
    // An approval is for one immutable peer and scope. Discard both checkboxes
    // or the negotiated limits if a subsequent read presents a different scope.
    const key = JSON.stringify([sessionId, deviceId, name, session.expiresAt, session.folderId, session.label, mode, path, direction, session.maxMiB, session.seconds]);
    return invite ? <JoinInvite flow={flow} session={session} key={key} />
      : <Probe flow={flow} session={session} key={key} deviceId={deviceId} />;
  }
  const running = active(session);
  return <Frame flow={flow} title={invite ? '定向邀请' : '主动测速'} actions={<>
    <button className="btn" type="button" disabled={flow.busy} onClick={() => flow.visit({ kind: 'list' })}>全部请求</button>
    {!running && <button className="btn" type="button" disabled={flow.busy}
      onClick={() => flow.send({ action: 'peer_dismiss', sessionId })}>清除记录</button>}
    {!expired && (waiting || !invite && running) && <button className="btn danger" type="button" disabled={flow.busy}
      onClick={() => flow.send({ action: 'peer_cancel', sessionId })}>{invite ? '撤销邀请' : '取消测速'}</button>}
    <button className="btn primary" type="button" disabled={flow.busy} onClick={flow.close}>关闭</button>
  </>}>
    <Identity name={name} id={deviceId} session={session} />
    {invite && <p>{session.label || session.folderId || '空间邀请'}{mode && ' · ' + modeLabels[mode]}</p>}
    {report ? <Results report={report} /> : !invite && path && direction && <p>{paths[path]} · {directions[direction]} · 每向最多 {session.maxMiB} MiB 或 {session.seconds} 秒</p>}
    {session.message && <p role={session.state === 'failed' ? 'alert' : 'status'}>{session.message}</p>}
    {expired ? <small role="alert">请求已到期，正在更新状态。</small>
      : running && <small>关闭后仍可在「设备管理 → 设备请求」查看进度。{!invite && '任一方可取消测速。'}</small>}
    {session.state === 'failed' && <small>{invite ? '可改用邀请链接。' : '请查看同步流量或检查双方版本和路径。'}</small>}
  </Frame>;
}

function RequestList({ flow, sessions }: { flow: Flow; sessions: PeerSession[] }) {
  const rank = (session: PeerSession) => session.incoming && session.state === 'waiting' ? 0 : active(session) ? 1 : 2;
  return <Frame flow={flow} title="设备请求" actions={<>
    <button className="btn" type="button" onClick={flow.refresh}>刷新请求</button>
    <button className="btn primary" type="button" onClick={flow.close}>关闭</button>
  </>}>
    {sessions.length ? <ul className="peer-requests">{[...sessions].sort((a, b) => rank(a) - rank(b)).map(session =>
      <li key={session.sessionId}>
        <div>
          <strong>{session.kind === 'invite' ? '邀请 · ' + (session.label || session.folderId || '同步空间') : '主动测速'} · {session.name || session.deviceId || '对端设备'}</strong>
          <small>{session.incoming ? '收到' : '发出'} · {stateText(session)}</small>
        </div>
        <button className="btn" type="button" onClick={() => flow.visit({ kind: 'detail', sessionId: session.sessionId })}>
          {session.incoming && session.state === 'waiting' ? '查看请求' : '查看详情'}
        </button>
      </li>)}</ul> : <p className="muted">暂无定向邀请或主动测速请求。</p>}
  </Frame>;
}

function useExpired(expiresAt: string | undefined, observedAt: string | undefined) {
  // A Web administrator's clock can differ from the service clock.
  const at = useMemo(() => ({ observed: Date.parse(observedAt ?? ''), start: performance.now() }), [observedAt]);
  const [expired, setExpired] = useState<string>();
  const deadline = Date.parse(expiresAt ?? '');
  const now = () => Number.isFinite(at.observed) ? at.observed + performance.now() - at.start : Date.now();
  useEffect(() => {
    if (!expiresAt || !Number.isFinite(deadline)) return;
    const timer = window.setTimeout(() => setExpired(expiresAt), Math.max(0, deadline - now()));
    return () => window.clearTimeout(timer);
  }, [expiresAt, deadline, at]);
  return !!expiresAt && (expired === expiresAt || !Number.isFinite(deadline) || deadline <= now());
}

export function PeerSessions({ ws, initial, close }: { ws: Workspace; initial: PeerView; close: () => void }) {
  const { commands, snapshot } = ws;
  const identity = useRef(snapshot?.deviceId);
  const [view, setView] = useState<View>(initial);
  const [status, setStatus] = useState<PeerStatus>();
  const [readError, setReadError] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [revision, setRevision] = useState(0);
  const generation = useRef(0);
  const enabled = snapshot?.engineState === 'ready' && snapshot.peerSessions && snapshot.deviceId === identity.current;
  const sessions = status?.sessions ?? [];
  const current = view.kind === 'detail' ? sessions.find(item => item.sessionId === view.sessionId) : undefined;
  const expired = useExpired(current?.state === 'waiting' ? current.expiresAt : undefined, snapshot?.observedAt);
  const refresh = () => setRevision(n => n + 1);
  const interval = view.kind === 'detail' ? current && active(current) ? 1500 : 0 : view.kind === 'list' ? 5000 : 10000;

  // No background request stream: open dialogs only. A new action invalidates
  // an in-flight IPC read even if the native picker takes several minutes.
  useEffect(() => {
    if (!enabled) { setStatus(undefined); return; }
    if (busy) return;
    const token = ++generation.current;
    let timer: number;
    let reading = false;
    async function read() {
      if (document.hidden || reading || token !== generation.current) return;
      reading = true;
      try {
        const next = await commands.linkInvite<PeerStatus>({ action: 'peer_status' });
        if (token !== generation.current) return;
        if (!next?.available) throw new Error(unavailable);
        setStatus(next);
        setReadError('');
      } catch (reason) {
        if (token === generation.current) {
          setReadError(message(reason));
          setStatus(undefined);
        }
      } finally {
        reading = false;
        if (token === generation.current && interval) timer = window.setTimeout(read, interval);
      }
    }
    function visibility() {
      window.clearTimeout(timer);
      if (!document.hidden) void read();
    }
    void read();
    document.addEventListener('visibilitychange', visibility);
    return () => {
      ++generation.current;
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', visibility);
    };
  }, [commands, enabled, busy, revision, interval, snapshot?.peerRequests]);

  function visit(next: View) {
    setError('');
    setView(next);
  }

  async function send(action: PeerAction) {
    if (busy || !enabled || !status) return;
    ++generation.current;
    setBusy(true);
    setError('');
    try {
      const result = await commands.linkInvite<PeerSession | null>(action);
      if (action.action === 'peer_dismiss') {
        setStatus({ ...status, sessions: sessions.filter(item => item.sessionId !== action.sessionId) });
        visit({ kind: 'list' });
      } else if (result?.sessionId) {
        setStatus({ ...status, sessions: [result, ...sessions.filter(item => item.sessionId !== result.sessionId)] });
        visit({ kind: 'detail', sessionId: result.sessionId });
      } else if (action.action !== 'peer_join') {
        throw new Error('未收到请求结果，请在设备请求中刷新。');
      }
      void ws.refresh();
    } catch (reason) {
      const hint = action.action === 'peer_invite' ? ' 可改用邀请链接。' : '';
      setError(message(reason) + hint);
    } finally {
      setBusy(false);
      refresh();
    }
  }

  const flow = { ws, busy, close, error, send, visit, refresh };
  if (!enabled || readError || !status) return <Frame flow={flow} title="设备请求"
    actions={<><button type="button" className="btn" disabled={busy} onClick={close}>关闭</button>
      <button type="button" className="btn" disabled={busy} onClick={() => { refresh(); void ws.refresh(); }}>刷新请求</button></>}>
    {enabled && !readError ? <p role="status">正在核实设备请求…</p> : <p role="alert">{enabled ? readError : unavailable}</p>}
  </Frame>;
  if (view.kind === 'invite') return <NewInvite flow={flow} folderId={view.folderId} targets={status.targets ?? []} />;
  if (view.kind === 'probe') return <Probe flow={flow} deviceId={view.deviceId} />;
  if (view.kind === 'list') return <RequestList flow={flow} sessions={sessions} />;
  if (!current) return <Frame flow={flow} title="设备请求">
    <p role="status">此请求已失效或已清除。</p>
    <button type="button" className="text-btn" onClick={() => visit({ kind: 'list' })}>全部请求</button>
  </Frame>;
  return <Details flow={flow} session={current} expired={expired} />;
}
