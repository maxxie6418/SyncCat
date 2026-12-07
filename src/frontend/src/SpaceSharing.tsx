import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { deviceStatus, nativePathLabel } from './model';
import type { Device, PeerProgress, Space } from './model';
import { PeerConfirm } from './PeerConfirm';
import { Modal } from './Modal';
import { SendLinkInvite } from './LinkInvites';
import { SpaceStorageSelect } from './SpaceStorageSelect';
import { SyncModeSelect } from './SyncModeSettings';
import type { Invitation, SpaceStorage, SyncMode } from './model';
import { Badge, Card, Icon } from './ui';
import type { Workspace } from './useWorkspace';

const percent = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 });
const observedTime = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'short', timeStyle: 'short' });

function deviceName(id: string, device?: Device) {
  return device?.name || '设备 ' + id.split('-')[0];
}

function shareStatus(peer: PeerProgress) {
  if (peer.state === 'valid') return '已共享';
  if (peer.state === 'notSharing') return '等待对端共享';
  if (peer.state === 'paused') return '对端已暂停';
  return '共享状态未知';
}

function progressText(peer: PeerProgress) {
  if (peer.completion == null || peer.needItems == null) return '进度未知';
  return `${percent.format(peer.completion)}% · ${peer.needItems.toLocaleString('zh-CN')} 项待同步`;
}

export function SpaceSharing({ space, ws, openActivity }: { space: Space; ws: Workspace; openActivity: (id: string) => void }) {
  const [selected, setSelected] = useState('');
  const [inviting, setInviting] = useState(false);
  const [inviteError, setInviteError] = useState('');
  const [stopping, setStopping] = useState<PeerProgress | null>(null);
  const peers = space.peers ?? [];
  const devices = new Map(ws.snapshot?.devices?.map(device => [device.id, device]));
  const memberIds = new Set(peers.map(peer => peer.deviceId));
  const available = (ws.snapshot?.devices ?? []).filter(device => !memberIds.has(device.id));
  const target = available.find(device => device.id === selected);
  const busy = Boolean(ws.pending);
  const ready = ws.snapshot?.engineState === 'ready';
  const disabled = busy || !ready;
  const stopTitle = stopping?.state === 'notSharing' ? '撤回邀请' : '停止分享';

  function closeInvite() {
    setInviting(false);
    setSelected('');
    setInviteError('');
  }

  async function share(event: FormEvent) {
    event.preventDefault();
    if (disabled || !target) return;
    setInviteError('');
    const result = await ws.share('share_space', space.id, target.id);
    if (result.ok) closeInvite();
    else setInviteError(result.error);
  }

  return <Card title="同步信息" tip="查看关联设备的分享状态、当前路径和同步进度。"
    action={<div className="sp-tools">
      <button type="button" className="btn" disabled={disabled || !available.length} onClick={() => setInviting(true)}>邀请设备</button>
      <SendLinkInvite ws={ws} folderId={space.id} disabled={disabled} />
    </div>}>
    {peers.length ? <ul className="peer-rows">
      {peers.map(peer => {
        const device = devices.get(peer.deviceId);
        const observedAt = peer.observedAt ? new Date(peer.observedAt) : null;
        const time = observedAt && Number.isFinite(observedAt.getTime()) ? observedTime.format(observedAt) : '';
        const action = peer.state === 'notSharing' ? '撤回邀请' : '停止分享';
        return <li key={peer.deviceId}>
          <div className="peer-name">
            <strong>{deviceName(peer.deviceId, device)}</strong>
            <span>{peer.stale ? '上次' : ''}{shareStatus(peer)} · <span className="mono">{progressText(peer)}</span></span>
            {peer.stale && time ? <span>最近观测 <time className="mono" dateTime={peer.observedAt}>{time}</time></span> : null}
          </div>
          {device ? <div className="peer-path"><Badge status={deviceStatus(device)} />{device.connected ? <span>{nativePathLabel(device.path)}</span> : null}</div> : null}
          <button className="btn danger" disabled={disabled} onClick={() => setStopping(peer)}>{action}</button>
        </li>;
      })}
    </ul> : <p className="sharing-detail">此空间尚未分享。</p>}
    {inviting && <Modal title="邀请设备加入空间" busy={busy} onCancel={closeInvite} onSubmit={share} actions={<>
      <button type="button" className="btn" disabled={busy} onClick={closeInvite}>取消</button>
      <button type="submit" className="btn primary" disabled={!target || disabled}>发出邀请</button>
    </>}>
      <p>{space.label || space.id}</p>
      <label className="app-modal-field">已配对设备
        <select autoFocus value={target?.id ?? ''} onChange={event => setSelected(event.target.value)} disabled={disabled || !available.length}>
          <option value="">{available.length ? '选择分享设备' : '暂无可邀请设备'}</option>
          {available.map(device => <option value={device.id} key={device.id}>{deviceName(device.id, device)}</option>)}
        </select>
      </label>
      {inviteError && <p className="app-modal-problem" role="alert">{inviteError}</p>}
    </Modal>}
    <div className="space-activity">
      <div className="card-head"><h3>文件活动记录</h3>
        <button className="btn" type="button" disabled={!ws.snapshot?.activityAvailable} onClick={() => openActivity(space.id)}>全部活动</button></div>
    </div>
    {stopping ? <PeerConfirm title={stopTitle} detail={`停止向「${deviceName(stopping.deviceId, devices.get(stopping.deviceId))}」分享此空间。双方已有文件保留。`}
      busy={busy} confirmDisabled={!ready} onCancel={() => setStopping(null)} onConfirm={async () => {
        const result = await ws.share('stop_sharing', space.id, stopping.deviceId);
        if (result.ok) setStopping(null);
        return result;
      }} /> : null}
  </Card>;
}

