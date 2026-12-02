export interface Space {
  id: string;
  label: string;
  path: string;
  paused: boolean;
  state: string;
  issue?: string;
  localFiles?: number;
  localBytes?: number;
}

export interface Snapshot {
  appVersion: string;
  expectedEngineVersion: string;
  engineVersion: string;
  engineState: 'starting' | 'ready' | 'unavailable';
  deviceId: string;
  deviceName?: string;
  engineStartedAt?: string;
  engineMemoryBytes?: number;
  onlineDeviceCount?: number;
  traffic?: { at: string; inBytesTotal: number; outBytesTotal: number };
  observedAt: string;
  error: string;
  spaces: Space[];
}

export type Tone = 'neutral' | 'good' | 'active' | 'warning' | 'error';
export interface Status {
  label: string;
  tone: Tone;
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
