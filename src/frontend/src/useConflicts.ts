import { useCallback } from 'react';
import { desktop } from './runtime';
import type { Workspace } from './useWorkspace';
import { consoleURL, useResourceQuery } from './web/consoleState';
import { api } from './web/requests';

export type ConflictNotice = { id: number; space: string; path: string; at: number };
export type Conflicts = { items: ConflictNotice[]; partial: boolean };

export function useConflicts({ web, snapshot }: Workspace, revision = '', enabled = true) {
  const read = useCallback((signal: AbortSignal) => web
    ? api<Conflicts>(consoleURL('activity/conflicts'), undefined, signal) : desktop.activityConflicts<Conflicts>(), [web, revision]);
  return useResourceQuery(enabled && snapshot?.engineState === 'ready' && snapshot.activityAvailable ? read : null, 30000);
}
