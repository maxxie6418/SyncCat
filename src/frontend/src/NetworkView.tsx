import { useNodeRole } from './NodeRole';
import { Fragment, useCallback, useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { RateChart, SpeedReadings, trafficRates } from './EngineActivity';
import type { useTrafficHistory } from './EngineActivity';
import { deviceEvidence, displayTime, elapsedTime, engineStatus, engineUptime, exitLabel, formatBytes, isCurrentExitObservation, queueStates, scopedTransfers } from './model';
import type { ExitCheck, ObservationRecord } from './model';
import { ObservationHistory, observationReason } from './ObservationHistory';
import { peerName, Topology } from './Topology';
import { Badge, Card, Tabs, Tip } from './ui';
import { desktop } from './runtime';
import { useFileQueue } from './web/ActivityPage';
import { useResourceQuery } from './web/consoleState';
import { webNetwork } from './web/requests';
import type { Workspace } from './useWorkspace';
import './network.css';

const pathGroups = [
  { label: '原生 TCP/QUIC', paths: ['tcp', 'quic'], tone: 'good' },
  { label: 'Tailnet 直连', paths: ['tailnet-direct'], tone: 'active' },
  { label: 'Tailnet 中继', paths: ['tailnet-derp', 'tailnet-peer-relay'], tone: 'warning' },
  { label: 'Syncthing 中继', paths: ['relay'], tone: 'warning' },
  { label: '未知路径', paths: ['unknown', 'tailnet-unknown'], tone: 'neutral' },
] as const;

function NetworkTable({ columns, empty, rows, visible = columns.length }: {
  columns: string[]; empty: string; visible?: number; rows?: { id: string; cells: ReactNode[] }[];
}) {
  const [expanded, setExpanded] = useState('');
  const details = columns.length > visible;
  const span = visible + Number(details);
  return <div className="network-table-scroll"><table className="network-table">
    <thead><tr>{columns.slice(0, visible).map(label => <th key={label} scope="col">{label}</th>)}{details && <th scope="col">详情</th>}</tr></thead>
    <tbody>{rows?.length ? rows.map(row => <Fragment key={row.id}>
      <tr>{row.cells.slice(0, visible).map((cell, index) => <td key={columns[index]} data-label={columns[index]}>{cell}</td>)}
        {details && <td className="network-toggle"><button className="text-btn" type="button" aria-expanded={expanded === row.id}
          onClick={() => setExpanded(expanded === row.id ? '' : row.id)}>{expanded === row.id ? '收起' : '展开'}</button></td>}
      </tr>
      {details && expanded === row.id && <tr><td colSpan={span}><dl className="network-details">
        {columns.slice(visible).map((label, index) => <div key={label}><dt>{label}</dt><dd>{row.cells[visible + index]}</dd></div>)}
      </dl></td></tr>}
    </Fragment>) : <tr><td className="network-empty" colSpan={span}>{empty}</td></tr>}</tbody>
  </table></div>;
}

function useRecentFiles(ws: Workspace, enabled: boolean, deviceId?: string) {
  const snapshot = ws.snapshot;
  const queue = useFileQueue(ws, enabled && ws.connected && snapshot?.engineState === 'ready');
  const [search, setSearch] = useState('');
  const [space, setSpace] = useState('');
  const [status, setStatus] = useState('');
  const names = new Map(snapshot?.spaces.map(item => [item.id, item.label || item.id]));
  const devices = new Map(snapshot?.devices?.map(item => [item.id, peerName(item)]));
  const scope = scopedTransfers(queue.value?.items ?? [], queue.value?.recent ?? [], deviceId);
  const match = (path: string, folder: string, state: string) =>
    (!search.trim() || path.toLowerCase().includes(search.trim().toLowerCase())) && (!space || space === folder) && (!status || status === state);
  const rows = [
    ...scope.items.filter(item => match(item.path, item.space, item.state)).map(item => ({
      id: `${item.space}/${item.direction}/${item.device ?? ''}/${item.path}`,
      cells: [item.path, names.get(item.space) ?? item.space, item.device ? devices.get(item.device) ?? item.device : '本机范围',
        item.direction === 'receive' ? '接收' : '发送',
        item.size == null ? '未知' : formatBytes(item.size),
        item.done != null && item.size ? `${Math.floor(item.done * 100 / item.size)}%` : '未知',
        item.state === 'source-waiting' ? <Badge status={queueStates[item.state]} /> : queueStates[item.state].label, '—'],
    })),
    ...scope.recent.filter(item => match(item.path, item.space, 'complete')).map(item => ({
      id: `${item.space}/complete/${item.path}`,
      cells: [item.path, names.get(item.space) ?? item.space, '本机范围', '接收', '未知', '已应用', '本机完成', displayTime(item.at) || '—'],
    })),
  ];
  const actions = <div className="network-filters">
    {queue.value && <span className="muted">{rows.length} 条</span>}
    <input className="setting-select" type="search" aria-label="筛选最近传输文件" placeholder="文件名或路径"
      value={search} onChange={event => setSearch(event.target.value)} />
    <select className="setting-select" aria-label="筛选传输空间" value={space} onChange={event => setSpace(event.target.value)}>
      <option value="">全部空间</option>{Array.from(names, ([id, label]) => <option key={id} value={id}>{label}</option>)}
    </select>
    <select className="setting-select" aria-label="筛选传输状态" value={status} onChange={event => setStatus(event.target.value)}>
      <option value="">全部状态</option>
      {Object.entries(queueStates).map(([id, state]) => <option key={id} value={id}>{state.label}</option>)}
      <option value="complete">本机完成</option>
    </select>
    <button type="button" className="btn" onClick={queue.refresh}>刷新</button>
  </div>;
  const content = <>
    {queue.value?.partial && <span className="muted" role="status">部分队列未读取</span>}
    <small className="muted">{deviceId && scope.localCount > 0 ? '已隐藏无法归属具体设备的本机记录。' : ''}这里只列出本机已应用的文件，可在活动日志查看同步情况。</small>
    <NetworkTable columns={['文件', '空间', '对端或范围', '方向', '大小', '进度', '状态', '应用时间']} rows={rows}
      empty={queue.error ?? (queue.value ? '暂无符合条件的传输' : '等待读取本机传输')} />
  </>;
  return { actions, content };
}

function ReadingsComparison({ ws, deviceId }: { ws: Workspace; deviceId?: string }) {
  const [records, setRecords] = useState<ObservationRecord[]>();
  const [error, setError] = useState(false);
  const [busy, setBusy] = useState(false);
  async function query() {
    setBusy(true);
    setError(false);
    try {
      const to = Date.now();
      const result = await ws.commands.observationQuery({ mode: 'regular', deviceId, from: to - 86400000, to });
      setRecords(result.records);
    } catch { setError(true); }
    finally { setBusy(false); }
  }
  const groups = ['native', 'tailnet', 'unknown'].flatMap(id => {
    const samples = records?.filter(row => row.kind === 'traffic' && row.channel === id && (row.intervalMs ?? 0) > 0) ?? [];
    if (!samples.length) return [];
    const duration = samples.reduce((sum, row) => sum + (row.intervalMs ?? 0), 0) / 1000;
    const bytes = (row: ObservationRecord) => (row.inBytes ?? 0) + (row.outBytes ?? 0);
    const total = samples.reduce((sum, row) => sum + bytes(row), 0);
    const peak = Math.max(...samples.map(row => bytes(row) * 1000 / (row.intervalMs ?? 1)));
    const direct = samples.filter(row => row.path === 'tcp' || row.path === 'quic' || row.path === 'direct').length;
    return [{ id, cells: [id === 'native' ? '原生' : id === 'tailnet' ? 'Tailnet' : '归属未知', formatBytes(total / duration) + '/s',
      formatBytes(peak) + '/s', id === 'unknown' ? '—' : Math.round(100 * direct / samples.length) + '%', samples.length] }];
  });
  return <>
    <div className="network-compare"><span className="muted">最近 24 小时内最近一页留存的分钟样本</span>
      <button className="btn" type="button" disabled={!ws.connected || busy} onClick={() => void query()}>{busy ? '读取中…' : '读取通道样本'}</button></div>
    <NetworkTable columns={['通道', '平均速率', '分钟峰值', '直连样本占比', '样本数']}
      empty={error ? '无法读取通道观测' : records ? '当前范围暂无传输样本' : '读取当前范围的实际观测'} rows={groups} />
  </>;
}

export function NetworkView({ ws, samples, openExit, exitRecords, initialTopology }: {
  ws: Workspace; samples: ReturnType<typeof useTrafficHistory>; openExit: (id: string) => void;
  exitRecords: Record<string, ExitCheck | undefined>; initialTopology?: boolean;
}) {
  const { label: roleLabel } = useNodeRole(ws.web, ws.web || ws.desktopConnected);
  const [selected, setSelected] = useState('');
  const graph = useRef<HTMLDivElement>(null);
  const [record, setRecord] = useState('transfers');
  const [compact] = useState(() => window.matchMedia('(max-width: 780px)'));
  const [expanded, setExpanded] = useState(() => initialTopology || !compact.matches);
  useEffect(() => {
    const resize = () => setExpanded(!compact.matches);
    compact.addEventListener('change', resize);
    return () => compact.removeEventListener('change', resize);
  }, [compact]);
  useEffect(() => {
    if (initialTopology) {
      graph.current?.querySelector<HTMLButtonElement>('.text-btn')?.focus({ preventScroll: true });
      graph.current?.scrollIntoView({ block: 'start' });
    }
  }, [initialTopology]);
  const snapshot = ws.snapshot;
  const ready = snapshot?.engineState === 'ready';
  const peers = ready ? snapshot.devices ?? [] : [];
  const peer = peers.find(item => item.id === selected);
  const local = ready && snapshot.deviceId ? { id: snapshot.deviceId, label: snapshot.deviceName || '本机节点' } : null;
  const current = peer?.id ?? (selected && selected === local?.id ? selected : '');
  const scope = [{ id: '', label: '本机链路' }, ...(local ? [local] : []), ...peers.map(item => ({ id: item.id, label: peerName(item) }))];
  const scopedPeers = peer ? [peer] : peers;
  const commands = ws.web ? webNetwork : desktop;
  const peerId = peer?.id;
  const recent = useRecentFiles(ws, record === 'transfers', peerId);
  const readTailnetAddress = useCallback(async () => {
    if (peerId) {
      const connection = await commands.deviceNetwork({ action: 'device_network', deviceId: peerId });
      return connection.authorized && connection.bound ? connection.peers.find(node => node.id === connection.node)?.address : undefined;
    }
    const status = await commands.tailnetStatus();
    return status.state === 'connected' ? status.address : undefined;
  }, [commands, peerId]);
  const tailnetAddress = useResourceQuery(ready && (ws.web || ws.desktopConnected) ? readTailnetAddress : null, 10000);
  const observation = snapshot?.observation;
  const activeLinks = (ws.currentObservation ? scopedPeers : []).map(item => ({ item, ...deviceEvidence(item, snapshot, samples) }));
  const paths = activeLinks.flatMap(({ links }) => links.map(({ path, transport }) =>
    path === 'tailnet' ? `tailnet-${transport ?? 'unknown'}` : path || 'unknown'));
  const rates = trafficRates(ws.currentObservation ? snapshot : null, samples, peer?.id, 60_000);
  const nodes = activeLinks.map(({ item, sync, presence, route, paths, activity, pathAt, trafficAt, speed }) => ({
    id: item.id,
    cells: [<button className="text-btn" type="button" title="查看此设备的链路明细"
        onClick={() => { setSelected(item.id); setRecord('links'); }}>{peerName(item)}</button>,
      <Badge status={sync} />, item.path === 'relay' && item.address ? <span title={item.address}>{paths} · {item.address}</span> : paths, route, activity,
      <span className="mono">{speed ? `↓ ${formatBytes(speed.incoming)}/s · ↑ ${formatBytes(speed.outgoing)}/s` : '未知'}</span>,
      presence?.label ?? (item.tailnetBound === false ? '未绑定' : '未知'), displayTime(pathAt) || '未知', displayTime(trafficAt) || '未知',
      '未知', item.id === peerId ? (tailnetAddress.value ?? '未知') : '未知',
      item.lastConnectedAt ? new Date(item.lastConnectedAt).toLocaleString('zh-CN') : '未知',
    ],
  }));
  if (local && !peer && ws.currentObservation) nodes.unshift({
    id: local.id,
    cells: [<button className="text-btn" type="button" onClick={() => setSelected(local.id)}>{local.label} · 本机</button>,
      <Badge status={engineStatus(snapshot, ws.readError, ws.connected)} />, '—', '—', '—', '—', '—', '—', '—',
      roleLabel, tailnetAddress.value ?? '未知', engineUptime(snapshot)],
  });

  return <div className="network-view">
    <header className="page-header">
      <div className="page-title-wrap"><h1>网络状态</h1><Tip text="数据来自本机同步引擎。实际路径和本机出口分别观测。" /></div>
      {scope.length <= 7 && <div className="segmented network-scopes" role="group" aria-label="网络观测范围">
        {scope.map(item => <button key={item.id} type="button" title={item.label} aria-pressed={current === item.id} onClick={() => setSelected(item.id)}>{item.label}</button>)}
      </div>}
      <select className="setting-select network-scope-select" aria-label="网络观测范围" value={current} onChange={event => setSelected(event.target.value)}>
        {scope.map(item => <option key={item.id} value={item.id}>{item.label}</option>)}
      </select>
    </header>
    <div className={expanded ? "network-workspace" : "network-workspace is-collapsed"}>
      <div ref={graph} className="network-graph">
        <Topology ws={ws} samples={samples} title="设备拓扑" selected={current} onSelect={setSelected}
          expanded={expanded} onToggle={() => setExpanded(!expanded)}>
          {current && <div className="network-node-facts">
            <strong>{peer ? peerName(peer) : local?.label}</strong>
            <span>{peer ? '对端设备' : roleLabel}</span>
            <span>Tailnet IP <b className="mono">{tailnetAddress.value || '未知'}</b></span>
            {peer ? peer.lastConnectedAt && <span>最近连接 {displayTime(peer.lastConnectedAt)}</span>
              : <span>引擎运行时长 {engineUptime(snapshot)}</span>}
          </div>}
        </Topology>
      </div>
      <div className="network-metrics">
        <Card title="传输速率" action={<small>近 60 秒</small>}>
          <SpeedReadings rates={rates} />
          <RateChart rates={rates} windowMs={60_000} />
          <div className="network-time-axis"><span>60 秒前</span><span>30 秒前</span><span>现在</span></div>
        </Card>
        <Card title="路径分布" tip="按当前连接计数。Tailnet 外层采样缺失、过期或无法对应当前连接时计入未知路径。" action={<small className="mono">{ready && ws.currentObservation && snapshot.devices ? `已观测 ${paths.length} 条` : '待读取'}</small>}>
          <ul className="network-paths">
            {pathGroups.map(group => {
              const count = paths.filter(path => group.paths.some(item => item === path)).length;
              const percent = paths.length ? Math.round(100 * count / paths.length) : null;
              return <li key={group.label} className={`tone-${group.tone}`}><span>{group.label}</span>
                <span className="meter-track" aria-hidden="true"><i style={{ width: (percent ?? 0) + '%' }} /></span>
                <span className="mono">{ready && ws.currentObservation && snapshot.devices ? count + ' 条' : '—'}</span>
                <strong className="mono">{percent == null ? '—' : percent + '%'}</strong></li>;
            })}
          </ul>
        </Card>
      </div>
    </div>
    <section className="card network-records" aria-label="网络观测记录">
      <Tabs label="观测记录类型" selection={{ id: record, change: setRecord }} items={[
        { id: 'transfers', label: '最近传输', ...recent },
        { id: 'events', label: '观测历史', content: <>
          <p className="muted observation-empty">常规观测按 7 天、32 MiB 双重上限留存。</p>
          {observation?.gap && <p className="muted observation-empty" role="status">采样中断 · {observationReason(observation.gap)}</p>}
          {observation?.writeGap && <p className="muted observation-empty" role="status">记录写入中断，部分时段缺少记录。</p>}
          <ObservationHistory mode="regular" available={ws.connected} commands={ws.commands} deviceId={peer?.id} />
        </> },
        { id: 'nodes', label: '节点状态', content: <NetworkTable visible={7} columns={['节点', '同步状态', '实际路径', '所选通道', '活跃路径', '收发速率', 'Tailnet 状态', '路径采样', '流量采样', '角色', 'Tailnet IP', '本机运行时长／对端最近连接']} rows={nodes} empty={ws.currentObservation ? '暂无节点数据' : '等待最新节点观测'} /> },
        { id: 'links', label: '链路明细', content: <NetworkTable visible={7} columns={['对端设备', '所选通道', '实际链路', '流量状态', '接收', '发送', '本机出口', '连接时长', 'RTT', '路径采样', '流量采样']} empty={!ws.currentObservation ? '等待最新链路观测' : peer?.paused ? '设备已暂停 · 暂无已连接链路' : peer?.connected === false ? '同步未连接 · 暂无已连接链路' : '暂无已连接链路'}
          rows={activeLinks.flatMap(({ item, route, links, trafficAt }) => {
            return links.map(({ link, label, active, rate, at }, index) => {
              const record = exitRecords[item.id];
              const check = index === 0 && isCurrentExitObservation(record, item, observation) ? record : undefined;
              const exit = check ? exitLabel(check) : '出口未知';
              return { id: `${item.id}/${index}`, cells: [peerName(item), route, label, active ? '活跃' : rate ? '无流量' : '未知',
                rate ? formatBytes(rate.incoming) + '/s' : '未知', rate ? formatBytes(rate.outgoing) + '/s' : '未知',
                index > 0 || !ws.desktopConnected ? exit : <button className="text-btn" type="button" onClick={() => openExit(item.id)}>
                  {exit}{check && <time className="mono" dateTime={check.observedAt}> · {displayTime(check.observedAt)}</time>} · 核对
                </button>,
                elapsedTime(link?.startedAt, snapshot?.observedAt), '未知', <time className="mono" dateTime={at}>{displayTime(at) || '未知'}</time>,
                rate ? displayTime(trafficAt) : '未知'] };
            });
          })} /> },
        { id: 'compare', label: '通道对比', content: <ReadingsComparison key={peer?.id} ws={ws} deviceId={peer?.id} /> },
      ]} />
    </section>
  </div>;
}
