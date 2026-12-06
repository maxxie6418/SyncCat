import { Fragment, useCallback, useDeferredValue, useState } from 'react';
import { displayTime, isQueuedSpace, spaceStatus } from '../model';
import { Badge, Blank, Card, Tabs } from '../ui';
import type { Workspace } from '../useWorkspace';
import { consoleURL, errorMessage, ResultNotice, useConsoleQuery, useResourceQuery } from './consoleState';
import { api } from './requests';
import { desktop } from '../runtime';

type Event = { id: number; at: number; space: string; path: string; action: string };
type ActivityListing = { items: Event[]; next?: number };
const eventLabels: Record<string, string> = {
  added: '新增', modified: '修改', deleted: '删除', change: '变动', applied: '已应用', failed: '失败',
  edit: '编辑', upload: '上传', restore: '恢复', conflict: '冲突处置',
};

function History({ ws, recover, initialSpace = '' }: { ws: Workspace; recover: (id: string) => void; initialSpace?: string }) {
  const [filter, setFilter] = useState({ q: '', space: initialSpace, action: '', from: '' });
  const [offset, setOffset] = useState(0);
  const [exporting, setExporting] = useState(false);
  const [exportStatus, setExportStatus] = useState<{ message: string; error?: boolean }>();
  const q = useDeferredValue(filter.q);
  const selectedDay = Date.parse(filter.from);
  const from = Number.isNaN(selectedDay) ? undefined : selectedDay;
  const { action, space } = filter;
  const { web, desktopConnected } = ws;
  const query = { q, space, action, from };
  const read = useCallback((signal: AbortSignal) => {
    const parameters = { q, space, action, from, offset };
    return web ? api<ActivityListing>(consoleURL('activity', parameters), undefined, signal)
      : desktop.activity<ActivityListing>(parameters);
  }, [action, from, offset, q, space, web]);
  const items = useResourceQuery(web || desktopConnected ? read : null, 10000);
  const spaces = ws.snapshot?.spaces ?? [];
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
  const groups = new Map<string, Event[]>();
  for (const event of items.value?.items ?? []) {
    const directory = event.path.slice(0, event.path.lastIndexOf('/') + 1);
    const key = `${event.space}\0${directory}\0${event.action}\0${Math.floor(event.at / 10000)}`;
    const group = groups.get(key);
    if (group) group.push(event);
    else groups.set(key, [event]);
  }
  function row(event: Event) {
    return <li key={event.id} className="console-event"><time className="mono">{displayTime(new Date(event.at).toISOString())}</time>
      <strong>{eventLabels[event.action] ?? event.action}</strong><span title={event.path}>{event.path}</span>
      <span>{spaces.find(space => space.id === event.space)?.label || event.space}</span>
      {web && (event.action === 'conflict' || event.action === 'restore') ? <button className="text-btn" onClick={() => recover(event.space)}>查看历史</button> : null}
    </li>;
  }
  return <Card title="文件活动" action={web ? <a className="btn" href={consoleURL('activity', { ...query, export: 'csv' })} download>导出当前筛选</a>
    : <button className="btn" disabled={exporting || !desktopConnected} onClick={() => void exportLocal()}>导出当前筛选</button>}>
    <div className="console-actions">
      <input className="setting-select" type="search" aria-label="搜索文件路径" placeholder="搜索文件路径" value={filter.q} onChange={event => update('q', event.target.value)} />
      <select className="setting-select" aria-label="按同步空间筛选" value={filter.space} onChange={event => update('space', event.target.value)}>
        <option value="">全部空间</option>{spaces.map(space => <option key={space.id} value={space.id}>{space.label || space.id}</option>)}
      </select>
      <select className="setting-select" aria-label="按活动筛选" value={filter.action} onChange={event => update('action', event.target.value)}>
        <option value="">全部活动</option>{Object.entries(eventLabels).map(([id, label]) => <option key={id} value={id}>{label}</option>)}
      </select>
      <input type="date" aria-label="起始日期" className="setting-select" value={filter.from} onChange={event => update('from', event.target.value)} />
      <button className="btn" onClick={items.refresh}>刷新</button>
    </div>
    <ResultNotice error={items.error} pending={!!(web || desktopConnected) && !items.value} />
    {exportStatus && <p role={exportStatus.error ? 'alert' : 'status'} className={exportStatus.error ? 'app-modal-problem' : 'muted'}>{exportStatus.message}</p>}
    {items.value && groups.size === 0 && <Blank title="暂无符合条件的活动" />}
    <ul className="console-list">
      {Array.from(groups.values(), group => group.length <= 20 ? <Fragment key={group[0].id}>{group.map(row)}</Fragment>
        : <li key={group[0].id}><details className="console-batch"><summary>{eventLabels[group[0].action]} · 同目录 {group.length} 项</summary>
          <ul className="console-list">{group.map(row)}</ul>
        </details></li>)}
    </ul>
    {offset || items.value?.next ? <div className="console-actions">
      <button className="btn" disabled={!offset} onClick={() => setOffset(Math.max(0, offset - 200))}>上一页</button>
      <button className="btn" disabled={!items.value?.next} onClick={() => setOffset(items.value?.next ?? 0)}>下一页</button>
    </div> : null}
  </Card>;
}

function Queue({ ws, openSpace }: { ws: Workspace; openSpace: (id: string) => void }) {
  const { snapshot } = ws;
  const ready = snapshot?.engineState === 'ready';
  const spaces = ready ? snapshot.spaces.filter(isQueuedSpace) : [];
  return <Card title="当前队列">
    {!spaces.length && <Blank title={ready ? '暂无同步任务' : '等待读取任务状态'} />}
    <ul className="transfer-queue">{spaces.map(space => <li key={space.id}>
      <button className="table-link" type="button" onClick={() => openSpace(space.id)}>{space.label || space.id}</button>
      <Badge status={spaceStatus(space)} />
      <button className="btn" onClick={() => void ws.togglePause(space)} disabled={!!ws.pending}>{space.paused ? '继续' : '暂停'}</button>
    </li>)}</ul>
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

export function ActivityPage({ ws, queue, initialSpace, openSpace, recover }: { ws: Workspace; queue?: boolean; initialSpace?: string; openSpace: (id: string) => void; recover: (id: string) => void }) {
  const currentQueue = { id: 'queue', label: '当前队列', content: <Queue ws={ws} openSpace={openSpace} /> };
  const items = [
    { id: 'history', label: '历史活动', content: <History ws={ws} recover={recover} initialSpace={initialSpace} /> },
    currentQueue,
    ...(ws.web ? [{ id: 'signins', label: '登录记录', content: <SigninHistory /> }] : []),
  ];
  return <section className="activity-view">
    <header className="page-header"><h1>活动日志</h1></header>
    <Tabs label="活动记录分类" initial={queue ? 'queue' : 'history'} items={items} />
  </section>;
}
