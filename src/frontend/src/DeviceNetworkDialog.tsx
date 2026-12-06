import { useEffect, useId, useRef, useState } from 'react';
import type { Device, DeviceNetwork } from './model';
import { formatBytes, nativePathLabel } from './model';
import { DisabledAction } from './ui';
import { DesktopRateLimits } from './RateLimits';
import { desktop } from './runtime';
import type { DeviceNetworkRequest } from './runtime';
import { VerifyDialog } from './web/consoleState';
import { webNetwork } from './web/requests';
import { ServerPeerSettings } from './web/ServerSettings';

export function DeviceNetworkDialog({ device, web, dismiss, refresh, busy, setBusy }: {
  device: Device;
  web: boolean;
  dismiss: () => void;
  refresh: () => Promise<void>;
  busy: boolean;
  setBusy: (value: boolean) => void;
}) {
  const id = device.id;
  const [current, setCurrent] = useState<DeviceNetwork>();
  const [node, setNode] = useState('');
  const [showAllPeers, setShowAllPeers] = useState(false);
  const [error, setError] = useState('');
  const [verifying, setVerifying] = useState<DeviceNetworkRequest>();
  const commands = web ? webNetwork : desktop;
  const close = useRef<HTMLButtonElement>(null);
  const title = useId();

  useEffect(() => {
    close.current?.focus({ preventScroll: true });
    let cancelled = false;
    void commands.deviceNetwork({ action: 'device_network', deviceId: id }).then(
      value => { if (!cancelled) setCurrent(value); },
      reason => { if (!cancelled) setError(String(reason)); },
    );
    return () => { cancelled = true; };
  }, [commands, id]);

  async function execute(request: DeviceNetworkRequest) {
    setBusy(true);
    setError('');
    try {
      setCurrent(await commands.deviceNetwork(request));
      setNode('');
      await refresh();
    } finally {
      setBusy(false);
    }
  }

  function apply(request: DeviceNetworkRequest) {
    if (busy) return;
    if (web && request.action !== 'device_network') {
      setVerifying(request);
      return;
    }
    void execute(request).catch(reason => setError(reason instanceof Error ? reason.message : String(reason)));
  }

  const paths = device.paths ?? (device.path ? [device.path] : []);
  const tailnetConnected = paths.includes('tailnet');
  const pending = current?.route === 'tailnet' && !tailnetConnected;
  const onlyTailnet = paths.length === 1 && tailnetConnected;
  const peers = current?.peers ?? [];
  const boundPeer = current?.bound ? peers.find(peer => peer.id === current.node) : undefined;
  const waitingMessage = device.paused ? '设备已暂停。' : !current?.authorized
    ? '本机 Tailnet 未就绪。请在本机资料查看授权状态，或切回原生通道。'
    : !current.bound ? '当前绑定节点不可用。可切回原生通道后重新绑定。'
      : '等待 Tailnet 连接。请确认对端已绑定本机。';
  return <section id="device-policy-panel" className="device-policy" role="dialog" aria-labelledby={title} aria-busy={busy}
    onKeyDown={event => {
      if (event.key === 'Escape' && !event.defaultPrevented && !busy) { event.preventDefault(); dismiss(); }
    }}>
    <header><div><small>设备策略</small><h3 id={title}>{device.name || device.id.split('-')[0]}</h3></div>
      <button ref={close} type="button" className="win-btn" aria-label="关闭策略面板" disabled={busy} onClick={dismiss}>×</button>
    </header>
    <div className="device-policy-body">
    {!current && !error && <p role="status">正在读取设备通道</p>}
    {current && <>
      <dl className="device-tailnet-facts">
        <div><dt>实际路径</dt><dd>{paths.length ? paths.map(nativePathLabel).join(' / ') : device.connected ? '未知' : '未连接'}</dd></div>
        {current.name && <div><dt>绑定节点</dt><dd>{current.name}</dd></div>}
      </dl>
      <div className="device-tailnet-actions">
        <span className="device-network-selection-label">所选通道</span>
        <div className="device-segment device-route-segment" role="group" aria-label="所选通道">
          <button type="button" aria-pressed={current.route === 'native'} disabled={busy} onClick={() => {
            if (current.route !== 'native') void apply({ action: 'device_route', deviceId: id, route: 'native' });
          }}>原生通道</button>
          <button type="button" aria-pressed={current.route === 'tailnet'} disabled={busy || !current.bound && current.route !== 'tailnet'} onClick={() => {
            if (current.route !== 'tailnet') void apply({ action: 'device_route', deviceId: id, route: 'tailnet' });
          }}>Tailnet 通道</button>
        </div>
        {pending && current.bound && <button type="button" className="btn" disabled={busy || device.paused}
          onClick={() => void apply({ action: 'device_route', deviceId: id, route: 'tailnet' })}>重试连接</button>}
      </div>
      {pending && <small role="status">{waitingMessage}</small>}
      {current.route === 'native' && onlyTailnet && <small role="status">当前仍经 Tailnet 连接。可以在对端也选择原生通道。</small>}
      {device.connections && device.connections.length > 1 && <details>
        <summary>各连接收发流量</summary>
        <dl className="device-tailnet-facts">
          {device.connections.map((connection, index) => <div key={index}>
            <dt>{nativePathLabel(connection.path) || '未知'} · {index === 0 ? '主连接' : `次连接 ${index}`}</dt>
            <dd className="mono">收 {formatBytes(connection.inBytesTotal)} · 发 {formatBytes(connection.outBytesTotal)}</dd>
          </div>)}
        </dl>
      </details>}
      {current.authorized && peers.length > 0 ? <>
        {!boundPeer && !showAllPeers ? <small>暂无已绑定的可见节点。</small> : null}
        {peers.length > (boundPeer ? 1 : 0) || showAllPeers ? <label className="device-tailnet-checkbox">
          <input type="checkbox" checked={showAllPeers} disabled={busy} onChange={event => {
            setShowAllPeers(event.target.checked);
            setNode('');
          }} />
          显示全部可见 Tailnet 节点
        </label> : null}
        {showAllPeers ? <label className="app-modal-field">
          Tailnet 对端节点
          <select value={node} disabled={busy || current.route === 'tailnet'} onChange={event => setNode(event.target.value)}>
            <option value="">选择与对端本机资料一致的节点</option>
            {peers.map(peer => <option key={peer.id} value={peer.id}>{peer.name} · {peer.address}</option>)}
          </select>
        </label> : null}
      </> : <small>{current.authorized ? '当前 Tailnet 没有可见的对端节点。' : '请先在本机资料中完成 Tailnet 授权。'}</small>}
      {(node || current.node) && <div className="device-tailnet-actions">
        {node && <button type="button" className="btn" disabled={busy}
          onClick={() => void apply({ action: 'tailnet_bind', deviceId: id, node })}>确认绑定</button>}
        {current.node && <button type="button" className="btn" disabled={busy}
          onClick={() => void apply({ action: 'tailnet_unbind', deviceId: id })}>解除绑定</button>}
      </div>}
    </>}
    <details className="device-rate-limits">
      <summary>{web && current?.route === 'native' ? '收发限速与固定地址' : '收发限速'}</summary>
      {web ? <ServerPeerSettings deviceId={id} native={current?.route === 'native'} refresh={refresh} />
        : <DesktopRateLimits deviceId={id} enabled disabled={busy} />}
    </details>
    {!web && <div className="device-policy-option"><span>设备冻结</span><DisabledAction>冻结设备</DisabledAction></div>}
    {error && <p className="app-modal-problem" role="alert">{error}</p>}
    </div>
    <footer><button type="button" className="btn" disabled={busy} onClick={() => void apply({ action: 'device_network', deviceId: id })}>刷新节点</button></footer>
    {verifying && <VerifyDialog title="确认设备网络操作" close={() => setVerifying(undefined)} run={() => execute(verifying)} />}
  </section>;
}
