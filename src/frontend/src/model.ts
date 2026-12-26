export interface Space {
  priorityCandidate?: boolean;
  priorityUntil?: number;
  devices?: {deviceID: string; encrypted?: boolean}[];
  errorCount?: number;
  errorsPending?: boolean;
  watchFailed?: boolean;
  watchRecovered?: number;
  scan?: { current: number; total: number; rate: number };
  containerPath?: string;
  storage?: SpaceStorage;
  id: string;
  label: string;
  path: string;
  paused: boolean;
  type?: SyncMode | 'receiveencrypted';
  state: string;
  issue?: string;
  receiveOnlyChanged?: number;
  localFiles?: number;
  localBytes?: number;
  peers?: PeerProgress[];
  fsWatcherEnabled?: boolean;
  rescanIntervalS?: number;
}

export type SyncMode = 'sendreceive' | 'sendonly' | 'receiveonly';

export const syncModeLabels: Record<SyncMode, string> = {
  sendreceive: '双向同步',
  sendonly: '只发送',
  receiveonly: '只接收',
};

export interface Device {
  discoveredAt?: number;
  id: string;
  // The service resolves the display name. Only alias is editable on this node.
  name: string;
  alias?: string;
  reportedName?: string;
  paused: boolean;
  connected?: boolean;
  tailnetBound?: boolean;
  tailnetAutoBound?: boolean;
  tailnetAutoBlocked?: boolean;
  tailnetOnline?: boolean;
  tailnetProbe?: 'checking' | 'reachable' | 'unconfirmed';
  path?: 'tcp' | 'quic' | 'relay' | 'tailnet';
  selectedRoute?: 'native' | 'tailnet';
  lastConnectedAt?: string;
  engineVersion?: string;
  engineVersionAt?: string;
  paths?: NonNullable<Device['path']>[];
  address?: string;
  connections?: { path?: Device['path']; startedAt: string; inBytesTotal: number; outBytesTotal: number }[];
}

export interface ExitObservation {
  channel: NonNullable<Device['path']> | '';
  target: string;
  targetIp?: string;
  tailnetTransport?: 'direct' | 'peer-relay' | 'derp';
  tailnetRegion?: string;
  executable: string;
  pid: number;
  observedAt: string;
  connectionStarted: string;
  tcpSocketMatched: boolean;
  proxySocketMatched?: boolean;
  routeInterface?: string;
  systemProxy?: boolean;
  explicitProxy?: string;
  exit: 'unknown' | 'explicit-proxy' | 'loopback';
}

// A manual assessment belongs only to the inspected sample in this window.
export type ExitCheck = ExitObservation & { manual?: 'direct' | 'proxied' };

export function exitLabel(record: ExitCheck) {
  if (record.exit === 'loopback') return '本机环回';
  if (record.manual === 'direct') return '本机直出（人工核对）';
  if (record.manual === 'proxied') return '经代理转发（人工核对）';
  return '出口未知';
}

// targetIp is the unwrapped address parsed by Go. Never propose the proxy itself
// or a local, scoped or unverified address as a remote destination rule.
export function exitTarget(record: ExitObservation) {
  const ip = record.targetIp;
  if (!ip || !record.channel || record.exit === 'loopback' || record.target.includes('%') || !/^[0-9a-f:.]+$/i.test(ip)) return;
  const v6 = ip.includes(':');
  const host = v6 ? '[' + ip + ']' : ip;
  try {
    if (new URL('http://' + host).hostname !== host) return;
  } catch { return; }
  if (!record.target.startsWith(host + ':') || ip === '::1' || ip === '::' || /^(127|0)\./.test(ip)) return;
  const port = record.target.slice(host.length + 1);
  if (!/^\d+$/.test(port) || Number(port) < 1 || Number(port) > 65535) return;
  if (record.explicitProxy?.startsWith(host + ':')) return;
  return ip;
}

export function directAddressRule(ip: string) {
  return ip.includes(':') ? 'IP-CIDR6,' + ip + '/128,DIRECT,no-resolve' : 'IP-CIDR,' + ip + '/32,DIRECT,no-resolve';
}

