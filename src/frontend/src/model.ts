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

export const exitObservationLabels = { unknown: '出口未知', 'explicit-proxy': '已连接显式代理', loopback: '本机环回' };

export function observedTailnetTransport(deviceId: string, observation?: ObservationStatus) {
  if (observation?.gap) return undefined;
  const paths = new Set(observation?.paths.filter(link => link.deviceId === deviceId && link.channel === 'tailnet').map(link => link.path));
  const [path] = paths;
  return paths.size === 1 && (path === 'direct' || path === 'peer-relay' || path === 'derp') ? path : undefined;
}

export function isCurrentExitObservation(record: ExitObservation | undefined, device: Device, observation?: ObservationStatus): record is ExitObservation {
  const primary = device.connections?.[0];
  if (record?.channel === 'tailnet' && (observation?.at ?? 0) > Date.parse(record.observedAt)) {
    const expected = observedTailnetTransport(device.id, observation);
    if (expected && expected !== record.tailnetTransport) return false;
  }
  return !!record && device.connected === true && (record.channel || undefined) === device.path &&
    (!primary || record.connectionStarted === primary.startedAt) &&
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

export interface ObservationStatus {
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
  if (device.connected === false) return { label: '等待连接', tone: 'neutral' };
  return { label: '连接状态未知', tone: 'neutral' };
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
  const elapsed = Date.parse(snapshot.observedAt) - Date.parse(snapshot.engineStartedAt);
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
