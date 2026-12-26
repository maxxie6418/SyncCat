import { SpaceBackups } from './BackupPage';
import { BatchConflicts, maxPairs } from './BatchConflicts';
import { useEffect, useMemo, useState } from 'react';
import { formatBytes } from '../model';
import { Blank, Card, Tabs, Tip } from '../ui';
import type { Workspace } from '../useWorkspace';
import { api, RequestError } from './requests';
import { consoleURL, ResultNotice, useResourceQuery, VerifyDialog } from './consoleState';
import { loadVersions, RecoveryExport, useConflictList, useRecoveryPreview, useReview, useVersions, type Conflict } from './RecoveryAccess';
import { archiveIndex, compareLines, directoryOf, extensionOf, type Version } from './archive';
import { CsvPreview, PdfPreview } from './ArchivePreview';
import { MarkdownPreview } from './MarkdownPreview';
type Selection = { web: boolean; space: string; refresh: (created?: Version[]) => void; initialVersion?: string; writable: boolean; revision: number; initialPath?: string };

const reasons: Record<string, string> = { edit: '编辑前', conflict: '冲突处置', restore: '恢复前', sync: '同步归档' };

function VersionDetail({ web, space, item, refresh, writable }: Selection & { item: Version }) {
  const [confirm, setConfirm] = useState(false);
  const [target, setTarget] = useState<string>();
  const [backups, setBackups] = useState(false);
  const { review, notice, submit, ready } = useReview(web, space, { id: item.id }, writable, refresh);
  const source = { space, id: item.id, path: item.path, revision: review?.source };
  const link = consoleURL('version', { space, id: item.id, revision: review?.source });
  const [render, setRender] = useState(false);
  const showText = /\.(txt|md|csv|json|log|xml|ya?ml)$/i.test(item.path);
  const showImage = /\.(png|jpe?g|gif|webp)$/i.test(item.path);
  const preview = useRecoveryPreview(web, source, ready && (showText || showImage), showImage);
  return <Card title={item.path}>
    <p className="muted">{item.reason === 'sync' ? '同步归档' : '应用归档 · ' + (reasons[item.reason] ?? item.reason)} · {formatBytes(item.size)}</p>
    <div className="mono">归档 {archiveTime(item.archivedAt)} · 原修改 {archiveTime(item.modifiedAt)}</div>
    {notice}
    {ready && showText && <><ResultNotice error={preview?.error} pending={!preview} />{preview?.text !== undefined && <>
      {/\.md$/i.test(item.path) && <button className="btn" aria-pressed={render} onClick={() => setRender(!render)}>Markdown 预览</button>}
      {/\.csv$/i.test(item.path) && <button className="btn" aria-pressed={render} onClick={() => setRender(!render)}>表格预览</button>}
      {render && /\.csv$/i.test(item.path) ? <CsvPreview source={preview.text} /> : render ? <MarkdownPreview source={preview.text} /> : <pre className="file-preview-text">{preview.text}</pre>}
    </>}</>}
    {ready && web && /\.pdf$/i.test(item.path) && <PdfPreview key={link} link={link} size={item.size} />}
    {ready && showImage && <><ResultNotice error={preview?.error} pending={!preview} />
      {preview?.image && <img className="file-preview-image" alt={item.path} src={preview.image} />}</>}
    {!web && !showText && !showImage && <small>请导出此版本后在本机查看。</small>}
    <div className="console-actions">
      {!writable && <small>只读空间</small>}
      <RecoveryExport web={web} source={source} title="导出版本" />
      <button className="btn primary" disabled={!writable || !review} onClick={() => { setTarget(undefined); setConfirm(true); }}>恢复到原位置</button>
      <button className="btn" disabled={!writable || !review} onClick={() => { setTarget(''); setConfirm(true); }}>恢复到其他位置</button>
    </div>
    {web && <button type="button" className="text-btn" aria-expanded={backups} onClick={() => setBackups(!backups)}>{backups ? '收起冷备快照' : '查询此文件的冷备快照'}</button>}
    {web && backups && <SpaceBackups key={item.path} space={space} file={item.path} />}
    {confirm && writable && review && <VerifyDialog verify={web} title="恢复历史版本" close={() => setConfirm(false)}
      run={() => submit({ id: item.id, target })} disabled={target !== undefined && !target.trim()}>
      <p className="archive-target">{item.path} · {archiveTime(item.archivedAt)} · {formatBytes(item.size)}</p>
      <p>恢复会进入同步。{target !== undefined ? '仅在当前空间已有目录中新建文件，不覆盖同名文件。' : review.target === 'missing' ? '原位置没有文件，将新建文件。' : '将先归档当前文件，再替换为所选版本。'}</p>
      {target !== undefined && <label className="app-modal-field">目标相对路径<input required placeholder="例如 恢复副本.txt" value={target} onChange={event => setTarget(event.target.value)} /></label>}</VerifyDialog>}
  </Card>;
}

