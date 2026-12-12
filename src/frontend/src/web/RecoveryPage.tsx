import { useState } from 'react';
import { displayTime, formatBytes } from '../model';
import { Blank, Card, Tabs } from '../ui';
import type { Workspace } from '../useWorkspace';
import { api, RequestError } from './requests';
import { consoleURL, ResultNotice, useConsoleQuery, VerifyDialog } from './consoleState';
import { useTextPreview } from './FilesPage';

type Version = { id: string; space: string; path: string; reason: string; size: number; modifiedAt: number; archivedAt: number };
type Conflict = { path: string; original: string; modifiedAt: number };
type Repository = { versions: Version[]; conflicts: Conflict[]; policy: string; keep: number; policyEditable: boolean; engineError: boolean; writable: boolean };
type Review = { source: string; target: string };
type Selection = { space: string; refresh: () => void; writable: boolean; revision: number; initialPath?: string };

const reasons: Record<string, string> = { edit: '编辑前', conflict: '冲突处置', restore: '恢复前', sync: '同步归档' };

function useReview(url: string, writable: boolean, refresh: () => void) {
  const result = useConsoleQuery<Review>(writable ? url : null);
  const [stale, setStale] = useState('');
  const review = !stale && result.value?.source && result.value.target ? result.value : undefined;
  const error = stale || result.error || (result.value && !review ? '请刷新页面后重新核对文件。' : '');
  async function submit(action: string, body: object) {
    if (!review) throw new Error('请先重新核对文件。');
    try {
      await api(action, { ...body, review });
      refresh();
    } catch (reason) {
      if (!(reason instanceof RequestError) || ![409, 428].includes(reason.status)) throw reason;
      setStale(reason.message);
    }
  }
  const notice = writable ? <>
    <ResultNotice error={error} pending={!review} />
    {error && <button className="btn" onClick={refresh}>重新核对</button>}
  </> : null;
  return { review, notice, submit };
}

function VersionDetail({ space, item, refresh, writable }: Selection & { item: Version }) {
  const [confirm, setConfirm] = useState(false);
  const { review, notice, submit } = useReview(consoleURL('versions', { space, id: item.id, review: 'restore' }), writable, refresh);
  const params = { space, id: item.id, revision: review?.source };
  const link = consoleURL('version', params);
  const previewURL = !writable || review ? consoleURL('version', { ...params, view: 'preview' }) : null;
  const showText = /\.(txt|md|csv|json|log|xml|ya?ml)$/i.test(item.path);
  const preview = useTextPreview(showText ? previewURL : null);
  return <Card title={item.path}>
    <p className="muted">{displayTime(new Date(item.archivedAt).toISOString())} · {reasons[item.reason] ?? item.reason} · {formatBytes(item.size)}</p>
    {notice}
    {previewURL && showText && <><ResultNotice error={preview?.error} pending={!preview} />{preview?.text !== undefined && <pre className="file-preview-text">{preview.text}</pre>}</>}
    {previewURL && /\.(png|jpe?g|gif|webp)$/i.test(item.path) && <img className="file-preview-image" alt={item.path} src={previewURL} />}
    <div className="console-actions">
      {!writable && <small>只读空间</small>}
      <a className="btn" href={link} download>导出版本</a>
      <button className="btn primary" disabled={!review} onClick={() => setConfirm(true)}>恢复到原位置</button>
    </div>
    {confirm && review && <VerifyDialog title="恢复历史版本" close={() => setConfirm(false)}
      run={() => submit(consoleURL('version/restore', { space }), { id: item.id })}>
      <p>恢复会进入同步。{review.target === 'missing' ? '原位置没有文件，将新建文件。' : '将先归档当前文件，再替换为所选版本。'}</p></VerifyDialog>}
  </Card>;
}

