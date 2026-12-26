import type { Device, PeerProgress, Snapshot, Space, Status } from './model';

// Use the same unfiltered order as the content browser tabs.
export function spaceAccent(index: number) {
  return ['var(--brand)', 'var(--amber)', 'var(--green)', 'var(--purple)'][index % 4];
}

export function spaceMeter(space: Space, snapshot?: Pick<Snapshot, 'deviceId' | 'devices' | 'observedAt'> | null) {
  const { devices, observedAt, deviceId } = snapshot ?? {};
  if (space.paused || space.issue || space.state === 'source-waiting') return;
  const scan = space.scan;
  if (space.state === 'scanning' && scan && scan.total > 0 && scan.current >= 0) {
    return { label: '本机扫描', value: Math.min(100, 100 * scan.current / scan.total), done: false };
  }
  const peers = space.peers;
  if (!peers?.length || space.devices?.some(d => d.deviceID !== deviceId && !peers.some(p => p.deviceId === d.deviceID))) return;
  let value = 100, done = true;
  for (const peer of peers) {
    const state = peerProgress(space, peer, devices?.find(d => d.id === peer.deviceId), observedAt);
    if (state !== 'complete' && state !== 'pending') return;
    value = Math.min(value, peer.completion!);
    done &&= state === 'complete';
  }
  // A byte count of 100% can still have pending deletions.
  if (!done && value === 100) return;
  return { label: done ? '对端索引已追平' : '对端最低完成度', value, done };
}

const percent = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 });

export function shareStatus(peer: PeerProgress) {
  const label = { valid: '已共享', paused: '对端已暂停', notSharing: '等待对端共享', unknown: '共享状态未知' }[peer.state];
  return peer.stale ? '上次观测 · ' + label : label;
}

export function progressText(peer: PeerProgress) {
  const value = peer.completion;
  if (value == null || !Number.isFinite(value) || value < 0 || value > 100) return '进度未知';
  const progress = value < 100 && value >= 99.95 ? '<100%' : percent.format(value) + '%';
  const items = peer.needItems == null ? '待同步数未知' : peer.needItems.toLocaleString('zh-CN') + ' 项待同步';
  const deletes = peer.needDeletes == null ? '删除进度未知'
    : peer.needDeletes > 0 ? '待删除 ' + peer.needDeletes.toLocaleString('zh-CN') + ' 项' : '';
  return [progress, items, deletes].filter(Boolean).join(' · ');
}

// Compare timestamps from the same engine, never the browser and server clocks.
// The snapshot starts before the per-device reads, which share a 700 ms budget.
export function peerProgress(space: Space, peer: PeerProgress, device: Device | undefined, observedAt?: string) {
  if (space.paused || device?.paused) return 'paused';
  if (device?.id !== peer.deviceId || !device.connected || peer.stale) return 'unknown';
  const offset = Date.parse(peer.observedAt ?? '') - Date.parse(observedAt ?? '');
  if (!Number.isFinite(offset) || offset < 0 || offset >= 15000) return 'unknown';
  if (peer.state === 'notSharing') return 'invited';
  if (peer.state === 'paused') return 'paused';
  if (space.issue || space.errorsPending || !space.state || space.state === 'error' || space.state === 'unknown') return 'unknown';
  const { completion, needItems, needDeletes } = peer;
  if (peer.state !== 'valid' || completion == null || needItems == null || needDeletes == null ||
      !Number.isFinite(completion) || completion < 0 || completion > 100 ||
      !Number.isSafeInteger(needItems) || needItems < 0 || !Number.isSafeInteger(needDeletes) || needDeletes < 0) return 'unknown';
  return space.state === 'idle' && completion === 100 && needItems === 0 && needDeletes === 0 ? 'complete' : 'pending';
}

// Remote need describes outstanding index entries, not measured upload traffic.
export function pendingPeers(space: Space, devices?: Device[] | null, observedAt?: string) {
  return (space.peers ?? []).flatMap(peer => {
    const device = devices?.find(item => item.id === peer.deviceId);
    if (!device || peerProgress(space, peer, device, observedAt) !== 'pending' ||
        !(peer.needItems || peer.needDeletes)) return [];
    return [{ id: device.id, text: (device.name || device.id) + ' · ' + progressText(peer) }];
  });
}

export function queueStatus(space: Space, pending: boolean, fallback: Status): Status {
  return pending && space.state === 'idle' && !space.paused && !space.issue
    ? { tone: 'active', label: '对端待同步' } : fallback;
}

