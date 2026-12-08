import { useCallback } from 'react';
import { desktop, type ActivityQuery } from './runtime';
import { consoleURL, useResourceQuery } from './web/consoleState';
import { api } from './web/requests';

export type ActivityEvent = { id: number; at: number; space: string; path: string; action: string; device?: string; batchTotal?: number };
type ActivityListing = { items: ActivityEvent[]; next?: number };
export const eventLabels: Record<string, string> = {
  added: '新增', modified: '修改', deleted: '删除', change: '变动', applied: '已应用', failed: '失败',
  edit: '编辑', upload: '上传', restore: '恢复', conflict: '冲突处置', 'conflict-detected': '发现冲突', archived: '已归档',
};

export function useActivityHistory(web: boolean, enabled: boolean, query: ActivityQuery, interval = 10000) {
  const { q, space, action, device, from, to, offset } = query;
  const read = useCallback((signal: AbortSignal) => {
    const parameters = { q, space, action, device, from, to, offset };
    return web ? api<ActivityListing>(consoleURL('activity', { ...parameters, group: 1 }), undefined, signal)
      : desktop.activity<ActivityListing>({ ...parameters, group: true });
  }, [action, device, from, offset, q, space, to, web]);
  return useResourceQuery(enabled ? read : null, interval);
}

export function groupActivity(events: ActivityEvent[]) {
  const groups: ActivityEvent[][] = [];
  const recentGroups = new Map<string, ActivityEvent[]>();
  for (const event of events) {
    const directory = event.path.slice(0, event.path.lastIndexOf('/') + 1);
    const key = `${event.space}\0${directory}\0${event.action}\0${event.device ?? ''}`;
    const group = recentGroups.get(key);
    if (group && group[0].at - event.at <= 10000) {
      group.push(event);
    } else {
      const next = [event];
      groups.push(next);
      recentGroups.set(key, next);
    }
  }
  return groups;
}
