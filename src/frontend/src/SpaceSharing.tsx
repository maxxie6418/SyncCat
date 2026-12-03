import { useState } from 'react';
import type { FormEvent } from 'react';
import { deviceStatus, nativePathLabel } from './model';
import type { Device, PeerProgress, Space } from './model';
import { PeerConfirm } from './PeerConfirm';
import { Modal } from './Modal';
import { SyncModeSelect } from './SyncModeSettings';
import type { Invitation, SyncMode } from './model';
import { Badge, Card } from './ui';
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

export function SpaceSharing({ space, ws }: { space: Space; ws: Workspace }) {
  const [selected, setSelected] = useState('');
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

  async function share(event: FormEvent) {
    event.preventDefault();
    if (disabled || !target) return;
    if ((await ws.share('share_space', space.id, target.id)).ok) setSelected('');
  }

  return <Card title="关联设备">
    {peers.length ? <ul className="peer-rows">
      {peers.map(peer => {
        const device = devices.get(peer.deviceId);
        const observedAt = peer.observedAt ? new Date(peer.observedAt) : null;
        const time = observedAt && Number.isFinite(observedAt.getTime()) ? observedTime.format(observedAt) : '';
        const action = peer.state === 'notSharing' ? '撤回邀请' : '停止分享';
        return <li key={peer.deviceId}>
          <div className="peer-name">
            <strong>{deviceName(peer.deviceId, device)}</strong>
            <span>{peer.stale ? '上次' : ''}{shareStatus(peer)} · {progressText(peer)}</span>
            {peer.stale && time ? <span>最近观测 {time}</span> : null}
          </div>
          {device ? <div className="peer-path"><Badge status={deviceStatus(device)} />{device.connected ? <span>{nativePathLabel(device.path)}</span> : null}</div> : null}
          <button className="btn danger" disabled={disabled} onClick={() => setStopping(peer)}>{action}</button>
        </li>;
      })}
    </ul> : <p className="sharing-detail">此空间尚未分享。</p>}
    {available.length ? <form className="share-form" onSubmit={share}>
      <select aria-label="选择分享设备" className="btn" value={target?.id ?? ''} onChange={event => setSelected(event.target.value)} disabled={disabled}>
        <option value="">选择分享设备</option>
        {available.map(device => <option value={device.id} key={device.id}>{deviceName(device.id, device)}</option>)}
      </select>
      <button className="btn primary" type="submit" disabled={disabled || !target}>发出邀请</button>
    </form> : null}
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
  const [error, setError] = useState('');
  const busy = Boolean(ws.pending);
  const connected = ws.snapshot?.devices?.some(device => device.id === invite.deviceId && device.connected);
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !connected) return;
    setError('');
    const result = await ws.accept(invite.folderId, invite.deviceId, mode);
    if (result.ok) accepted();
    else setError(result.error);
  }
  return <Modal title="接受空间分享" busy={busy} onCancel={dismiss} onSubmit={submit} actions={<>
    <button className="btn" type="button" disabled={busy} onClick={dismiss}>取消</button>
    <button className="btn primary" type="submit" disabled={busy || !connected}>选择文件夹</button>
  </>}>
    <p>{invite.label}</p>
    <SyncModeSelect mode={mode} change={setMode} locked={busy} allowReceive />
    {mode === 'receiveonly' ? <small>本机修改不会向对端发送。此模式在加入后锁定。</small> : null}
    {!connected ? <small>等待来源设备连接。</small> : null}
    {error ? <p className="app-modal-problem" role="alert">{error}</p> : null}
  </Modal>;
}

export function SpaceInvitations({ ws, onAccepted }: { ws: Workspace; onAccepted: (id: string) => void }) {
  const [accepting, setAccepting] = useState<Invitation | null>(null);
  const snapshot = ws.snapshot;
  if (snapshot?.engineState !== 'ready') return null;
  if (!snapshot.invitations) return <div className="space-invitations sharing-detail">邀请状态待读取</div>;
  if (!snapshot.invitations.length && !accepting) return null;
  const devices = new Map(snapshot.devices?.map(device => [device.id, device]));
  return <section className="space-invitations" aria-label="待接收分享">
    <h3>待接收分享</h3>
    <ul className="peer-rows">
      {snapshot.invitations.map(invite => {
        const device = devices.get(invite.deviceId);
        const busy = Boolean(ws.pending);
        return <li key={JSON.stringify([invite.deviceId, invite.folderId])}>
          <div className="peer-name">
            <strong title={invite.label}>{invite.label}</strong>
            <span>{deviceName(invite.deviceId, device)}{invite.encrypted ? ' · 需加密接收' : device?.connected ? '' : ' · 等待连接'}</span>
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