type QueueEvidence = {
  partial: boolean;
  items: { space: string; path: string; direction: string; device?: string }[];
};

// Remote need is a bounded list of paths, without version or receipt data.
export function filePeerStatus(space: Space, target: string, device: Device | undefined, observedAt: string | undefined,
  path: string, queue: QueueEvidence | undefined): Status {
  const unknown = (label: string): Status => ({ label, tone: 'neutral' });
  const waiting = (label: string): Status => ({ label, tone: 'warning' });
  const peer = space.peers?.find(item => item.deviceId === target);
  if (!peer) return unknown('目标已移出分享列表');
  if (!observedAt) return unknown('等待最新观测');
  if (space.issue || space.state === 'error') return { label: '空间异常', tone: 'issue' };
  if (space.paused) return waiting('本机空间已暂停');
  if (space.type === 'receiveonly') return unknown('只接收，不发送本机修改');
  if (device?.id !== target) return unknown('设备状态未知');
  if (device.paused) return waiting('设备已暂停');
  if (device.connected !== true) return unknown(device.connected === false ? '同步未连接' : '连接未知');
  const progress = peerProgress(space, peer, device, observedAt);
  if (progress === 'paused') return waiting('对端已暂停');
  if (progress === 'invited') return waiting('等待接受分享');
  if (progress === 'unknown') return unknown('对端进度未知');
  if (!queue) return unknown('暂无队列数据');
  const needed = queue.items.some(item => item.direction === 'send' && item.device === target &&
    item.space === space.id && item.path === path);
  if (needed) return peer.needItems === 0 ? unknown('队列与索引待复核') : waiting('对端待接收');
  if (queue.partial) return unknown('队列不完整');
  return unknown('当前队列未列出');
}

export function syncCheck(space: Space, target: string, devices: Device[] | null | undefined, observedAt: string | undefined,
  conflicts: { count: number; partial: boolean } | undefined): Status & { reason: string } {
  const peer = space.peers?.find(item => item.deviceId === target);
  const device = devices?.find(item => item.id === target);
  const unknown = (reason: string): Status & { reason: string } => ({ label: '证据不足', tone: 'neutral', reason });
  const waiting = (reason: string): Status & { reason: string } => ({ label: '仍在等待', tone: 'warning', reason });
  if (!peer) return unknown('目标设备已不在此空间的分享列表中。');
  if (space.issue || space.state === 'error') return { label: '空间异常', tone: 'issue', reason: space.issue || '请检查空间目录和引擎状态。' };
  if (space.paused) return waiting('本机空间已暂停，请恢复后再检测。');
  if (device?.paused) return waiting('已暂停与目标设备同步，请在设备管理中恢复。');
  if (device?.connected !== true) return unknown(device?.connected === false
    ? '目标设备未建立同步连接，请检查设备状态和所选通道。' : '暂时无法读取目标设备的连接状态。');
  const progress = peerProgress(space, peer, device, observedAt);
  if (progress === 'invited') return waiting('请在目标设备接受此空间的分享。');
  if (progress === 'paused') return waiting('目标设备已暂停此空间。');
  if (space.state === 'source-waiting') {
    return { label: '等待来源设备', tone: 'waiting', reason: '本机仍有内容等待接收，暂时无法确认是否已追平。' };
  }
  if (!space.state || space.state === 'unknown') return unknown('本机空间状态尚未读到。');
  if (progress === 'unknown') return unknown('缺少本轮有效进度，请重新检测。');
  if (space.state !== 'idle') return waiting('本机空间仍在处理变更，完成后将自动更新。');
  if (progress === 'pending') return waiting('目标设备尚未追平，请查看待同步项和待删除项。');
  if (space.type === 'receiveonly') {
    if (!Number.isSafeInteger(space.receiveOnlyChanged) || space.receiveOnlyChanged! < 0)
      return unknown('本机仅接收，本地修改不会发送，当前差异数未知。');
    if (space.receiveOnlyChanged) return waiting('本机有 ' + space.receiveOnlyChanged + ' 项本地修改不会发送到目标设备。');
  }
  if (conflicts?.count) return waiting('本机发现近期冲突副本，请先核对。');
  if (!conflicts || conflicts.partial) return unknown('近期冲突记录未完整读取。');
  return { label: '对端索引已追平', tone: 'good', reason: space.type === 'receiveonly'
    ? '本机仅接收，本地修改不会发送到目标设备。' : '本次观测没有待同步或待删除项。' };
}
