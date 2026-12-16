import { useEffect, useState } from 'react';
import { Modal } from './Modal';
import { deviceEvidence, deviceSyncStatus, spaceStatus, type Space } from './model';
import { progressText, syncCheck } from './spaceProgress';
import { Badge } from './ui';
import { useConflicts, type ConflictNotice } from './useConflicts';
import type { Workspace } from './useWorkspace';

export function SpaceCheck({ ws, space, current, close, openDevice, openQueue, showConflict }: {
  ws: Workspace; space: Space; current: boolean; close: () => void;
  openDevice: (id?: string) => void; openQueue: (space: string) => void; showConflict: (item: ConflictNotice) => void;
}) {
  const { snapshot, refresh } = ws;
  const [target, setTarget] = useState(space.peers?.[0]?.deviceId ?? '');
  const [baseline, setBaseline] = useState(snapshot);
  const [revision, setRevision] = useState(0);
  const [scanError, setScanError] = useState('');
  const [scanning, setScanning] = useState(false);
  // A scan can discover new conflicts. Invalidate the pre-scan result before
  // showing a verdict for the first idle observation.
  const peer = space.peers?.find(item => item.deviceId === target);
  const device = snapshot?.devices?.find(item => item.id === target);
  const conflicts = useConflicts(ws, JSON.stringify([revision, target, space.id, space.state, space.paused, space.issue,
    device?.connected, device?.paused, peer?.state, peer?.stale]), current);
  const reports = conflicts.value?.items.filter(item => item.space === space.id);
  const observed = peer?.observedAt && new Date(peer.observedAt);
  const busy = Boolean(ws.pending) || scanning;
  const checking = busy || (current && (baseline === snapshot || (snapshot?.activityAvailable && !conflicts.value && !conflicts.error)));
  const result = syncCheck(space, target, snapshot?.devices, current ? snapshot?.observedAt : undefined,
    conflicts.value && { count: reports?.length ?? 0, partial: conflicts.value.partial });

  // Use a new reading on entry, after a scan and when returning from the background.
  // Scans are asynchronous. The snapshot returned on submission is not a completion signal.
  useEffect(() => {
    void refresh();
    function resume() {
      if (!document.hidden) setRevision(value => value + 1);
    }
    document.addEventListener('visibilitychange', resume);
    return () => document.removeEventListener('visibilitychange', resume);
  }, [refresh]);

  async function check(scan: boolean) {
    if (busy) return;
    if (scan) {
      setScanning(true);
      const response = await ws.scan(space.id);
      setScanning(false);
      setScanError(response.ok ? '' : response.error);
      if (!response.ok) return;
      setBaseline(response.snapshot);
    } else {
      setBaseline(snapshot);
      setScanError('');
    }
    setRevision(value => value + 1);
    await refresh();
  }

  return <Modal title="同步检测" size="medium" className="space-check" busy={scanning} onCancel={close}
    onSubmit={event => { event.preventDefault(); void check(false); }}
    actions={<>
      <button className="btn" type="button" onClick={() => void check(true)} disabled={busy || space.paused}>扫描并复检</button>
      <button className="btn primary" type="submit" disabled={busy}>重新检测</button>
    </>}>
    <label className="app-modal-field">目标设备 · {space.label || space.id}
      <select data-dialog-focus value={target} disabled={scanning} onChange={event => setTarget(event.target.value)}>
        {!peer && <option value={target} disabled>原目标已不在分享列表</option>}
        {space.peers?.map(item => {
          const name = snapshot?.devices?.find(value => value.id === item.deviceId)?.name;
          return <option key={item.deviceId} value={item.deviceId}>{name || '设备'} · {item.deviceId.split('-')[0]}</option>;
        })}
      </select>
    </label>
    <div className="check-verdict" role="status">
      {checking ? '正在读取本次同步状态…' : !current ? '观测已过期，请重新检测。' : scanError ? <p className="app-modal-problem">{scanError}</p>
        : <><Badge status={result} /><span>{result.reason}</span></>}
    </div>
    <dl className="check-facts">
      <div><dt>本机空间</dt><dd><Badge status={spaceStatus(space)} />
        <button type="button" className="text-btn" disabled={busy} onClick={() => openQueue(space.id)}>查看队列</button></dd></div>
      <div><dt>同步连接</dt><dd>{current && device && peer ? <>
        <Badge status={deviceSyncStatus(device)} />
        {current && device.connected && !device.paused && <span>{deviceEvidence(device, snapshot, []).paths}</span>}
        <button type="button" className="text-btn" disabled={busy} onClick={() => openDevice(device.id)}>设备详情</button>
      </> : '未知'}</dd></div>
      <div><dt>对端索引</dt><dd>{peer ? <>{(peer.stale || !current) && '上次观测 · '}{progressText(peer)}</> : '未知'}
        {observed && Number.isFinite(observed.getTime()) && <time className="mono">{observed.toLocaleString('zh-CN')}</time>}</dd></div>
      <div><dt>近期冲突</dt><dd>{reports?.length
        ? <button type="button" className="text-btn" disabled={busy} onClick={() => showConflict(reports[0])}>查看冲突（{reports.length}）</button>
        : conflicts.error || !current || !snapshot?.activityAvailable ? '无法读取' : !reports ? '读取中…'
        : conflicts.value?.partial ? '记录不完整' : '近 30 天可见记录中未发现'}
        {!!reports?.length && conflicts.value?.partial && '仅部分记录'}</dd></div>
    </dl>
    <small className="muted">检测整个空间的索引和本机可见冲突。单个文件是否已在对端落盘仍需另行核对。</small>
  </Modal>;
}