function Versions({ items, engineReadable, ...selection }: Selection & { items: Version[]; engineReadable: boolean }) {
  const { initialPath } = selection;
  const [layout, setLayout] = useState('files');
  const [query, setQuery] = useState(initialPath ?? '');
  const [selected, setSelected] = useState('');
  const [reason, setReason] = useState('');
  const rows = items.filter(item => (!reason || reason === item.reason) && (query === initialPath
    ? item.path === query : item.path.toLowerCase().includes(query.trim().toLowerCase())));
  if (layout === 'directories') rows.sort((a, b) => a.path.localeCompare(b.path) || b.archivedAt - a.archivedAt);
  const picked = rows.find(item => item.id === selected) ?? rows[0];
  const sizes = items.reduce((sum, item) => {
    sum[item.reason === 'sync' ? 'engine' : 'app'] += item.size;
    return sum;
  }, { app: 0, engine: 0 });
  return <div className="console-two-columns"><Card title="归档文件">
    <p className="muted">当前空间可见版本合计 · 应用归档 {formatBytes(sizes.app)} · 同步归档 {engineReadable ? formatBytes(sizes.engine) : '未知'}</p>
    <div className="version-filters">
      <input className="setting-select" type="search" aria-label="搜索归档路径" placeholder="搜索归档路径" value={query} onChange={event => setQuery(event.target.value)} />
      <select className="setting-select" aria-label="历史版本布局" value={layout} onChange={event => setLayout(event.target.value)}>
        <option value="files">文件清单</option><option value="timeline">归档时间线</option><option value="directories">目录索引</option>
      </select>
      <select className="setting-select" aria-label="归档原因" value={reason} onChange={event => setReason(event.target.value)}>
        <option value="">全部原因</option>{Object.entries(reasons).map(([key, value]) => <option key={key} value={key}>{value}</option>)}
      </select>
    </div>
    {!rows.length && <Blank title="暂无历史版本" />}
    <ul className="console-list">{rows.map(item => <li key={item.id}><button className="console-list-button" aria-current={item.id === picked?.id ? 'true' : undefined}
      onClick={() => setSelected(item.id)}>
      <span>{layout === 'timeline' ? `${displayTime(new Date(item.archivedAt).toISOString())} · ${item.path}` : item.path}</span>
      <small>{layout === 'timeline' ? reasons[item.reason] ?? item.reason : displayTime(new Date(item.archivedAt).toISOString())}</small>
    </button></li>)}</ul>
  </Card>{picked && <VersionDetail key={selection.revision + ':' + picked.id} {...selection} item={picked} />}</div>;
}

function ConflictDetail({ space, item, refresh, writable }: Selection & { item: Conflict }) {
  const [keep, setKeep] = useState<'original' | 'conflict'>();
  const { review, notice, submit } = useReview(consoleURL('versions', { space, path: item.path, review: 'conflict' }), writable, refresh);
  const isText = /\.(txt|md|csv|json|log|xml|ya?ml)$/i.test(item.original);
  const isImage = /\.(png|jpe?g|gif|webp)$/i.test(item.original);
  const ready = !writable || !!review;
  const original = ready && review?.target !== 'missing' ? consoleURL('file', { space, path: item.original, view: 'preview', revision: review?.target }) : null;
  const conflict = ready ? consoleURL('file', { space, path: item.path, view: 'preview', revision: review?.source }) : null;
  const left = useTextPreview(isText ? original : null), right = useTextPreview(isText ? conflict : null);
  return <Card title={item.original}>
    {notice}
    {ready && <div className="console-two-columns">
      {[{ title: '当前文件', path: item.original, data: left, url: original, revision: review?.target },
        { title: '冲突副本', path: item.path, data: right, url: conflict, revision: review?.source }].map(side => <div key={side.path}>
        <div className="console-row"><strong>{side.title}</strong>{side.url && <a className="btn" download
          href={consoleURL('file', { space, path: side.path, revision: side.revision })}>导出</a>}</div>
        {!side.url && <p className="muted">当前文件已不存在。</p>}
        {side.url && isText && <><ResultNotice error={side.data?.error} pending={!side.data} /><pre className="file-preview-text">{side.data?.text}</pre></>}
        {side.url && isImage && <img className="file-preview-image" src={side.url} alt={side.title} />}
      </div>)}
    </div>}
    <div className="console-actions">
      <button className="btn" disabled={!review || !original} onClick={() => setKeep('original')}>保留当前文件</button>
      <button className="btn primary" disabled={!review} onClick={() => setKeep('conflict')}>保留冲突副本</button>
    </div>
    {keep && review && <VerifyDialog title="处理同步冲突" close={() => setKeep(undefined)}
      run={() => submit(consoleURL('conflict', { space }), { path: item.path, keep })}>
      <p>保留前会归档其他版本。结果会按空间规则同步。</p></VerifyDialog>}
  </Card>;
}