export function observedTailnetTransport(deviceId: string, observation?: ObservationStatus) {
  if (observation?.gap || observation?.disabled) return undefined;
  const paths = new Set(observation?.paths.filter(link => link.deviceId === deviceId && link.channel === 'tailnet').map(link => link.path));
  const [path] = paths;
  return paths.size === 1 && (path === 'direct' || path === 'peer-relay' || path === 'derp') ? path : undefined;
}

// An outer Tailnet sample must belong to the current connection generation.
// Parallel links carry no stable observation ID, so never assign mixed paths by index.
export function currentNetworkLinks(device: Device, observation?: ObservationStatus, observedAt?: string) {
  if (!device.connected || device.paused) return [];
  const links = device.connections?.length ? device.connections.map(link => ({ path: link.path, link }))
    : (device.paths?.length ? device.paths : [device.path]).map(path => ({ path, link: undefined }));
  const tailnet = links.filter(item => item.path === 'tailnet');
  const at = observation?.at ?? 0;
  const age = observedAt ? Date.parse(observedAt) - at : Infinity;
  const samples = observation?.paths.filter(item => item.deviceId === device.id && item.channel === 'tailnet');
  const matched = at > 0 && age >= 0 && age < 15_000 && tailnet.length === samples?.length &&
    tailnet.every(({ link }) => link && Date.parse(link.startedAt) > 0 && Date.parse(link.startedAt) <= at);
  const transport = matched ? observedTailnetTransport(device.id, observation) : undefined;
  return links.map(({ path, link }) => ({ path, link, transport: path === 'tailnet' ? transport : undefined }));
}

export function canReviewExit(record: ExitObservation, device: Device, observation?: ObservationStatus) {
  const primary = device.connections?.[0];
  return !!primary && !!exitTarget(record) && !!record.executable && record.pid > 0 && !observation?.gap &&
    Date.parse(record.connectionStarted) > 0 && primary.startedAt === record.connectionStarted && primary.path === record.channel;
}

export function isCurrentExitObservation(record: ExitCheck | undefined, device: Device, observation?: ObservationStatus): record is ExitCheck {
  const primary = device.connections?.[0];
  if (record?.manual && !canReviewExit(record, device, observation)) return false;
  if (record?.channel === 'tailnet' && (observation?.at ?? 0) > Date.parse(record.observedAt)) {
    const expected = observedTailnetTransport(device.id, observation);
    if (observation?.gap || expected !== record.tailnetTransport) return false;
  }
  return !!record && !device.paused && device.connected === true && (record.channel || undefined) === device.path &&
    (!primary || (record.connectionStarted === primary.startedAt && primary.path === device.path)) &&
    (record.channel === 'tailnet' || record.target === (device.address ?? ''));
}

export interface PendingDevice {
  id: string;
  name: string;
  receivedAt?: string;
}

export interface Invitation {
  folderId: string;
  deviceId: string;
  label: string;
  encrypted?: boolean;
  remoteEncrypted?: boolean;
  receivedAt?: string;
}

export interface PeerProgress {
  deviceId: string;
  state: 'unknown' | 'valid' | 'paused' | 'notSharing';
  completion?: number;
  needItems?: number;
  needDeletes?: number;
  observedAt?: string;
  stale?: boolean;
}

export type SpaceStorage = 'default' | 'nas';

