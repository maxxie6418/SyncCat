import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { deviceEvidence, deviceSyncStatus, syncModeLabels } from './model';
import type { Device, Space } from './model';
import { peerProgress, progressText, shareStatus } from './spaceProgress';
import { CheckFile, useLastBatches } from './SyncHistory';
import { SpaceCheck } from './SpaceCheck';
import type { ConflictNotice } from './useConflicts';
import { eventLabels, groupActivity, useActivityHistory } from './useActivityHistory';
import { ResultNotice } from './web/consoleState';
import { PeerConfirm, useInvalidation } from './PeerConfirm';
import { Modal } from './Modal';
import { SendLinkDialog } from './LinkInvites';
import { usePeerActions } from './PeerSessions';
import { SpaceStorageSelect } from './SpaceStorageSelect';
import { desktop } from './runtime';
import { SyncModeSelect } from './SyncModeSettings';
import type { Invitation, SpaceStorage, SyncMode } from './model';
import { Card, Icon } from './ui';
import type { Workspace } from './useWorkspace';

const observedTime = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'short', timeStyle: 'short' });

function deviceName(id: string, device?: Device) {
  return device?.name || '设备 ' + id.split('-')[0];
}


export function SpaceActivity({ space, ws, openActivity, conflicts, showConflict }: {
  conflicts: ConflictNotice[]; showConflict: (item: ConflictNotice) => void;
  space: Space; ws: Workspace; openActivity: (id: string, action?: string, path?: string) => void;
}) {
  const [action, setAction] = useState('');
  const enabled = Boolean(ws.snapshot?.activityAvailable && ws.connected && space.id);
  const records = useActivityHistory(ws.web, enabled, { q: '', space: space.id, action }, 30000);
  const groups = groupActivity(records.value?.items ?? []);
  const recent = groups.flatMap(group => group[0].batchTotal ? [group[0]] : group)
    .sort((a, b) => b.at - a.at || b.id - a.id).slice(0, 5);
  return <section className="space-history"><header className="card-head">
    <h3>文件活动记录（最近 5 条）</h3>
    <div className="sp-tools">
      <select className="setting-select" aria-label="筛选当前空间活动" value={action} disabled={!enabled}
        onChange={event => setAction(event.target.value)}>
        <option value="">全部类型</option>
        {Object.entries(eventLabels).map(([id, label]) => <option key={id} value={id}>{label}</option>)}
      </select>
      <button type="button" className="btn" disabled={!enabled} onClick={() => openActivity(space.id, action)}>查看日志</button>
    </div></header>
    {!enabled && <p className="muted">文件活动暂不可用</p>}
    <ResultNotice error={records.error} pending={enabled && !records.value} />
    {records.value && !recent.length && <p className="muted">暂无符合条件的活动</p>}
    {recent.length > 0 && <div className="space-history-scroll">
    <div className="space-event-row" aria-hidden="true"><span>时间</span><span>操作</span><span>文件 / 目录路径</span><span>对端设备</span><span>体积 / 结果</span></div>
    <ul className="space-activity">{recent.map(item => {
      const conflict = item.action === 'conflict-detected' && !item.batchTotal
        ? conflicts.find(entry => entry.id === item.id && entry.path === item.path) : undefined;
      const source = item.device === ws.snapshot?.deviceId && item.device ? '本机'
        : item.device ? deviceName(item.device, ws.snapshot?.devices?.find(device => device.id === item.device)) : '未知';
      const directory = item.path.slice(0, item.path.lastIndexOf('/') + 1);
      const path = item.batchTotal ? directory : item.path;
      const label = item.batchTotal ? (directory || '根目录') + ' · ' + item.batchTotal + ' 项' : item.path;
      return <li className="space-event-row" key={item.id}>
        <time className="mono" dateTime={new Date(item.at).toISOString()}>{observedTime.format(item.at).replace(/^\d{4}\//, '').replace('/', '-')}</time>
        <span>{eventLabels[item.action] ?? item.action}</span>
        <button type="button" className="text-btn" title={label}
          onClick={() => openActivity(space.id, item.action, path)}>{label}</button>
        <span className="sp-activity-source" title={source}>{source}</span>
        {conflict ? <button type="button" className="text-btn" onClick={() => showConflict(conflict)}>查看冲突</button> : item.batchTotal || item.action === 'deleted' || item.action === 'failed' || item.path.split('/').some(part => part.startsWith('.'))
          ? <small>{item.action === 'failed' ? '处理失败' : '—'}</small> : <CheckFile eventId={item.id} ws={ws} space={space.id} path={item.path} />}
      </li>;
    })}</ul></div>}
  </section>;
}

function ShareMenu({ disabled, available, invite, directed }: {
  disabled: boolean; available: boolean; invite: (kind: 'device' | 'link') => void; directed?: () => void;
}) {
  const [open, setOpen] = useState(false);
  const group = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return;
    function dismiss(event: PointerEvent) {
      if (event.target instanceof Node && !group.current?.contains(event.target)) setOpen(false);
    }
    document.addEventListener('pointerdown', dismiss);
    return () => document.removeEventListener('pointerdown', dismiss);
  }, [open]);
  function close() {
    setOpen(false);
    trigger.current?.focus();
  }
  return <div ref={group} className="sp-share-menu" onBlur={event => {
    if (!event.currentTarget.contains(event.relatedTarget)) setOpen(false);
  }} onKeyDown={event => {
    if (open && event.key === 'Escape') { event.preventDefault(); close(); }
  }}>
    <button type="button" className="btn primary" ref={trigger} aria-expanded={open} disabled={disabled}
      onClick={() => setOpen(!open)}>分享<Icon name="next" /></button>
    {open && <div className="sp-share-choices" role="group" aria-label="分享方式">
      {available && <button type="button" className="btn" disabled={disabled} onClick={() => { close(); invite('device'); }}>邀请设备</button>}
      {directed && <button type="button" className="btn" disabled={disabled} onClick={() => { close(); directed(); }}>邀请新设备</button>}
      <button type="button" className="btn" disabled={disabled} onClick={() => { close(); invite('link'); }}>邀请链接</button>
    </div>}
  </div>;
}

