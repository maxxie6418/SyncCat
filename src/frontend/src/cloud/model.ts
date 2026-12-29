import type { Status } from '../model';
import { formatBytes } from '../model';

export type Provider = 'webdav' | 'drive' | 'dropbox';
export const providers = { webdav: 'WebDAV', drive: 'Google Drive', dropbox: 'Dropbox' };

export type Account = {
  id: string; name: string; kind: Provider; url?: string; user?: string; revision?: string;
  state: 'unknown' | 'ready' | 'error' | 'auth'; error?: string; checked?: string;
  total?: number; used?: number; free?: number;
};

export type Task = {
  id: string; account: string; name: string; action: string; path: string; target?: string;
  state: 'queued' | 'running' | 'done' | 'error' | 'cancelled' | 'interrupted';
  bytes: number; total: number; at: string; error?: string; retryable?: boolean; folder?: boolean;
};

export type CloudStatus = { available: boolean; dropbox?: boolean; accounts: Account[]; tasks: Task[] };

export type CloudEntry = {
  name: string; path: string; folder: boolean; size: number; modified: string;
  objectId?: string; duplicate?: boolean; unsupported?: string;
};

// The name in a rename request is the new name. Always send the original
// path and identity separately, including a size of zero for an empty file.
export function objectRef({ path, folder, size, modified, objectId }: CloudEntry) {
  return { path, folder, size, modified, objectId };
}

export type GuidePage = 'google-personal' | 'google-drive-api' | 'google-clients' | 'dropbox-create' | 'dropbox-apps';
export type CloudRequest =
  | { action: 'status' }
  | { action: 'open_guide'; id: GuidePage }
  | { action: 'save'; id?: string; accountRevision?: string; name: string; kind: Provider; url?: string; user?: string; password?: string; clientId?: string; clientSecret?: string }
  | { action: 'reauth' | 'remove' | 'check'; id: string; accountRevision?: string }
  | ({ id: string; accountRevision?: string } & (
    | { action: 'list'; path: string }
    | { action: 'mkdir'; path: string; name: string }
    | ({ action: 'preview' | 'delete' } & ReturnType<typeof objectRef>)
    | ({ action: 'rename'; name: string } & ReturnType<typeof objectRef>)
    | ({ action: 'download'; overwrite: boolean } & ReturnType<typeof objectRef>)
    | { action: 'upload'; path: string; folder: boolean; overwrite: boolean }))
  | { action: 'retry' | 'cancel'; task: string; overwrite?: boolean };

export const connections: Record<Account['state'], Status> = {
  unknown: { tone: 'neutral', label: '未检查' }, ready: { tone: 'good', label: '已连接' },
  error: { tone: 'issue', label: '连接失败' }, auth: { tone: 'warning', label: '需重新授权' },
};

export const taskStates: Record<Task['state'], Status> = {
  queued: { tone: 'neutral', label: '排队中' }, running: { tone: 'active', label: '进行中' },
  done: { tone: 'good', label: '已完成' }, cancelled: { tone: 'neutral', label: '已取消' },
  interrupted: { tone: 'warning', label: '已中断' }, error: { tone: 'error', label: '失败' },
};

export function active(task: Task) {
  return task.state === 'queued' || task.state === 'running';
}

export function capacity(bytes?: number) {
  return bytes != null && Number.isFinite(bytes) && bytes >= 0 ? formatBytes(bytes) : '未知';
}

const dateFormat = new Intl.DateTimeFormat('sv-SE', { dateStyle: 'short', timeStyle: 'short', hour12: false });
export function time(iso?: string) {
  return iso && Number.isFinite(Date.parse(iso)) && !iso.startsWith('0001-') ? dateFormat.format(Date.parse(iso)) : '未知';
}
