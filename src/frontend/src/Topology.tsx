import type { CSSProperties } from 'react';
import { trafficRates } from './EngineActivity';
import type { useTrafficHistory } from './EngineActivity';
import { deviceStatus, engineStatus, nativePathLabel } from './model';
import type { Device } from './model';
import type { Workspace } from './useWorkspace';
import { Card } from './ui';

export function peerName(device: Device) {
  return device.name || device.id.split('-')[0];
}

export function pathTone(path: Device['path']) {
  if (path === 'tcp' || path === 'quic') return 'good';
  if (path === 'tailnet') return 'active';
  if (path === 'relay') return 'warning';
  return 'neutral';
}

export function Topology({ ws, samples, title, selected, onSelect }: {
  ws: Workspace; samples: ReturnType<typeof useTrafficHistory>; title: string; selected?: string; onSelect?: (id: string) => void;
}) {
  const snapshot = ws.snapshot;
  const ready = snapshot?.engineState === 'ready';
  const peers = ready ? snapshot.devices ?? [] : [];
  const status = engineStatus(snapshot, ws.readError, ws.desktopConnected);
  const rows = Math.max(2, peers.length);
  const localId = snapshot?.deviceId;
  function select(id: string) { onSelect?.(id === selected ? '' : id); }

  return <Card title={title} tip="拓扑显示本机与已配置设备之间的实际连接。流动虚线表示该方向在最近一次采样期间有流量。">
    <div className="topo-scroll">
      <div className="topo-canvas" style={{ '--topo-height': `${rows * 61}px` } as CSSProperties}>
        {ready && localId ? <>
          {peers.length ? <svg className="topo-lines" aria-hidden="true" viewBox="0 0 100 100" preserveAspectRatio="none">
            {peers.map((device, index) => {
              const y = 100 * (index + .5) / peers.length;
              const edge = `M20 50 C44 50 53 ${y} 80 ${y}`;
              const rate = device.connected ? trafficRates(snapshot, samples, device.id).at(-1) : undefined;
              return <g key={device.id} className={`tone-${pathTone(device.connected ? device.path : undefined)}`}
                data-dimmed={Boolean(selected && selected !== localId && selected !== device.id)}>
                <path d={edge} data-connected={Boolean(device.connected)} />
                {rate && rate.outgoing > 0 ? <path d={edge} className="topo-flow topo-flow-out" transform="translate(0 -0.7)" /> : null}
                {rate && rate.incoming > 0 ? <path d={edge} className="topo-flow topo-flow-in" transform="translate(0 0.7)" /> : null}
              </g>;
            })}
          </svg> : null}
          <div className="topo-local">
            <button type="button" className="topo-node is-local" aria-pressed={onSelect ? selected === localId : undefined}
              title={onSelect ? '查看本机链路' : '复制本机 Device ID'} onClick={() => onSelect ? select(localId) : void ws.copyDeviceId()}>
              <strong><i className="indicator tone-good" />{snapshot.deviceName || '本机节点'}</strong>
              <span className="mono">{localId.split('-')[0]} · 本机</span>
            </button>
          </div>
          <div className="topo-peers">
            {peers.map(device => {
              const sub = device.connected ? nativePathLabel(device.path) : deviceStatus(device).label;
              const contents = <><strong><i className={`indicator tone-${device.connected ? pathTone(device.path) : 'neutral'}`} />{peerName(device)}</strong><span>{sub}</span></>;
              return onSelect
                ? <button key={device.id} type="button" className="topo-node" aria-pressed={selected === device.id} onClick={() => select(device.id)}>{contents}</button>
                : <div key={device.id} className="topo-node">{contents}</div>;
            })}
            {!peers.length && <span className="canvas-note">{snapshot.devices ? '尚无对端设备' : '对端设备待读取'}</span>}
          </div>
        </> : <div className="topo-empty canvas-note">{status.label} · 节点待读取</div>}
      </div>
    </div>
    <div className="topo-legend">
      <span className="tone-good"><i />原生 TCP/QUIC</span><span className="tone-active"><i />Tailnet</span>
      <span className="tone-warning"><i />Syncthing 中继</span><span className="tone-neutral"><i />离线 / 未知</span>
    </div>
  </Card>;
}