function Conflicts({ items, ...selection }: Selection & { items: Conflict[] }) {
  const { initialPath } = selection;
  const [selected, setSelected] = useState(initialPath ?? '');
  const item = items.find(value => value.path === selected) ?? (initialPath && selected === initialPath
    ? items.find(value => value.original === initialPath) : items[0]);
  return <div className="console-two-columns"><Card title="待处理冲突">
    {!items.length && <Blank title="暂无待处理冲突" />}
    {initialPath && !item && <p className="muted" role="status">列表中没有此文件的冲突</p>}
    <ul className="console-list">{items.map(value => <li key={value.path}><button className="console-list-button" aria-current={item?.path === value.path ? 'true' : undefined}
      onClick={() => setSelected(value.path)}>{value.original}</button></li>)}</ul>
  </Card>{item && <ConflictDetail key={selection.revision + ':' + item.path} {...selection} item={item} />}</div>;
}

export function RecoveryPage({ ws, target, initialView, initialPath }: {
  ws: Workspace; target: string | null; initialView?: 'conflicts' | 'versions'; initialPath?: string;
}) {
  const [chosen, setChosen] = useState(target);
  const spaces = ws.snapshot?.spaces ?? [];
  const space = spaces.find(item => item.id === chosen)?.id ?? spaces[0]?.id;
  const path = space === target ? initialPath : undefined;
  const records = useConsoleQuery<Repository>(space ? consoleURL('versions', { space }) : null);
  const [revision, setRevision] = useState(0);
  const refresh = () => { setRevision(value => value + 1); records.refresh(); };
  const selection = { refresh, revision, writable: !!records.value?.writable, initialPath: path };
  const [policy, setPolicy] = useState<number>();
  return <section className="console-page">
    <header className="page-header"><h1>恢复管理</h1><div className="console-actions">
      {space && <select className="setting-select" aria-label="恢复来源空间" value={space} onChange={event => setChosen(event.target.value)}>
        {spaces.map(item => <option key={item.id} value={item.id}>{item.label || item.id}</option>)}
      </select>}
      <button className="btn" disabled={!records.value?.policyEditable} onClick={() => setPolicy(records.value?.keep ?? 0)}>版本保留设置</button>
      <button className="btn" disabled={!space} onClick={refresh}>刷新</button>
    </div></header>
    <ResultNotice error={records.error} pending={!!space && !records.value} />
    {records.value?.engineError && <p className="muted" role="status">当前无法读取 Syncthing 同步归档。</p>}
    {records.value && !selection.writable && <p className="muted" role="status">当前空间仅可查看和导出文件。</p>}
    {!space && <Card title="同步空间"><Blank title="暂无可查询空间" /></Card>}
    {space && records.value && <Tabs key={space} label="恢复管理分类" initial={initialView ?? (target ? 'versions' : 'conflicts')} items={[
      { id: 'conflicts', label: '待处理冲突', content: <Conflicts {...selection} space={space} items={records.value.conflicts} /> },
      { id: 'versions', label: '历史版本', content: <Versions {...selection} space={space} items={records.value.versions}
        engineReadable={!records.value.engineError && (records.value.policyEditable && records.value.policy === 'simple' || records.value.versions.some(item => item.reason === 'sync'))} /> },
    ]} />}
    {space && policy !== undefined && <VerifyDialog title="设置同步版本保留" close={() => setPolicy(undefined)} run={async () => {
      if (!Number.isInteger(policy) || policy < 0 || policy > 1000) throw new Error('请输入 0 到 1000 之间的整数。');
      await api(consoleURL('versions/policy', { space }), { count: policy }); records.refresh();
    }}><p>此设置只影响 Syncthing 同步归档。编辑、恢复与处理冲突时保存的应用归档会继续保留。</p>
    <label className="app-modal-field">每个文件保留的版本数（0 表示停用）
      <input type="number" min="0" max="1000" value={policy} onChange={event => setPolicy(Number(event.target.value))} />
    </label></VerifyDialog>}
  </section>;
}
