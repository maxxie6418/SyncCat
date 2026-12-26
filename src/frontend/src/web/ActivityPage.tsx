import { preference } from '../nativePreferences';
import { PriorityButton } from '../NativeTools';
import { CheckFile, SyncHistory } from '../SyncHistory';
import { createPortal } from 'react-dom';
import { Fragment, useCallback, useDeferredValue, useState } from 'react';
import { formatBytes, isQueuedSpace, queueStates, spaceStatus } from '../model';
import { pendingPeers, queueStatus } from '../spaceProgress';
import { useConflicts } from '../useConflicts';
import { Modal } from '../Modal';
import { Badge, Blank, Card, Tabs, Tip } from '../ui';
import { useCurrentObservation, type Workspace } from '../useWorkspace';
import { consoleURL, errorMessage, ResultNotice, useConsoleQuery, useResourceQuery } from './consoleState';
import { api } from './requests';
import { RecentTransfers } from '../RecentTransfers';
import { desktop } from '../runtime';
import { eventLabels, groupActivity, useActivityHistory, type ActivityEvent } from '../useActivityHistory';

const commonActions = ['added', 'modified', 'change', 'deleted', 'applied', 'conflict-detected', 'archived', 'restore'];
const deliveryEvents = new Set(['added', 'modified', 'deleted', 'change', 'applied', 'edit', 'upload']);
const historyActions = new Set(['conflict', 'conflict-detected', 'restore', 'archived']);

function localDay(value: string, end = false) {
  if (!value) return undefined;
  const time = new Date(`${value}T00:00:00`);
  if (end) time.setDate(time.getDate() + 1);
  return time.getTime() - (end ? 1 : 0);
}

