import { FileIcon } from '../FileIcon';
import { useCallback, useDeferredValue, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { PrivateNote, leaveNote } from '../PrivateNote';
import { FocusControl, IndexButton } from '../NativeTools';
import { CheckFile } from '../SyncHistory';
import { Badge, Blank, Card, Icon } from '../ui';
import type { Workspace } from '../useWorkspace';
import { filePeerStatus, peerProgress, progressText } from '../spaceProgress';
import { formatBytes, queueStates } from '../model';
import { api, request, RequestError } from './requests';
import { consoleURL, errorMessage, ResultNotice, useResourceQuery, VerifyDialog } from './consoleState';
import { desktop } from '../runtime';
import { useDrafts, useFileAccess, type Draft } from '../FileDrafts';
import { MarkdownPreview } from './MarkdownPreview';
import { useFileQueue } from './ActivityPage';
import { DirectoryTree, listFiles } from './DirectoryTree';
import type { Entry } from './DirectoryTree';

type Preview = { text: string; tag?: string; image?: string; mime?: string; updating?: boolean };

type ShowRecovery = (space: string, view: 'conflicts' | 'versions', path: string) => void;

function FileSystemAction({ label, complete, run }: { label: string; complete?: string; run: () => Promise<boolean | null> }) {
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ text: string; error?: boolean }>();
  async function submit() {
    setResult(undefined);
    setBusy(true);
    try {
      const finished = await run();
      if (finished && complete) setResult({ text: complete });
    } catch (reason) {
      setResult({ text: errorMessage(reason), error: true });
    } finally {
      setBusy(false);
    }
  }
  return <><button type="button" className="btn" aria-label={label} title={label} disabled={busy} onClick={() => void submit()}>{label === '打开当前目录' ? <Icon name="folder" /> : label}</button>
    {result && <small role={result.error ? 'alert' : 'status'}>{result.text}</small>}</>;
}

function FileExport({ space, path }: { space: string; path: string }) {
  const job = useRef<string | null>(null);
  const [state, setState] = useState<'idle' | 'running' | 'cancelling' | 'done'>('idle');
  const [error, setError] = useState('');
  useEffect(() => () => {
    const tag = job.current;
    job.current = null;
    if (tag) void desktop.cancelExport(tag).catch(() => {});
  }, []);
  async function start() {
    if (job.current) return;
    const tag = crypto.randomUUID();
    job.current = tag;
    setError('');
    setState('running');
    try {
      const saved = await desktop.exportLocalFile(space, path, tag);
      setState(saved ? 'done' : 'idle');
    } catch (reason) {
      setState('idle');
      setError(errorMessage(reason));
    } finally { job.current = null; }
  }
  async function cancel() {
    const tag = job.current;
    if (!tag) return;
    setState('cancelling');
    try { await desktop.cancelExport(tag); }
    catch (reason) {
      if (job.current !== tag) return;
      setState('running');
      setError(errorMessage(reason));
    }
  }
  const busy = state === 'running' || state === 'cancelling';
  return <>
    {busy ? <button type="button" className="btn" disabled={state === 'cancelling'} onClick={() => void cancel()}>
      {state === 'cancelling' ? '正在取消…' : '取消导出'}
    </button> : <button type="button" className="btn" aria-label="导出文件" title="导出文件" onClick={() => void start()}><Icon name="download" /></button>}
    {busy && <small role="status">正在导出，离开当前文件会取消导出。</small>}
    {state === 'done' && <small role="status">文件已导出</small>}
    {error && <small role="alert">{error}</small>}
  </>;
}

export function useTextPreview(url: string | null) {
  const [value, setValue] = useState<{ url: string; text?: string; tag?: string; error?: string }>();
  useEffect(() => {
    if (!url) return;
    const abort = new AbortController();
    void request(url, { signal: abort.signal }).then(async response => {
      const text = await response.text();
      if (!abort.signal.aborted) setValue({ url, text, tag: response.headers.get('ETag') ?? undefined });
    }).catch(reason => {
      if (!abort.signal.aborted) setValue({ url, error: errorMessage(reason) });
    });
    return () => abort.abort();
  }, [url]);
  return value?.url === url ? value : undefined;
}

