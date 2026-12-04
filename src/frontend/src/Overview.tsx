import { useState } from 'react';
import type { ReactNode } from 'react';
import { EngineActivity } from './EngineActivity';
import type { useTrafficHistory } from './EngineActivity';
import { overviewLayout } from './layout';
import { engineStatus, formatBytes, spaceStatus } from './model';
import type { Snapshot, Space } from './model';
import { Badge, Card, DisabledAction, Icon, Tip } from './ui';
import { Topology } from './Topology';
import { Modal } from './Modal';
import { usePairing } from './usePairing';
import type { Workspace } from './useWorkspace';
import './overview.css';

type GoToSpace = (id?: string, invites?: boolean) => void;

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

function Tasks({ spaces, open, title, showQueue }: { spaces: Space[] | null, open: GoToSpace, title: string, showQueue?: () => void }) {
  const tasks = spaces?.filter(space => {
    const status = spaceStatus(space);
    return status.tone === 'error' || (!space.paused && ['active', 'warning'].includes(status.tone));
  }) ?? [];
  return <Card title={title} action={showQueue ? <button className="text-btn" onClick={showQueue}>查看全部<Icon name="next" /></button>
    : <small className="mono">{spaces ? `${tasks.length} 项任务` : '待读取'}</small>}>
    {tasks.length ? <div className="overview-tasks">{tasks.map(space => <button className="task-row" key={space.id} onClick={() => open(space.id)}>
      <span className={`indicator tone-${spaceStatus(space).tone}`} /><strong>{space.label || space.id}</strong><Badge status={spaceStatus(space)} />
    </button>)}</div> : <div className="activity-empty"><span>{spaces ? '暂无活动任务' : '等待读取任务状态'}</span></div>}
  </Card>;
}

function SpaceTable({ spaces, open, title, emptyText }: { spaces: Space[] | null, open: GoToSpace, title: string, emptyText: string }) {
  const bytes = spaces?.every(space => space.localBytes != null)
    ? spaces.reduce((sum, space) => sum + (space.localBytes ?? 0), 0) : undefined;
  return <Card title={title} action={<button className="text-btn" onClick={() => open()}>查看全部<Icon name="next" /></button>}>
    <div className="overview-table-scroll"><table className="overview-table"><thead><tr><th>空间</th><th>本地路径</th><th>设备</th><th>状态</th></tr></thead>
      <tbody>{spaces?.length ? spaces.map(space => <tr key={space.id}>
        <td><button className="table-link" onClick={() => open(space.id)}>{space.label || space.id}</button></td>
        <td className="mono muted" title={space.path}>{space.path}</td>
        <td className="mono muted">{space.peers == null ? '—' : `${space.peers.length + 1} 台`}</td>
        <td><Badge status={spaceStatus(space)} /></td>
      </tr>) : <tr><td colSpan={4} className="table-empty">{emptyText}</td></tr>}</tbody>
    </table></div>
    {bytes != null ? <small className="table-foot">本机索引 <span className="mono">{formatBytes(bytes)}</span></small> : null}
  </Card>;
}

function PendingNotices({ snapshot, open, showPairing }: { snapshot: Snapshot | null; open: GoToSpace; showPairing: () => void }) {
  const [visible, setVisible] = useState(false);
  const pairing = usePairing(snapshot);
  const ready = snapshot?.engineState === 'ready';
  const invites = ready ? snapshot.invitations ?? [] : [];
  const devices = new Map(snapshot?.devices?.map(device => [device.id, device.name]));
  const requests = ready ? pairing.requests ?? [] : [];
  const count = invites.length + requests.length;

  return <>
    <button type="button" className="icon-btn overview-bell" aria-haspopup="dialog" aria-label={count ? `待处理通知，${count} 项` : '待处理通知'}
      title="待处理通知" onClick={() => setVisible(true)}><Icon name="bell" />
      {count ? <span className="mono" aria-hidden="true">{count}</span> : null}
    </button>
    {visible && <Modal title="待处理通知" className="overview-notice-dialog" busy={false} onCancel={() => setVisible(false)}
      onSubmit={event => event.preventDefault()} actions={<button className="btn" type="button" autoFocus onClick={() => setVisible(false)}>关闭</button>}>
      {count ? <ul className="overview-notice-list">
        {invites.map(invite => <li key={JSON.stringify([invite.folderId, invite.deviceId])}>
          <span className="notice-icon tone-warning"><Icon name="mail" /></span>
          <div><strong>「{invite.label || invite.folderId}」的空间分享</strong><small>{devices.get(invite.deviceId) || invite.deviceId.split('-')[0]} 发来邀请</small></div>
          <button className="btn" type="button" onClick={() => { setVisible(false); open(undefined, true); }}>查看分享</button>
        </li>)}
        {requests.map(device => <li key={device.id}>
          <span className="notice-icon tone-neutral"><Icon name="monitor" /></span>
          <div><strong>设备配对请求</strong><small>{device.name || device.id.split('-')[0]}</small></div>
          <button className="btn" type="button" onClick={() => { setVisible(false); showPairing(); }}>查看配对</button>
        </li>)}
      </ul> : <p className="overview-notice-empty">{!ready || !snapshot.invitations || (pairing.seconds > 0 && !pairing.requests) ? '通知状态待读取' : '暂无待处理通知'}</p>}
    </Modal>}
  </>;
}