function History({ tools, ws, recover, openFile, initialSpace = '', initialPath = '', initialAction = '' }: {
  tools: HTMLElement | null;
  ws: Workspace; recover: (id: string, view: 'conflicts' | 'versions', path?: string) => void; openFile: (space: string, path: string) => void;
  initialSpace?: string; initialPath?: string; initialAction?: string;
}) {
  const [filter, setFilter] = useState({ q: initialPath, space: initialSpace, action: initialAction, device: '', from: '', to: '' });
  const [offset, setOffset] = useState(0);
  const [expanded, setExpanded] = useState(false);
  const extraCount = [filter.space, filter.device, filter.from, filter.to].filter(Boolean).length;
  const [layout, setLayout] = useState<'list' | 'table'>('table');
  const [exporting, setExporting] = useState(false);
  const [exportStatus, setExportStatus] = useState<{ message: string; error?: boolean }>();
  const q = useDeferredValue(filter.q);
  const from = localDay(filter.from);
  const to = localDay(filter.to, true);
  const validRange = from === undefined || to === undefined || from <= to;
  const { action, space, device } = filter;
  const { web, desktopConnected } = ws;
  const query = { q, space, action, device, from, to };
  const items = useActivityHistory(web, validRange && (web || desktopConnected), { ...query, offset });
  const pending = useConflicts(ws, '', !!items.value?.items.some(item => item.action === 'conflict-detected'));
  const spaces = ws.snapshot?.spaces ?? [];
  const devices = new Map(ws.snapshot?.devices?.map(item => [item.id, item.name || item.id]));
  if (ws.snapshot?.deviceId) devices.set(ws.snapshot.deviceId, '本机');
  for (const event of items.value?.items ?? []) {
    if (event.device && !devices.has(event.device)) devices.set(event.device, event.device);
  }
  const exportReady = validRange && q === filter.q;
  function update(key: keyof typeof filter, value: string) {
    setOffset(0);
    setFilter(current => ({ ...current, [key]: value }));
  }

  async function exportLocal() {
    setExporting(true);
    setExportStatus(undefined);
    try {
      const count = await desktop.exportActivity(query);
      if (count !== null) setExportStatus({ message: `已导出 ${count} 条文件活动` });
    } catch (reason) {
      setExportStatus({ message: errorMessage(reason), error: true });
    } finally {
      setExporting(false);
    }
  }
  const groups = groupActivity(items.value?.items ?? []);
  const retention = ws.snapshot?.activityRetention;
  function period(days: number) {
    const start = new Date();
    start.setDate(start.getDate() - days + 1);
    setOffset(0);
    setFilter(current => ({ ...current, from: days ? start.toLocaleDateString('sv-SE') : '', to: '' }));
  }
  function row(event: ActivityEvent) {
    // Local activity can name dot paths that neither file browser may open.
    const canOpen = event.action !== 'deleted' && spaces.some(item => item.id === event.space)
      && !event.path.split('/').some(part => part.startsWith('.'));
    return <li key={event.id} className="console-event activity-event"><time className="mono" title={new Date(event.at).toLocaleString()}>{new Date(event.at).toLocaleString('sv-SE').slice(5, 16)}</time>
      <strong className="event-tag" title={event.action === 'change' ? '记录不足，无法区分新增和修改' : undefined} data-action={event.action}>{eventLabels[event.action] ?? event.action}</strong><span className="activity-path" title={event.path}>
        {canOpen ? <button type="button" className="text-btn" onClick={() => openFile(event.space, event.path)}>{event.path}</button>
          : event.path}
      </span>
      <span className="activity-space">{spaces.find(space => space.id === event.space)?.label || event.space}</span>
      <span className="activity-device" title={event.device}>{event.device ? (devices.get(event.device) ?? event.device) : '未知'}</span>
      <div className="activity-result">
        {canOpen && deliveryEvents.has(event.action) ? <CheckFile eventId={event.id} ws={ws} space={event.space} path={event.path} /> : null}
        {event.action === 'conflict-detected' && !pending.value?.items.some(item =>
          item.id === event.id && item.space === event.space && item.path === event.path)
          ? <span className="muted">{pending.error || pending.value?.partial || !pending.value ? '待处理状态未知' : '未匹配当前冲突'}</span>
          : historyActions.has(event.action) ?
          <button className="text-btn" onClick={() => recover(event.space, event.action === 'conflict-detected' ? 'conflicts' : 'versions', event.path)}>查看恢复管理</button> : null}
      </div>
    </li>;
  }
  return <section className="card records-card">
    {tools && createPortal(web && exportReady ? <a className="btn" href={consoleURL('activity', { ...query, export: 'csv' })} download>导出当前筛选</a>
    : <button className="btn" disabled={web || !exportReady || exporting || !desktopConnected} onClick={() => void exportLocal()}>导出当前筛选</button>, tools)}
    <div className="records-filters" data-expanded={expanded}>
    <div className="segmented event-options" role="group" aria-label="常用活动">
      {['', ...commonActions].map(value =>
        <button key={value} type="button" aria-pressed={action === value} onClick={() => update('action', value)}>{eventLabels[value] ?? '全部'}</button>)}
    </div>
    <div className="filter-bar">
      <input className="setting-select" type="search" aria-label="搜索文件路径" placeholder="搜索文件名或路径" value={filter.q} onChange={event => update('q', event.target.value)} />
      <select className="setting-select" data-extra={!!action && !commonActions.includes(action)} aria-label="按活动筛选" value={action} onChange={event => update('action', event.target.value)}>
        <option value="">全部活动</option>
        {Object.entries(eventLabels).map(([id, label]) => <option key={id} value={id}>{label}</option>)}
      </select>
      <button className="btn" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
        {expanded ? '收起' : '筛选'}{extraCount > 0 && ' · ' + extraCount}
      </button>
    </div>
    <div className="filter-fields" data-open={expanded}>
      <select className="setting-select" aria-label="按同步空间筛选" value={filter.space} onChange={event => update('space', event.target.value)}>
          <option value="">全部空间</option>{spaces.map(space => <option key={space.id} value={space.id}>{space.label || space.id}</option>)}
        </select>
      <select className="setting-select" aria-label="按关联设备筛选" value={device} onChange={event => update('device', event.target.value)}>
          <option value="">全部设备</option><option value="unknown">未知设备</option>
          {device && device !== 'unknown' && !devices.has(device) ? <option value={device}>{device}</option> : null}
          {Array.from(devices, ([id, label]) => <option key={id} value={id}>{label}</option>)}
        </select>
      <select className="setting-select" aria-label="按时间筛选" value={filter.to ? 'custom' : !filter.from ? '' : [1, 7, 30].find(days => {
        const day = new Date(); day.setDate(day.getDate() - days + 1);
        return day.toLocaleDateString('sv-SE') === filter.from;
      }) ?? 'custom'} onChange={e => e.target.value === 'custom' ? setExpanded(true) : period(Number(e.target.value))}>
        <option value="">全部时间</option><option value="1">当天</option><option value="7">近 7 天</option><option value="30">近 30 天</option><option value="custom">自定义日期</option>
      </select>
      {expanded && <><label>起始日期<input type="date" aria-label="起始日期" className="setting-select" max={filter.to || undefined} value={filter.from} onChange={event => update('from', event.target.value)} /></label>
      <label>结束日期<input type="date" aria-label="结束日期" className="setting-select" min={filter.from || undefined} value={filter.to} onChange={event => update('to', event.target.value)} /></label>
      </>}
    </div>
    <div className="result-tools">
      <div className="segmented" role="group" aria-label="活动显示方式">
        <button type="button" aria-pressed={layout === 'list'} onClick={() => setLayout('list')}>列表</button>
        <button type="button" aria-pressed={layout === 'table'} onClick={() => setLayout('table')}>表格</button>
      </div>
      {(extraCount > 0 || filter.q || action) && <button className="text-btn" onClick={() => {
        setOffset(0);
        setFilter({ q: '', space: '', action: '', device: '', from: '', to: '' });
      }}>清空筛选</button>}
      <button className="btn" onClick={items.refresh}>刷新</button>
    </div></div>
    <ResultNotice error={validRange ? items.error : '结束日期须在起始日期当天或之后。'} pending={validRange && (web || desktopConnected) && !items.value} />
    {exportStatus && <p role={exportStatus.error ? 'alert' : 'status'} className={exportStatus.error ? 'app-modal-problem' : 'muted'}>{exportStatus.message}</p>}
    {items.value && groups.length === 0 && <Blank title="暂无符合条件的活动" />}
    {layout === 'table' && groups.length > 0 ? <div className="console-event activity-event activity-table-heading" aria-hidden="true">
      <span>时间</span><span>事件</span><span>同步空间 / 路径</span><span>来源设备</span><span>状态 / 操作</span>
    </div> : null}
    <ul className={`console-list activity-history activity-history--${layout}`}>
      {groups.map(group => {
        const total = group[0].batchTotal ?? group.length;
        return total <= 20 ? <Fragment key={group[0].id}>{group.map(row)}</Fragment>
          : <li key={group[0].id}><details className="console-batch"><summary>{eventLabels[group[0].action]} · 同目录 {total} 项</summary>
            <ul className="console-list">{group.map(row)}</ul>
            {total > group.length ? <p className="muted">本批显示前 {group.length} 项。导出可查看全部记录。</p> : null}
          </details></li>;
      })}
    </ul>
    {validRange && (offset || items.value?.next) ? <div className="console-actions">
      <button className="btn" disabled={!offset} onClick={() => setOffset(Math.max(0, offset - 200))}>上一页</button>
      <button className="btn" disabled={!items.value?.next} onClick={() => setOffset(items.value?.next ?? 0)}>下一页</button>
    </div> : null}
    <footer className="records-foot muted">
      <span>{retention && `留存上限 ${retention.days} 天 / ${formatBytes(retention.bytes)}`}</span>
      {items.value && <span>本页 {items.value.items.length} 条</span>}
    </footer>
  </section>;
}

