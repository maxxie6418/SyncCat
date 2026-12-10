export interface Space {
  id: string;
  label: string;
  path: string;
  paused: boolean;
  type?: SyncMode | 'receiveencrypted';
  state: string;
  issue?: string;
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
  id: string;
  name: string;
  paused: boolean;
  connected?: boolean;
  tailnetBound?: boolean;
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
  if (observation?.gap) return undefined;
  const paths = new Set(observation?.paths.filter(link => link.deviceId === deviceId && link.channel === 'tailnet').map(link => link.path));
  const [path] = paths;
  return paths.size === 1 && (path === 'direct' || path === 'peer-relay' || path === 'derp') ? path : undefined;
}

// An outer Tailnet sample must belong to the current connection generation.
// Parallel links carry no stable observation ID, so never assign mixed paths by index.
export function currentNetworkLinks(device: Device, observation?: ObservationStatus, observedAt?: string) {
  if (!device.connected) return [];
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
  return !!record && device.connected === true && (record.channel || undefined) === device.path &&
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
  appVersion: string;
  expectedEngineVersion: string;
  engineVersion: string;
  engineState: 'starting' | 'ready' | 'unavailable';
  deviceId: string;
  deviceName?: string;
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

export interface DeviceNetwork {
  authorized: boolean;
  node?: string;
  name?: string;
  bound: boolean;
  route: 'native' | 'tailnet';
  peers: { id: string; name: string; address: string; online: boolean }[];
}

export interface RateLimits {
  maxSendKbps: number;
  maxRecvKbps: number;
}

export type Tone = 'neutral' | 'good' | 'active' | 'warning' | 'error';
export interface Status {
  label: string;
  tone: Tone;
}

export function deviceStatus(device: Device): Status {
  if (device.paused) return { label: '已暂停', tone: 'warning' };
  if (device.connected === true) return { label: '已连接', tone: 'good' };
  if (device.connected === false) return { label: '未连接', tone: 'neutral' };
  return { label: '连接状态未知', tone: 'neutral' };
}

export function deviceSyncStatus(device: Device): Status {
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

const folderStates: Record<string, Status> = {
  idle: { label: '空闲', tone: 'good' },
  scanning: { label: '扫描中', tone: 'active' },
  'scan-waiting': { label: '等待扫描', tone: 'warning' },
  syncing: { label: '同步中', tone: 'active' },
  'sync-waiting': { label: '等待同步', tone: 'warning' },
  'sync-preparing': { label: '准备同步', tone: 'active' },
  cleaning: { label: '整理中', tone: 'active' },
  'clean-waiting': { label: '等待整理', tone: 'warning' },
  error: { label: '空间异常', tone: 'error' },
  unknown: { label: '状态未知', tone: 'neutral' },
};

export function spaceStatus(space: Space): Status {
  if (space.issue) return { label: '空间异常', tone: 'error' };
  if (space.paused) return { label: '已暂停', tone: 'warning' };
  return folderStates[space.state] ?? { label: space.state || '状态未知', tone: 'neutral' };
}

export function isQueuedSpace(space: Space) {
  const { tone } = spaceStatus(space);
  return tone === 'active' || tone === 'warning' || tone === 'error';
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