export function SpaceSharing({ space, ws, openDevice, openQueue, showConflict, children }: {
  children: React.ReactNode;
  space: Space; ws: Workspace; openDevice: (id?: string) => void; openQueue: (space: string) => void;
  showConflict: (item: ConflictNotice) => void;
}) {
  const [selected, setSelected] = useState('');
  const [inviting, setInviting] = useState<'device' | 'link'>();
  const openPeer = usePeerActions();
  const directed = openPeer && !space.paused ? () => openPeer({ kind: 'invite', folderId: space.id }) : undefined;
  const [checking, setChecking] = useState(false);
  const [encrypted, setEncrypted] = useState(false);
  const [savingKey, setSavingKey] = useState(false);
  const [inviteError, setInviteError] = useState('');
  const [stopping, setStopping] = useState<{ id: string; pending: boolean }>();
  const { snapshot } = ws;
  const current = ws.currentObservation;
  const batches = useLastBatches(ws, space.id);
  const devices = new Map(snapshot?.devices?.map(device => [device.id, device]));
  const rows = (space.peers ?? []).map(peer => {
    const device = devices.get(peer.deviceId);
    const state = peerProgress(space, peer, device, current ? snapshot?.observedAt : undefined);
    return { peer, device, state };
  });
  const memberIds = new Set(rows.map(row => row.peer.deviceId));
  const available = (snapshot?.devices ?? []).filter(device => !memberIds.has(device.id));
  const target = available.find(device => device.id === selected);
  const stopRow = rows.find(row => row.peer.deviceId === stopping?.id);
  const stopChanged = !stopRow || stopping?.pending !== (stopRow.state === 'invited');
  const busy = Boolean(ws.pending) || savingKey;
  const disabled = space.type === 'receiveencrypted' || busy || snapshot?.engineState !== 'ready';
  const label = space.label || space.id;
  const noCandidate = !snapshot?.devices ? '设备列表待读取' : devices.size ? '全部已配对设备均已登记分享' : '尚未配对设备';

  function closeInvite() {
    setEncrypted(false);
    setInviting(undefined);
    setSelected('');
    setInviteError('');
  }

  async function share(event: FormEvent) {
    event.preventDefault();
    if (disabled || !target) return;
    setInviteError('');
    if (encrypted && !ws.web) {
      setSavingKey(true);
      try {
        if (await desktop.replica(space.id, 'share', target.id)) {
          closeInvite(); await ws.refresh();
        }
      } catch (error) { setInviteError(String(error)); }
      finally { setSavingKey(false); }
      return;
    }
    const result = await ws.share('share_space', space.id, target.id);
    if (result.ok) closeInvite();
    else setInviteError(result.error);
  }

  return <Card title="同步信息" tip="查看本机登记的分享关系和对端索引进度。连接中断时仅保留上次观测。"
    action={<div className="sp-tools">
      {rows.length > 0 && <button type="button" className="btn" disabled={disabled} onClick={() => setChecking(true)}>同步检测</button>}
      <button className="btn sp-invite" type="button" disabled={disabled || !available.length} title={!available.length ? noCandidate : undefined} onClick={() => setInviting('device')}>邀请设备</button>
      {directed && <button className="btn sp-invite" type="button" disabled={disabled} onClick={directed}>邀请新设备</button>}
      <button className="btn sp-invite" type="button" disabled={disabled} onClick={() => setInviting('link')}>邀请链接</button>
      <ShareMenu disabled={disabled} available={available.length > 0} invite={setInviting} directed={directed} />
    </div>}>
    {space.paused && <small>本机空间已暂停，可在上方恢复同步。</small>}
    {rows.length > 0 && <div className="share-table">
      <div className="share-columns" aria-hidden="true"><span>关联设备</span><span>分享状态</span><span>连接方式</span><span>对端进度</span><span>最近观测</span></div>
      <ul aria-label="关联设备">{rows.map(({ peer, device, state }) => {
        const id = peer.deviceId;
        const name = deviceName(id, device);
        const observedAt = peer.observedAt ? new Date(peer.observedAt) : null;
        const time = observedAt && Number.isFinite(observedAt.getTime()) ? observedTime.format(observedAt) : '';
        const pending = state === 'invited';
        const cached = peer.stale || !current || !device?.connected || state === 'unknown';
        return <li className="share-columns" data-status={state} key={id}>
          <div className="share-name">
            {device ? <button type="button" className="text-btn" title={name + ' · ' + id} onClick={() => openDevice(id)}>{name}</button> : <strong>{name}</strong>}
          </div>
          <div className="share-relation">
            <span>{space.devices?.some(d => d.deviceID === id && d.encrypted) && "加密副本 · "}{shareStatus(cached && peer.observedAt ? { ...peer, stale: true } : peer)}</span>
            <button type="button" className="btn" disabled={disabled} onClick={() => setStopping({ id, pending })}>{pending ? '撤回邀请' : '停止分享'}</button>
          </div>
          <div className="share-connection" data-online={device?.connected && !device.paused}>{device ? device.connected && !device.paused
            ? deviceEvidence(device, snapshot, []).paths : deviceSyncStatus(device).label : '连接未知'}</div>
          <div className="share-progress">
            {!pending && peer.completion != null && peer.completion >= 0 && peer.completion <= 100 &&
              <progress aria-label={name + ' 同步进度'} max={100} value={peer.completion} />}
            <span className="mono" title={progressText(peer)}>{pending ? '等待接受' : state === 'complete' ? '100% · 已追平'
              : progressText(peer).split(' · ')[0] + (state === 'paused' ? ' · 已暂停' : state === 'unknown' && peer.completion != null ? ' · 待核对' : '')}</span>
            {state === 'pending' && <button className="text-btn" type="button" onClick={() => openQueue(space.id)}>队列</button>}
          </div>
          <div className="share-time">{time ? <time className="mono" dateTime={peer.observedAt}>{time}</time> : '暂无观测'}{batches.has(id) && <div>{batches.get(id)}</div>}</div>
        </li>;
      })}</ul>
    </div>}
    {!rows.length && <div className="sharing-detail">
      <span>{available.length ? '尚未分享，可邀请已配对设备或使用邀请链接。' : noCandidate}</span>
      {!available.length && (snapshot?.devices
        ? <button type="button" className="text-btn" onClick={() => openDevice()}>设备管理</button>
        : <button type="button" className="text-btn" disabled={disabled} onClick={() => void ws.refresh()}>重新读取</button>)}
    </div>}
    {children}
    {checking && <SpaceCheck space={space} ws={ws} current={current} close={() => setChecking(false)}
      openDevice={openDevice} openQueue={openQueue} showConflict={showConflict} />}
    {inviting === 'link' && <SendLinkDialog ws={ws} folderId={space.id} disabled={disabled} close={closeInvite} />}
    {inviting === 'device' && <Modal title="邀请设备加入空间" size="medium" busy={busy} onCancel={closeInvite} onSubmit={share} actions={<>
      <button type="button" className="btn" disabled={busy} onClick={closeInvite}>取消</button>
      <button type="submit" className="btn primary" disabled={!target || disabled}>{encrypted ? '导出凭据并邀请' : '发出邀请'}</button>
    </>}>
      <p><strong>{label}</strong> · 本机{space.type && space.type !== 'receiveencrypted' ? syncModeLabels[space.type] : '同步空间'}</p>
      <label className="app-modal-field">已配对设备
        <select data-dialog-focus value={target?.id ?? ''} onChange={event => setSelected(event.target.value)} disabled={disabled || !available.length}>
          <option value="">{available.length ? '选择分享设备' : noCandidate}</option>
          {available.map(device => <option value={device.id} key={device.id}>{deviceName(device.id, device)} · {device.id.split('-')[0]} · {deviceSyncStatus(device).label}</option>)}
        </select>
      </label>
      {!ws.web && <label><input type="checkbox" checked={encrypted} disabled={busy} onChange={e => setEncrypted(e.target.checked)} /> 向此设备发送加密副本</label>}
      {encrypted && <small>仅用于新建密文副本。先把明文恢复文件离线保管，切勿交给接收节点。可信端引擎配置也含解密凭据。邀请失败时仍需保管已导出的文件。</small>}
      {target && <div className="sp-confirm-path"><small>核对目标设备 ID</small><code>{target.id}</code></div>}
      <small>{target && (!target.connected || target.paused) ? '邀请会先在本机登记，建立同步连接后再发送。' : ''}请在对端的「同步空间」接受分享，选择新目录或空目录。</small>
      {inviteError && <p className="app-modal-problem" role="alert">{inviteError}</p>}
    </Modal>}
    {stopping && <PeerConfirm title={stopping.pending ? '撤回邀请' : '停止分享'}
      invalidReason={stopChanged || snapshot?.engineState !== 'ready' ? '分享状态已变化。请取消后重新核对。' : ''}
      detail={
        `确认${stopping.pending ? '撤回邀请' : '停止分享'}？仅解除本机「${label}」与「${deviceName(stopping.id, stopRow?.device)} · ${stopping.id.split('-')[0]}」的共享关系，保留双方已有文件和其他设备的分享。`}
      busy={busy} onCancel={() => setStopping(undefined)} onConfirm={async () => {
        const result = await ws.share('stop_sharing', space.id, stopping.id);
        if (result.ok) setStopping(undefined);
        return result;
      }} />}
  </Card>;
}