const pageSize = 20;
const emptyFilter = { query: '', exact: false, reason: '', extension: '', from: '', to: '' };
const archiveTime = (at: number) => Number.isFinite(at) ? new Date(at).toLocaleString('zh-CN', { hour12: false }) : '未知';

function Filters({ items, filter, update, layout, setLayout }: {
  items: Version[]; filter: typeof emptyFilter; update: (change: Partial<typeof emptyFilter>) => void;
  layout?: string; setLayout?: (value: string) => void;
}) {
  return (<div className="version-filters">
      <input className="setting-select" type="search" aria-label="搜索归档路径" placeholder="搜索归档路径" value={filter.query}
        onChange={event => update({ query: event.target.value, exact: false })} />
      {setLayout && <select className="setting-select" aria-label="历史版本布局" value={layout} onChange={event => setLayout(event.target.value)}>
        <option value="files">文件清单</option><option value="timeline">归档时间线</option><option value="directories">目录索引</option>
      </select>}
      <select className="setting-select" aria-label="归档原因" value={filter.reason} onChange={event => update({ reason: event.target.value })}>
        <option value="">全部原因</option>{Object.entries(reasons).map(([key, value]) => <option key={key} value={key}>{value}</option>)}
      </select>
      <select className="setting-select" aria-label="文件格式" value={filter.extension} onChange={event => update({ extension: event.target.value })}>
        <option value="">全部格式</option>{Array.from(new Set(items.map(item => extensionOf(item.path)))).sort().map(ext => <option key={ext}>{ext}</option>)}
      </select>
      <label>归档起始日<input className="setting-select" type="date" value={filter.from} max={filter.to || undefined} onChange={event => update({ from: event.target.value })} /></label>
      <label>归档截止日<input className="setting-select" type="date" value={filter.to} min={filter.from || undefined} onChange={event => update({ to: event.target.value })} /></label>
    </div>);
}

function ArchiveSearch({ scope, open, web }: { web: boolean; scope: string; open: (item: Version) => void }) {
  const spaces: { id: string; label: string }[] = useMemo(() => JSON.parse(scope), [scope]);
  const read = useMemo(() => async (signal: AbortSignal) => {
    const items: Version[] = [];
    let incomplete = 0;
    for (const { id } of spaces) {
      if (signal.aborted) break;
      try {
        const data = await loadVersions(web, id, signal);
        for (const item of data.versions) if (item.space === id) items.push(item);
        if (data.engineError) incomplete++;
      } catch (error) {
        if (error instanceof RequestError && error.status === 401) throw error;
        incomplete++;
      }
    }
    return { items, incomplete };
  }, [spaces, web]);
  const result = useResourceQuery(read);
  const [filter, setFilter] = useState(emptyFilter);
  const [page, setPage] = useState(0);
  const items = result.value?.items ?? [];
  const { rows } = useMemo(() => archiveIndex(items, filter), [items, filter]);
  return <Card title="跨空间检索">
    {!result.value && !result.error && <p role="status">正在逐个读取空间，归档较多时可能需要较长时间。</p>}
    <ResultNotice error={result.error} pending={!result.value} />
    {!!result.value?.incomplete && <p role="status">{result.value.incomplete} 个空间未能完整读取，仅显示可见归档。</p>}
    <Filters items={items} filter={filter} update={change => { setPage(0); setFilter({ ...filter, ...change }); }} />
    <div className="console-actions">
      <span role="status">{filter.from > filter.to && filter.to ? '起始日不能晚于截止日' : rows.length + ' 个版本'}</span>
      <button className="btn" disabled={!page} onClick={() => setPage(page - 1)}>上一页</button>
      <button className="btn" disabled={(page + 1) * pageSize >= rows.length} onClick={() => setPage(page + 1)}>下一页</button>
    </div>
    <ul className="console-list">{rows.slice(page * pageSize, (page + 1) * pageSize).map(item =>
      <li key={JSON.stringify([item.space, item.id])}><button className="console-list-button archive-row" onClick={() => open(item)}>
        <span>{spaces.find(s => s.id === item.space)?.label} ({item.space}) · {item.path}</span>
        <small>{archiveTime(item.archivedAt)} · {reasons[item.reason]} · {formatBytes(item.size)}</small>
      </button></li>)}</ul>
  </Card>;
}