export function Overview({ ws, open, samples, createSpace, showPairing, showQueue }: {
  ws: Workspace; open: GoToSpace; samples: ReturnType<typeof useTrafficHistory>; createSpace: () => void; showPairing: () => void; showQueue?: () => void;
}) {
  const { snapshot, pending } = ws;
  const ready = snapshot?.engineState === 'ready';
  const spaces = ready ? snapshot.spaces : null;
  const allPaused = !!spaces?.length && spaces.every(space => space.paused);
  const status = engineStatus(snapshot, ws.readError, ws.connected);
  const issues = spaces?.filter(space => spaceStatus(space).tone === 'error') ?? [];
  const emptyText = spaces ? (ws.web ? '尚无同步空间 · 点击「新建空间」' : '尚无同步空间 · 点击「新建空间」选择本地目录') : !ws.connected
    ? '打开 SyncCat 桌面应用即可读取本机空间' : ws.problem ? '无法读取同步空间' : '等待读取同步空间';

  function renderCard({ id, title }: typeof overviewLayout[number]['cards'][number]) {
    switch (id) {
      case 'engine':
        return <Metric title={title} badge={<Badge status={{ ...status, label: ready ? '正常' : status.label }} />} detail={`本次引擎运行 ${ready ? engineUptime(snapshot) : '—'}`}>
          <span className={`indicator tone-${status.tone}`} />{status.label}</Metric>;
      case 'spaceCount':
        return <Metric title={title} detail={spaces ? <>{spaces.filter(space => space.paused).length} 已暂停 · {issues.length ? <IssueLink issues={issues} open={open} /> : '0 异常'}</> : '等待读取空间配置'}>
          {spaces ? `${spaces.length} 个` : '—'}</Metric>;
      case 'devices':
        return <Metric title={title} detail={ready && snapshot.devices && snapshot.onlineDeviceCount != null
          ? `${snapshot.onlineDeviceCount} 台在线 · ${Math.max(0, snapshot.devices.length + 1 - snapshot.onlineDeviceCount)} 台离线` : '含本机与已连接设备'}>
          <span className="mono">{ready && snapshot.onlineDeviceCount != null
            ? snapshot.devices ? `${snapshot.onlineDeviceCount} / ${snapshot.devices.length + 1}` : `${snapshot.onlineDeviceCount} 台` : '—'}</span></Metric>;
      case 'topology':
        return <Topology title={title} ws={ws} samples={samples} />;
      case 'tasks':
        return <Tasks title={title} spaces={spaces} open={open} showQueue={showQueue} />;
      case 'spaces':
        return <SpaceTable title={title} spaces={spaces} open={open} emptyText={emptyText} />;
      case 'application':
        return <EngineActivity title={title} snapshot={snapshot} samples={samples} />;
    }
  }
  return <div className="overview">
    <header className="page-header"><div className="page-title-wrap"><h1>总概览</h1><Tip text="查看本机引擎、空间任务和最近一次读取的状态。" /></div>
      <div className="page-actions">
        <button className="icon-btn" aria-label="刷新" title="刷新节点状态" disabled={!ws.connected || Boolean(pending)} onClick={() => void ws.refresh()}><Icon name="refresh" /></button>
        {ws.web ? <button className="icon-btn" type="button" title={allPaused ? '恢复所有空间' : '暂停所有空间'}
          aria-label={allPaused ? '恢复所有空间' : '暂停所有空间'} disabled={!spaces?.length || Boolean(pending)} onClick={() => void ws.pauseSpaces(!allPaused)}>
          <Icon name={allPaused ? 'play' : 'pause'} /></button> : <DisabledAction label="暂停传输"><Icon name="pause" /></DisabledAction>}
        <button className="icon-btn primary" aria-label="新建空间" title="新建空间" disabled={!ready || Boolean(pending)} onClick={createSpace}><Icon name="plus" /></button>
        <PendingNotices snapshot={snapshot} open={open} showPairing={showPairing} />
      </div>
    </header>
    {overviewLayout.map(row => <div key={row.row} className={`overview-row row-${row.row}`}>{row.cards.map(card => <div key={card.id} className="slot">{renderCard(card)}</div>)}</div>)}
  </div>;
}