const dateTime = new Intl.DateTimeFormat('sv-SE', { dateStyle: 'short', timeStyle: 'medium', hour12: false });

function FileFacts({ item, space, ws, dirty }: { item: Entry; space: string; ws: Workspace; dirty: boolean }) {
  const { snapshot, currentObservation } = ws;
  const folder = snapshot?.spaces.find(value => value.id === space);
  const peers = folder?.peers ?? [];
  const [target, setTarget] = useState(peers[0]?.deviceId ?? '');
  const peer = peers.find(candidate => candidate.deviceId === target);
  const device = snapshot?.devices?.find(value => value.id === target);
  const observedAt = currentObservation ? snapshot?.observedAt : undefined;
  const progress = folder && peer ? peerProgress(folder, peer, device, observedAt) : 'unknown';
  const scope = JSON.stringify([space, item.path, item.modifiedAt, target, device?.connected, device?.paused, peer?.state, peer?.stale]);
  const queue = useFileQueue(ws, currentObservation && !!folder && !folder.paused && !folder.issue, scope);
  const incoming = queue.value?.items.find(entry => entry.space === space && entry.path === item.path && entry.direction === 'receive');
  const status = folder && target && filePeerStatus(folder, target, device, observedAt, item.path, queue.value);
  const observed = Date.parse(peer?.observedAt ?? '');
  const last = item.lastAppliedAt;
  return <dl className="file-facts">
    <div><dt>文件大小</dt><dd>{formatBytes(item.size)}</dd></div>
    <div><dt>修改时间</dt><dd>{dateTime.format(item.modifiedAt)}</dd></div>
    <div><dt>创建时间</dt><dd>{item.createdAt ? dateTime.format(item.createdAt) : '未知'}</dd></div>
    <div><dt>本机接收队列</dt><dd>{folder?.paused ? '已暂停' : incoming
      ? incoming.state === 'source-waiting' ? <Badge status={queueStates[incoming.state]} /> : incoming.state === 'syncing' ? '接收中' : '等待接收'
      : queue.value ? queue.value.partial ? '队列不完整' : '未列出' : '未知'}
      {incoming?.state === 'syncing' && <>
        {incoming.done != null && incoming.size != null && incoming.size > 0 &&
          <span> · {Math.floor(incoming.done * 100 / incoming.size)}%</span>}
        {incoming.rate != null && <span> · 约 {formatBytes(incoming.rate)}/s</span>}
      </>}
    </dd></div>
    <div title="当前空间、同一路径最近一次成功应用的记录，不能确认对端已收到当前版本。">
      <dt>本机最近应用</dt><dd>{last ? dateTime.format(last) : '未知'}</dd>
    </div>
    <div><dt>设备同步</dt>
      <dd>{dirty ? '草稿尚未保存' : <CheckFile key={scope} ws={ws} space={space} path={item.path} />}</dd></div>
    {(peers.length > 0 || target) && <>
      <div><dt>目标设备</dt><dd>
        <select className="setting-select" aria-label="文件目标设备" value={target} onChange={event => setTarget(event.target.value)}>
          {!peer && <option value={target} disabled>{target ? '原设备已移出分享列表' : '选择设备'}</option>}
          {peers.map(candidate => {
            const name = snapshot?.devices?.find(value => value.id === candidate.deviceId)?.name;
            return <option key={candidate.deviceId} value={candidate.deviceId}>{name || '设备'} · {candidate.deviceId.split('-')[0]}</option>;
          })}
        </select>
      </dd></div>
      <div><dt>该文件的对端队列</dt><dd role="status">{status ? <Badge status={status} /> : '未知'}</dd></div>
      <div><dt>对端空间索引</dt><dd>{peer && (progress === 'complete' || progress === 'pending')
        ? progressText(peer) : '未知'}
        {peer && Number.isFinite(observed) && <small className="muted file-observed">上次观测 {dateTime.format(observed)}</small>}
      </dd></div>
    </>}
  </dl>;
}

