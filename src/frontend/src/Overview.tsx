import type { ReactNode } from 'react';
import { EngineActivity } from './EngineActivity';
import type { useTrafficHistory } from './EngineActivity';
import { overviewLayout } from './layout';
import { displayTime, engineStatus, formatBytes, spaceStatus } from './model';
import type { Snapshot, Space, Status } from './model';
import { Badge, Card, DeviceIdButton, Icon } from './ui';
import type { Workspace } from './useWorkspace';
import './overview.css';

type GoToSpace = (id?: string) => void;
const integer = new Intl.NumberFormat('zh-CN');

function engineUptime(snapshot: Snapshot | null) {
  if (!snapshot?.engineStartedAt || !snapshot.observedAt) return '待读取';
  const elapsed = Date.parse(snapshot.observedAt) - Date.parse(snapshot.engineStartedAt);
  if (!Number.isFinite(elapsed) || elapsed < 0) return '待读取';
  const minutes = Math.floor(elapsed / 60_000);
  if (!minutes) return '不足 1 分钟';
  if (minutes < 60) return `${minutes} 分钟`;
  const hours = Math.floor(minutes / 60);
  return hours < 24 ? `${hours} 小时 ${minutes % 60} 分` : `${Math.floor(hours / 24)} 天 ${hours % 24} 小时`;
}

function Tip({ text }: { text: string }) {
  return <span className="tip-icon" title={text} aria-label={text} tabIndex={0}>?</span>;
}

function Metric({ title, badge, children, detail }: { title: string, badge?: ReactNode, children: ReactNode, detail: ReactNode }) {
  return <section className="card metric">
    <div className="kpi-label"><h2>{title}</h2>{badge}</div>
    <strong className="kpi-value">{children}</strong>
    <div className="kpi-sub">{detail}</div>
  </section>;
}

function IssueLink({ issues, open }: { issues: Space[], open: GoToSpace }) {
  if (!issues.length) return null;
  if (issues.length === 1) return <button className="issue-count" onClick={() => open(issues[0].id)}>1 个异常</button>;
  return <details className="issue-select" onBlur={event => {
    if (!event.currentTarget.contains(event.relatedTarget)) event.currentTarget.open = false;
  }} onKeyDown={event => {
    if (event.key === 'Escape') { event.currentTarget.open = false; event.currentTarget.querySelector('summary')?.focus(); }
  }}>
    <summary className="issue-count">{issues.length} 个异常</summary>
    <div className="issue-menu">{issues.map(space => <button key={space.id} onClick={() => open(space.id)}>{space.label || space.id}</button>)}</div>
  </details>;
}

function LocalTopology({ ws, status, title }: { ws: Workspace, status: Status, title: string }) {
  const { snapshot } = ws;
  const id = snapshot?.engineState === 'ready' ? snapshot.deviceId : '';
  return <Card title={title} action={<small>本机范围</small>}>
    <div className="topo-canvas">
      {id ? <DeviceIdButton className="topo-node" id={id} copy={ws.copyDeviceId}>
        <strong><i className="indicator tone-good" />{snapshot?.deviceName || '本机节点'}</strong>
        <span className="mono">{id.split('-')[0]} · 本机</span>
      </DeviceIdButton> : <span className="canvas-note">{status.label} · 节点待读取</span>}
    </div>
    <div className="topo-legend"><span><i className="legend-dot" />本机节点</span><span>采样时间 <time className="mono" dateTime={snapshot?.observedAt}>{displayTime(snapshot?.observedAt) || '—'}</time></span></div>
  </Card>;
}

function Tasks({ spaces, open, title }: { spaces: Space[] | null, open: GoToSpace, title: string }) {
  const tasks = spaces?.filter(space => {
    const status = spaceStatus(space);
    return status.tone === 'error' || (!space.paused && ['active', 'warning'].includes(status.tone));
  }) ?? [];
  return <Card title={title} action={<small>按空间状态</small>}>
    {tasks.length ? <div className="overview-tasks">{tasks.map(space => <button className="task-row" key={space.id} onClick={() => open(space.id)}>
      <span className={`indicator tone-${spaceStatus(space).tone}`} /><strong>{space.label || space.id}</strong><Badge status={spaceStatus(space)} />
    </button>)}</div> : <div className="activity-empty"><span>{spaces ? '暂无活动任务' : '等待读取任务状态'}</span></div>}
  </Card>;
}