function Versions({ items, engineReadable, disabled, ...selection }: Selection & {
  items: Version[]; engineReadable: boolean; disabled: boolean;
}) {
  const [layout, setLayout] = useState('files');
  const [filter, setFilter] = useState({ ...emptyFilter, query: selection.initialPath ?? '', exact: !!selection.initialPath });
  const [selected, setSelected] = useState(selection.initialVersion ?? '');
  const [directory, setDirectory] = useState('');
  const index = useMemo(() => archiveIndex(items, filter), [items, filter]);
  const { files, directories, rows } = index;
  const picked = selected ? rows.find(item => item.id === selected) : rows[0];
  const folder = picked ? directoryOf(picked.path) : directories.has(directory) ? directory : directories.keys().next().value ?? '';
  const list = layout === 'timeline' ? rows : layout === 'directories' ? directories.get(folder) ?? []
    : Array.from(files.values(), versions => versions[0]);
  const active = (item: Version) => layout === 'timeline' ? item.id === picked?.id : item.path === picked?.path;
  const page = Math.max(0, Math.floor(list.findIndex(active) / pageSize));
  const sizes = items.reduce((sum, item) => {
    sum[item.reason === 'sync' ? 'engine' : 'app'] += item.size;
    return sum;
  }, { app: 0, engine: 0 });
  function update(change: Partial<typeof filter>) {
    setFilter({ ...filter, ...change });
    setSelected('');
    setDirectory('');
  }
  const invalid = filter.from && filter.to && filter.from > filter.to;
  return <div className="console-two-columns"><Card title="归档文件">
    <p className="muted">当前空间可见版本合计 · 应用归档 {formatBytes(sizes.app)} · 同步归档 {engineReadable ? formatBytes(sizes.engine) : '未知'}</p>
    <Filters {...{ items, filter, update, layout, setLayout }} />
    <div className="console-actions">
      <span className="mono" role="status">{files.size} 个文件 · {rows.length} 个版本</span>
      {Object.values(filter).some(Boolean) && <button className="text-btn" onClick={() => update(emptyFilter)}>清空筛选</button>}
    </div>
    {layout === 'directories' && directories.size > 0 && <select aria-label="归档目录" className="setting-select" value={folder}
      onChange={event => { setDirectory(event.target.value); setSelected(directories.get(event.target.value)![0].id); }}>
      {Array.from(directories.keys()).sort().map(path => <option key={path} value={path}>{path || '根目录'}（{directories.get(path)!.length} 个文件）</option>)}
    </select>}
    {invalid ? <Blank title="起始日不能晚于截止日" /> : !rows.length && <Blank title={items.length ? '没有符合筛选条件的版本'
      : disabled ? '同步版本留存已关闭，暂无应用归档' : engineReadable ? '当前空间暂无历史版本' : '暂无可见归档，无法确认同步历史'} />}
    {selected && !picked && <p role="status">原选版本已不可用，请重新选择。</p>}
    <ul className="console-list">{list.slice(page * pageSize, (page + 1) * pageSize).map(item =>
      <li key={item.id}><button className="console-list-button archive-row" aria-current={active(item) ? 'true' : undefined}
        onClick={() => { if (!active(item)) setSelected(item.id); }}>
        <span>{layout === 'directories' ? item.path.slice(folder.length) : item.path}</span>
        <small className="mono">{layout === 'timeline' ? archiveTime(item.archivedAt) + ' · ' + (reasons[item.reason] ?? item.reason)
          : files.get(item.path)!.length + ' 个版本'}</small>
      </button></li>)}</ul>
    {list.length > pageSize && <div className="console-actions">
      <button className="btn" disabled={!page} onClick={() => setSelected(list[(page - 1) * pageSize].id)}>上一页</button>
      <span className="mono">{page + 1} / {Math.ceil(list.length / pageSize)}</span>
      <button className="btn" disabled={(page + 1) * pageSize >= list.length} onClick={() => setSelected(list[(page + 1) * pageSize].id)}>下一页</button>
    </div>}
  </Card>{picked && <div className="archive-detail">
    <label className="app-modal-field">所选文件的版本
      <select value={picked.id} onChange={event => setSelected(event.target.value)}>
        {files.get(picked.path)!.map((v, i) => <option key={v.id} value={v.id}>{i + 1} · {archiveTime(v.archivedAt)} · {reasons[v.reason] ?? v.reason} · {formatBytes(v.size)}</option>)}
      </select>
    </label>
    <VersionDetail key={selection.revision + ':' + picked.id} {...selection} item={picked} />
  </div>}</div>;
}

