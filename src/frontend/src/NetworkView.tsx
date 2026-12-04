import { useState } from 'react';
import type { ReactNode } from 'react';
import { RateChart, SpeedReadings, trafficRates } from './EngineActivity';
import type { useTrafficHistory } from './EngineActivity';
import { deviceStatus, displayTime, engineStatus, formatBytes, nativePathLabel } from './model';
import type { ObservationRecord } from './model';
import { ObservationHistory, observedPathLabel } from './ObservationHistory';
import { peerName, Topology } from './Topology';
import { Badge, Card, DisabledAction, Tabs, Tip } from './ui';
import type { Workspace } from './useWorkspace';
import './network.css';

const pathGroups = [
  { label: '原生 TCP/QUIC', paths: ['tcp', 'quic'], tone: 'good' },
  { label: 'Tailnet', paths: ['tailnet'], tone: 'active' },
  { label: 'Syncthing 中继', paths: ['relay'], tone: 'warning' },
  { label: '未知路径', paths: [undefined], tone: 'neutral' },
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
      <button className="btn" type="button" disabled={busy} onClick={() => void query()}>{busy ? '读取中…' : '读取通道样本'}</button></div>
    <NetworkTable columns={['通道', '平均速率', '分钟峰值', '直连样本占比', '样本数']}
      empty={error ? '无法读取通道观测' : records ? '当前范围暂无传输样本' : '读取当前范围的实际观测'} rows={groups} />
  </>;
}

export function NetworkView({ ws, samples, openExit }: {
  ws: Workspace; samples: ReturnType<typeof useTrafficHistory>; openExit: (id: string) => void;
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
  const observation = snapshot?.observation;
  const recentPaths = observation?.at && snapshot && !observation.gap && Date.parse(snapshot.observedAt) - observation.at < 15_000
    ? observation.paths : [];
  const paths = connected.flatMap(item => item.connections?.length ? item.connections.map(link => link.path) : item.paths?.length ? item.paths : [item.path]);
  const rates = trafficRates(snapshot, samples, peer?.id, 60_000);
  const nodes = scopedPeers.map(item => ({
    id: item.id,
    cells: [<button className="text-btn" type="button" onClick={() => setSelected(item.id)}>{peerName(item)}</button>,
      <Badge status={deviceStatus(item)} />, item.connected ? nativePathLabel(item.path) : '—'],
  }));
  if (local && !peer) nodes.unshift({
    id: local.id,
    cells: [<button className="text-btn" type="button" onClick={() => setSelected(local.id)}>{local.label} · 本机</button>,
      <Badge status={engineStatus(snapshot, ws.readError, ws.connected)} />, '—'],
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
        { id: 'events', label: '观测历史', content: <>
          {observation?.writeGap || observation?.gap ? <p className="muted observation-empty" role="status">本机采集存在缺口，部分时段缺少记录。</p> : null}
          <ObservationHistory mode="regular" available={ws.connected} commands={ws.commands} deviceId={peer?.id} />
        </> },
        { id: 'nodes', label: '节点状态', content: <NetworkTable columns={['节点', '状态', '实际路径']} rows={nodes} empty="暂无节点数据" /> },
        { id: 'links', label: '链路明细', content: <NetworkTable columns={['对端设备', '所选通道', '实际路径', '本机出口', '采样时间']} empty="暂无已连接链路"
          rows={connected.map(item => {
            const paths = recentPaths.filter(link => link.deviceId === item.id);
            const labels = paths.length ? paths.map(link => observedPathLabel(link.channel, link.path))
              : (item.paths?.length ? item.paths : [item.path]).map(nativePathLabel);
            const at = paths.length && observation?.at ? new Date(observation.at).toISOString() : snapshot?.observedAt;
            return { id: item.id, cells: [peerName(item), item.selectedRoute === 'tailnet' ? 'Tailnet' : item.selectedRoute === 'native' ? '原生' : '—',
              [...new Set(labels)].join(' / '), ws.web ? '出口未知' : <button className="text-btn" type="button" onClick={() => openExit(item.id)}>核对本机出口</button>,
              <time className="mono" dateTime={at}>{displayTime(at) || '—'}</time>] };
          })} /> },
        { id: 'compare', label: '通道对比', content: ws.web ? <ReadingsComparison key={peer?.id} ws={ws} deviceId={peer?.id} /> : <>
          <div className="network-compare"><span className="muted">需要同一对设备的两条通道样本</span><DisabledAction>内存测速</DisabledAction></div>
          <NetworkTable columns={['通道', '平均速率', '峰值速率', '直连占比', '样本数']} empty="通道对比暂未接入" />
        </> },
      ]} />
    </section>
  </div>;
}
