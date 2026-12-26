export type Version = { id: string; space: string; path: string; reason: string; size: number; modifiedAt: number; archivedAt: number; conflictSource?: string };

export function directoryOf(path: string) {
  return path.slice(0, path.lastIndexOf('/') + 1);
}

export function extensionOf(path: string) {
  const name = path.slice(path.lastIndexOf('/') + 1);
  const dot = name.lastIndexOf('.');
  return dot > 0 && dot < name.length - 1 ? name.slice(dot).toLowerCase() : '无扩展名';
}

export function archiveIndex(items: Version[], filter: {
  query: string; exact: boolean; reason: string; extension: string; from: string; to: string;
}) {
  const start = filter.from ? new Date(filter.from + 'T00:00:00').getTime() : -Infinity;
  const end = new Date(filter.to + 'T00:00:00');
  end.setDate(end.getDate() + 1);
  const query = filter.query.trim().toLowerCase();
  const rows = items.filter(item => (!filter.reason || item.reason === filter.reason)
    && (!filter.extension || extensionOf(item.path) === filter.extension)
    && item.archivedAt >= start && (!filter.to || item.archivedAt < end.getTime())
    && (filter.exact ? item.path === filter.query : item.path.toLowerCase().includes(query)))
    .sort((a, b) => b.archivedAt - a.archivedAt || a.id.localeCompare(b.id));
  const files = new Map<string, Version[]>();
  const directories = new Map<string, Version[]>();
  for (const item of rows) {
    const versions = files.get(item.path);
    if (versions) { versions.push(item); continue; }
    files.set(item.path, [item]);
    const directory = directoryOf(item.path);
    const group = directories.get(directory);
    if (group) group.push(item);
    else directories.set(directory, [item]);
  }
  return { files, directories, rows };
}

export type LineChange = { left?: number; right?: number; text: string };

// Bound both the comparison matrix and the number of rendered lines.
export function compareLines(before: string, after: string): LineChange[] | null {
  if (before.length + after.length > 256_000) return null;
  const a = before.split('\n'), b = after.split('\n');
  if (a.length + b.length > 1600) return null;
  const lengths = Array.from({ length: a.length + 1 }, () => new Uint16Array(b.length + 1));
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      lengths[i][j] = a[i] === b[j] ? 1 + lengths[i + 1][j + 1] : Math.max(lengths[i + 1][j], lengths[i][j + 1]);
    }
  }
  const result: LineChange[] = [];
  let i = 0, j = 0;
  while (i < a.length || j < b.length) {
    if (a[i] === b[j]) result.push({ text: a[i], left: ++i, right: ++j });
    else if (j === b.length || (i < a.length && lengths[i + 1][j] >= lengths[i][j + 1])) {
      result.push({ text: a[i], left: ++i });
    } else result.push({ text: b[j], right: ++j });
  }
  return result;
}