function ConflictDetail({ web, space, item, refresh, writable }: Selection & { item: Conflict }) {
  const [keep, setKeep] = useState<'original' | 'conflict'>();
  const { review, notice, submit, ready } = useReview(web, space, { path: item.path }, writable, refresh);
  const isText = /\.(txt|md|csv|json|log|xml|ya?ml)$/i.test(item.original);
  const isImage = /\.(png|jpe?g|gif|webp)$/i.test(item.original);
  const original = ready && review?.target !== 'missing';
  const leftSource = { space, path: item.original, revision: review?.target };
  const rightSource = { space, path: item.path, revision: review?.source };
  const left = useRecoveryPreview(web, leftSource, original && (isText || isImage), isImage);
  const right = useRecoveryPreview(web, rightSource, ready && (isText || isImage), isImage);
  const [diff, setDiff] = useState(false);
  const comparable = left?.text !== undefined && right?.text !== undefined;
  const changes = useMemo(() => diff && left?.text !== undefined && right?.text !== undefined
    ? compareLines(left.text, right.text) : null, [diff, left?.text, right?.text]);
  return <Card title={item.original}>
    {notice}
    {ready && comparable && <button type="button" className="btn" aria-pressed={diff} onClick={() => setDiff(!diff)}>逐行对比</button>}
    {ready && diff && comparable && (!changes ? <p role="status">文本较长，保留并排预览。</p>
      : left?.text === right?.text ? <p role="status">两份文本相同</p>
      : <div className="archive-diff mono" role="region" aria-label="逐行差异" tabIndex={0}>
        <div><b>当前</b><b>副本</b><span>− 仅当前文件　+ 仅冲突副本</span></div>
        {changes.map((line, index) => <div key={index} className={!line.left ? 'added' : !line.right ? 'removed' : ''}>
          <span>{line.left}</span><span>{line.right}</span><code>{!line.left ? '+ ' : !line.right ? '− ' : ' '}{line.text.replace(/\r$/, '␍')}</code>
        </div>)}
      </div>)}
    {ready && <div className="console-two-columns archive-comparison">
      {[{ title: '当前文件', source: leftSource, data: left, exists: original, size: review?.targetSize, at: review?.targetModified },
        { title: '冲突副本', source: rightSource, data: right, exists: true, size: review?.sourceSize, at: review?.sourceModified }].map(side => <div key={side.source.path}>
        <div className="console-row"><strong>{side.title}</strong>
          {side.exists && <RecoveryExport web={web} source={side.source} title="导出" />}</div>
        {!side.exists && <p className="muted">当前文件已不存在。</p>}
        {side.exists && <small className="archive-target">{side.source.path}</small>}
        {side.exists && side.size != null && <p className="muted">{formatBytes(side.size)} · {archiveTime(side.at ?? NaN)}</p>}
        {side.exists && (isText || isImage) && <ResultNotice error={side.data?.error} pending={!side.data} />}
        {side.exists && isText && !changes && side.data?.text !== undefined && <pre className="file-preview-text">{side.data.text}</pre>}
        {side.exists && side.data?.image && <img className="file-preview-image" src={side.data.image} alt={side.title} />}
      </div>)}
    </div>}
    <div className="console-actions">
      <button className="btn" disabled={!writable || !review || !original} onClick={() => setKeep('original')}>保留当前文件</button>
      <button className="btn primary" disabled={!writable || !review} onClick={() => setKeep('conflict')}>保留冲突副本</button>
    </div>
    {keep && writable && review && <VerifyDialog verify={web} title="处理同步冲突" close={() => setKeep(undefined)}
      run={() => submit({ path: item.path, keep })}>
      <p className="archive-target">将保留{keep === 'original' ? '当前文件' : '冲突副本'} · {keep === 'original' ? item.original : item.path}</p>
      <p>保留前会归档其他版本。结果会按空间规则同步。</p></VerifyDialog>}
  </Card>;
}

