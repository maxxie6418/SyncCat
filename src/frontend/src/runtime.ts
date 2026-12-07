import { invoke, isTauri } from '@tauri-apps/api/core';
import type { AddSpaceResult, DeviceNetwork, ExitObservation, ObservationPage, ObservationQuery, ObservationStatus, Snapshot, SyncMode, TailnetStatus } from './model';
import type { LinkInviteRequest } from './linkInvite';
import type { RateLimits } from './model';

export const desktopConnected = isTauri();

export type PeerRequest =
  | { action: 'add_device' | 'confirm_device' | 'rename_device'; deviceId: string; label: string }
  | { action: 'open_pairing' | 'close_pairing' }
  | { action: 'remove_device'; deviceId: string }
  | { action: 'set_device_paused'; deviceId: string; paused: boolean }
  | { action: 'share_space' | 'stop_sharing' | 'reject_space'; id: string; deviceId: string };

export type DeviceNetworkRequest =
  | { action: 'device_network' | 'tailnet_unbind'; deviceId: string }
  | { action: 'tailnet_bind'; deviceId: string; node: string }
  | { action: 'device_route'; deviceId: string; route: DeviceNetwork['route'] };

type LocalFileRequest =
  | { action: 'list'; space: string; path: string; offset: number }
  | { action: 'preview'; space: string; path: string }
  | { action: 'save'; space: string; path: string; text: string; tag: string };

export type ActivityQuery = { q: string; space: string; action: string; from?: number; offset?: number };

// This boundary owns the desktop transport. Shared views only consume product data.
export const desktop = {
  localFile: <T>(request: LocalFileRequest) => invoke<T>('local_file', { request }),
  activity: <T>(query: ActivityQuery) => invoke<T>('activity_query', { query }),
  exportActivity: (query: ActivityQuery) => invoke<number | null>('activity_export', { query }),
  snapshot: () => invoke<Snapshot>('snapshot'),
  pauseSpaces: (paused: boolean) => invoke<Snapshot>('set_transfer_paused', { paused }),
  transferLimits: (deviceId?: string, limits?: RateLimits) => invoke<RateLimits>('transfer_limits', { deviceId, limits }),
  tailnetStatus: () => invoke<TailnetStatus>('tailnet_status'),
  setTailnetEnabled: (enabled: boolean) => invoke<TailnetStatus>('tailnet_change', { enabled }),
  logoutTailnet: () => invoke<TailnetStatus>('tailnet_logout'),
  authorizeTailnet: () => invoke<boolean>('authorize_tailnet'),
  add: async () => (await invoke<AddSpaceResult | null>('add_space')) ?? 'cancelled' as const,
  peer: (request: PeerRequest) => invoke<Snapshot>('peer_action', { request }),
  linkInvite: <T>(request: LinkInviteRequest) => invoke<T>('link_invite', { request }),
  takeInviteLink: () => invoke<string | null>('take_invite_link'),
  takeTrayDestination: () => invoke<string | null>('take_tray_destination'),
  deviceNetwork: (request: DeviceNetworkRequest) => invoke<DeviceNetwork>('peer_action', { request }),
  inspectExit: (deviceId: string) => invoke<ExitObservation>('peer_action', { request: { action: 'inspect_exit', deviceId } }),
  observationQuery: (query: ObservationQuery) => invoke<ObservationPage>('observation_query', { query }),
  observationChange: (deviceId: string | null) => invoke<ObservationStatus>('observation_change', { deviceId }),
  observationExport: (query: ObservationQuery) => invoke<number | null>('observation_export', { query }),
  accept: async (id: string, deviceId: string, mode: SyncMode) => (await invoke<Snapshot | null>('accept_space', { id, deviceId, mode })) ?? 'cancelled' as const,
  setSpaceMode: (id: string, mode: SyncMode) => invoke<Snapshot>('set_space_mode', { id, mode }),
  setPaused: (id: string, paused: boolean) => invoke<Snapshot>('set_paused', { id, paused }),
  rename: (id: string, label: string) => invoke<Snapshot>('rename_space', { id, label }),
  remove: (id: string) => invoke<Snapshot>('remove_space', { id }),
  scan: (id: string) => invoke<Snapshot>('scan', { id }),
  open: (id: string) => invoke<null>('open_space', { id }),
  restart: () => invoke<Snapshot>('restart_engine'),
};
