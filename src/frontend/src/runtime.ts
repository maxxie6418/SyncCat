import { invoke, isTauri } from '@tauri-apps/api/core';
import type { Snapshot } from './model';

export const desktopConnected = isTauri();

// This boundary owns the desktop transport. Shared views only consume product data.
export const desktop = {
  snapshot: () => invoke<Snapshot>('snapshot'),
  add: async () => (await invoke<Snapshot | null>('add_space')) ?? 'cancelled' as const,
  setPaused: (id: string, paused: boolean) => invoke<Snapshot>('set_paused', { id, paused }),
  rename: (id: string, label: string) => invoke<Snapshot>('rename_space', { id, label }),
  remove: (id: string) => invoke<Snapshot>('remove_space', { id }),
  scan: (id: string) => invoke<Snapshot>('scan', { id }),
  open: (id: string) => invoke<null>('open_space', { id }),
  restart: () => invoke<Snapshot>('restart_engine'),
};