// Validate first, then change only whitespace. Re-serializing parsed values
// would round large integers, remove duplicate keys and reorder numeric keys.
function formatJSONText(source: string) {
  const maxBytes = 1 << 20; // Match the text editor's server-side limit.
  if (source.length > maxBytes) return;
  try { JSON.parse(source); } catch { return; }
  const tokens = source.match(/"(?:[^"\\]|\\.)*"|[{}[\],:]|[^\s{}[\],:"]+/g) ?? [];
  let result = '', depth = 0;
  const indent = () => '\n' + '  '.repeat(depth);
  for (const [index, token] of tokens.entries()) {
    if (token === '{' || token === '[') {
      result += token;
      if (++depth > 128) return;
      if (!['}', ']'].includes(tokens[index + 1])) result += indent();
    } else if (token === '}' || token === ']') {
      depth--;
      if (!['{', '['].includes(tokens[index - 1])) result += indent();
      result += token;
    } else if (token === ',') result += ',' + indent();
    else result += token === ':' ? ': ' : token;
    if (result.length > maxBytes) return;
  }
  return new TextEncoder().encode(result).length <= maxBytes ? result : undefined;
}

function FilePreview({ item, space, refresh, revision, writable, local, localRoot, ws, showRecovery }: {
  item: Entry; space: string; refresh: () => void; revision: number; writable: boolean; local: boolean; localRoot?: string; ws: Workspace; showRecovery?: ShowRecovery;
}) {
  const { files, put, drop, revoke, protected: guarded } = useDrafts();
  const draft = writable ? files.find(file => file.space === space && file.path === item.path) : undefined;
  const current = useRef<Draft | undefined>(undefined);
  useLayoutEffect(() => {
    current.current = draft;
    return () => { current.current = undefined; };
  }, [draft]);
  // Clean editors need no retention on navigation.
  useEffect(() => () => { if (draft && !draft.dirty) drop(draft); }, [draft, drop]);
  const [confirm, setConfirm] = useState(false);
  const [version, setVersion] = useState(0);
  const [formatError, setFormatError] = useState(false);
  const [formatJSON, setFormatJSON] = useState(true);
  const [showPreview, setShowPreview] = useState(false);
  const [renderMarkdown, setRenderMarkdown] = useState(true);
  const view = consoleURL('file', { space, path: item.path, view: 'preview', version: version + revision });
  const read = useCallback(async (signal: AbortSignal): Promise<Preview> => {
    if (local) {
      const value = await desktop.localFile<Preview>({ action: 'preview', space, path: item.path });
      if (value.tag) value.updating = await desktop.updateWillExit();
      return value;
    }
    try {
      const response = await request(view, { signal });
      return { text: await response.text(), tag: response.headers.get('ETag') ?? undefined };
    } catch (reason) {
      if (!signal.aborted && reason instanceof RequestError && reason.status === 403) revoke(space);
      throw reason;
    }
  }, [item.path, local, revoke, space, view]);
  const preview = useResourceQuery(item.preview === 'text' || item.preview === 'image' && local ? read : null);
  const text = preview.value;
  const source = text?.text;
  const markdown = item.name.toLowerCase().endsWith('.md');
  const json = useMemo(() => {
    if (!item.name.toLowerCase().endsWith('.json') || source === undefined) return undefined;
    return formatJSONText(source);
  }, [item.name, source]);
  const image = local ? text?.image && `data:${text.mime};base64,${text.image}` : view;
  const link = consoleURL('file', { space, path: item.path });
  const conflict = draft && (draft.conflict || (text && text.tag !== draft.tag));
  const canSave = guarded && draft?.dirty && !conflict && text?.tag === draft.tag;
  async function save() {
    // Administrator verification is asynchronous. A disconnect, logout or revocation
    // can unmount this editor before the verification response arrives.
    if (!canSave || !draft || current.current !== draft) return;
    try {
      if (local) {
        const result = await desktop.localFile<{ changed: boolean }>({ action: 'save', space, path: item.path, text: draft.text, tag: draft.tag });
        if (result.changed) throw new RequestError('文件已发生变化，请刷新后重新操作。', 409);
      } else {
        await request(link, { method: 'PUT', headers: { 'Content-Type': 'text/plain', 'If-Match': draft.tag }, body: draft.text });
      }
    } catch (reason) {
      if (reason instanceof RequestError && reason.status === 403) revoke(space);
      if (reason instanceof RequestError && reason.status === 409 && current.current === draft) {
        put({ ...draft, conflict: true });
        setConfirm(false);
        setVersion(value => value + 1);
      }
      throw reason;
    }
    drop(draft);
    setVersion(value => value + 1);
    refresh();
  }
  const fullPath = local && localRoot ? localRoot.replace(/[\\/]+$/, '') + '\\' + item.path.replaceAll('/', '\\') : undefined;
  return <Card title={item.name} action={<div className="console-row">
    {local ? <>
      <FileSystemAction label="系统打开" run={() => desktop.openLocation(space, item.path, false)} />
      <FileExport space={space} path={item.path} />
    </> : <a className="btn" href={link} download title="下载" aria-label="下载"><Icon name="download" /></a>}
  </div>}>
    <h3 className="file-heading">文件属性</h3>
    <div className="file-location"><small>{fullPath ? '完整路径' : '相对路径'}</small>
      <button className="text-btn mono" title={fullPath ?? item.path} aria-label={fullPath ? '复制完整路径' : '复制相对路径'}
        onClick={() => void ws.copyValue(fullPath ?? item.path, fullPath ? '完整路径' : '相对路径')}>{fullPath ?? item.path} ⧉</button>
      {fullPath && <button className="text-btn" onClick={() => void ws.copyValue(item.path, '相对路径')}>复制相对路径</button>}
    </div>
    {(local || writable) && <button type="button" className="text-btn" disabled={!!ws.pending || !!draft?.dirty || ws.snapshot?.spaces.find(s => s.id === space)?.paused}
      onClick={() => void ws.scan(space, item.path)}>扫描此文件</button>}
    <FileFacts item={item} space={space} ws={ws} dirty={!!draft?.dirty} />
    {showRecovery && <div className="console-actions">
      <button type="button" className="text-btn" onClick={() => showRecovery(space, 'versions', item.path)}>文件历史</button>
      <button type="button" className="text-btn" onClick={() => showRecovery(space, 'conflicts', item.path)}>相关冲突</button>
    </div>}
    {item.preview === 'image' && (image ? <img className="file-preview-image" src={image} alt={item.name} />
      : <ResultNotice error={preview.error} pending={!text} />)}
    {item.preview === 'text' && <>
      <ResultNotice error={preview.error} pending={!text} />
      {(source !== undefined || draft) && <div className="console-actions file-modes">
        <div className="segmented" role="group" aria-label="文本模式">
          <button type="button" aria-pressed={!draft || showPreview} onClick={() => setShowPreview(true)}>预览</button>
          {writable && (draft || (text?.tag && !text.updating)) && <button type="button" aria-label="编辑文本" aria-pressed={!!draft && !showPreview} onClick={() => {
            setShowPreview(false);
            if (!draft && text?.tag) put({ space, path: item.path, tag: text.tag, text: text.text, dirty: false });
          }}>编辑</button>}
        </div>
        <small className="mono muted">UTF-8</small>
      {draft === undefined && json !== undefined ? <button type="button" className="btn" aria-pressed={formatJSON}
        onClick={() => setFormatJSON(current => !current)}>格式化 JSON</button> : null}
      {draft === undefined && markdown && source !== undefined ? <button type="button" className="btn" aria-pressed={renderMarkdown}
        onClick={() => setRenderMarkdown(current => !current)}>Markdown 预览</button> : null}
      </div>}
      {draft && showPreview && (markdown ? <MarkdownPreview source={draft.text} /> : <pre className="file-preview-text">{draft.text}</pre>)}
      {draft === undefined && source !== undefined && (renderMarkdown && markdown ? <MarkdownPreview source={source} />
        : <pre className="file-preview-text">{formatJSON && json !== undefined ? json : source}</pre>)}
      {draft && !showPreview && <textarea aria-label="文件内容" className="file-editor" value={draft.text} readOnly={!guarded || !text || !!conflict}
        onChange={event => { setFormatError(false); put({ ...draft, text: event.target.value, dirty: event.target.value !== source }); }} />}
      {conflict && <p role="alert" className="app-modal-problem">文件已变化。请先复制草稿，取消编辑后核对最新版本。</p>}
      {text?.updating && <small role="status">更新可能自动退出应用，请在更新结束后刷新目录再编辑。</small>}
      {writable && draft && <div className="console-actions">
          {item.name.toLowerCase().endsWith('.json') && <button type="button" className="btn" disabled={!guarded || !text || !!conflict}
            onClick={() => {
              const formatted = formatJSONText(draft.text);
              setFormatError(formatted === undefined);
              if (formatted !== undefined) put({ ...draft, text: formatted, dirty: formatted !== source });
            }}>格式化 JSON</button>}
          {formatError && <small role="alert">请检查 JSON 语法、嵌套深度或长度，草稿已保留。</small>}
          <button className="btn" onClick={() => { setFormatError(false); drop(draft); }}>取消编辑</button>
          <button className="btn primary" disabled={!canSave} onClick={() => setConfirm(true)}>保存修改</button>
          {draft.dirty && <small role="status">草稿仅保留在当前会话</small>}
      </div>}
    </>}
    {!item.preview && <p className="muted">{local ? '可通过系统打开。' : '下载后可用本地应用打开。'}</p>}
    {confirm && canSave && <VerifyDialog title="保存文件" verify={!local} close={() => setConfirm(false)} run={save}>
      <p>保存后进入空间同步，修改前的内容保留在历史版本。</p>
    </VerifyDialog>}
  </Card>;
}