export type FileQueue = {
  items: {
    space: string; path: string; direction: 'receive' | 'send'; state: keyof typeof queueStates;
    remoteBlocks?: number; device?: string; size?: number; done?: number; rate?: number; reason?: string;
  }[];
  partial: boolean;
  recent?: { space: string; path: string; at: string }[];
};

const queueReasons: Record<string, string> = {
  'awaiting-device': '等待可提供此文件的设备，恢复后自动重试',
  'remote-progress': '对端下载中，数据可能来自其他设备', queued: '已进入接收队列', pending: '等待引擎排队', 'remote-need': '对端需要此文件，实际传输状态未知',
};

const queueURL = consoleURL('activity/queue');

export function useFileQueue({ web, snapshot }: Workspace, enabled: boolean, scope = '', remote = false) {
  const read = useCallback((signal: AbortSignal) =>
    web ? api<FileQueue>(remote ? queueURL + '?remote=1' : queueURL, undefined, signal) : desktop.activityQueue<FileQueue>(remote), [web, scope, remote]);
  const result = useResourceQuery(enabled ? read : null, 5000);
  const current = useCurrentObservation(result.value);
  const value = current ? result.value : undefined;
  // The queue and snapshot refresh separately. Retire an old receive rate
  // only if the entire space is waiting. A single waiting file can coexist
  // with active transfers, including sends to other peers.
  const waiting = new Set(snapshot?.spaces.filter(space => spaceStatus(space).tone === 'waiting').map(space => space.id));
  if (!value || !waiting.size) return { ...result, value };
  const items = value.items.map((file): FileQueue['items'][number] =>
    file.direction === 'receive' && file.state === 'syncing' && waiting.has(file.space)
      ? { ...file, state: 'source-waiting', reason: 'awaiting-device', done: undefined, rate: undefined } : file);
  return { ...result, value: { ...value, items } };
}

