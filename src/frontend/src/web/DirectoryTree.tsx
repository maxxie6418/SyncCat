import { useCallback, useEffect, useRef, useState } from 'react';
import { desktop } from '../runtime';
import { Icon } from '../ui';
import { consoleURL, useResourceQuery } from './consoleState';
import { api } from './requests';

export type Entry = { name: string; path: string; size: number; modifiedAt: number; createdAt?: number; lastAppliedAt?: number; directory: boolean; preview?: 'text' | 'image' };
type Listing = { items: Entry[]; next?: number };

export function listFiles(local: boolean, space: string, path: string, offset: number, q: string, signal: AbortSignal) {
  return local ? desktop.localFile<Listing>({ action: 'list', space, path, q, offset })
    : api<Listing>(consoleURL('files', { space, path, q, offset }), undefined, signal);
}

type TreeProps = {
  rootLabel: string; noteOpen?: boolean;
  space: string; local: boolean; current: string; move: (path: string) => void;
  firstPage?: { value?: Listing; error?: string; refresh: () => void }; revision: number;
};

function Branch({ tree, path, label }: { tree: TreeProps; path: string; label: string }) {
  const { current, local, space } = tree;
  const active = !tree.noteOpen && path === current;
  const ancestor = !path || current.startsWith(path + '/');
  const selected = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (active && path) selected.current?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }, [active, path]);
  const [open, setOpen] = useState(active || ancestor);
  const [offset, setOffset] = useState(0);
  const [previous, setPrevious] = useState<Entry[]>([]);
  useEffect(() => {
    if (active || ancestor) setOpen(true);
  }, [active, ancestor, current]);
  const shared = active && !offset ? tree.firstPage : undefined;
  const read = useCallback((signal: AbortSignal) => listFiles(local, space, path, offset, '', signal),
    [local, space, path, offset]);
  const result = useResourceQuery(open && !shared ? read : null);
  const { value: page, error, refresh } = shared ?? result;
  const directories = page?.items.filter(item => item.directory) ?? [];
  // The server sorts directories first. Stop paging once the first regular file appears.
  const next = page && directories.length === page.items.length ? page.next : undefined;
  const children = new Map([...previous, ...directories].map(item => [item.path, item.name]));
  // A deep link may point past the first page. Keep its ancestor visible without scanning every page.
  if (ancestor && !active && page && next) {
    const part = current.slice(path ? path.length + 1 : 0).split('/')[0];
    children.set(path ? path + '/' + part : part, part);
  }
  return <li>
    <div className="folder-line" data-current={active || undefined}>
      <button type="button" className="folder-toggle" aria-expanded={open} aria-label={(open ? '收起 ' : '展开 ') + label}
        onClick={() => setOpen(!open)}><Icon name="next" /></button>
      <button type="button" ref={selected} className="folder-name" title={path || label} aria-current={active ? 'location' : undefined}
        onClick={() => { setOpen(true); if (!active) tree.move(path); }}>
        <Icon name="folder" /><span>{label}</span>
      </button>
    </div>
    {open && <ul>
      {Array.from(children, ([child, name]) => <Branch key={child} tree={tree} path={child} label={name} />)}
      {error ? <li><button className="text-btn" title={error} onClick={refresh}>读取失败，重试</button></li>
        : !page ? <li className="muted">读取中…</li>
        : next ? <li><button className="text-btn" onClick={() => {
          setPrevious([...previous, ...directories]);
          setOffset(next);
        }}>更多子目录</button></li>
        : !children.size ? <li className="muted">无子目录</li> : null}
    </ul>}
  </li>;
}

export function DirectoryTree(props: TreeProps) {
  return <nav className="folder-tree" aria-label="目录树">
    <ul><Branch key={props.revision} tree={props} path="" label={props.rootLabel + '（根目录）'} /></ul>
  </nav>;
}