function SpaceTable({ spaces, open, title, emptyText }: { spaces: Space[] | null, open: GoToSpace, title: string, emptyText: string }) {
  const bytes = spaces?.every(space => space.localBytes != null)
    ? spaces.reduce((sum, space) => sum + (space.localBytes ?? 0), 0) : undefined;
  return <Card title={title} action={<button className="text-btn" onClick={() => open()}>查看全部<Icon name="next" /></button>}>
    <div className="overview-table-scroll"><table className="overview-table"><thead><tr><th>空间</th><th>本地路径</th><th>本机文件</th><th>状态</th></tr></thead>
      <tbody>{spaces?.length ? spaces.map(space => <tr key={space.id}>
        <td><button className="table-link" onClick={() => open(space.id)}>{space.label || space.id}</button></td>
        <td className="mono muted" title={space.path}>{space.path}</td>
        <td className="mono muted">{space.localFiles == null ? '—' : integer.format(space.localFiles)}</td>
        <td><Badge status={spaceStatus(space)} /></td>
      </tr>) : <tr><td colSpan={4} className="table-empty">{emptyText}</td></tr>}</tbody>
    </table></div>
    {bytes != null ? <small className="table-foot">本机索引 <span className="mono">{formatBytes(bytes)}</span></small> : null}
  </Card>;
}

export function Overview({ ws, open, samples }: { ws: Workspace, open: GoToSpace, samples: ReturnType<typeof useTrafficHistory> }) {
  const { snapshot, pending } = ws;
  const ready = snapshot?.engineState === 'ready';
  const spaces = ready ? snapshot.spaces : null;
  const status = engineStatus(snapshot, ws.readError, ws.desktopConnected);
  const issues = spaces?.filter(space => spaceStatus(space).tone === 'error') ?? [];
  const emptyText = spaces ? '尚无同步空间 · 点击「新建空间」选择本地目录' : !ws.desktopConnected
    ? '打开 SyncCat 桌面应用即可读取本机空间' : ws.problem ? '无法读取同步空间' : '等待读取同步空间';

  async function addSpace() {
    const result = await ws.add();
    if (result.ok) open(result.snapshot.spaceId);
  }

  function renderCard({ id, title }: typeof overviewLayout[number]['cards'][number]) {
    switch (id) {
      case 'engine':
        return <Metric title={title} badge={<Badge status={{ ...status, label: ready ? '正常' : status.label }} />} detail={`本次引擎运行 ${ready ? engineUptime(snapshot) : '—'}`}>
          <span className={`indicator tone-${status.tone}`} />{status.label}</Metric>;
      case 'spaceCount':
        return <Metric title={title} detail={spaces ? <>{spaces.filter(space => space.paused).length} 已暂停 · {issues.length ? <IssueLink issues={issues} open={open} /> : '0 异常'}</> : '等待读取空间配置'}>
          {spaces ? `${spaces.length} 个` : '—'}</Metric>;
      case 'devices':
        return <Metric title={title} detail="含本机与已连接设备">{ready && snapshot.onlineDeviceCount != null ? `${snapshot.onlineDeviceCount} 台` : '—'}</Metric>;
      case 'topology':
        return <LocalTopology title={title} ws={ws} status={status} />;
      case 'tasks':
        return <Tasks title={title} spaces={spaces} open={open} />;
      case 'spaces':
        return <SpaceTable title={title} spaces={spaces} open={open} emptyText={emptyText} />;
      case 'application':
        return <EngineActivity title={title} snapshot={snapshot} samples={samples} />;
    }
  }
  return <div className="overview">
    <header className="page-header"><div className="page-title-wrap"><h1>总概览</h1><Tip text="查看本机引擎、空间任务和最近一次读取的状态。" /></div>
      <div className="page-actions">
        <button className="icon-btn" aria-label="刷新" title="刷新本机状态" disabled={!ws.desktopConnected || Boolean(pending)} onClick={() => void ws.refresh()}><Icon name="refresh" /></button>
        <button className="icon-btn primary" aria-label="新建空间" title="新建空间" disabled={!ready || Boolean(pending)} onClick={() => void addSpace()}><Icon name="plus" /></button>
      </div>
    </header>
    {overviewLayout.map(row => <div key={row.row} className={`overview-row row-${row.row}`}>{row.cards.map(card => <div key={card.id} className="slot">{renderCard(card)}</div>)}</div>)}
  </div>;
}
