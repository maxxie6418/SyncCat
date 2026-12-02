import { useEffect, useState } from 'react';
import { formatBytes } from './model';
import type { Snapshot } from './model';
import { Card } from './ui';

interface Sample { engine: string; time: number; received: number; sent: number }
interface Rate { time: number; incoming: number; outgoing: number }

export function useTrafficHistory(snapshot: Snapshot | null) {
  const [samples, setSamples] = useState<Sample[]>([]);
  useEffect(() => {
    const traffic = snapshot?.traffic;
    if (snapshot?.engineState !== 'ready' || !traffic) {
      setSamples(previous => previous.length ? [] : previous);
      return;
    }
    const sample = { engine: `${snapshot.deviceId}/${snapshot.engineStartedAt ?? ''}`, time: Date.parse(traffic.at),
      received: traffic.inBytesTotal, sent: traffic.outBytesTotal };
    if (!Number.isFinite(sample.time)) return;
    setSamples(previous => {
      const last = previous.at(-1);
      if (!last || last.engine !== sample.engine || sample.time < last.time || sample.received < last.received || sample.sent < last.sent) return [sample];
      if (sample.time === last.time) return previous;
      return [...previous.slice(-24), sample];
    });
  }, [snapshot]);
  return samples;
}

function RateChart({ rates }: { rates: Rate[] }) {
  if (!rates.length) return <div className="chart-empty">等待读取连续流量样本</div>;
  const first = rates[0].time;
  const duration = rates[rates.length - 1].time - first;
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

export function EngineActivity({ title, snapshot, samples }: { title: string, snapshot: Snapshot | null, samples: Sample[] }) {
  const traffic = snapshot?.engineState === 'ready' ? snapshot.traffic : undefined;
  const rates: Rate[] = [];
  if (traffic && samples.at(-1)?.time === Date.parse(traffic.at)) {
    for (let index = 1; index < samples.length; index++) {
      const now = samples[index], before = samples[index - 1];
      const seconds = (now.time - before.time) / 1000;
      rates.push({ time: now.time, incoming: (now.received - before.received) / seconds, outgoing: (now.sent - before.sent) / seconds });
    }
  }
  const latest = rates.at(-1);
  return <Card title={title} action={<span className="device-tag">{snapshot?.deviceName || '本机'}</span>}>
    <div className="speed-row">
      <span>接收 <strong className="mono incoming">{latest ? formatBytes(latest.incoming) + '/s' : '—'}</strong></span>
      <span>发送 <strong className="mono outgoing">{latest ? formatBytes(latest.outgoing) + '/s' : '—'}</strong></span>
    </div>
    <RateChart rates={rates} />
    <div className="total-pair"><span>累计接收 <strong>{traffic ? formatBytes(traffic.inBytesTotal) : '—'}</strong></span>
      <span>累计发送 <strong>{traffic ? formatBytes(traffic.outBytesTotal) : '—'}</strong></span></div>
    <dl className="facts engine-facts">
      <div><dt>引擎已分配内存</dt><dd className="mono">{snapshot?.engineState === 'ready' && snapshot.engineMemoryBytes != null ? formatBytes(snapshot.engineMemoryBytes) : '—'}</dd></div>
      <div><dt>实测引擎版本</dt><dd className="mono">{snapshot?.engineVersion || '—'}</dd></div>
    </dl>
  </Card>;
}
