import { displayTime, type Space } from './model';
import type { FileQueue } from './web/ActivityPage';

export function RecentTransfers({ recent, spaces, space, compact }: {
  recent: FileQueue['recent']; spaces: Space[]; space?: string; compact?: boolean;
}) {
  const names = new Map(spaces.map(s => [s.id, s.label || s.id]));
  const rows = recent?.filter(item => names.has(item.space) && (!space || item.space === space)).slice(0, compact ? 3 : 12);
  if (!rows?.length) return null;
  return <section className="recent-transfers" aria-label="最近完成">
    <header><strong>最近完成</strong><small>本机已应用 · 近 7 天</small></header>
    <ul>{rows.map(item => <li key={JSON.stringify([item.space, item.path])}>
      <span title={item.path} dir="auto">{item.path}</span>
      <small title={names.get(item.space)}>{names.get(item.space)}</small>
      <time dateTime={item.at}>{displayTime(item.at)}</time>
    </li>)}</ul>
  </section>;
}