function ConflictList(selection: Selection) {
  const records = useConflictList(selection.web, selection.space);
  if (!records.value) return <ResultNotice error={records.error} pending={!records.error} />;
  return <Conflicts {...selection} items={records.value.conflicts} />;
}

function Conflicts({ items, ...selection }: Selection & { items: Conflict[] }) {
  const { initialPath } = selection;
  const [chosen, setChosen] = useState(new Set<string>());
  const [batch, setBatch] = useState<Conflict[]>();
  function toggle(path: string) {
    const updated = new Set(chosen);
    if (updated.has(path)) updated.delete(path);
    else updated.add(path);
    setChosen(updated);
  }
  const [selected, setSelected] = useState(() => {
    if (!initialPath) return items[0]?.path;
    const matches = items.filter(value => value.original === initialPath);
    return items.find(value => value.path === initialPath)?.path ?? (matches.length === 1 ? matches[0].path : initialPath);
  });
  const item = items.find(value => value.path === selected);
  return <div className="management-split"><Card title="待处理" action={<small className="mono">{items.length} 项</small>}>
    {items.length > 0 && <div className="console-row">
      <button type="button" className="text-btn" onClick={() => setChosen(chosen.size ? new Set() :
        new Set(items.slice(0, maxPairs).map(value => value.path)))}>
        {chosen.size ? '取消全选' : items.length > maxPairs ? '选择前 ' + maxPairs + ' 项' : '全选'}</button>
      <button type="button" className="btn" disabled={!chosen.size}
        onClick={() => setBatch(items.filter(value => chosen.has(value.path)))}>批量预览（{chosen.size}）</button>
    </div>}
    {batch && <BatchConflicts web={selection.web} space={selection.space} writable={selection.writable} items={batch}
      close={archives => { setBatch(undefined); if (archives) selection.refresh(archives); }} />}
    {!items.length && <Blank title="暂无待处理冲突" />}
    {!item && items.length > 0 && <p className="muted" role="status">请从列表重新选择冲突副本。</p>}
    <ul className="console-list">{items.map(value => <li key={value.path} className="conflict-choice">
      <input type="checkbox" checked={chosen.has(value.path)} aria-label={'选择 ' + value.path}
        disabled={!chosen.has(value.path) && chosen.size >= maxPairs} onChange={() => toggle(value.path)} />
      <button className="console-list-button" aria-current={item?.path === value.path ? 'true' : undefined}
      onClick={() => setSelected(value.path)}><span className="archive-target"><strong>{value.original}</strong>
        <small className="mono">{value.path} · {archiveTime(value.modifiedAt)}</small></span></button></li>)}</ul>
  </Card>{item && <ConflictDetail key={selection.revision + ':' + item.path} {...selection} item={item} />}</div>;
}

