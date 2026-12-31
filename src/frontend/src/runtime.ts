import { invoke, isTauri } from '@tauri-apps/api/core';
import type { AddSpaceResult, DeviceNetwork, ExitObservation, ObservationPage, ObservationQuery, ObservationStatus, Snapshot, SyncMode, TailnetStatus } from './model';
import type { InviteFolder, LinkInviteRequest } from './linkInvite';
import type { RateLimits, RouteStrategy } from './model';
import type { CloudRequest } from './cloud/model';

export const desktopConnected = isTauri();

export type PeerRequest =
  | { action: 'add_device' | 'confirm_device' | 'rename_device'; deviceId: string; label: string }
  | { action: 'open_pairing' | 'close_pairing' }
  | { action: 'remove_device'; deviceId: string }
  | { action: 'set_device_paused'; deviceId: string; paused: boolean }
  | { action: 'share_space' | 'stop_sharing' | 'reject_space'; id: string; deviceId: string };

export type DeviceNetworkRequest =
  | { action: 'device_network' | 'device_probe' | 'tailnet_unbind'; deviceId: string }
  | { action: 'tailnet_bind'; deviceId: string; node: string }
  | { action: 'device_connect'; deviceId: string; route: DeviceNetwork['route']; node: string }
  | { action: 'device_route'; deviceId: string; route: DeviceNetwork['route'] | RouteStrategy };

type LocalFileRequest =
  | { action: 'list'; space: string; path: string; offset: number; q?: string }
  | { action: 'availability'; eventId?: number; space: string; path: string }
  | { action: 'preview' | 'info'; space: string; path: string }
  | { action: 'save'; space: string; path: string; text: string; tag: string };

export type ActivityQuery = { batches?: string; q: string; space: string; action: string; device?: string; from?: number; to?: number; offset?: number; group?: boolean };
export type ResourceValues = Record<string, number>;
export type ResourceChange = { previous: ResourceValues; next: ResourceValues };
export type ResourceSettings = { readOnly?: boolean; current: ResourceValues; undo?: ResourceValues };
export type VersionSettings = { archive?: string; hasNAS?: boolean; strategy?: string; previous?: string; count: number; days: number; editable: boolean };

// This boundary owns the desktop transport. Shared views only consume product data.
export const desktop = {
  async updateWillExit() {
    const { phase } = await invoke<{ phase: string }>('update_status');
    return phase !== 'idle' && phase !== 'current';
  },
  replica: (id: string, op: 'share' | 'verify' | 'export', deviceId = '') => invoke<boolean>('replica_key', { id, deviceId, op }),
  sharing: <T>(request: object) => invoke<T>('sharing', { request }),
  privateNote: <T>(note: object) => invoke<T>('private_note', { note }),
  cloud: <T>(request: CloudRequest) => invoke<T>('cloud', { request }),
  localRecovery: <T>(request: object) => invoke<T>('local_recovery', { request }),
  localFile: <T>(request: LocalFileRequest) => invoke<T>('local_file', { request }),
  spaceIgnores: (id: string, previous?: string[], rules?: string[]) => invoke<string[]>('space_ignores', { id, previous, rules }),
  spaceVersionSettings: (id: string, settings?: Omit<VersionSettings, 'editable'>) => invoke<VersionSettings>('space_version_settings', { id, settings }),
  openLocation: (space: string, path: string, directory: boolean) => invoke<null>('open_location', { space, path, directory }),
  exportLocalFile: (space: string, path: string, tag: string) => invoke<boolean>('export_local_file', { space, path, tag }),
  cancelExport: (tag: string) => invoke('local_file', { request: { action: 'export_cancel', tag } }),
  activity: <T>(query: ActivityQuery) => invoke<T>('activity_query', { query }),
  activityQueue: <T>(remote = false) => invoke<T>('activity_queue', { remote }),
  activityConflicts: <T>() => invoke<T>('activity_conflicts'),
  exportActivity: (query: ActivityQuery) => invoke<number | null>('activity_export', { query }),
  snapshot: (probePeers = false) => invoke<Snapshot>('snapshot', { probePeers }),
  pauseSpaces: (paused: boolean) => invoke<Snapshot>('set_transfer_paused', { paused }),
  transferLimits: (deviceId?: string, limits?: RateLimits) => invoke<RateLimits>('transfer_limits', { deviceId, limits }),
  tailnetStatus: () => invoke<TailnetStatus>('tailnet_status'),
  setTailnetEnabled: (enabled: boolean) => invoke<TailnetStatus>('tailnet_change', { enabled }),
  logoutTailnet: () => invoke<TailnetStatus>('tailnet_logout'),
  authorizeTailnet: () => invoke<boolean>('authorize_tailnet'),
  add: async (label?: string) => (await invoke<AddSpaceResult | null>('add_space', { label })) ?? 'cancelled' as const,
  peer: (request: PeerRequest) => invoke<Snapshot>('peer_action', { request }),
  linkInvite: <T>(request: LinkInviteRequest) => invoke<T>('link_invite', { request }),
  pickInviteFolder: (link: string) => invoke<InviteFolder | null>('pick_invite_folder', { link }),
  releaseInviteFolder: (selectionId: number) => invoke<void>('release_invite_folder', { selectionId }),
  takeInviteLink: () => invoke<string | null>('take_invite_link'),
  takeTrayDestination: () => invoke<string | null>('take_tray_destination'),
  deviceNetwork: (request: DeviceNetworkRequest) => invoke<DeviceNetwork>('peer_action', { request }),
  inspectExit: (deviceId: string) => invoke<ExitObservation>('peer_action', { request: { action: 'inspect_exit', deviceId } }),
  observationQuery: (query: ObservationQuery) => invoke<ObservationPage>('observation_query', { query }),
  observationChange: (deviceId: string | null) => invoke<ObservationStatus>('observation_change', { deviceId }),
  observationExport: (query: ObservationQuery) => invoke<number | null>('observation_export', { query }),
  accept: async (id: string, deviceId: string, mode: SyncMode | 'receiveencrypted') => (await invoke<Snapshot | null>('accept_space', { id, deviceId, mode })) ?? 'cancelled' as const,
  setSpaceMode: (id: string, mode: SyncMode) => invoke<Snapshot>('set_space_mode', { id, mode }),
  setPaused: (id: string, paused: boolean) => invoke<Snapshot>('set_paused', { id, paused }),
  rename: (id: string, label: string) => invoke<Snapshot>('rename_space', { id, label }),
  remove: (id: string) => invoke<Snapshot>('remove_space', { id }),
  scan: (id: string, sub?: string) => invoke<Snapshot>('scan', { id, sub }),
  native: <T,>(query: object) => invoke<T>('native_query', { query }),
  resources: (id?: string, resources?: ResourceChange) => invoke<ResourceSettings>('resource_settings', { id, resources }),
  setScanOptions: (id: string, fsWatcherEnabled: boolean, rescanIntervalS: number) => invoke<Snapshot>('set_scan_options', { id, fsWatcherEnabled, rescanIntervalS }),
  open: (id: string) => invoke<null>('open_space', { id }),
  restart: () => invoke<Snapshot>('restart_engine'),
};
