import { Fragment, useCallback, useDeferredValue, useState } from 'react';
import { displayTime, formatBytes, isQueuedSpace, spaceStatus } from '../model';
import { Modal } from '../Modal';
import { Badge, Blank, Card, Tabs } from '../ui';
import type { Workspace } from '../useWorkspace';
import { consoleURL, errorMessage, ResultNotice, useConsoleQuery, useResourceQuery } from './consoleState';
import { api } from './requests';
import { desktop } from '../runtime';

type Event = { id: number; at: number; space: string; path: string; action: string; device?: string; batchTotal?: number };
type ActivityListing = { items: Event[]; next?: number };
const eventLabels: Record<string, string> = {
  added: '新增', modified: '修改', deleted: '删除', change: '变动', applied: '已应用', failed: '失败',
  edit: '编辑', upload: '上传', restore: '恢复', conflict: '冲突处置', 'conflict-detected': '发现冲突', archived: '已归档',
};
const deliveryEvents = new Set(['added', 'modified', 'deleted', 'change', 'applied', 'edit', 'upload']);
const historyActions = new Set(['conflict', 'conflict-detected', 'restore', 'archived']);

function localDay(value: string, end = false) {
  if (!value) return undefined;
  const time = new Date(`${value}T00:00:00`);
  if (end) time.setDate(time.getDate() + 1);
  return time.getTime() - (end ? 1 : 0);
}