export interface Snapshot {
  peerSessions?: boolean;
  peerRequests?: number;
  listenerChanged?: number;
  appVersion: string;
  expectedEngineVersion: string;
  engineVersion: string;
  engineState: 'starting' | 'ready' | 'unavailable';
  deviceId: string;
  deviceName?: string;
  networkState?: 'online' | 'offline' | 'limited' | 'unknown';
  localInterfaces?: { name: string; addresses: string[] }[];
  dataPorts?: string[];
  engineStartedAt?: string;
  engineMemoryBytes?: number;
  engineUsage?: ObservationUsage;
  onlineDeviceCount?: number;
  traffic?: { at: string; inBytesTotal: number; outBytesTotal: number };
  observedAt: string;
  error: string;
  spaces: Space[];
  nasStorage?: boolean;
  nasHostRoot?: string;
  volumeHostRoot?: string;
  volumeName?: string;
  transferPaused?: boolean;
  devices?: Device[] | null;
  pendingDevices?: PendingDevice[] | null;
  pairingClosesAt?: number;
  invitations?: Invitation[] | null;
  observation?: ObservationStatus;
  tailnetVersion?: string;
  activityAvailable?: boolean;
  activityRetention?: RetentionLimit;
  configDirectory?: string;
  dataDirectory?: string;
}

export interface RetentionLimit { days: number; bytes: number }

export interface ObservationPath {
  deviceId: string;
  channel: string;
  path: string;
}

export interface ResourceHour {
  at: number;
  seconds: number;
  cpu?: number;
  memory?: number;
  read?: number;
  write?: number;
}

export interface ObservationStatus {
  resources?: { hours: ResourceHour[]; mean: ResourceHour };
  at?: number;
  paths: ObservationPath[];
  gap?: string;
  writeGap: boolean;
  disabled: boolean;
  session?: { deviceId: string; startedAt: number; expiresAt: number };
  lastEnd?: { at: number; reason: string };
  retention?: Record<'regular' | 'diagnostic', RetentionLimit>;
}

export interface ObservationUsage {
  cpuMillis?: number;
  workingSetBytes?: number;
  readBytes?: number;
  writtenBytes?: number;
}

export interface ObservationRecord {
  at: number;
  kind: string;
  device?: string;
  channel?: string;
  path?: string;
  reason?: string;
  inBytes?: number;
  outBytes?: number;
  intervalMs?: number;
  agent?: ObservationUsage;
  engine?: ObservationUsage;
}

export interface ObservationCursor { segment: number; before: number }

export interface ObservationQuery {
  connectionsOnly?: boolean;
  mode: 'regular' | 'diagnostic';
  deviceId?: string;
  from: number;
  to: number;
  cursor?: ObservationCursor;
}

export interface ObservationPage {
  records: ObservationRecord[];
  next?: ObservationCursor;
  gap: boolean;
  writeGap?: boolean;
}

export interface AddSpaceResult extends Snapshot {
  spaceId: string;
  created: boolean;
}

export interface TailnetStatus {
  enabled: boolean;
  state: 'off' | 'starting' | 'needsLogin' | 'needsApproval' | 'connected' | 'expired' | 'unavailable';
  authorizationReady?: boolean;
  node?: string;
  address?: string;
  problem?: string;
}

export type RouteStrategy = 'auto-native' | 'auto-tailnet' | 'lan-native' | 'lan-tailnet';
export interface DeviceNetwork {
  discovery?: number;
  probe?: 'reachable' | 'unconfirmed' | 'unavailable';
  authorized: boolean;
  node?: string;
  name?: string;
  bound: boolean;
  tailnetAutoBound?: boolean;
  tailnetAutoBlocked?: boolean;
  route: 'native' | 'tailnet';
  strategy?: RouteStrategy;
  strategyState?: string;
  strategyReason?: string;
  lanEvidence?: string;
  lanVerified?: boolean;
  peers: { id: string; name: string; address: string; online: boolean }[];
}

export interface RateLimits {
  maxSendKbps: number;
  maxRecvKbps: number;
}

export type Tone = 'neutral' | 'good' | 'active' | 'warning' | 'error' | 'issue' | 'waiting';
export interface Status {
  label: string;
  tone: Tone;
}

export function deviceSyncStatus(device: Device): Status {
  if (device.paused) return { label: '同步已暂停', tone: 'warning' };
  if (device.connected === true) return { label: '同步已连接', tone: 'good' };
  if (device.connected === false) return { label: '同步未连接', tone: 'neutral' };
  return { label: '同步状态未知', tone: 'neutral' };
}