export function Directory({ space, writable, local = false, localRoot, initialPath, ws, showRecovery }: {
  space: string; writable: boolean; local?: boolean; localRoot?: string; initialPath?: string; ws: Workspace; showRecovery?: ShowRecovery;
}) {
  const { files, drop, revoke } = useDrafts();
  const drafts = writable ? files.filter(file => file.space === space && file.dirty) : [];
  const [target, setTarget] = useState<string | undefined>(() => initialPath ?? drafts[0]?.path);
  const [directory, setDirectory] = useState(() => target?.slice(0, Math.max(0, target.lastIndexOf('/'))) ?? '');
  const [offset, setOffset] = useState(0);
  const [search, setSearch] = useState('');
  const query = useDeferredValue(search);
  const [upload, setUpload] = useState<File>();
  const locate = useCallback(async (signal: AbortSignal) => {
    if (local) return desktop.localFile<Entry>({ action: 'info', space, path: target ?? '' });
    try {
      return await api<Entry>(consoleURL('file', { space, path: target, view: 'info' }), undefined, signal);
    } catch (reason) {
      if (!signal.aborted && reason instanceof RequestError && reason.status === 403) revoke(space);
      throw reason;
    }
  }, [local, revoke, space, target]);
  const located = useResourceQuery(target ? locate : null);
  const selected = located.value;
  const missing = located.error && drafts.find(file => file.path === target);
  const [revision, setRevision] = useState(0);
  const [treeOpen, setTreeOpen] = useState(false);
  const [wide, setWide] = useState(() => window.matchMedia('(min-width: 1060px)').matches);
  useEffect(() => {
    const media = window.matchMedia('(min-width: 1060px)');
    const update = () => setWide(media.matches);
    media.addEventListener('change', update);
    return () => media.removeEventListener('change', update);
  }, []);
  const read = useCallback((signal: AbortSignal) => listFiles(local, space, directory, offset, query, signal),
    [directory, local, offset, query, space]);
  const listing = useResourceQuery(read);
  const [noteSpace, setNoteSpace] = useState('');
  const canNote = local && !ws.web && ws.snapshot?.spaces.some(item => item.id === space && item.type !== 'receiveencrypted');
  const noteOpen = canNote && noteSpace === space;
  function move(next: string) {
    setNoteSpace('');
    setTreeOpen(false);
    setDirectory(next);
    setOffset(0);
    setSearch('');
    setTarget(undefined);
  }
  async function sendFile() {
    if (!upload) return;
    const target = directory ? `${directory}/${upload.name}` : upload.name;
    await request(consoleURL('file', { space, path: target }), { method: 'PUT', headers: { 'If-None-Match': '*' }, body: upload });
    listing.refresh();
  }
  const rootLabel = ws.snapshot?.spaces.find(item => item.id === space)?.label || space;
  return <>
    <div className="browser-commands">
      <IndexButton ws={ws} space={space} path={directory} />
      {local ? <FileSystemAction key={directory} label="打开当前目录" run={() => desktop.openLocation(space, directory, true)} /> : writable ? <label className="btn file-upload-button">
        上传文件<input aria-label="上传文件" type="file" onChange={event => { setUpload(event.target.files?.[0]); event.target.value = ''; }} />
      </label> : null}
      {(local || writable) && !noteOpen && <FocusControl key={space} ws={ws} space={space} directory={directory} />}
      {directory && (local || writable) && <button type="button" className="btn" disabled={!!ws.pending || ws.snapshot?.spaces.find(s => s.id === space)?.paused}
        onClick={() => void ws.scan(space, directory)}>扫描此目录</button>}
      <button type="button" className="btn" aria-label="刷新目录" title="刷新目录" onClick={() => { listing.refresh(); located.refresh(); setRevision(n => n + 1); }}><Icon name="refresh" /></button>
    </div>
    <div className={'console-two-columns browser-panes' + (wide ? ' wide' : treeOpen ? ' expanded' : '')}>
    {(wide || treeOpen || noteOpen) && <Card title="路径文件夹" action={!wide && !noteOpen && <button className="text-btn" onClick={() => setTreeOpen(false)}>收起</button>}>
      {canNote && <button className="note-entry" type="button" aria-pressed={!!noteOpen} onClick={() => setNoteSpace(space)}>
        <svg width="15" height="15" viewBox="0 0 20 20" fill="none" stroke="currentColor" aria-hidden="true"><rect x="4" y="8" width="12" height="10" rx="2"/><path d="M7 8V5a3 3 0 0 1 6 0v3M10 12v2"/></svg>加密笔记</button>}
      <DirectoryTree noteOpen={noteOpen} rootLabel={rootLabel} local={local} space={space} current={directory} move={path => leaveNote(() => move(path))} revision={revision}
        firstPage={!offset && !query ? listing : undefined} />
    </Card>}
    {noteOpen ? <PrivateNote key={space} space={space} label={rootLabel} report={ws.reportError} dismiss={() => setNoteSpace('')} /> : <>
    <section className="card browser-list">
      <nav aria-label="当前路径" className="console-actions">
        {!wide && canNote && !treeOpen && <button className="btn" onClick={() => setNoteSpace(space)}>加密笔记</button>}
        {!wide && <button className="btn" aria-expanded={treeOpen} onClick={() => setTreeOpen(!treeOpen)}>目录树</button>}
        <button className="text-btn" title="根目录" onClick={() => move('')}>{rootLabel}</button>
        {directory ? directory.split('/').map((part, index, all) => <button className="text-btn" key={index} onClick={() => move(all.slice(0, index + 1).join('/'))}>{part}</button>) : null}
        <input type="search" className="setting-select" value={search} aria-label="搜索当前目录"
          placeholder="过滤…" onChange={event => { setSearch(event.target.value); setOffset(0); }} />
      </nav>
      {!!drafts.length && <div className="console-actions">
        <label>未保存草稿 <select className="setting-select" value={drafts.some(file => file.path === target) ? target : ''}
          onChange={event => {
            const path = event.target.value;
            move(path.slice(0, Math.max(0, path.lastIndexOf('/'))));
            setTarget(path);
          }}>
          <option disabled value="">选择草稿</option>
          {drafts.map(file => <option value={file.path} key={file.path}>{file.path}</option>)}
        </select></label>
      </div>}
      <ResultNotice error={listing.error} pending={!listing.value} />
      {listing.value && !listing.value.items.length && <Blank title={query ? '目录内没有匹配项' : '此目录没有可浏览的文件'} />}
      {listing.value?.items.length ? <ul className="console-list">
        {listing.value.items.map(item => <li key={item.path}><button className="console-list-button" aria-current={item.path === selected?.path ? 'true' : undefined}
          onClick={() => {
            if (item.directory) {
              move(item.path);
            } else {
              setTarget(item.path);
            }
          }}>
          {item.directory ? <Icon name="folderOpen" /> : <FileIcon name={item.name} />}<span title={item.name}>{item.name}{item.directory && '/'}</span>
          {!item.directory && <small className="mono">{formatBytes(item.size)}{item.modifiedAt ? ' · ' + new Date(item.modifiedAt).toLocaleString('sv-SE').slice(5, 16) : ''}</small>}
        </button></li>)}
      </ul> : null}
      {offset || listing.value?.next ? <div className="console-actions">
        <button className="btn" disabled={!offset} onClick={() => setOffset(value => Math.max(0, value - 200))}>上一页</button>
        <button className="btn" disabled={!listing.value?.next} onClick={() => setOffset(listing.value?.next ?? 0)}>下一页</button>
      </div> : null}
    </section>
    {selected ? <FilePreview key={selected.path} item={selected} space={space} revision={revision} writable={writable} refresh={() => { listing.refresh(); located.refresh(); }} local={local} localRoot={localRoot} ws={ws} showRecovery={showRecovery} />
      : <Card title="文件预览">{target ? <ResultNotice error={located.error} pending={!located.value} /> : <Blank title="选择文件查看详情" />}
        {missing && <>
          <p>无法核对原文件。请复制草稿，或刷新目录后重试。</p>
          <textarea aria-label="文件草稿" className="file-editor" readOnly value={missing.text} />
          <button className="btn" onClick={() => drop(missing)}>取消编辑</button>
        </>}
      </Card>}
    </>}
    {upload && <VerifyDialog title="上传文件" close={() => setUpload(undefined)} run={sendFile}>
      <p>{upload.name} · {formatBytes(upload.size)}</p><p>单文件上限 32 MiB。同名文件须选其他目录或改名。</p>
    </VerifyDialog>}
  </div></>;
}

