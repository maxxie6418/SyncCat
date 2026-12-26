import { scanProgress } from './model';
import { useEffect, useId, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { EngineActivity } from './EngineActivity';
import type { useTrafficHistory } from './EngineActivity';
import { overviewLayout } from './layout';
import { displayTime, engineStatus, engineUptime, formatBytes, isQueuedSpace, spaceStatus } from './model';
import type { Snapshot, Space } from './model';
import { Badge, Card, Icon, Tip } from './ui';
import { pendingPeers, queueStatus } from './spaceProgress';
import { SpacePath } from './SpacePath';
import { Topology } from './Topology';
import { usePairing } from './usePairing';
import { usePeerActions } from './PeerSessions';
import { useScanAll, type Workspace } from './useWorkspace';
import { RecentTransfers } from './RecentTransfers';
import { useFileQueue } from './web/ActivityPage';
import type { useConflicts } from './useConflicts';
import type { Conflicts, ConflictNotice } from './useConflicts';
import './overview.css';

type GoToSpace = (id?: string, invites?: boolean) => void;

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

function Tasks({ spaces, ws, title, showQueue }: { spaces: Space[] | null; ws: Workspace; title: string; showQueue: (space?: string) => void }) {
  const queue = useFileQueue(ws, ws.connected && spaces != null);
  const filesBySpace = new Map<string, NonNullable<typeof queue.value>['items']>();
  for (const file of queue.value?.items ?? []) {
    const files = filesBySpace.get(file.space);
    if (files) files.push(file);
    else filesBySpace.set(file.space, [file]);
  }
  const tasks = spaces?.map(space => ({
    space, peers: ws.connected && !ws.readError ? pendingPeers(space, ws.snapshot?.devices, ws.snapshot?.observedAt) : [],
  })).filter(({ space, peers }) => isQueuedSpace(space) || peers.length || filesBySpace.has(space.id)) ?? [];
  return <Card title={title} action={<button className="text-btn" onClick={() => showQueue()}>查看全部<Icon name="next" /></button>}>
    {tasks.length ? <div className="overview-tasks">{tasks.map(({ space, peers }) => {
      const listed = space.paused || space.issue ? [] : filesBySpace.get(space.id) ?? [];
      const files = listed.filter(file => file.direction !== 'send');
      const active = files.filter(file => file.state === 'syncing');
      const progress = active.length === 1 ? active[0] : undefined;
      const status = active.length > 0 ? { tone: 'active' as const, label: '传输中' } : queueStatus(space, peers.length > 0 || listed.length > files.length, spaceStatus(space));
      return <button className="task-row" key={space.id} onClick={() => showQueue(space.id)}>
        <span className={`indicator tone-${status.tone}`} /><strong>{space.label || space.id}</strong><Badge status={status} />
        {space.scan && <small className="muted">{scanProgress(space)}</small>}
        {peers.map(peer => <small key={peer.id} className="muted">{peer.text}</small>)}
        {files.length > 0 && <small className="muted">{active.length > 0 && `传输中 ${active.length} · `}等待中 {files.length - active.length}
          {progress?.done != null && progress.size ? ` · ${Math.floor(progress.done * 100 / progress.size)}%` : ''}
          {progress?.rate != null ? ` · 约 ${formatBytes(progress.rate)}/s` : ''}</small>}
      </button>;
    })}</div> : <div className="overview-tasks"><div className="activity-empty"><span>{queue.error || (queue.value?.partial ? '队列未读全' : queue.value ? '暂无活动任务' : '等待读取任务状态')}</span></div>
      {spaces && <RecentTransfers compact spaces={spaces} recent={queue.value?.recent} />}
    </div>}
    {tasks.length > 0 && queue.value?.partial && <small className="muted">部分队列未读取</small>}
  </Card>;
}

function SpaceTable({ spaces, open, title, emptyText, conflicts, showConflict, web, openBrowser }: { web: boolean; openBrowser: (id: string) => void; spaces: Space[] | null; open: GoToSpace; title: string;
  emptyText: string; conflicts?: Conflicts; showConflict: (notice: ConflictNotice) => void;
}) {
  const bytes = spaces?.every(space => space.localBytes != null)
    ? spaces.reduce((sum, space) => sum + (space.localBytes ?? 0), 0) : undefined;
  return <Card title={title} action={<button className="text-btn" onClick={() => open()}>查看全部<Icon name="next" /></button>}>
    <div className="overview-table-scroll"><table className="overview-table"><thead><tr><th>空间</th><th>本地路径</th><th>设备</th><th>状态</th></tr></thead>
      <tbody>{spaces?.length ? spaces.map(space => {
        const items = conflicts?.items.filter(item => item.space === space.id) ?? [];
        return <tr key={space.id}>
        <td><button className="table-link" title={space.path} onClick={() => open(space.id)}>{space.label || space.id}</button></td>
        <td><SpacePath space={space} web={web} openBrowser={openBrowser} /></td>
        <td className="mono muted">{space.peers == null ? '—' : `${space.peers.length + 1} 台`}</td>
        <td><Badge status={spaceStatus(space)} />{items.length ? <button type="button" className="text-btn" onClick={() => showConflict(items[0])}>{items.length} 项近期冲突</button> : null}</td>
      </tr>;
      }) : <tr><td colSpan={4} className="table-empty">{emptyText}</td></tr>}</tbody>
    </table></div>
    {bytes != null ? <small className="table-foot">本机索引 <span className="mono">{formatBytes(bytes)}</span></small> : null}
  </Card>;
}

function PendingNotices({ snapshot, pairing, open, showPairing, conflicts, showConflict, conflictError }: {
  snapshot: Snapshot | null; pairing: ReturnType<typeof usePairing>; open: GoToSpace; showPairing: () => void; conflicts?: Conflicts;
  showConflict: (notice: ConflictNotice) => void; conflictError?: string;
}) {
  const [visible, setVisible] = useState(false);
  const id = useId();
  const container = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const ready = snapshot?.engineState === 'ready';
  const invites = ready ? snapshot.invitations ?? [] : [];
  const devices = new Map(snapshot?.devices?.map(device => [device.id, device.name]));
  const requests = ready ? pairing.requests ?? [] : [];
  const items = conflicts?.items ?? [];
  const openPeer = usePeerActions();
  const peerRequests = ready && openPeer ? snapshot.peerRequests ?? 0 : 0;
  const count = invites.length + requests.length + items.length + peerRequests;

  useEffect(() => {
    if (!visible) return;
    function dismiss(event: PointerEvent) {
      if (event.target instanceof Node && !container.current?.contains(event.target)) setVisible(false);
    }
    document.addEventListener('pointerdown', dismiss);
    return () => document.removeEventListener('pointerdown', dismiss);
  }, [visible]);

  return <div ref={container} className="overview-notices" onBlur={event => {
    if (!event.currentTarget.contains(event.relatedTarget)) setVisible(false);
  }} onKeyDown={event => {
    if (event.key === 'Escape' && visible) { event.stopPropagation(); setVisible(false); trigger.current?.focus(); }
  }}>
    <button ref={trigger} type="button" className="icon-btn overview-bell" aria-haspopup="dialog" aria-controls={visible ? id : undefined}
      aria-expanded={visible} aria-label={count ? `待处理通知，${count} 项` : '待处理通知'}
      title="待处理通知" onClick={() => setVisible(current => !current)}><Icon name="bell" />
      {count ? <span className="mono" aria-hidden="true">{count}</span> : null}
    </button>
    {visible && <section id={id} className="card overview-notice-panel" role="dialog" aria-label="待处理通知">
      <div className="overview-notice-heading"><strong>待处理通知</strong>
        <button className="text-btn" type="button" onClick={() => { setVisible(false); trigger.current?.focus(); }}>关闭</button></div>
      {count ? <ul className="overview-notice-list">
        {peerRequests > 0 && openPeer && <li>
          <span className="notice-icon tone-warning"><Icon name="mail" /></span>
          <div><strong>设备请求 · {peerRequests}</strong><small>定向邀请与主动测速</small></div>
          <button className="btn" type="button" onClick={() => { setVisible(false); openPeer({ kind: 'list' }); }}>查看请求</button>
        </li>}
        {invites.map(invite => <li key={JSON.stringify([invite.folderId, invite.deviceId])}>
          <span className="notice-icon tone-warning"><Icon name="mail" /></span>
          <div><strong>「{invite.label || invite.folderId}」的空间分享</strong><small>{devices.get(invite.deviceId) || invite.deviceId.split('-')[0]} 发来邀请
            {invite.receivedAt ? <> · <time dateTime={invite.receivedAt}>{displayTime(invite.receivedAt)}</time></> : null}</small></div>
          <button className="btn" type="button" onClick={() => { setVisible(false); open(undefined, true); }}>查看分享</button>
        </li>)}
        {requests.map(device => <li key={device.id}>
          <span className="notice-icon tone-neutral"><Icon name="monitor" /></span>
          <div><strong>设备配对请求</strong><small>{device.name || device.id.split('-')[0]}
            {device.receivedAt ? <> · <time dateTime={device.receivedAt}>{displayTime(device.receivedAt)}</time></> : null}</small></div>
          <button className="btn" type="button" onClick={() => { setVisible(false); showPairing(); }}>查看配对</button>
        </li>)}
        {items.map(conflict => <li key={conflict.id}>
          <span className="notice-icon tone-warning"><Icon name="file" /></span>
          <div><strong>{conflict.path}</strong><small>{snapshot?.spaces.find(space => space.id === conflict.space)?.label ?? conflict.space}
            {' · '}<time dateTime={new Date(conflict.at).toISOString()}>{displayTime(new Date(conflict.at).toISOString())}</time></small></div>
          <button className="btn" type="button" onClick={() => { setVisible(false); showConflict(conflict); }}>查看冲突</button>
        </li>)}
      </ul> : <p className="overview-notice-empty">{!ready || !snapshot.invitations || (pairing.seconds > 0 && !pairing.requests) ? '通知状态待读取' : '暂无待处理通知'}</p>}
      {conflicts?.partial || conflictError ? <small className="muted overview-notice-empty">{conflictError ? '近期冲突读取失败' : '部分近期冲突状态暂不可读'}</small> : null}
    </section>}
  </div>;
}

export function Overview({ openBrowser, conflictNotices, search, ws, open, samples, createSpace, showPairing, showQueue, showActivity, showConflict, showNetwork, guide }: {
  openBrowser: (id: string) => void;
  conflictNotices: ReturnType<typeof useConflicts>;
  search: () => void; ws: Workspace; open: GoToSpace; samples: ReturnType<typeof useTrafficHistory>; createSpace: () => void;
  showPairing: () => void; showQueue: (space?: string) => void; showActivity: () => void;
  showConflict: (notice: ConflictNotice) => void;
  showNetwork: () => void;
  guide?: ReactNode;
}) {
  const { scanning, scanFailures, scanAll, disabled: scanDisabled } = useScanAll(ws);
  const { snapshot, pending } = ws;
  const ready = snapshot?.engineState === 'ready';
  const spaces = ready ? snapshot.spaces : null;
  const paused = Boolean(snapshot?.transferPaused);
  const peers = ready && ws.currentObservation && !ws.readError ? snapshot.devices : undefined;
  const offline = snapshot?.networkState === 'offline';
  const connected = peers?.filter(device => device.connected && !device.paused).length;
  const pauseLabel = paused ? '恢复传输' : '暂停传输';
  const status = engineStatus(snapshot, ws.readError, ws.connected);
  const issues = spaces?.filter(space => spaceStatus(space).tone === 'issue') ?? [];
  const emptyText = spaces ? (ws.web ? '尚无同步空间 · 点击「新建空间」' : '尚无同步空间 · 点击「新建空间」选择本地目录') : !ws.connected
    ? '打开 SyncCat 桌面应用即可读取本机空间' : ws.problem ? '无法读取同步空间' : '等待读取同步空间';
  const pairing = usePairing(snapshot);
  const invites = ready ? snapshot.invitations ?? [] : [];
  const requests = ready ? pairing.requests ?? [] : [];
  const conflicts = conflictNotices.value?.items ?? [];

  function renderCard({ id, title }: typeof overviewLayout[number]['cards'][number]) {
    switch (id) {
      case 'engine':
        return <Metric title={title} badge={<Badge status={ws.health} />} detail={`本次引擎运行 ${ready ? engineUptime(snapshot) : '—'}`}>
          <span className={`indicator tone-${ws.health.tone}`} />{ready && !ws.readError ? `引擎${status.label}` : status.label}</Metric>;
      case 'spaceCount':
        return <Metric title={title} detail={spaces ? <>{spaces.filter(space => space.paused).length} 已暂停 · {issues.length} 异常</> : '等待读取空间配置'}>
          {spaces ? `${spaces.length} 个` : '—'}</Metric>;
      case 'devices':
        return <Metric title={title} detail={peers && snapshot?.onlineDeviceCount != null
          ? offline ? '本机网络已断开' : `本机与 ${connected} 台同步已连接的对端` : '等待读取同步连接'}>
          <span className="mono">{peers && connected != null && snapshot?.onlineDeviceCount != null
            ? `${offline ? 0 : connected + 1} / ${peers.length + 1}` : '—'}</span></Metric>;
      case 'topology':
        return <Topology title={title} ws={ws} samples={samples} openNetwork={showNetwork} />;
      case 'tasks':
        return <Tasks title={title} spaces={spaces} ws={ws} showQueue={showQueue} />;
      case 'spaces':
        return <SpaceTable web={ws.web} openBrowser={openBrowser} title={title} spaces={spaces} open={open} emptyText={emptyText} conflicts={conflictNotices.value} showConflict={showConflict} />;
      case 'application':
        return <EngineActivity title={title} snapshot={snapshot} samples={samples} />;
    }
  }
  return <div className="overview">
    <header className="page-header"><div className="page-title-wrap"><h1>总概览</h1><Tip text="查看本机引擎、空间任务和最近一次读取的状态。" /></div>
      <div className="page-actions">
        <div className="overview-secondary">
        <button className="icon-btn" type="button" aria-label="快速检索" title="快速检索 (Ctrl+K)" onClick={search}><Icon name="search" /></button>
        <button className="text-btn" type="button" onClick={showActivity}>最近变动</button>
        <button className="btn" type="button" disabled={scanDisabled} onClick={() => void scanAll()}>
          {scanning ? '正在提交扫描' : '扫描全部'}
        </button></div>
        <div className="overview-primary">
        <button className="icon-btn" aria-label="刷新" title="刷新节点状态" disabled={!ws.connected || Boolean(pending)} onClick={() => void ws.refresh()}><Icon name="refresh" /></button>
        <button className="icon-btn" type="button" title={pauseLabel} aria-label={pauseLabel}
          disabled={!ready || Boolean(pending) || (!paused && !spaces?.some(space => !space.paused))} onClick={() => void ws.pauseSpaces(!paused)}>
          <Icon name={paused ? 'play' : 'pause'} />
        </button>
        <button className="icon-btn primary" aria-label="新建空间" title="新建空间" disabled={!ready || Boolean(pending)} onClick={createSpace}><Icon name="plus" /></button>
        <PendingNotices snapshot={snapshot} pairing={pairing} open={open} showPairing={showPairing}
          conflicts={conflictNotices.value} conflictError={conflictNotices.error} showConflict={showConflict} />
        </div>
      </div>
    </header>
    {guide && <div className="overview-guide">{guide}</div>}
    {scanFailures.length ? <div className="console-actions" role="status">扫描请求未提交
      {scanFailures.map(space => <button type="button" className="text-btn" key={space.id} onClick={() => open(space.id)}>{space.label || space.id}</button>)}
    </div> : null}
    {issues.length + invites.length + requests.length + conflicts.length > 0 && <div className="overview-attention" role="group" aria-label="待处理事项">
      <strong>待处理</strong>
      {issues.length > 0 && <IssueLink issues={issues} open={open} />}
      {invites.length > 0 && <button type="button" className="text-btn" onClick={() => open(undefined, true)}>{invites.length} 个空间分享<Icon name="next" /></button>}
      {requests.length > 0 && <button type="button" className="text-btn" onClick={showPairing}>{requests.length} 个配对请求<Icon name="next" /></button>}
      {conflicts.length > 0 && <button type="button" className="text-btn" onClick={() => showConflict(conflicts[0])}>{conflicts.length} 项近期冲突<Icon name="next" /></button>}
    </div>}
    {overviewLayout.map(row => <div key={row.row} className={`overview-row row-${row.row}`}>{row.cards.map(card => <div key={card.id} className="slot">{renderCard(card)}</div>)}</div>)}
  </div>;
}