export function tailnetPresenceStatus(device: Device): Status | null {
  if (device.tailnetBound !== true) return null;
  if (device.tailnetProbe === 'reachable') return { label: 'Tailnet 有回应', tone: 'good' };
  if (device.tailnetOnline === true) return { label: 'Tailnet 在线', tone: 'good' };
  if (device.tailnetOnline === false) return { label: 'Tailnet 离线', tone: 'neutral' };
  return { label: 'Tailnet 状态未知', tone: 'neutral' };
}

export function nativePathLabel(path?: Device['path']) {
  switch (path) {
    case 'tcp': return 'TCP 直连';
    case 'quic': return 'QUIC 直连';
    case 'relay': return 'Syncthing 中继';
    case 'tailnet': return 'Tailnet';
    default: return '未知';
  }
}

interface Counter { received: number; sent: number }
interface PeerCounter extends Counter { connections: string; links: Record<string, Counter> }
export interface TrafficSample extends Counter {
  engine: string; time: number; peers: Record<string, PeerCounter>; cpuMillis?: number; memory?: number;
  readBytes?: number; writtenBytes?: number;
}
type DeviceLink = NonNullable<Device['connections']>[number];

function linkKey(link: DeviceLink) {
  return `${link.path ?? ''}/${link.startedAt}`;
}

export function linkCounters(connections: DeviceLink[]) {
  const counts = new Map<string, number>();
  for (const link of connections) {
    const key = linkKey(link);
    counts.set(key, (counts.get(key) ?? 0) + 1);
  }
  return Object.fromEntries(connections.flatMap(link => {
    const key = linkKey(link);
    return counts.get(key) === 1 ? [[key, { received: link.inBytesTotal, sent: link.outBytesTotal }]] : [];
  }));
}

// Both timestamps come from the node. Snapshot assembly can start before counters are read.
export function freshTraffic(snapshot: Snapshot | null): snapshot is Snapshot & { traffic: NonNullable<Snapshot['traffic']> } {
  return snapshot?.engineState === 'ready' && !!snapshot.traffic &&
    Math.abs(Date.parse(snapshot.observedAt) - Date.parse(snapshot.traffic.at)) < 15_000;
}

function linkTrafficRate(snapshot: Snapshot | null, samples: TrafficSample[], peerId: string, link: DeviceLink) {
  const before = samples.at(-2);
  const current = samples.at(-1);
  if (!before || !current || !freshTraffic(snapshot) || current.time !== Date.parse(snapshot.traffic.at) ||
    current.time <= before.time || current.time - before.time >= 15_000) return undefined;
  if (!(Date.parse(link.startedAt) > 0 && Date.parse(link.startedAt) <= before.time)) return undefined;
  const key = linkKey(link);
  const previousLink = before.peers[peerId]?.links[key];
  const currentLink = current.peers[peerId]?.links[key];
  if (!previousLink || !currentLink || ![previousLink.received, previousLink.sent, currentLink.received, currentLink.sent].every(Number.isFinite) ||
      currentLink.received < previousLink.received || currentLink.sent < previousLink.sent) return undefined;
  const seconds = (current.time - before.time) / 1000;
  return { incoming: (currentLink.received - previousLink.received) / seconds, outgoing: (currentLink.sent - previousLink.sent) / seconds };
}

export function observedPathLabel(channel?: string, path?: string) {
  if (channel === 'tailnet') {
    if (path === 'direct') return 'Tailnet · 直连';
    if (path === 'derp') return 'Tailnet · DERP';
    if (path === 'peer-relay') return 'Tailnet · Peer Relay';
    return 'Tailnet · 路径未知';
  }
  if (path === 'tcp' || path === 'quic' || path === 'relay') return nativePathLabel(path);
  return channel === 'native' ? '原生 · 路径未知' : '未知';
}