export function ServerFiles({ spaceId, initialPath, ws, showRecovery }: { spaceId: string; initialPath?: string; ws: Workspace; showRecovery: ShowRecovery }) {
  const [permission, setPermission] = useState<string>();
  const { files, revoke, setActiveSpace } = useDrafts();
  const editing = files.some(file => file.space === spaceId);
  const access = useFileAccess(spaceId, editing);
  useLayoutEffect(() => {
    setActiveSpace(spaceId);
    return () => setActiveSpace(undefined);
  }, [setActiveSpace, spaceId]);
  return <>
    <div className="browser-access">
      {access.value && <Badge status={{ tone: 'neutral', label: { read: '只读', write: '允许写入', hidden: '网页访问关闭' }[access.value.mode] }} />}
      <button className="btn" type="button" disabled={!access.value} onClick={() => setPermission(access.value?.mode)}>网页访问权限</button>
    </div>
    <ResultNotice error={access.error} pending={!access.value} />
    {access.error && <div className="console-actions">
      {editing && <small role="status">无法确认空间权限。当前会话已保留草稿，暂时不能保存。</small>}
      <button type="button" className="btn" onClick={access.refresh}>重试读取权限</button>
    </div>}
    {access.value && access.value.mode !== 'hidden' && <Directory space={spaceId} writable={access.value.mode === 'write'} initialPath={initialPath} ws={ws} showRecovery={showRecovery} />}
    {access.value?.mode === 'hidden' && <Card title="同步空间"><Blank title="此空间已关闭网页文件访问" /></Card>}
    {permission && <VerifyDialog title="设置网页访问权限" close={() => setPermission(undefined)} run={async () => {
      await request(access.url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ mode: permission }) });
      if (permission !== 'write') {
        revoke(spaceId);
        if (typeof BroadcastChannel === 'function') {
          const channel = new BroadcastChannel('synccat-revoked');
          channel.postMessage(spaceId);
          channel.close();
        }
      }
      access.refresh();
    }}>
      {permission !== 'write' && editing && <p role="alert">撤销写入权限将清除此空间中的未保存草稿。</p>}
      <label className="app-modal-field">空间访问方式<select value={permission} onChange={event => setPermission(event.target.value)}>
      <option value="hidden">关闭文件访问</option><option value="read">浏览与下载</option><option value="write">允许编辑、上传与恢复</option>
    </select></label></VerifyDialog>}
  </>;
}
