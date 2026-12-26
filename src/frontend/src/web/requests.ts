import type { AddSpaceResult, DeviceNetwork, ObservationPage, ObservationQuery, ObservationStatus, Snapshot, SpaceStorage, TailnetStatus } from '../model';
import type { DeviceNetworkRequest, PeerRequest } from '../runtime';
import type { LinkInviteRequest } from '../linkInvite';

export const sessionExpired = 'synccat:session-expired';

export class RequestError extends Error {
  constructor(message: string, readonly status: number, readonly lockedUntil?: number, readonly inviteFailure?: unknown,
    readonly retryAt?: number) {
    super(message);
  }
}

export async function request(path: string, options?: RequestInit) {
  let response: Response;
  try {
    response = await fetch(path, options);
  } catch {
    throw new Error('暂时无法连接 SyncCat。');
  }
  if (!response.ok) {
    if (response.status === 401 && path.startsWith('/api/console/')) {
      window.dispatchEvent(new Event(sessionExpired));
    }
    const error = await response.json().catch(() => ({}));
    throw new RequestError(error.error ?? '请求失败，请重试。', response.status, error.lockedUntil, error.inviteFailure, error.retryAt);
  }
  return response;
}

export function postJSON(body: object): RequestInit {
  return { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) };
}

export async function api<T>(path: string, body?: object, signal?: AbortSignal): Promise<T> {
  const response = await request(path, { ...(body ? postJSON(body) : {}), signal });
  return response.json();
}

function action<T = Snapshot>(action: string, params?: object) {
  return api<T>('/api/console/workspace', { action, ...params });
}

const tailnetPath = '/api/console/tailnet';
const deviceNetworkPath = '/api/console/devices/network';
export const webNetwork = {
  tailnetStatus: () => api<TailnetStatus>(tailnetPath),
  setTailnetEnabled: (enabled: boolean) => api<TailnetStatus>(tailnetPath, { action: 'tailnet_change', enabled }),
  logoutTailnet: () => api<TailnetStatus>(tailnetPath, { action: 'tailnet_logout' }),
  authorizeTailnet: () => api<string>(tailnetPath, { action: 'tailnet_authorization_url' }),
  deviceNetwork: (request: DeviceNetworkRequest) => request.action === 'device_network'
    ? api<DeviceNetwork>(deviceNetworkPath + '?device=' + encodeURIComponent(request.deviceId))
    : api<DeviceNetwork>(deviceNetworkPath, request),
};

export function downloadFile(blob: Blob, name: string) {
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = name;
  link.click();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export const webCommands = {
  snapshot: () => api<Snapshot>('/api/console/workspace'),
  add: (directory?: string, storage?: SpaceStorage, label?: string) => action<AddSpaceResult>('add_space', { directory, storage, label }),
  accept: (id: string, deviceId: string, mode: string, directory?: string, storage?: SpaceStorage) => action('accept_space', { id, deviceId, mode, directory, storage }),
  peer: ({ action: name, ...params }: PeerRequest) => action(name, params),
  linkInvite: <T>(body: LinkInviteRequest, signal?: AbortSignal) => api<T>('/api/console/invites', body, signal),
  setSpaceMode: (id: string, mode: string) => action('set_space_mode', { id, mode }),
  setPaused: (id: string, paused: boolean) => action('set_paused', { id, paused }),
  rename: (id: string, label: string) => action('rename_space', { id, label }),
  remove: (id: string) => action('remove_space', { id }),
  scan: (id: string, sub?: string) => action(sub === undefined ? 'scan' : 'scan_path', { id, sub }),
  setScanOptions: (id: string, fsWatcherEnabled: boolean, rescanIntervalS: number) => action('set_scan_options', { id, fsWatcherEnabled, rescanIntervalS }),
  restart: () => action('restart_engine'),
  pauseSpaces: (paused: boolean) => action('set_transfer_paused', { paused }),
  observationQuery: (query: ObservationQuery) => api<ObservationPage>('/api/console/diagnostics/query', query),
  observationChange: (deviceId: string | null) => api<ObservationStatus>('/api/console/diagnostics/session', { deviceId }),
  observationExport: async (query: ObservationQuery) => {
    const res = await request('/api/console/diagnostics/query', postJSON({ ...query, export: true }));
    const blob = await res.blob();
    const lines = (await blob.text()).trimEnd().split('\n').filter(Boolean);
    const count = lines.filter(line => {
      const { kind } = JSON.parse(line) as { kind?: string };
      return kind !== 'metadata' && kind !== 'export_warning';
    }).length;
    if (!lines.length) return 0;
    downloadFile(blob, 'synccat-diagnostics.jsonl');
    return count;
  },
};