function currentInvite(ws: Workspace, invite: Invitation) {
  return ws.snapshot?.invitations?.find(item => item.deviceId === invite.deviceId && item.folderId === invite.folderId &&
    item.label === invite.label && item.receivedAt === invite.receivedAt && !!item.encrypted === !!invite.encrypted);
}

function AcceptSpace({ invite, ws, dismiss, accepted }: { invite: Invitation; ws: Workspace; dismiss: () => void; accepted: () => void }) {
  const [mode, setMode] = useState<SyncMode>('sendreceive');
  const [directory, setDirectory] = useState('');
  const [storage, setStorage] = useState<SpaceStorage>('default');
  const [error, setError] = useState('');
  const busy = Boolean(ws.pending);
  const source = ws.snapshot?.devices?.find(device => device.id === invite.deviceId);
  const connected = source?.connected && !source.paused;
  const invalid = useInvalidation(!currentInvite(ws, invite) || invite.remoteEncrypted ? '邀请已变化或暂不可用，请关闭后重新核对。' : '');
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !connected || invalid || ws.web && !directory.trim()) return;
    setError('');
    const result = await ws.accept(invite.folderId, invite.deviceId, invite.encrypted ? 'receiveencrypted' : mode, ws.web ? directory : undefined, storage);
    if (result.ok) accepted();
    else setError(result.error);
  }
  return <Modal title="接受空间分享" size="medium" busy={busy} onCancel={dismiss} onSubmit={submit} actions={<>
    <button className="btn" type="button" disabled={busy} onClick={dismiss}>取消</button>
    <button className="btn primary" type="submit" disabled={busy || !connected || !!invalid || ws.web && !directory.trim()}>{ws.web ? '接受分享' : '选择文件夹'}</button>
  </>}>
    <p><strong>{invite.label || invite.folderId}</strong> · 来自 {deviceName(invite.deviceId, source)}</p>
    <div className="sp-confirm-path"><small>来源设备 ID</small><code>{invite.deviceId}</code></div>
    {ws.web && <>
      <SpaceStorageSelect value={storage} onChange={setStorage} snapshot={ws.snapshot} disabled={busy}
          directory={directory} select={setDirectory} />
    </>}
    {invite.encrypted ? <p>只接收密文。请选择独立空目录，不能在此设备浏览或编辑明文。</p> : <>
    <SyncModeSelect mode={mode} change={setMode} locked={busy} allowReceive />
    <small>{mode === 'receiveonly' ? '本机修改不会向对端发送。此模式在加入后锁定。'
      : mode === 'sendonly' ? '本机只发送变更，不接收对端文件。' : '两端的文件变更和删除都会同步。'}首次接收请选择空文件夹或新建文件夹。</small></>}
    {invalid ? <small role="alert">{invalid}</small> : !connected ? <small>等待来源设备连接。</small> : null}
    {error ? <p className="app-modal-problem" role="alert">{error}</p> : null}
  </Modal>;
}