// A selected route is a preference. Only comparable counters from a concrete
// connection can establish traffic on a path, never delivery of a particular file.
export function deviceEvidence(device: Device, snapshot: Snapshot | null, samples: TrafficSample[]) {
  const observation = snapshot?.observation;
  const links = currentNetworkLinks(device, observation, snapshot?.observedAt).map(item => {
    const rate = item.link && linkTrafficRate(snapshot, samples, device.id, item.link);
    const active = rate && (rate.incoming > 0 || rate.outgoing > 0);
    const label = item.path === 'tailnet' ? observedPathLabel('tailnet', item.transport) : nativePathLabel(item.path);
    const at = item.transport && observation?.at ? new Date(observation.at).toISOString() : snapshot?.observedAt;
    return { ...item, rate, label, active, at };
  });
  const active = links.filter(item => item.active);
  const names = (rows: typeof links) => rows.map(row => row.label).join(' / ');
  const rates = links.flatMap(item => item.rate ? [item.rate] : []);
  const counters = links.flatMap(({ link }) => link && Number.isFinite(link.inBytesTotal) && Number.isFinite(link.outBytesTotal) ? [link] : []);
  const speed = rates.length && rates.length === links.length
    ? { incoming: rates.reduce((n, r) => n + r.incoming, 0), outgoing: rates.reduce((n, r) => n + r.outgoing, 0) } : undefined;
  const totals = counters.length && counters.length === links.length && freshTraffic(snapshot)
    ? { incoming: counters.reduce((n, r) => n + r.inBytesTotal, 0), outgoing: counters.reduce((n, r) => n + r.outBytesTotal, 0) } : undefined;
  const trafficAt = links.some(item => item.rate) ? snapshot?.traffic?.at : undefined;
  const activity = active.length ? names(active) : links.length && links.every(item => item.rate) ? '无流量' : '未知';
  return {
    route: device.selectedRoute === 'tailnet' ? 'Tailnet' : device.selectedRoute === 'native' ? '原生' : '未知',
    sync: deviceSyncStatus(device), presence: tailnetPresenceStatus(device),
    paths: names(links) || '未知', links, activity, trafficAt, speed, totals,
    syncAt: snapshot?.observedAt,
    pathAt: links.find(link => link.transport)?.at ?? links[0]?.at,
  };
}

export function scopedTransfers<T extends { device?: string }, R>(items: T[], recent: R[], deviceId?: string) {
  // Recently applied files and unattributed receive entries are local evidence only.
  const localCount = recent.length + items.filter(item => !item.device).length;
  return deviceId ? { items: items.filter(item => item.device === deviceId), recent: [], localCount }
    : { items, recent, localCount };
}

export function engineStatus(snapshot: Snapshot | null, readError: string, desktop: boolean): Status {
  if (!desktop) return { label: '未连接', tone: 'neutral' };
  if (readError) return { label: '后台不可用', tone: 'error' };
  switch (snapshot?.engineState) {
    case 'ready': return { label: '运行中', tone: 'good' };
    case 'starting': return { label: '启动中', tone: 'active' };
    case 'unavailable': return { label: '引擎不可用', tone: 'error' };
    default: return { label: '正在读取', tone: 'neutral' };
  }
}

export interface NodeStatus extends Status {
  accent: 'blue' | 'orange' | 'gray' | 'red' | 'waiting';
}

export function nodeStatus(snapshot: Snapshot | null, readError: string, connected: boolean, fresh = true): NodeStatus {
  const engine = engineStatus(snapshot, readError, connected);
  if (!snapshot || engine.tone !== 'good') {
    return { ...engine, accent: engine.tone === 'error' ? 'red' : 'gray' };
  }
  const unknown: NodeStatus = { label: '状态未知', tone: 'neutral', accent: 'gray' };
  if (!fresh) return unknown;
  if (snapshot.networkState === 'offline') return { label: '网络已断开', tone: 'error', accent: 'red' };
  if (snapshot.networkState === 'limited') return { label: '外网异常', tone: 'warning', accent: 'orange' };
  const problems = snapshot.spaces.filter(space => !space.paused && spaceStatus(space).tone === 'issue').length;
  if (problems) return { label: String(problems) + ' 异常', tone: 'issue', accent: 'orange' };
  if (snapshot.networkState !== 'online' || !snapshot.devices) return unknown;
  if (snapshot.transferPaused) {
    return { label: snapshot.spaces.some(space => !space.paused) ? '部分传输暂停' : '传输已暂停', tone: 'warning', accent: 'blue' };
  }
  // An unrelated online peer does not make a missing source available.
  const waiting = snapshot.spaces.some(space => !space.paused && space.state === 'source-waiting');
  const peers = snapshot.devices.filter(device => !device.paused);
  if (waiting || peers.length && !peers.some(device => device.connected)) {
    if (!waiting && peers.some(device => device.connected == null)) return unknown;
    return { label: '等待连接', tone: 'waiting', accent: 'waiting' };
  }
  return { label: '正常', tone: 'good', accent: 'blue' };
}

