import type { ReactNode } from 'react';
import type { Status } from '../model';

export interface Entry {
  path: string;
  size: number;
  modified: number;
  version: string;
  deleted?: number;
}
export interface TunnelStatus {
  managed?: boolean;
  domains?: Record<string, string>;
  enabled: boolean;
  configured: boolean;
  host?: string;
  ingress: string;
  clientId?: string;
  authDomain?: string;
  redirect?: string;
  url?: string;
  phase?: 'authorizing' | 'exchanging' | 'choose' | 'checking' | 'creating' | 'failed';
  problem?: string;
  zones?: { id: string; name: string }[];
  previewHost?: string;
  previewName?: string;
  pending?: string;
  steps?: string[];
  running: boolean;
  connected: boolean;
  reachable: boolean;
  isolated: boolean;
  checked?: number;
  notice?: string;
}
export interface View {
  space: string;
  revision: number;
  admin: boolean;
  hosted: boolean;
  webFilesHidden?: boolean;
  restored?: boolean;
  needsReset?: boolean;
  delivery?: string;
  pendingLink?: string;
  linkState: 'off' | 'active' | 'expired' | 'waiting' | 'changed';
  directory?: string;
  linkId?: string;
  expires?: number;
  ai: boolean;
  area: boolean;
  created: boolean;
  read: string[];
  invalid?: string[];
  limit: number;
  used: number;
  invitation?: string;
  clients?: { name: string; id: string; bound?: number; deadline?: number }[];
  selected?: string;
  entries?: Entry[];
  trash?: Entry[];
  trashVersion?: string;
  history?: { at: number; action: string; ok: boolean }[];
  device?: string;
  route?: 'lan' | 'tailnet';
  offline?: boolean;
  pending?: 'share' | 'revoke';
  local?: { root?: string; state: string; message?: string; path?: string; at?: number; pending?: number };
  tunnel: TunnelStatus;
}

export interface Job {
  op: string;
  path?: string;
  name?: string;
  password?: string;
  expected?: 'local';
  pins?: Record<string, string>;
  permanent?: boolean;
  days?: number;
  ai?: boolean;
  area?: boolean;
  read?: string[];
  limitMB?: number;
  id?: string;
  version?: string;
  tunnel?: { op: string; authDomain?: string; clientId?: string; zone?: string; host?: string; token?: string };
  username?: string;
  adminPassword?: string;
}
export type Perform = (job: Job) => Promise<View>;
export interface Panel {
  web: boolean;
  view: View;
  busy: boolean;
  run: Perform;
  copy: (value: string, label: string) => Promise<boolean>;
  verify: () => void;
  confirm: (title: string, message: ReactNode, job: Job) => void;
  tab: (name: string) => void;
}

export const linkLabels: Record<View['linkState'], Status> = {
  active: { label: '分享中', tone: 'good' }, waiting: { label: '等待同步', tone: 'waiting' },
  changed: { label: '目录已变更', tone: 'warning' }, off: { label: '未分享', tone: 'neutral' },
  expired: { label: '已过期', tone: 'neutral' },
};
export function badge(view: View): Status {
  if (view.pending) return { label: view.pending === 'share' ? '授权待送达' : '待撤销', tone: 'warning' };
  if (view.offline) return { label: '等待确认', tone: 'waiting' };
  return linkLabels[view.linkState] ?? linkLabels.off;
}
export function tunnelBadge(t: TunnelStatus): Status {
  if (!t.configured) return { label: '未配置', tone: 'neutral' };
  if (!t.enabled) return { label: '已停用', tone: 'neutral' };
  if (t.running && t.connected && t.reachable && t.isolated) return { label: '对外可用', tone: 'good' };
  if (t.connected) return { label: '入口待核对', tone: 'warning' };
  return { label: '等待连接', tone: 'waiting' };
}
export const dateText = (time?: number) => time ? new Date(time).toLocaleString('zh-CN', { hour12: false }) : '—';
export const sizeText = (bytes: number) => (bytes / 1_000_000).toLocaleString('zh-CN', { maximumFractionDigits: 2 }) + ' MB';
export const displayName = (path: string) => path.split('/').pop() || path;
export function publicURL(view: View, path: string) {
  const host = view.tunnel.host;
  if (!host || host.length > 253 || !host.includes('.') ||
    !host.split('.').every(label => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(label))) return '';
  if (path !== '/mcp' && path !== '/bind' && !/^\/s\/[A-Za-z0-9_-]{43}$/.test(path)) return '';
  return 'https://' + host + path;
}