export function SpaceInvitations({ ws, onAccepted, focusOnOpen, compact }: {
  ws: Workspace; onAccepted: (id: string) => void; focusOnOpen?: boolean; compact: boolean;
}) {
  const [accepting, setAccepting] = useState<Invitation | null>(null);
  const [rejecting, setRejecting] = useState<Invitation | null>(null);
  const [expanded, setExpanded] = useState(false);
  const focusRequested = useRef(focusOnOpen);
  const section = useRef<HTMLElement>(null);
  const snapshot = ws.snapshot;
  const hasInvitations = snapshot?.engineState === 'ready' && Boolean(snapshot.invitations?.length);
  useLayoutEffect(() => {
    const overlay = section.current;
    const master = overlay?.closest<HTMLElement>('.sp-master');
    if (compact || !hasInvitations || !overlay || !master) return;
    const reserve = () => master.style.setProperty('--invite-reserve', (overlay.offsetHeight + 16) + 'px');
    const observer = new ResizeObserver(reserve);
    reserve();
    observer.observe(overlay);
    return () => {
      observer.disconnect();
      master.style.removeProperty('--invite-reserve');
    };
  }, [hasInvitations, compact]);
  useEffect(() => {
    if (!compact || !hasInvitations) setExpanded(false);
    if (!focusRequested.current || !hasInvitations) return;
    focusRequested.current = false;
    if (compact) setExpanded(true);
    else section.current?.focus();
  }, [compact, hasInvitations]);
  if (snapshot?.engineState !== 'ready') return null;
  if (!snapshot.invitations && !accepting && !rejecting) return <small className="space-invitation-status">邀请状态待读取</small>;
  if (!snapshot.invitations?.length && !accepting && !rejecting) return null;
  const devices = new Map(snapshot.devices?.map(device => [device.id, device]));
  const invitations = <ul className="sp-incoming">
      {snapshot.invitations?.map(invite => {
        const device = devices.get(invite.deviceId);
        const busy = Boolean(ws.pending);
        return <li key={JSON.stringify([invite.deviceId, invite.folderId])}>
          <span className="sp-incoming-icon"><Icon name="mail" /></span>
          <div className="sp-incoming-text">
            <div>{!compact && <strong>待接收分享</strong>}
              {invite.receivedAt && <time className="mono" dateTime={invite.receivedAt}>{new Date(invite.receivedAt).toLocaleString('zh-CN')}</time>}
            </div>
            <span>{invite.label || invite.folderId} · {deviceName(invite.deviceId, device)}</span>
            {invite.encrypted || !device?.connected || device.paused
              ? <small>{invite.encrypted ? '需加密接收' : device?.paused ? '同步已暂停' : '等待连接'}</small> : null}
          </div>
          <div className="sp-incoming-actions">
            <button className="btn primary" title="选择空文件夹或新建文件夹" disabled={busy || invite.remoteEncrypted || !device?.connected || device.paused}
              onClick={() => setAccepting(invite)}>接受</button>
            <button className="btn" disabled={busy} onClick={() => setRejecting(invite)}>拒绝</button>
          </div>
        </li>;
      })}
    </ul>;
  return <>
    {hasInvitations && (compact ? <>
      <button type="button" className="btn sp-inbox" aria-haspopup="dialog" onClick={() => setExpanded(true)}>
        <Icon name="mail" />待接收分享 <span className="mono">{snapshot.invitations?.length}</span>
      </button>
      {expanded && !accepting && !rejecting && <Modal title="待接收分享" size="medium" busy={false}
        onCancel={() => setExpanded(false)} onSubmit={event => event.preventDefault()}
        actions={<button className="btn" type="button" onClick={() => setExpanded(false)}>关闭</button>}>
        {invitations}
      </Modal>}
    </> : <section ref={section} tabIndex={-1} className="space-invitations" aria-label="待接收分享">{invitations}</section>)}
    {rejecting && <PeerConfirm title="拒绝分享" busy={Boolean(ws.pending)}
      invalidReason={currentInvite(ws, rejecting) ? '' : '邀请状态已变化，请取消后重新核对。'}
      detail={`拒绝「${deviceName(rejecting.deviceId, devices.get(rejecting.deviceId))} · ${rejecting.deviceId.split('-')[0]}」的「${rejecting.label || rejecting.folderId}」？本机会持续忽略该设备对同一空间的邀请。仅想稍后处理，请取消。`}
      onCancel={() => setRejecting(null)} onConfirm={async () => {
        const result = await ws.share('reject_space', rejecting.folderId, rejecting.deviceId);
        if (result.ok) setRejecting(null);
        return result;
      }} />}
    {accepting ? <AcceptSpace ws={ws} invite={accepting} dismiss={() => setAccepting(null)} accepted={() => {
      setAccepting(null);
      setExpanded(false);
      onAccepted(accepting.folderId);
    }} /> : null}
  </>;
}
