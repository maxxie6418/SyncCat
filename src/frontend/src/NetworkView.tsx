import { useCallback, useState } from 'react';
import type { ReactNode } from 'react';
import { linkTrafficRate, RateChart, SpeedReadings, trafficRates } from './EngineActivity';
import type { useTrafficHistory } from './EngineActivity';
import { deviceStatus, displayTime, engineStatus, engineUptime, exitObservationLabels, formatBytes, isCurrentExitObservation, nativePathLabel } from './model';
import type { ExitObservation, ObservationRecord } from './model';
import { ObservationHistory, observedPathLabel } from './ObservationHistory';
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

function NetworkTable({ columns, empty, rows }: {
  columns: string[]; empty: string; rows?: { id: string; cells: ReactNode[] }[];
}) {
  return <div className="network-table-scroll"><table className="network-table">
    <thead><tr>{columns.map(label => <th key={label} scope="col">{label}</th>)}</tr></thead>
    <tbody>{rows?.length ? rows.map(row => <tr key={row.id}>{row.cells.map((cell, index) => <td key={columns[index]}>{cell}</td>)}</tr>)
      : <tr><td className="network-empty" colSpan={columns.length}>{empty}</td></tr>}</tbody>
  </table></div>;
}

function RecentFiles({ ws }: { ws: Workspace }) {
  const snapshot = ws.snapshot;
  const queue = useFileQueue(ws.web, ws.connected && snapshot?.engineState === 'ready');
  const [search, setSearch] = useState('');
  const [space, setSpace] = useState('');
  const [status, setStatus] = useState('');
  const names = new Map(snapshot?.spaces.map(item => [item.id, item.label || item.id]));
  const match = (path: string, folder: string, state: string) =>
    (!search.trim() || path.toLowerCase().includes(search.trim().toLowerCase())) && (!space || space === folder) && (!status || status === state);
  const rows = [
    ...(queue.value?.items ?? []).filter(item => match(item.path, item.space, item.state)).map(item => ({
      id: `${item.space}/${item.direction}/${item.device ?? ''}/${item.path}`,
      cells: [item.path, names.get(item.space) ?? item.space, item.direction === 'receive' ? '接收' : '发送',
        item.size == null ? '未知' : formatBytes(item.size),
        item.done != null && item.size ? `${Math.floor(item.done * 100 / item.size)}%` : '未知',
        item.state === 'syncing' ? '传输中' : '等待中', '—'],
    })),
    ...(queue.value?.recent ?? []).filter(item => match(item.path, item.space, 'complete')).map(item => ({
      id: `${item.space}/complete/${item.path}`,
      cells: [item.path, names.get(item.space) ?? item.space, '接收', '未知', '已应用', '本机完成', displayTime(item.at) || '—'],
    })),
  ];
  return <>
    <div className="console-actions">
      <input className="setting-select" type="search" aria-label="筛选最近传输文件" placeholder="文件名或路径"
        value={search} onChange={event => setSearch(event.target.value)} />
      <select className="setting-select" aria-label="筛选传输空间" value={space} onChange={event => setSpace(event.target.value)}>
        <option value="">全部空间</option>{Array.from(names, ([id, label]) => <option key={id} value={id}>{label}</option>)}
      </select>
      <select className="setting-select" aria-label="筛选传输状态" value={status} onChange={event => setStatus(event.target.value)}>
        <option value="">全部状态</option><option value="syncing">传输中</option><option value="sync-waiting">等待中</option><option value="complete">本机完成</option>
      </select>
      <button type="button" className="btn" onClick={queue.refresh}>刷新</button>
      {queue.value?.partial && <span className="muted" role="status">部分队列未读取</span>}
    </div>
    <NetworkTable columns={['文件', '空间', '方向', '大小', '进度', '状态', '应用时间']} rows={rows}
      empty={queue.error ?? (queue.value ? '暂无符合条件的传输' : '等待读取本机传输')} />
  </>;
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

export function NetworkView({ ws, samples, openExit, exitRecords }: {
  ws: Workspace; samples: ReturnType<typeof useTrafficHistory>; openExit: (id: string) => void;
  exitRecords: Record<string, ExitObservation | undefined>;
}) {
  const [selected, setSelected] = useState('');
  const snapshot = ws.snapshot;
  const ready = snapshot?.engineState === 'ready';
  const peers = ready ? snapshot.devices ?? [] : [];
  const peer = peers.find(item => item.id === selected);
  const local = ready && snapshot.deviceId ? { id: snapshot.deviceId, label: snapshot.deviceName || '本机节点' } : null;
  const current = peer?.id ?? (selected && selected === local?.id ? selected : '');
  const scope = [{ id: '', label: '本机链路' }, ...(local ? [local] : []), ...peers.map(item => ({ id: item.id, label: peerName(item) }))];
  const scopedPeers = peer ? [peer] : peers;
  const connected = scopedPeers.filter(item => item.connected);
  const commands = ws.web ? webNetwork : desktop;
  const peerId = peer?.id;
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
  const recentPaths = observation?.at && snapshot && !observation.gap && Date.parse(snapshot.observedAt) - observation.at < 15_000
    ? observation.paths : [];
  const paths = connected.flatMap(item => {
    const observed = recentPaths.filter(link => link.deviceId === item.id);
    if (observed.length) return observed.map(link => link.channel === 'tailnet' ? `tailnet-${link.path || 'unknown'}` : link.path || 'unknown');
    return (item.paths?.length ? item.paths : [item.path]).map(path => path === 'tailnet' ? 'tailnet-unknown' : path || 'unknown');
  });
  const rates = trafficRates(snapshot, samples, peer?.id, 60_000);
  const nodes = scopedPeers.map(item => ({
    id: item.id,
    cells: [<button className="text-btn" type="button" onClick={() => setSelected(item.id)}>{peerName(item)}</button>,
      <Badge status={deviceStatus(item)} />, '未知', item.id === peerId ? (tailnetAddress.value ?? '未知') : '未知',
      displayTime(item.lastConnectedAt) || '未知',
      item.connected ? nativePathLabel(item.path) : '未知'],
  }));
  if (local && !peer) nodes.unshift({
    id: local.id,
    cells: [<button className="text-btn" type="button" onClick={() => setSelected(local.id)}>{local.label} · 本机</button>,
      <Badge status={engineStatus(snapshot, ws.readError, ws.connected)} />, ws.web ? 'Docker 服务节点' : '桌面节点', tailnetAddress.value ?? '未知',
      engineUptime(snapshot), '—'],
  });

  return <div className="network-view">
    <header className="page-header">
      <div className="page-title-wrap"><h1>网络状态</h1><Tip text="数据来自本机同步引擎。实际路径和本机出口分别观测。" /></div>
      <div className="segmented network-scopes" role="group" aria-label="网络观测范围">
        {scope.map(item => <button key={item.id} type="button" aria-pressed={current === item.id} onClick={() => setSelected(item.id)}>{item.label}</button>)}
      </div>
    </header>
    <div className="network-workspace">
      <Topology ws={ws} samples={samples} title="设备拓扑" selected={current} onSelect={setSelected} />
      <div className="network-metrics">
        <Card title="传输速率" action={<small>近 60 秒</small>}>
          <SpeedReadings rates={rates} />
          <RateChart rates={rates} windowMs={60_000} />
          <div className="network-time-axis"><span>60 秒前</span><span>30 秒前</span><span>现在</span></div>
        </Card>
        <Card title="路径分布" action={<small className="mono">{ready && snapshot.devices ? `已观测 ${paths.length} 条` : '待读取'}</small>}>
          <ul className="network-paths">
            {pathGroups.map(group => {
              const count = paths.filter(path => group.paths.some(item => item === path)).length;
              const percent = paths.length ? Math.round(100 * count / paths.length) : null;
              return <li key={group.label} className={`tone-${group.tone}`}><span>{group.label}</span>
                <span className="meter-track" aria-hidden="true"><i style={{ width: (percent ?? 0) + '%' }} /></span>
                <span className="mono">{ready && snapshot.devices ? count + ' 条' : '—'}</span>
                <strong className="mono">{percent == null ? '—' : percent + '%'}</strong></li>;
            })}
          </ul>
        </Card>
      </div>
    </div>
    <section className="card network-records" aria-label="网络观测记录">
      <Tabs label="观测记录类型" items={[
        { id: 'transfers', label: '最近传输', content: <RecentFiles ws={ws} /> },
        { id: 'events', label: '观测历史', content: <>
          <p className="muted observation-empty">常规观测按 7 天、32 MiB 双重上限留存。</p>
          {observation?.writeGap || observation?.gap ? <p className="muted observation-empty" role="status">本机采集存在缺口，部分时段缺少记录。</p> : null}
          <ObservationHistory mode="regular" available={ws.connected} commands={ws.commands} deviceId={peer?.id} />
        </> },
        { id: 'nodes', label: '节点状态', content: <NetworkTable columns={['节点', '状态', '角色', 'Tailnet IP', '本机运行时长／对端最近连接', '实际路径']} rows={nodes} empty="暂无节点数据" /> },
        { id: 'links', label: '链路明细', content: <NetworkTable columns={['对端设备', '所选通道', '实际链路', '接收', '发送', 'RTT', '本机出口', '采样时间']} empty="暂无已连接链路"
          rows={connected.flatMap(item => {
            const paths = recentPaths.filter(link => link.deviceId === item.id);
            const links = item.connections?.length ? item.connections : [undefined];
            return links.map((link, index) => {
              const observationPaths = paths.filter(path => link?.path === 'tailnet' ? path.channel === 'tailnet' : path.path === link?.path);
              const labels = observationPaths.length ? observationPaths.map(path => observedPathLabel(path.channel, path.path))
                : [nativePathLabel(link?.path ?? item.path)];
              const rate = link && linkTrafficRate(snapshot, samples, item.id, link);
              const at = observationPaths.length && observation?.at ? new Date(observation.at).toISOString() : snapshot?.observedAt;
              const record = exitRecords[item.id];
              const exit = index === 0 && isCurrentExitObservation(record, item, observation) ? exitObservationLabels[record.exit] : '出口未知';
              return { id: `${item.id}/${index}`, cells: [peerName(item), item.selectedRoute === 'tailnet' ? 'Tailnet' : item.selectedRoute === 'native' ? '原生' : '未知',
                [...new Set(labels)].join(' / '), rate ? formatBytes(rate.incoming) + '/s' : '未知',
                rate ? formatBytes(rate.outgoing) + '/s' : '未知', '未知',
                index > 0 || !ws.desktopConnected ? exit : <button className="text-btn" type="button" onClick={() => openExit(item.id)}>
                  {exit} · 核对
                </button>,
                <time className="mono" dateTime={at}>{displayTime(at) || '未知'}</time>] };
            });
          })} /> },
        { id: 'compare', label: '通道对比', content: <ReadingsComparison key={peer?.id} ws={ws} deviceId={peer?.id} /> },
      ]} />
    </section>
  </div>;
}