function queueKey(file: FileQueue['items'][number]) {
  return JSON.stringify([file.space, file.direction, file.device, file.path]);
}

function Queue({ ws, openSpace, initialSpace }: { ws: Workspace; openSpace: (id: string) => void; initialSpace?: string }) {
  const { snapshot, web, desktopConnected } = ws;
  const [status, setStatus] = useState<'' | 'paused' | keyof typeof queueStates>('');
  const [space, setSpace] = useState(initialSpace ?? '');
  const [selected, setDetails] = useState<FileQueue['items'][number]>();
  const ready = snapshot?.engineState === 'ready' && (web || desktopConnected) && !ws.readError;
  const queue = useFileQueue(ws, ready, '', preference('remoteProgress'));
  const pending = new Map(ready ? snapshot.spaces.map(item =>
    [item.id, pendingPeers(item, snapshot.devices, snapshot.observedAt)] as const) : []);
  const candidates = ready ? snapshot.spaces.filter(item => (isQueuedSpace(item) || pending.get(item.id)?.length)
    && (!space || item.id === space)) : [];
  const paused = candidates.filter(item => item.paused);
  const pausedIds = new Set(paused.map(item => item.id));
  const files = (queue.value?.items ?? []).filter(item => (!space || item.space === space) && !pausedIds.has(item.space));
  const rows = status ? files.filter(file => file.state === status) : files;
  const details = selected && files.find(file => queueKey(file) === queueKey(selected));
  const visibleSpaces = new Set(rows.map(file => file.space));
  const spaces = !status ? candidates : status === 'paused' ? paused : candidates.filter(item => visibleSpaces.has(item.id));
  const spaceNames = new Map(snapshot?.spaces.map(space => [space.id, space.label || space.id]));
  const deviceNames = new Map(snapshot?.devices?.map(device => [device.id, device.name || device.id]));
  return <Card title="当前队列">
    <div className="console-actions">
      <select className="setting-select" aria-label="按队列空间筛选" value={space} onChange={event => setSpace(event.target.value)}>
        <option value="">全部空间</option>
        {Array.from(spaceNames, ([id, label]) => <option key={id} value={id}>{label}</option>)}
      </select>
      <select className="setting-select" disabled={!ready} aria-label="按队列状态筛选" value={status} onChange={event => {
        const value = event.target.value;
        setStatus(value === 'paused' || value === 'syncing' || value === 'sync-waiting' || value === 'source-waiting' ? value : '');
      }}>
        <option value="">全部状态</option>
        <option value="paused">已暂停（{paused.length} 个空间）</option>
        {Object.entries(queueStates).map(([id, state]) =>
          <option key={id} value={id}>{state.label}（{files.filter(file => file.state === id).length}）</option>)}
      </select>
      <button type="button" className="btn" disabled={!ready} onClick={queue.refresh}>刷新</button>
      {ready && status === 'paused' ? <span role="status" className="muted mono">已暂停 {paused.length} 个空间</span>
        : queue.value && <span role="status" className="muted mono">文件 {rows.length} / {files.length} 项{queue.value.partial ? ' · 部分队列未读取' : ''}</span>}
    </div>
    {status !== 'paused' && <ResultNotice error={queue.error} pending={ready && !queue.value} />}
    {!ready ? <Blank title="等待服务恢复后读取队列" /> : null}
    {ready && status === 'paused' && !paused.length && <Blank title="没有已暂停的空间" />}
    {status !== 'paused' && queue.value && rows.length === 0 ? <Blank title={spaces.length ? '暂无符合条件的文件详情' : '暂无符合条件的同步任务'} /> : null}
    {rows.length > 0 && <div className="queue-columns queue-head" aria-hidden="true"><span>同步空间 / 路径</span><span>方向</span><span>状态</span><span>进度</span><span>等待原因 / 操作</span></div>}
    <ul className="console-list queue-items">
      {rows.map(file => <li className="activity-queue-file queue-columns" key={queueKey(file)}>
        <div><strong className="activity-path" title={file.path}>{file.path}</strong>
          <button type="button" className="text-btn" onClick={() => openSpace(file.space)}>{spaceNames.get(file.space) ?? file.space}</button>
        </div>
        <div className="queue-direction">
          <span>{file.direction === 'receive' ? '接收' : '发送'}</span>
          {file.device ? <span title={file.device}>{deviceNames.get(file.device) ?? file.device}</span> : null}
          {file.size == null ? null : <span>{formatBytes(file.size)}</span>}
        </div>
        <Badge status={file.remoteBlocks ? { tone: 'active', label: '对端下载中' } : queueStates[file.state]} />
        {file.done != null && file.size != null && file.size > 0 ? <div className="console-row">
          <progress aria-label={`${file.path} 接收进度`} value={file.done} max={file.size} />
          <span>{Math.floor(file.done * 100 / file.size)}%</span>
          {file.state === 'syncing' && file.rate != null && <span>约 {formatBytes(file.rate)}/s</span>}
        </div> : <span className="muted">—</span>}
        <div className="console-row">
          {file.reason && queueReasons[file.reason] ? <span className="muted">{queueReasons[file.reason]}</span> : null}
          <button type="button" className="text-btn" aria-label={`查看任务 ${file.path}`} onClick={() => setDetails(file)}>详情</button>
        </div>
      </li>)}
    </ul>
    <ul className="transfer-queue">{spaces.map(space => <li key={space.id}>
      <button className="table-link" type="button" onClick={() => openSpace(space.id)}>{space.label || space.id}</button>
      {pending.get(space.id)?.map(peer => <small className="muted" key={peer.id}>{peer.text}</small>)}
      <Badge status={queueStatus(space, !!pending.get(space.id)?.length, spaceStatus(space))} />
      <button className="btn" onClick={() => void ws.togglePause(space)} disabled={!!ws.pending}>{space.paused ? '继续' : '暂停'}</button>
    </li>)}</ul>
    {ready && !status && <RecentTransfers recent={queue.value?.recent} spaces={snapshot.spaces} space={space} />}
    {selected ? <Modal title="队列任务详情" busy={false} onCancel={() => setDetails(undefined)}
      onSubmit={event => { event.preventDefault(); setDetails(undefined); }}
      actions={<button type="submit" className="btn" autoFocus>关闭</button>}>
      <dl className="device-facts">
        <div><dt>同步空间</dt><dd>{spaceNames.get(selected.space) ?? selected.space}</dd></div>
        <div><dt>相对路径</dt><dd className="activity-path mono">{selected.path}</dd></div>
        <div><dt>方向</dt><dd>{selected.direction === 'receive' ? '接收' : '发送'}</dd></div>
        {selected.device && <div><dt>关联设备</dt><dd>{deviceNames.get(selected.device) ?? selected.device}</dd></div>}
        {!details ? <div><dt>状态</dt><dd role="status">{!ready || !queue.value ? '等待最新队列'
          : pausedIds.has(selected.space) ? '空间已暂停' : '当前队列未列出，完成状态未知'}</dd></div> : <>
        <div><dt>状态</dt><dd><Badge status={queueStates[details.state]} /></dd></div>
        <div><dt>大小</dt><dd>{details.size == null ? '未知' : formatBytes(details.size)}</dd></div>
        {details.direction === 'receive' && details.reason === 'queued' && <div><dt>本机队列</dt><dd>
          <PriorityButton web={web} space={details.space} path={details.path} refresh={queue.refresh} /></dd></div>}
        {details.direction === 'receive' ? <div><dt>接收进度</dt><dd>{details.done == null ? '未知' : formatBytes(details.done)}</dd></div> : null}
        {!!details.remoteBlocks && <div><dt>对端报告</dt><dd>{details.remoteBlocks} 个块，无法确认版本或发送来源</dd></div>}
        {details.reason && queueReasons[details.reason] ? <div><dt>等待原因</dt><dd>{queueReasons[details.reason]}</dd></div> : null}
        </>}
      </dl>
    </Modal> : null}
  </Card>;
}

