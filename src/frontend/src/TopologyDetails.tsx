import { useLayoutEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import { trafficRates } from './EngineActivity';
import { displayTime, elapsedTime, engineUptime, formatBytes, freshTraffic } from './model';
import type { Device, Snapshot, Status, TrafficSample, deviceEvidence } from './model';
import { Badge } from './ui';

export type NodeAnchor = { id: string; button: HTMLButtonElement; pinned: boolean };

export function TopologyDetails({ health, anchor, id, snapshot, samples, peer, current, close, copy }: {
  health: Status; anchor: NodeAnchor; id: string; snapshot: Snapshot; samples: TrafficSample[];
  peer?: { device: Device; evidence: ReturnType<typeof deviceEvidence> };
  current: boolean; close: () => void; copy?: () => void;
}) {
  const panel = useRef<HTMLDivElement>(null);
  const { button, pinned } = anchor;
  const device = peer?.device;
  const name = device ? device.name || device.id.split('-')[0] : snapshot.deviceName || '本机节点';
  const status: Status = !current ? { tone: 'neutral', label: '状态未知' }
    : peer ? peer.evidence.sync : health.tone === 'good' ? { tone: 'good', label: '在线' } : health;
  const traffic = current && freshTraffic(snapshot) ? snapshot.traffic : undefined;
  const totals = traffic && (peer ? peer.evidence.totals : { incoming: traffic.inBytesTotal, outgoing: traffic.outBytesTotal });
  const rates = totals ? trafficRates(snapshot, samples, device?.id) : [];
  const recent = rates.reverse().find(rate => rate.incoming > 0 || rate.outgoing > 0);
  const starts = peer?.evidence.links.flatMap(({ link }) => link?.startedAt ? [link.startedAt] : []) ?? [];
  const since = starts.sort((a, b) => Date.parse(a) - Date.parse(b))[0];
  const disconnected = device?.connected === false;
  const duration = disconnected ? device.lastConnectedAt && new Date(device.lastConnectedAt).toLocaleString('zh-CN')
    : device ? elapsedTime(since, snapshot.observedAt) : engineUptime(snapshot);

  useLayoutEffect(() => {
    const el = panel.current!;
    function place() {
      const rect = button.getBoundingClientRect();
      const { offsetWidth: w, offsetHeight: h } = el;
      const left = rect.left + (rect.width - w) / 2;
      const top = rect.bottom + h + 16 <= innerHeight ? rect.bottom + 8 : rect.top - h - 8;
      el.style.left = Math.max(8, Math.min(left, innerWidth - w - 8)) + 'px';
      el.style.top = Math.max(8, Math.min(top, innerHeight - h - 8)) + 'px';
    }
    function outside(event: Event) {
      if (event.target instanceof Node && !button.contains(event.target) && !el.contains(event.target)) close();
    }
    function escape(event: KeyboardEvent) {
      if (event.key === 'Tab' && !event.shiftKey && event.target === button) {
        const action = el.querySelector('button');
        if (action) {
          event.preventDefault();
          action.focus({ preventScroll: true });
        }
      }
      if (event.key === 'Escape') {
        if (el.contains(document.activeElement)) button.focus({ preventScroll: true });
        close();
      }
    }
    place();
    const observer = new ResizeObserver(place);
    observer.observe(el);
    observer.observe(button);
    document.addEventListener('pointerdown', outside, true);
    document.addEventListener('focusin', outside);
    document.addEventListener('keydown', escape);
    document.addEventListener('scroll', outside, true);
    window.addEventListener('resize', place);
    return () => {
      observer.disconnect();
      document.removeEventListener('pointerdown', outside, true);
      document.removeEventListener('focusin', outside);
      document.removeEventListener('keydown', escape);
      document.removeEventListener('scroll', outside, true);
      window.removeEventListener('resize', place);
    };
  }, [button, close, pinned]);

  return createPortal(<div className="topo-details" ref={panel} id={id} role={pinned ? 'dialog' : 'tooltip'}
    aria-label={pinned ? name + ' 节点详情' : undefined} data-pinned={pinned}>
    <header><strong>{name}</strong><Badge status={status} /></header>
    <dl>
      <dt>{disconnected ? '最近连接' : device ? '连接时长' : '引擎运行时长'}</dt>
      <dd>{current && duration ? duration : '未知'}</dd>
      <dt>最近流量</dt><dd>{recent ? displayTime(new Date(recent.time).toISOString()) : '未知'}</dd>
      <dt>累计上传</dt><dd className="outgoing">{totals ? formatBytes(totals.outgoing) : '未知'}</dd>
      <dt>累计下载</dt><dd className="incoming">{totals ? formatBytes(totals.incoming) : '未知'}</dd>
    </dl>
    <footer><small>{device ? '当前连接' : '本次引擎运行'} · 含协议流量</small>
      {pinned && copy && <button type="button" className="text-btn" onClick={copy}>复制 ID</button>}
    </footer>
  </div>, document.body);
}
