import { useCallback, useState } from 'react';
import { desktop } from '../runtime';
import { consoleURL, errorMessage, ResultNotice, useResourceQuery } from './consoleState';
import { api, downloadFile, postJSON, request, RequestError } from './requests';
import { useTextPreview } from './FilesPage';
import type { Version } from './archive';

export type Conflict = { path: string; original: string; modifiedAt: number };
type Repository = { versions: Version[]; policy: string; keep: number; policyEditable: boolean; engineError: boolean; writable: boolean };
export type Review = { source: string; target: string; sourceSize?: number; targetSize?: number; sourceModified?: number; targetModified?: number };
type SelectionRef = { id: string; path?: never } | { path: string; id?: never };
type Decision = { id: string; target?: string } | { path: string; keep: 'original' | 'conflict' };

export function loadVersions(web: boolean, space: string, signal: AbortSignal) {
  return web ? api<Repository>(consoleURL('versions', { space, view: 'versions' }), undefined, signal)
    : desktop.localRecovery<Repository>({ action: 'versions', space });
}

export function useVersions(web: boolean, space?: string) {
  const read = useCallback((signal: AbortSignal) => loadVersions(web, space!, signal), [web, space]);
  return useResourceQuery(space ? read : null);
}

export function useConflictList(web: boolean, space: string) {
  type Result = { conflicts: Conflict[] };
  const read = useCallback((signal: AbortSignal) => web
    ? api<Result>(consoleURL('versions', { space, view: 'conflicts' }), undefined, signal)
    : desktop.localRecovery<Result>({ action: 'conflicts', space }), [web, space]);
  return useResourceQuery(read);
}

export function readReview(web: boolean, space: string, { id, path }: SelectionRef, signal?: AbortSignal) {
  return web ? api<Review>(consoleURL('versions', { space, id, path, review: id ? 'restore' : 'conflict' }), undefined, signal)
    : desktop.localRecovery<Review>({ action: 'review', space, id, path });
}

export function revisions({ source, target }: Review) {
  return { source, target };
}

export function commitReview(web: boolean, space: string, decision: Decision, review: Review) {
  const restore = 'id' in decision;
  const body = { ...decision, review: revisions(review) };
  type Result = { archives?: Version[] };
  return web ? api<Result>(consoleURL(restore ? 'version/restore' : 'conflict', { space }), body)
    : desktop.localRecovery<Result>({ action: restore ? 'restore' : 'resolve', space, ...body });
}

export async function exportConflicts(web: boolean, space: string, items: { path: string; review: Review }[]) {
  if (!web) return desktop.localRecovery<boolean>({ action: 'export_conflicts', space, items });
  const response = await request(consoleURL('conflict/export', { space }), postJSON({ items }));
  downloadFile(await response.blob(), 'SyncCat-conflicts.zip');
  return true;
}

// Local reads, including exports from read-only spaces, are tied to a reviewed
// revision. A read-only Web session uses its existing restricted file endpoints.
export function useReview(web: boolean, space: string, { id, path }: SelectionRef, writable: boolean,
  refresh: (created?: Version[]) => void) {
  const read = useCallback((signal: AbortSignal) =>
    readReview(web, space, id !== undefined ? { id } : { path: path! }, signal), [web, space, id, path]);
  const required = !web || writable;
  const result = useResourceQuery(required ? read : null);
  const [stale, setStale] = useState('');
  const review = !stale && result.value?.source && result.value.target ? result.value : undefined;
  const error = stale || result.error || (result.value && !review ? '请刷新页面后重新核对文件。' : '');
  async function submit(decision: Decision) {
    if (!writable || !review) throw new Error('请先重新核对文件。');
    try {
      const saved = await commitReview(web, space, decision, review);
      refresh(saved.archives ?? []);
    } catch (reason) {
      if (web && (!(reason instanceof RequestError) || ![409, 428].includes(reason.status))) throw reason;
      setStale(errorMessage(reason));
    }
  }
  const notice = required ? <>
    <ResultNotice error={error} pending={!review} />
    {error && <button className="btn" onClick={() => refresh()}>重新核对</button>}
  </> : null;
  return { review, notice, submit, ready: !required || !!review };
}

type Source = { space: string; id?: string; path: string; revision?: string };
type Preview = { text?: string; image?: string; error?: string };
export function useRecoveryPreview(web: boolean, { space, id, path, revision }: Source, enabled: boolean, image: boolean): Preview | undefined {
  const url = web && enabled ? consoleURL(id ? 'version' : 'file', {
    space, id, path: id ? undefined : path, revision, view: 'preview',
  }) : null;
  const text = useTextPreview(!image ? url : null);
  const read = useCallback(() => desktop.localRecovery<Preview>({
    action: 'preview', space, path: id ? undefined : path, id, revision,
  }), [space, id, path, revision]);
  const local = useResourceQuery(!web && enabled && revision ? read : null);
  if (web) return url && image ? { image: url } : text;
  if (local.error) return { error: local.error };
  if (!local.value) return;
  if (image ? /^data:image\/(png|jpeg|gif|webp);base64,/i.test(local.value.image || '') : local.value.text !== undefined) return local.value;
  return { error: '此文件无法预览，可导出后查看。' };
}

export function RecoveryExport({ web, source, title }: { web: boolean; source: Source; title: string }) {
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<{ message: string; error?: boolean }>();
  if (web) {
    const { space, path, id, revision } = source;
    const href = consoleURL(id ? 'version' : 'file', { space, id, path: id ? undefined : path, revision });
    return <a className="btn" href={href} download>{title}</a>;
  }
  async function save() {
    if (busy || !source.revision) return;
    setNotice(undefined);
    setBusy(true);
    try {
      const exported = await desktop.localRecovery<boolean>({ action: 'export', ...source });
      if (exported) setNotice({ message: '已导出' });
    } catch (reason) {
      setNotice({ message: errorMessage(reason), error: true });
    } finally {
      setBusy(false);
    }
  }
  return <>
    <button className="btn" onClick={() => void save()} disabled={busy || !source.revision}>{busy ? '正在导出…' : title}</button>
    {notice && <small className="archive-target" role={notice.error ? 'alert' : 'status'}>{notice.message}</small>}
  </>;
}