type Signin = { id: number; at: number; method: 'password' | 'activation'; entry: 'https' | 'loopback'; result: 'success' | 'failed' | 'locked' };

const signinResults = {
  success: { label: '成功', tone: 'good' }, failed: { label: '失败', tone: 'error' }, locked: { label: '已锁定', tone: 'warning' },
} as const;

function SigninHistory() {
  const [result, setResult] = useState('');
  const [day, setDay] = useState('');
  const [offset, setOffset] = useState(0);
  const from = day ? new Date(`${day}T00:00:00`).getTime() : undefined;
  const records = useConsoleQuery<{ items: Signin[]; next?: number }>(consoleURL('activity/signins', { result, from, offset }), 10000);
  return <Card title="登录记录" action={<button type="button" className="btn" onClick={records.refresh}>刷新</button>}>
    <div className="console-actions">
      <select className="setting-select" aria-label="登录结果" value={result} onChange={event => { setResult(event.target.value); setOffset(0); }}>
        <option value="">全部结果</option>
        {Object.entries(signinResults).map(([id, status]) => <option key={id} value={id}>{status.label}</option>)}
      </select>
      <input type="date" className="setting-select" aria-label="登录记录起始日期" value={day} onChange={event => { setDay(event.target.value); setOffset(0); }} />
    </div>
    <ResultNotice error={records.error} pending={!records.value} />
    {records.value && (!records.value.items.length ? <Blank title="暂无符合条件的登录记录" /> : <table className="signin-table">
      <thead><tr><th>登录时间</th><th>方式</th><th>访问入口</th><th>结果</th></tr></thead>
      <tbody>{records.value.items.map(record => <tr key={record.id}>
        <td><time className="mono" dateTime={new Date(record.at).toISOString()}>{new Date(record.at).toLocaleString('zh-CN')}</time></td>
        <td>{record.method === 'activation' ? '首次激活' : '管理员登录'}</td>
        <td>{record.entry === 'loopback' ? '本地入口' : 'HTTPS 管理入口'}</td>
        <td><Badge status={signinResults[record.result]} /></td>
      </tr>)}</tbody>
    </table>)}
    {offset || records.value?.next ? <div className="console-actions">
      <button type="button" className="btn" disabled={!offset} onClick={() => setOffset(Math.max(0, offset - 100))}>上一页</button>
      <button type="button" className="btn" disabled={!records.value?.next} onClick={() => setOffset(records.value?.next ?? 0)}>下一页</button>
    </div> : null}
  </Card>;
}

