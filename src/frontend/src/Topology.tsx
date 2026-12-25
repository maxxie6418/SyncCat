import { useCallback, useEffect, useId, useState } from 'react';
import type { FocusEvent, MouseEvent, PointerEvent, ReactNode } from 'react';
import { TopologyDetails } from './TopologyDetails';
import type { NodeAnchor } from './TopologyDetails';
import type { useTrafficHistory } from './EngineActivity';
import { deviceEvidence, displayTime, engineStatus } from './model';
import type { Device } from './model';
import type { Workspace } from './useWorkspace';
import { Card, Icon } from './ui';

export function peerName(device: Device) {
  return device.name || device.id.split('-')[0];
}

export function pathTone(path: Device['path']) {
  if (path === 'tcp' || path === 'quic') return 'good';
  if (path === 'tailnet') return 'active';
  if (path === 'relay') return 'warning';
  return 'neutral';
}

export function Topology({ ws, samples, title, selected, onSelect, openNetwork, expanded = true, onToggle, children }: {
  ws: Workspace; samples: ReturnType<typeof useTrafficHistory>; title: string; selected?: string; onSelect?: (id: string) => void;
  openNetwork?: () => void; expanded?: boolean; onToggle?: () => void; children?: ReactNode;
}) {
  const snapshot = ws.snapshot;
  const ready = snapshot?.engineState === 'ready';
  const peers = ready ? snapshot.devices ?? [] : [];
  const status = engineStatus(snapshot, ws.readError, ws.connected);
  const preview = Boolean(openNetwork);
  const connected = (device: Device) => device.connected && !device.paused ? 1 : 0;
  const shown = preview ? [...peers].sort((a, b) => connected(b) - connected(a)).slice(0, 2) : peers;
  const nodes = (expanded ? shown : []).map(device => {
    const evidence = deviceEvidence(device, snapshot, samples);
    const active = evidence.links.filter(link => link.active);
    const paths = new Set((active.length ? active : evidence.links).map(link => link.path));
    return { device, evidence, tone: paths.size === 1 ? pathTone([...paths][0]) : 'neutral' };
  });
  const localId = snapshot?.deviceId;
  const tipId = useId();
  const [anchor, setAnchor] = useState<NodeAnchor>();
  const close = useCallback(() => setAnchor(undefined), []);
  const peer = nodes.find(node => node.device.id === anchor?.id);
  const visible = expanded && ready && anchor && (anchor.id === localId || Boolean(peer));
  useEffect(() => {
    if (anchor && !visible) close();
  }, [anchor, visible, close]);

  function interactions(id: string) {
    const active = anchor?.id === id;
    function previewNode(button: HTMLButtonElement) {
      setAnchor(previous => previous?.pinned ? previous : { id, button, pinned: false });
    }
    return {
      'aria-describedby': active && !anchor.pinned ? tipId : undefined,
      'aria-expanded': active && anchor.pinned,
      'aria-controls': active ? tipId : undefined,
      'aria-pressed': onSelect ? selected === id : undefined,
      onPointerEnter: (event: PointerEvent<HTMLButtonElement>) => {
        if (event.pointerType !== 'touch') previewNode(event.currentTarget);
      },
      onPointerLeave: () => { if (active && !anchor.pinned) close(); },
      onFocus: (event: FocusEvent<HTMLButtonElement>) => {
        if (event.currentTarget.matches(':focus-visible')) previewNode(event.currentTarget);
      },
      onClick: (event: MouseEvent<HTMLButtonElement>) => {
        setAnchor(active && anchor.pinned ? undefined : { id, button: event.currentTarget, pinned: true });
        onSelect?.(id === selected ? '' : id);
      },
    };
  }

  return <Card title={title} tip="所选通道与实际连接可能不同。活跃路径和流动虚线取自连续两次采样的收发字节增量，包含协议流量。单个文件是否送达仍需单独核对。"
    action={openNetwork ? <button type="button" className="text-btn" onClick={openNetwork}>
      {peers.length > nodes.length && <>另有 {peers.length - nodes.length} 台 · </>}完整拓扑<Icon name="next" />
    </button> : <button type="button" className="text-btn" aria-expanded={expanded} onClick={onToggle}>
      {expanded ? '收起拓扑' : '展开拓扑'}
    </button>}>
    {expanded && <>
    <div className="topo-scroll">
      <div className="topo-canvas">
        {ready && localId ? <>
          {peers.length ? <svg className="topo-lines" aria-hidden="true" viewBox="0 0 100 100" preserveAspectRatio="none">
            {nodes.map(({ device, tone, evidence }, index) => {
              const y = 100 * (index + .5) / nodes.length;
              const edge = `M20 50 C44 50 53 ${y} 80 ${y}`;
              return <g key={device.id} className={`tone-${tone}`}
                data-dimmed={Boolean(selected && selected !== localId && selected !== device.id)}>
                <path d={edge} data-connected={evidence.links.length > 0} />
                {evidence.links.some(link => link.rate && link.rate.outgoing > 0) ? <path d={edge} className="topo-flow topo-flow-out" transform="translate(0 -0.7)" /> : null}
                {evidence.links.some(link => link.rate && link.rate.incoming > 0) ? <path d={edge} className="topo-flow topo-flow-in" transform="translate(0 0.7)" /> : null}
              </g>;
            })}
          </svg> : null}
          <div className="topo-local">
            <button type="button" className="topo-node is-local" {...interactions(localId)}>
              <strong><i className={`indicator tone-${ws.health.tone}`} /><span>{snapshot.deviceName || '本机节点'}</span></strong>
              <span className="mono">{localId.split('-')[0]} · 本机</span>
            </button>
          </div>
          <div className="topo-peers">
            {nodes.map(({ device, evidence, tone }) => {
              return <button key={device.id} type="button" className="topo-node" {...interactions(device.id)}>
                <strong><i className={`indicator tone-${tone}`} /><span>{peerName(device)}</span></strong>
                <span>{evidence.sync.label} · 已选 {evidence.route}</span>
                {evidence.presence && <span>{evidence.presence.label}</span>}
                {evidence.links.length > 0 && <>
                  <span>实际 {evidence.paths}{!preview && ' · ' + displayTime(evidence.pathAt)}</span>
                  <span>活跃 {evidence.activity}{!preview && evidence.trafficAt && ' · ' + displayTime(evidence.trafficAt)}</span>
                </>}
              </button>;
            })}
            {!peers.length && <span className="canvas-note">{snapshot.devices ? '尚无对端设备' : '对端设备待读取'}</span>}
          </div>
        </> : <div className="topo-empty canvas-note">{status.label} · 节点待读取</div>}
      </div>
    </div>
    <div className="topo-legend">
      <span className="tone-good"><i />原生 TCP/QUIC</span><span className="tone-active"><i />Tailnet</span>
      <span className="tone-warning"><i />Syncthing 中继</span><span className="tone-neutral"><i />多路径 / 未连接 / 未知</span>
    </div>
    {visible && <TopologyDetails health={ws.health} anchor={anchor} id={tipId} snapshot={snapshot} samples={samples} peer={peer}
      current={Boolean(ws.currentObservation && ws.connected && !ws.readError)} close={close}
      copy={!peer && preview ? ws.copyDeviceId : undefined} />}
    {children}
    </>}
  </Card>;
}