export function engineUptime(snapshot: Snapshot | null) {
  if (!snapshot?.engineStartedAt || !snapshot.observedAt) return '待读取';
  return elapsedTime(snapshot.engineStartedAt, snapshot.observedAt);
}

export function elapsedTime(start?: string, end?: string) {
  if (!start || !end) return '未知';
  const elapsed = Date.parse(end) - Date.parse(start);
  if (!Number.isFinite(elapsed) || elapsed < 0) return '待读取';
  const minutes = Math.floor(elapsed / 60_000);
  if (!minutes) return '不足 1 分钟';
  if (minutes < 60) return `${minutes} 分钟`;
  const hours = Math.floor(minutes / 60);
  return hours < 24 ? `${hours} 小时 ${minutes % 60} 分` : `${Math.floor(hours / 24)} 天 ${hours % 24} 小时`;
}

export const queueStates = {
  syncing: { tone: 'active', label: '传输中' },
  'sync-waiting': { tone: 'warning', label: '等待中' },
  'source-waiting': { tone: 'waiting', label: '等待来源设备' },
} as const;

const folderStates: Record<string, Status> = {
  idle: { label: '空闲', tone: 'good' },
  scanning: { label: '扫描中', tone: 'active' },
  'scan-waiting': { label: '等待扫描', tone: 'warning' },
  syncing: { label: '同步中', tone: 'active' },
  'sync-waiting': { label: '等待同步', tone: 'warning' },
  'source-waiting': queueStates['source-waiting'],
  'sync-preparing': { label: '准备同步', tone: 'active' },
  cleaning: { label: '整理中', tone: 'active' },
  'clean-waiting': { label: '等待整理', tone: 'warning' },
  error: { label: '空间异常', tone: 'issue' },
  unknown: { label: '状态未知', tone: 'neutral' },
};

export function spaceStatus(space: Space): Status {
  if (space.issue) return { label: '空间异常', tone: 'issue' };
  if (space.paused) return { label: '已暂停', tone: 'warning' };
  return folderStates[space.state] ?? { label: space.state || '状态未知', tone: 'neutral' };
}

export function isQueuedSpace(space: Space) {
  const { tone } = spaceStatus(space);
  return tone === 'active' || tone === 'waiting' || tone === 'warning' || tone === 'issue' || tone === 'error';
}

const sizeNumber = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 });
export function formatBytes(bytes: number) {
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  let amount = bytes;
  let unit = 0;
  while (amount >= 1000 && unit < units.length - 1) {
    amount /= 1000;
    unit++;
  }
  return sizeNumber.format(amount) + ' ' + units[unit];
}

export function displayTime(value?: string) {
  if (!value) return '';
  const time = new Date(value);
  return Number.isNaN(time.getTime()) ? '' : time.toLocaleTimeString('zh-CN', { hour12: false });
}

export function scanProgress(space: Space) {
  const s = space.scan;
  if (space.paused || space.state !== 'scanning' || !s || s.total <= 0) return '';
  return '已扫描 ' + formatBytes(s.current) + ' / ' + formatBytes(s.total) +
    (s.rate > 0 ? ' · ' + formatBytes(s.rate) + '/s' : '');
}