function AcceptSpace({ invite, ws, dismiss, accepted }: { invite: Invitation; ws: Workspace; dismiss: () => void; accepted: () => void }) {
  const [mode, setMode] = useState<SyncMode>('sendreceive');
  const [directory, setDirectory] = useState('');
  const [storage, setStorage] = useState<SpaceStorage>('default');
  const [error, setError] = useState('');
  const busy = Boolean(ws.pending);
  const connected = ws.snapshot?.devices?.some(device => device.id === invite.deviceId && device.connected);
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !connected) return;
    setError('');
    const result = await ws.accept(invite.folderId, invite.deviceId, mode, ws.web ? directory : undefined, storage);
    if (result.ok) accepted();
    else setError(result.error);
  }
  return <Modal title="接受空间分享" busy={busy} onCancel={dismiss} onSubmit={submit} actions={<>
    <button className="btn" type="button" disabled={busy} onClick={dismiss}>取消</button>
    <button className="btn primary" type="submit" disabled={busy || !connected || ws.web && !directory}>{ws.web ? '接受分享' : '选择文件夹'}</button>
  </>}>
    <p>{invite.label}</p>
    {ws.web && <>
      <SpaceStorageSelect value={storage} onChange={setStorage} available={ws.snapshot?.nasStorage} disabled={busy} />
      <label className="app-modal-field">服务器目录名<input required maxLength={120} value={directory} onChange={event => setDirectory(event.target.value)} /></label>
    </>}
    <SyncModeSelect mode={mode} change={setMode} locked={busy} allowReceive />
    {mode === 'receiveonly' ? <small>本机修改不会向对端发送。此模式在加入后锁定。</small> : null}
    {!connected ? <small>等待来源设备连接。</small> : null}
    {error ? <p className="app-modal-problem" role="alert">{error}</p> : null}
  </Modal>;
}

export function SpaceInvitations({ ws, onAccepted, focusOnOpen }: { ws: Workspace; onAccepted: (id: string) => void; focusOnOpen?: boolean }) {
  const [accepting, setAccepting] = useState<Invitation | null>(null);
  const section = useRef<HTMLElement>(null);
  const snapshot = ws.snapshot;
  const hasInvitations = snapshot?.engineState === 'ready' && Boolean(snapshot.invitations?.length);
  useLayoutEffect(() => {
    const overlay = section.current;
    const master = overlay?.parentElement;
    if (!hasInvitations || !overlay || !master) return;
    const reserve = () => master.style.setProperty('--invite-reserve', (overlay.offsetHeight + 8) + 'px');
    const observer = new ResizeObserver(reserve);
    reserve();
    observer.observe(overlay);
    return () => {
      observer.disconnect();
      master.style.removeProperty('--invite-reserve');
    };
  }, [hasInvitations]);
  useEffect(() => {
    if (focusOnOpen && hasInvitations) section.current?.focus();
  }, [focusOnOpen, hasInvitations]);
  if (snapshot?.engineState !== 'ready') return null;
  if (!snapshot.invitations) return <small className="space-invitation-status">邀请状态待读取</small>;
  if (!snapshot.invitations.length && !accepting) return null;
  const devices = new Map(snapshot.devices?.map(device => [device.id, device]));
  return <section ref={section} tabIndex={-1} className="space-invitations" aria-label="待接收分享">
    <ul className="peer-rows">
      {snapshot.invitations.map(invite => {
        const device = devices.get(invite.deviceId);
        const busy = Boolean(ws.pending);
        return <li key={JSON.stringify([invite.deviceId, invite.folderId])}>
          <span className="notice-icon tone-warning"><Icon name="mail" /></span>
          <div className="peer-name">
            <strong>待接收分享</strong>
            <span title={invite.label}>{invite.label || invite.folderId} · {deviceName(invite.deviceId, device)}{invite.encrypted ? ' · 需加密接收' : device?.connected ? '' : ' · 等待连接'}
              {invite.receivedAt ? <> · <time dateTime={invite.receivedAt}>{new Date(invite.receivedAt).toLocaleString('zh-CN')}</time></> : null}
            </span>
          </div>
          <div className="peer-buttons">
            <button className="btn primary" title="选择空文件夹或新建文件夹" disabled={busy || invite.encrypted || !device?.connected}
              onClick={() => setAccepting(invite)}>接受</button>
            <button className="btn" disabled={busy} onClick={() => void ws.share('reject_space', invite.folderId, invite.deviceId)}>拒绝</button>
          </div>
        </li>;
      })}
    </ul>
    {accepting ? <AcceptSpace ws={ws} invite={accepting} dismiss={() => setAccepting(null)} accepted={() => {
      setAccepting(null);
      onAccepted(accepting.folderId);
    }} /> : null}
  </section>;
}