export function RecoveryPage({ ws, target, initialView, initialPath, refreshConflicts }: {
  refreshConflicts: () => void;
  ws: Workspace; target: string | null; initialView?: 'conflicts' | 'versions'; initialPath?: string;
}) {
  const spaces = (ws.snapshot?.spaces ?? []).filter(item => ws.web || item.type !== 'receiveencrypted');
  const [chosen, setChosen] = useState(() => target ?? spaces[0]?.id);
  const first = spaces[0]?.id;
  useEffect(() => { if (!chosen && first) setChosen(first); }, [chosen, first]);
  const space = spaces.find(item => item.id === chosen)?.id;
  const [search, setSearch] = useState(false);
  const [jump, setJump] = useState<Version>();
  const [created, setCreated] = useState<Version[]>([]);
  function choose(id: string, item?: Version) {
    setChosen(id);
    setJump(item);
    setCreated([]);
    setSearch(false);
    setPolicy(undefined);
  }
  const focus = jump?.space === space ? jump : undefined;
  const path = focus?.path ?? (space === target ? initialPath : undefined);
  const records = useVersions(ws.web, search ? undefined : space);
  const [revision, setRevision] = useState(0);
  const refresh = (archives: Version[] = []) => {
    setCreated(archives);
    setRevision(value => value + 1);
    records.refresh();
    refreshConflicts();
  };
  const selection = { web: ws.web, refresh, revision, writable: !!records.value?.writable, initialPath: path, initialVersion: focus?.id };
  const [policy, setPolicy] = useState<{ space: string; count: string }>();
  useEffect(() => {
    if (policy && (policy.space !== space || !records.value?.policyEditable)) setPolicy(undefined);
  }, [space, records.value?.policyEditable, policy]);
  if (search) {
    const scope = JSON.stringify(spaces.map(({ id, label }) => ({ id, label })));
    return <section className="console-page">
      <header className="page-header"><h1>恢复管理</h1><button className="btn" onClick={() => setSearch(false)}>返回单个空间</button></header>
      <ArchiveSearch web={ws.web} key={scope} scope={scope} open={item => choose(item.space, item)} />
    </section>;
  }
  return <section className="console-page">
    <header className="page-header"><div className="page-title-wrap"><h1>恢复管理</h1><Tip text={ws.web ? '按空间核对冲突、历史版本和冷备快照。跨空间检索可查找归档文件。' : '查阅本机留存的版本和冲突副本。可先导出确认，再选择恢复。'} /></div><div className="console-actions">
      <button className="btn" disabled={!spaces.length} onClick={() => setSearch(true)}>跨空间检索</button>
      {spaces.length > 0 && <select className="setting-select" aria-label="恢复来源空间" value={space ?? ''} onChange={event => choose(event.target.value)}>
        {!space && <option disabled value="">请选择空间</option>}
        {spaces.map(item => <option key={item.id} value={item.id}>{item.label || item.id}</option>)}
      </select>}
      {ws.web && <button className="btn" disabled={!space || !records.value?.policyEditable} onClick={() => space && setPolicy({ space, count: String(records.value?.keep ?? 0) })}>版本保留设置</button>}
      <button className="btn" disabled={!space} onClick={() => refresh()}>刷新</button>
    </div></header>
    <ResultNotice error={records.error} pending={!!space && !records.value} />
    {records.value?.policy === 'external' && <small>当前使用外部归档，请在对应归档工具中核对旧版。</small>}
    {['staggered', 'trashcan'].includes(records.value?.policy ?? '') && <small>当前同步归档采用{records.value?.policy === 'staggered' ? '阶梯保留' : '回收站'}。如需调整，请前往同步空间的基础设置。</small>}
    {records.value?.engineError && <p className="muted" role="status">当前无法读取部分归档，请检查引擎及归档磁盘。</p>}
    {records.value && !selection.writable && <p className="muted" role="status">当前空间仅可查看和导出文件。</p>}
    {!space && <Card title="同步空间"><Blank title={chosen ? "原空间已不可用，请重新选择" : "暂无可查询空间"} /></Card>}
    {created.length > 0 && <div className="recovery-created">{created.map((item, i) => item.space === space && records.value?.versions.some(v => v.id === item.id && v.path === item.path) &&
      <button key={item.id} className="btn archive-target" onClick={() => choose(item.space, item)}>
        查看本次归档 · {item.conflictSource ?? (item.reason === 'restore' ? '恢复前文件' : i === 0 ? '冲突副本' : '原文件')} · {item.path}
      </button>)}</div>}
    {space && records.value && <Tabs key={JSON.stringify([space, focus?.id])} label="恢复管理分类" initial={focus ? 'versions' : initialView ?? 'conflicts'} items={[
      { id: 'conflicts', label: '冲突处理', content: <ConflictList key={revision} {...selection} space={space} /> },
      { id: 'versions', label: '历史版本', content: <Versions {...selection} space={space} items={records.value.versions}
        disabled={!records.value.engineError && records.value.policy === ''}
        engineReadable={!records.value.engineError && ((!ws.web || records.value.policyEditable) && !!records.value.policy || records.value.versions.some(item => item.reason === 'sync'))} /> },
      ...(ws.web ? [{ id: 'backups', label: '冷备快照', content: <SpaceBackups key={space} space={space} /> }] : []),
    ]} />}
    {ws.web && space && records.value?.policyEditable && policy?.space === space && <VerifyDialog title="设置同步版本保留" close={() => setPolicy(undefined)} run={async () => {
      const count = Number(policy.count);
      if (!policy.count || !Number.isInteger(count) || count < 0 || count > 1000) throw new Error('请输入 0 到 1000 之间的整数。');
      await api(consoleURL('versions/policy', { space }), { count }); records.refresh();
    }}><p>此设置只影响 Syncthing 同步归档。编辑、恢复与处理冲突时保存的应用归档会继续保留。</p>
    <label className="app-modal-field">每个文件保留的版本数（0 表示停用）
      <input type="number" min="0" max="1000" required value={policy.count} onChange={event => setPolicy({ space, count: event.target.value })} />
    </label></VerifyDialog>}
  </section>;
}