function History({ ws, recover, openFile, initialSpace = '', initialPath = '' }: {
  ws: Workspace; recover: (id: string, view: 'conflicts' | 'versions', path?: string) => void; openFile: (space: string, path: string) => void;
  initialSpace?: string; initialPath?: string;
}) {
  const [filter, setFilter] = useState({ q: initialPath, space: initialSpace, action: '', device: '', from: '', to: '' });
  const [offset, setOffset] = useState(0);
  const [layout, setLayout] = useState<'list' | 'table'>('list');
  const [exporting, setExporting] = useState(false);
  const [exportStatus, setExportStatus] = useState<{ message: string; error?: boolean }>();
  const q = useDeferredValue(filter.q);
  const from = localDay(filter.from);
  const to = localDay(filter.to, true);
  const validRange = from === undefined || to === undefined || from <= to;
  const { action, space, device } = filter;
  const { web, desktopConnected } = ws;
  const query = { q, space, action, device, from, to };
  const read = useCallback((signal: AbortSignal) => {
    const parameters = { q, space, action, device, from, to, offset };
    return web ? api<ActivityListing>(consoleURL('activity', { ...parameters, group: 1 }), undefined, signal)
      : desktop.activity<ActivityListing>({ ...parameters, group: true });
  }, [action, device, from, offset, q, space, to, web]);
  const items = useResourceQuery(validRange && (web || desktopConnected) ? read : null, 10000);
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
  const groups: Event[][] = [];
  const recentGroups = new Map<string, Event[]>();
  for (const event of items.value?.items ?? []) {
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
  function row(event: Event) {
    return <li key={event.id} className="console-event activity-event"><time className="mono">{displayTime(new Date(event.at).toISOString())}</time>
      <strong>{eventLabels[event.action] ?? event.action}</strong><span className="activity-path" title={event.path}>
        {event.action === 'deleted' || !spaces.some(item => item.id === event.space) ? event.path
          : <button type="button" className="text-btn" onClick={() => openFile(event.space, event.path)}>{event.path}</button>}
      </span>
      <span>{spaces.find(space => space.id === event.space)?.label || event.space}</span>
      <span title={event.device}>{event.device ? (devices.get(event.device) ?? event.device) : '未知'}</span>
      <div className="activity-result">
        {deliveryEvents.has(event.action) ? <span className="muted">送达：未知</span> : null}
        {web && historyActions.has(event.action) ?
          <button className="text-btn" onClick={() => recover(event.space, event.action === 'conflict-detected' ? 'conflicts' : 'versions', event.path)}>查看恢复管理</button> : null}
      </div>
    </li>;
  }
  return <Card title="文件活动" action={web && exportReady ? <a className="btn" href={consoleURL('activity', { ...query, export: 'csv' })} download>导出当前筛选</a>
    : <button className="btn" disabled={web || !exportReady || exporting || !desktopConnected} onClick={() => void exportLocal()}>导出当前筛选</button>}>
    <div className="console-actions activity-filter-buttons" role="group" aria-label="按活动筛选">
      <button type="button" className="btn" aria-pressed={!action} onClick={() => update('action', '')}>全部活动</button>
      {Object.entries(eventLabels).map(([id, label]) => <button key={id} type="button" className="btn"
        aria-pressed={action === id} onClick={() => update('action', id)}>{label}</button>)}
    </div>
    <div className="console-actions">
      <input className="setting-select" type="search" aria-label="搜索文件路径" placeholder="搜索文件路径" value={filter.q} onChange={event => update('q', event.target.value)} />
      <select className="setting-select" aria-label="按同步空间筛选" value={filter.space} onChange={event => update('space', event.target.value)}>
        <option value="">全部空间</option>{spaces.map(space => <option key={space.id} value={space.id}>{space.label || space.id}</option>)}
      </select>
      <select className="setting-select" aria-label="按关联设备筛选" value={device} onChange={event => update('device', event.target.value)}>
        <option value="">全部设备</option><option value="unknown">未知设备</option>
        {device && device !== 'unknown' && !devices.has(device) ? <option value={device}>{device}</option> : null}
        {Array.from(devices, ([id, label]) => <option key={id} value={id}>{label}</option>)}
      </select>
      <input type="date" aria-label="起始日期" className="setting-select" max={filter.to || undefined} value={filter.from} onChange={event => update('from', event.target.value)} />
      <input type="date" aria-label="结束日期" className="setting-select" min={filter.from || undefined} value={filter.to} onChange={event => update('to', event.target.value)} />
      <button className="btn" onClick={items.refresh}>刷新</button>
    </div>
    <div className="console-actions" role="group" aria-label="活动显示方式">
      <button type="button" className="btn" aria-pressed={layout === 'list'} onClick={() => setLayout('list')}>列表</button>
      <button type="button" className="btn" aria-pressed={layout === 'table'} onClick={() => setLayout('table')}>表格</button>
    </div>
    <ResultNotice error={validRange ? items.error : '结束日期须在起始日期当天或之后。'} pending={validRange && (web || desktopConnected) && !items.value} />
    {exportStatus && <p role={exportStatus.error ? 'alert' : 'status'} className={exportStatus.error ? 'app-modal-problem' : 'muted'}>{exportStatus.message}</p>}
    {items.value && groups.length === 0 && <Blank title="暂无符合条件的活动" />}
    {layout === 'table' && groups.length > 0 ? <div className="console-event activity-event activity-table-heading" aria-hidden="true">
      <span>时间</span><span>操作</span><span>路径</span><span>空间</span><span>关联设备</span><span>状态</span>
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
  </Card>;
}

export type FileQueue = {
  items: {
    space: string; path: string; direction: 'receive' | 'send'; state: 'syncing' | 'sync-waiting';
    device?: string; size?: number; done?: number; rate?: number; reason?: string;
  }[];
  partial: boolean;
  recent?: { space: string; path: string; at: string }[];
};

const queueStates = {
  syncing: { tone: 'active', label: '传输中' },
  'sync-waiting': { tone: 'warning', label: '等待中' },
} as const;
const queueReasons: Record<string, string> = {
  queued: '已进入接收队列', pending: '等待引擎排队', 'remote-need': '对端需要此文件，实际传输状态未知',
};

const queueURL = consoleURL('activity/queue');

export function useFileQueue(web: boolean, enabled: boolean) {
  const read = useCallback((signal: AbortSignal) =>
    web ? api<FileQueue>(queueURL, undefined, signal) : desktop.activityQueue<FileQueue>(), [web]);
  return useResourceQuery(enabled ? read : null, 5000);
}

function Queue({ ws, openSpace, initialSpace }: { ws: Workspace; openSpace: (id: string) => void; initialSpace?: string }) {
  const { snapshot, web, desktopConnected } = ws;
  const [status, setStatus] = useState<'' | keyof typeof queueStates>('');
  const [space, setSpace] = useState(initialSpace ?? '');
  const [details, setDetails] = useState<FileQueue['items'][number]>();
  const ready = snapshot?.engineState === 'ready';
  const queue = useFileQueue(web, ready && (web || desktopConnected));
  const spaces = ready ? snapshot.spaces.filter(item => isQueuedSpace(item) && (!space || item.id === space)) : [];
  const files = (queue.value?.items ?? []).filter(item => !space || item.space === space);
  const rows = status ? files.filter(file => file.state === status) : files;
  const spaceNames = new Map(snapshot?.spaces.map(space => [space.id, space.label || space.id]));
  const deviceNames = new Map(snapshot?.devices?.map(device => [device.id, device.name || device.id]));
  return <Card title="当前队列">
    <div className="console-actions">
      <select className="setting-select" aria-label="按队列空间筛选" value={space} onChange={event => setSpace(event.target.value)}>
        <option value="">全部空间</option>
        {Array.from(spaceNames, ([id, label]) => <option key={id} value={id}>{label}</option>)}
      </select>
      <select className="setting-select" aria-label="按队列状态筛选" value={status} onChange={event => {
        const value = event.target.value;
        setStatus(value === 'syncing' || value === 'sync-waiting' ? value : '');
      }}>
        <option value="">全部状态</option>
        {Object.entries(queueStates).map(([id, state]) =>
          <option key={id} value={id}>{state.label}（{files.filter(file => file.state === id).length}）</option>)}
      </select>
      <button type="button" className="btn" disabled={!ready} onClick={queue.refresh}>刷新</button>
      {queue.value && <span role="status" className="muted">显示 {rows.length} 项{queue.value.partial ? ' · 部分队列未读取' : ''}</span>}
    </div>
    <ResultNotice error={queue.error} pending={ready && !queue.value} />
    {!ready ? <Blank title="等待读取任务状态" /> : null}
    {queue.value && rows.length === 0 ? <Blank title={spaces.length ? '暂无符合条件的文件详情' : '暂无符合条件的同步任务'} /> : null}
    <ul className="console-list">
      {rows.map(file => <li className="activity-queue-file" key={`${file.space}\0${file.direction}\0${file.device ?? ''}\0${file.path}`}>
        <div><strong className="activity-path" title={file.path}>{file.path}</strong>
          <button type="button" className="text-btn" onClick={() => openSpace(file.space)}>{spaceNames.get(file.space) ?? file.space}</button>
        </div>
        <div className="console-row">
          <Badge status={queueStates[file.state]} />
          <span>{file.direction === 'receive' ? '接收' : '发送'}</span>
          {file.device ? <span title={file.device}>{deviceNames.get(file.device) ?? file.device}</span> : null}
          {file.size == null ? null : <span>{formatBytes(file.size)}</span>}
        </div>
        {file.done != null && file.size != null && file.size > 0 ? <div className="console-row">
          <progress aria-label={`${file.path} 接收进度`} value={file.done} max={file.size} />
          <span>{Math.floor(file.done * 100 / file.size)}%</span>
          {file.rate == null ? null : <span>约 {formatBytes(file.rate)}/s</span>}
        </div> : null}
        <div className="console-row">
          {file.reason && queueReasons[file.reason] ? <span className="muted">{queueReasons[file.reason]}</span> : null}
          <button type="button" className="text-btn" aria-label={`查看任务 ${file.path}`} onClick={() => setDetails(file)}>详情</button>
        </div>
      </li>)}
    </ul>
    <ul className="transfer-queue">{spaces.map(space => <li key={space.id}>
      <button className="table-link" type="button" onClick={() => openSpace(space.id)}>{space.label || space.id}</button>
      <Badge status={spaceStatus(space)} />
      <button className="btn" onClick={() => void ws.togglePause(space)} disabled={!!ws.pending}>{space.paused ? '继续' : '暂停'}</button>
    </li>)}</ul>
    {details ? <Modal title="队列任务详情" busy={false} onCancel={() => setDetails(undefined)}
      onSubmit={event => { event.preventDefault(); setDetails(undefined); }}
      actions={<button type="submit" className="btn" autoFocus>关闭</button>}>
      <dl className="device-facts">
        <div><dt>同步空间</dt><dd>{spaceNames.get(details.space) ?? details.space}</dd></div>
        <div><dt>相对路径</dt><dd className="activity-path mono">{details.path}</dd></div>
        <div><dt>方向</dt><dd>{details.direction === 'receive' ? '接收' : '发送'}</dd></div>
        <div><dt>状态</dt><dd><Badge status={queueStates[details.state]} /></dd></div>
        <div><dt>大小</dt><dd>{details.size == null ? '未知' : formatBytes(details.size)}</dd></div>
        {details.direction === 'receive' ? <div><dt>接收进度</dt><dd>{details.done == null ? '未知' : formatBytes(details.done)}</dd></div> : null}
        {details.reason && queueReasons[details.reason] ? <div><dt>等待原因</dt><dd>{queueReasons[details.reason]}</dd></div> : null}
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

export function ActivityPage({ ws, queue, initialSpace, initialPath, openSpace, recover, openFile }: {
  ws: Workspace; queue?: boolean; initialSpace?: string; initialPath?: string; openSpace: (id: string) => void;
  recover: (id: string, view: 'conflicts' | 'versions', path?: string) => void; openFile: (space: string, path: string) => void;
}) {
  const currentQueue = { id: 'queue', label: '当前队列', content: <Queue ws={ws} openSpace={openSpace} initialSpace={queue ? initialSpace : undefined} /> };
  const items = [
    { id: 'history', label: '历史活动', content: <History ws={ws} recover={recover} openFile={openFile} initialSpace={initialSpace} initialPath={initialPath} /> },
    currentQueue,
    ...(ws.web ? [{ id: 'signins', label: '登录记录', content: <SigninHistory /> }] : []),
  ];
  return <section className="activity-view">
    <header className="page-header"><h1>活动日志</h1></header>
    <Tabs label="活动记录分类" initial={queue ? 'queue' : 'history'} items={items} />
  </section>;
}
