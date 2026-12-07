import { useEffect, useState } from 'react';
import { formatBytes } from './model';
import type { Device, Snapshot } from './model';
import { Card } from './ui';

interface Counter { received: number; sent: number }
interface PeerCounter extends Counter { connections: string; links: Record<string, Counter> }
interface Sample extends Counter {
  engine: string; time: number; peers: Record<string, PeerCounter>; cpuMillis?: number; memory?: number;
  readBytes?: number; writtenBytes?: number;
}
interface Rate { time: number; incoming: number; outgoing: number }
const memoryScaleBytes = 256_000_000;

type DeviceLink = NonNullable<Device['connections']>[number];

function linkKey(link: DeviceLink) {
  return `${link.path ?? ''}/${link.startedAt}`;
}

function linkCounters(connections: DeviceLink[]) {
  const counts = new Map<string, number>();
  for (const link of connections) {
    const key = linkKey(link);
    counts.set(key, (counts.get(key) ?? 0) + 1);
  }
  return Object.fromEntries(connections.flatMap(link => {
    const key = linkKey(link);
    return counts.get(key) === 1 ? [[key, { received: link.inBytesTotal, sent: link.outBytesTotal }]] : [];
  }));
}

export function useTrafficHistory(snapshot: Snapshot | null, residentMemory?: number) {
  const [samples, setSamples] = useState<Sample[]>([]);
  useEffect(() => {
    const traffic = snapshot?.traffic;
    if (snapshot?.engineState !== 'ready' || !traffic) {
      setSamples(previous => previous.length ? [] : previous);
      return;
    }
    const peers: Sample['peers'] = Object.fromEntries(snapshot.devices?.flatMap(device => {
      const connections = device.connections;
      return device.connected && connections?.length && connections.every(link => link.startedAt) ? [[device.id, {
        connections: JSON.stringify(connections.map(link => [link.path, link.startedAt]).sort()),
        links: linkCounters(connections),
        received: connections.reduce((total, link) => total + link.inBytesTotal, 0),
        sent: connections.reduce((total, link) => total + link.outBytesTotal, 0),
      }]] : [];
    }) ?? []);
    const sample = { engine: `${snapshot.deviceId}/${snapshot.engineStartedAt ?? ''}`, time: Date.parse(traffic.at),
      received: traffic.inBytesTotal, sent: traffic.outBytesTotal, peers, cpuMillis: snapshot.engineUsage?.cpuMillis,
      memory: residentMemory, readBytes: snapshot.engineUsage?.readBytes, writtenBytes: snapshot.engineUsage?.writtenBytes };
    if (!Number.isFinite(sample.time)) return;
    setSamples(previous => {
      const last = previous.at(-1);
      if (!last || last.engine !== sample.engine || sample.time < last.time || sample.received < last.received || sample.sent < last.sent) return [sample];
      if (sample.time === last.time) return previous;
      return [...previous.slice(-24), sample];
    });
  }, [snapshot, residentMemory]);
  return samples;
}

export function resourceRates(snapshot: Snapshot | null, samples: Sample[]) {
  const at = snapshot?.traffic ? Date.parse(snapshot.traffic.at) : undefined;
  const previous = samples.at(-2);
  const latest = samples.at(-1);
  if (!previous || !latest || snapshot?.engineState !== 'ready' || latest.time !== at ||
    latest.time <= previous.time || latest.time - previous.time > 15_000) return {};
  const seconds = (latest.time - previous.time) / 1000;
  const delta = (before?: number, current?: number) =>
    before == null || current == null || current < before ? undefined : (current - before) / seconds;
  const cpu = delta(previous.cpuMillis, latest.cpuMillis);
  return { cpu: cpu == null ? undefined : cpu / 10,
    read: delta(previous.readBytes, latest.readBytes), write: delta(previous.writtenBytes, latest.writtenBytes) };
}

export function linkTrafficRate(snapshot: Snapshot | null, samples: Sample[], peerId: string, link: DeviceLink) {
  const before = samples.at(-2);
  const current = samples.at(-1);
  if (!before || !current || !snapshot?.traffic || current.time !== Date.parse(snapshot.traffic.at) ||
    current.time <= before.time || current.time - before.time > 15_000) return undefined;
  const key = linkKey(link);
  const previousLink = before.peers[peerId]?.links[key];
  const currentLink = current.peers[peerId]?.links[key];
  if (!previousLink || !currentLink || currentLink.received < previousLink.received || currentLink.sent < previousLink.sent) return undefined;
  const seconds = (current.time - before.time) / 1000;
  return { incoming: (currentLink.received - previousLink.received) / seconds, outgoing: (currentLink.sent - previousLink.sent) / seconds };
}