export function ActivityPage({ ws, queue, initialSpace, initialPath, initialAction, openSpace, recover, openFile }: {
  ws: Workspace; queue?: boolean; initialSpace?: string; initialPath?: string; initialAction?: string; openSpace: (id: string) => void;
  recover: (id: string, view: 'conflicts' | 'versions', path?: string) => void; openFile: (space: string, path: string) => void;
}) {
  const [tools, setTools] = useState<HTMLDivElement | null>(null);
  const currentQueue = { id: 'queue', label: '当前队列', content: <Queue ws={ws} openSpace={openSpace} initialSpace={queue ? initialSpace : undefined} /> };
  const items = [
    { id: 'history', label: '历史活动', content: <History tools={tools} ws={ws} recover={recover} openFile={openFile} initialSpace={initialSpace} initialPath={initialPath} initialAction={initialAction} /> },
    { id: 'batches', label: '同步记录', content: <SyncHistory ws={ws} initialSpace={initialSpace} /> },
    currentQueue,
    ...(ws.web ? [{ id: 'signins', label: '登录记录', content: <SigninHistory /> }] : []),
  ];
  return <section className="activity-view">
    <header className="page-header"><div className="page-title-wrap"><h1>活动日志</h1><Tip text="查阅本节点同步空间的文件活动。记录按保留时间和体积滚动清理。" /></div><div ref={setTools} /></header>
    <Tabs label="活动记录分类" initial={queue ? 'queue' : 'history'} items={items} />
  </section>;
}
