import { useCallback, useEffect, useRef, useState } from 'react';
import { desktop } from '../runtime';
import { Icon } from '../ui';
import { consoleURL, useResourceQuery } from './consoleState';
import { api } from './requests';

export type Entry = { name: string; path: string; size: number; modifiedAt: number; createdAt?: number; lastAppliedAt?: number; directory: boolean; hasDirectories?: boolean; preview?: 'text' | 'image' };
type Listing = { items: Entry[]; next?: number };

export function listFiles(local: boolean, space: string, path: string, offset: number, q: string, signal: AbortSignal) {
  return local ? desktop.localFile<Listing>({ action: 'list', space, path, q, offset })
    : api<Listing>(consoleURL('files', { space, path, q, offset }), undefined, signal);
}

type TreeProps = {
  rootLabel: string; noteOpen?: boolean;
  space: string; local: boolean; current: string; move: (path: string) => void;
  load?: (path: string, offset: number, signal: AbortSignal) => Promise<Listing>;
  firstPage?: { value?: Listing; error?: string; refresh: () => void }; revision: number;
};

function Branch({ tree, path, label, hint }: { tree: TreeProps; path: string; label: string; hint?: boolean }) {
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
  // When navigation hands the main listing to another folder, retain this
  // branch's first page so its mounted descendants keep their expanded state.
  const [retained, setRetained] = useState<Listing>();
  useEffect(() => {
    if (!shared?.value) return;
    const items = shared.value.items.filter(item => item.directory);
    setRetained({ items, next: items.length === shared.value.items.length ? shared.value.next : undefined });
  }, [shared?.value]);
  const cached = !offset && !shared ? retained : undefined;
  const { load } = tree;
  const read = useCallback((signal: AbortSignal) => load ? load(path, offset, signal) : listFiles(local, space, path, offset, '', signal),
    [load, local, space, path, offset]);
  const result = useResourceQuery(open && !shared && !cached ? read : null);
  const { value, error, refresh } = shared ?? result;
  const page = cached ?? value ?? (!offset && !error ? retained : undefined);
  const directories = page?.items.filter(item => item.directory) ?? [];
  // The server sorts directories first. Stop paging once the first regular file appears.
  const next = page && directories.length === page.items.length ? page.next : undefined;
  const children = new Map([...previous, ...directories].map(item => [item.path, { name: item.name, hint: item.hasDirectories }]));
  // A deep link may point past the first page. Keep its ancestor visible without scanning every page.
  if (ancestor && !active && page && next) {
    const part = current.slice(path ? path.length + 1 : 0).split('/')[0];
    children.set(path ? path + '/' + part : part, { name: part, hint: true });
  }
  const expandable = children.size > 0 || !!next;
  const showToggle = page && !error ? expandable : hint || previous.length > 0;
  return <li>
    <div className="folder-line" data-current={active || undefined}>
      {showToggle ? <button type="button" className="folder-toggle" aria-expanded={open} aria-label={(open ? '收起 ' : '展开 ') + label}
        onClick={() => setOpen(!open)}><Icon name="next" /></button> : <span className="folder-indent" aria-hidden="true" />}
      <button type="button" ref={selected} className="folder-name" title={path || label} aria-current={active ? 'location' : undefined}
        onClick={() => { setOpen(true); if (!active) tree.move(path); }}>
        <Icon name="folder" /><span>{label}</span>
      </button>
    </div>
    {open && (expandable || error || !page) && <ul>
      {Array.from(children, ([child, item]) => <Branch key={child} tree={tree} path={child} label={item.name} hint={item.hint} />)}
      {error ? <li><button className="text-btn" title={error} onClick={refresh}>读取失败，重试</button></li>
        : !page ? <li className="muted">读取中…</li>
        : next ? <li><button className="text-btn" onClick={() => {
          setPrevious([...previous, ...directories]);
          setOffset(next);
        }}>更多子目录</button></li>
        : null}
    </ul>}
  </li>;
}

export function DirectoryTree(props: TreeProps) {
  return <nav className="folder-tree" aria-label="目录树">
    <ul><Branch key={JSON.stringify([props.space, props.revision])} tree={props} path="" label={props.rootLabel + '（根目录）'} /></ul>
  </nav>;
}