export function RateChart({ rates, windowMs }: { rates: Rate[]; windowMs?: number }) {
  if (!rates.length) return <div className="chart-empty">等待读取连续流量样本</div>;
  const end = rates[rates.length - 1].time;
  const first = windowMs ? end - windowMs : rates[0].time;
  const duration = end - first;
  const peak = Math.max(1, ...rates.map(rate => Math.max(rate.incoming, rate.outgoing)));
  const x = (time: number) => duration ? 2 + 316 * (time - first) / duration : 160;
  const y = (value: number) => 58 - value / peak * 52;
  return <svg className="rate-chart" role="img" aria-label={`最近 ${rates.length} 个实测速率样本，绿色为接收，蓝色为发送`} viewBox="0 0 320 62" preserveAspectRatio="none">
    {[18, 38].map(level => <line key={level} x1="0" x2="320" y1={level} y2={level} className="chart-guide" />)}
    {(['incoming', 'outgoing'] as const).map(direction => {
      const last = rates[rates.length - 1];
      const points = rates.map(rate => `${x(rate.time)},${y(rate[direction])}`).join(' ');
      return <g key={direction} className={direction}><polyline points={points} /><circle cx={x(last.time)} cy={y(last[direction])} r={direction === 'incoming' ? 2.5 : 1.5} /></g>;
    })}
  </svg>;
}

export function trafficRates(snapshot: Snapshot | null, samples: Sample[], peerId?: string, windowMs = Infinity) {
  const traffic = snapshot?.engineState === 'ready' ? snapshot.traffic : undefined;
  const rates: Rate[] = [];
  const end = samples.at(-1)?.time;
  if (traffic && end === Date.parse(traffic.at)) {
    for (let index = 1; index < samples.length; index++) {
      const now = samples[index], before = samples[index - 1];
      if (end - now.time > windowMs) continue;
      const a = peerId ? before.peers[peerId] : before;
      const b = peerId ? now.peers[peerId] : now;
      if (!a || !b || ('connections' in a && 'connections' in b && a.connections !== b.connections) ||
          b.received < a.received || b.sent < a.sent) {
        rates.length = 0;
        continue;
      }
      const seconds = (now.time - before.time) / 1000;
      if (seconds <= 0 || seconds > 15) {
        rates.length = 0;
        continue;
      }
      rates.push({ time: now.time, incoming: (b.received - a.received) / seconds, outgoing: (b.sent - a.sent) / seconds });
    }
  }
  return rates;
}

export function SpeedReadings({ rates }: { rates: Rate[] }) {
  const latest = rates.at(-1);
  return <div className="speed-row">
    <span>下载 <strong className="mono incoming">{latest ? formatBytes(latest.incoming) + '/s' : '—'}</strong></span>
    <span>上传 <strong className="mono outgoing">{latest ? formatBytes(latest.outgoing) + '/s' : '—'}</strong></span>
  </div>;
}

export function EngineActivity({ title, snapshot, samples }: { title: string, snapshot: Snapshot | null, samples: Sample[] }) {
  const traffic = snapshot?.engineState === 'ready' ? snapshot.traffic : undefined;
  const rates = trafficRates(snapshot, samples);
  const memory = snapshot?.engineState === 'ready' ? snapshot.engineMemoryBytes : undefined;
  const before = samples.at(-2), current = samples.at(-1);
  const cpu = before?.cpuMillis != null && current?.cpuMillis != null && current.time > before.time
    && current.cpuMillis >= before.cpuMillis ? 100 * (current.cpuMillis - before.cpuMillis) / (current.time - before.time) : null;
  return <Card title={title} action={<span className="device-tag">{snapshot?.deviceName || '本机'}</span>}>
    <SpeedReadings rates={rates} />
    <RateChart rates={rates} />
    <div className="total-pair"><span>累计接收 <strong>{traffic ? formatBytes(traffic.inBytesTotal) : '—'}</strong></span>
      <span>累计发送 <strong>{traffic ? formatBytes(traffic.outBytesTotal) : '—'}</strong></span></div>
    <dl className="resource-meters">
      <div title="图表量程 0–256 MB"><dt>引擎已分配内存</dt><dd className="mono">{memory == null ? '—' : formatBytes(memory)}</dd>
        <div className="meter-track" aria-hidden="true"><i style={{ width: Math.min((memory ?? 0) * 100 / memoryScaleBytes, 100) + '%' }} /></div></div>
      <div title="100% 相当于占满一个逻辑核"><dt>引擎 CPU 占用</dt><dd className="mono">{cpu === null ? '—' : cpu.toFixed(1) + '%'}</dd>
        <div className="meter-track" aria-hidden="true"><i style={{ width: Math.min(cpu ?? 0, 100) + '%' }} /></div></div>
    </dl>
  </Card>;
}
