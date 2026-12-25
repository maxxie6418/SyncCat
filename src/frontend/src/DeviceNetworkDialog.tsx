import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import type { Device, DeviceNetwork } from './model';
import { displayTime, formatBytes, type deviceEvidence } from './model';
import { PolicyDialog } from './NativeTools';
import { ConnectionHistory } from './ConnectionHistory';
import { DisabledAction } from './ui';
import { DesktopRateLimits } from './RateLimits';
import { desktop } from './runtime';
import type { DeviceNetworkRequest } from './runtime';
import { VerifyDialog } from './web/consoleState';
import { webNetwork } from './web/requests';
import { ServerPeerSettings } from './web/ServerSettings';

export function DeviceNetworkDialog({ device, evidence, web, dismiss, refresh, busy, setBusy }: {
  device: Device;
  evidence: ReturnType<typeof deviceEvidence>;
  web: boolean;
  dismiss: () => void;
  refresh: (probe?: boolean, fast?: boolean) => Promise<void>;
  busy: boolean;
  setBusy: (value: boolean) => void;
}) {
  const id = device.id;
  const [compression, setCompression] = useState(false);
  const [action, setAction] = useState('');
  const [attempt, setAttempt] = useState<'waiting' | 'timeout'>();
  const [historyRevision, setHistoryRevision] = useState(0);
  useEffect(() => {
    if (device.connected || device.paused) { setAttempt(undefined); return; }
    if (attempt !== 'waiting') return;
    const timer = window.setTimeout(() => setAttempt('timeout'), 20000);
    return () => window.clearTimeout(timer);
  }, [attempt, device.connected, device.paused]);
  const [current, setCurrent] = useState<DeviceNetwork>();
  const [node, setNode] = useState('');
  const [showAllPeers, setShowAllPeers] = useState(false);
  const [error, setError] = useState('');
  const [verifying, setVerifying] = useState<DeviceNetworkRequest>();
  const commands = web ? webNetwork : desktop;
  const close = useRef<HTMLButtonElement>(null);
  const title = useId();
  const revision = useRef(0);

  useLayoutEffect(() => {
    close.current?.closest('section')?.scrollIntoView({ block: 'nearest' });
    close.current?.focus({ preventScroll: true });
  }, [id]);
  // Peers can become associated while this panel is open. Refresh the choices
  // without writing a route or keeping a confirmation for the previous binding.
  useEffect(() => {
    const generation = ++revision.current;
    setVerifying(undefined);
    setAttempt(undefined);
    setNode('');
    setCurrent(undefined);
    setError('');
    void commands.deviceNetwork({ action: 'device_network', deviceId: id }).then(
      value => { if (generation === revision.current) setCurrent(value); },
      reason => { if (generation === revision.current) setError(String(reason)); },
    );
    return () => { revision.current++; };
  }, [commands, id, device.tailnetBound, device.tailnetAutoBound, device.tailnetAutoBlocked, device.selectedRoute]);

  async function execute(request: DeviceNetworkRequest) {
    const generation = ++revision.current;
    setBusy(true);
    setAction(request.action);
    setError('');
    try {
      const result = await commands.deviceNetwork(request);
      if (generation !== revision.current) return;
      setCurrent(result);
      setNode('');
      if (request.action === 'device_connect') setAttempt('waiting');
      await refresh(false, request.action === 'device_connect');
    } finally {
      setAction('');
      setHistoryRevision(value => value + 1);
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

  const paths = evidence.links.map(item => item.path);
  const native = (current?.route ?? device.selectedRoute) === 'native';
  const tailnetConnected = paths.includes('tailnet');
  const pending = current?.route === 'tailnet' && !tailnetConnected;
  const onlyTailnet = tailnetConnected && paths.every(path => path === 'tailnet');
  const peers = current?.peers ?? [];
  const boundPeer = current?.bound ? peers.find(peer => peer.id === current.node) : undefined;
  const waitingMessage = device.paused ? '设备已暂停。' : !current?.authorized
    ? '本机 Tailnet 未就绪。请在本机资料查看授权状态，或切回原生通道。'
    : !current.bound ? '当前绑定节点不可用。可切回原生通道后重新绑定。'
      : '等待 Tailnet 连接。请确认对端已绑定本机。';
  return <section id="device-policy-panel" className="device-policy" role="dialog" aria-labelledby={title} aria-busy={busy}
    onKeyDown={event => {
      if (event.key === 'Escape' && !event.defaultPrevented && !busy && !verifying) { event.preventDefault(); dismiss(); }
    }}>
    <header><div><small>设备策略</small><h3 id={title} title={device.name || device.id}>{device.name || device.id.split('-')[0]}</h3></div>
      <button ref={close} type="button" className="win-btn" aria-label="关闭策略面板" disabled={busy} onClick={dismiss}>×</button>
    </header>
    <div className="device-policy-body">
    {!current && !error && <p role="status">正在读取设备通道</p>}
    {current && <>
      <dl className="device-tailnet-facts">
        <div><dt>同步连接</dt><dd>{evidence.sync.label} · {displayTime(evidence.syncAt)}</dd></div>
        {evidence.presence && <div><dt>Tailnet</dt><dd>{evidence.presence.label}</dd></div>}
        <div><dt>实际路径</dt><dd>{evidence.paths}{evidence.pathAt && ' · ' + displayTime(evidence.pathAt)}</dd></div>
        <div><dt>活跃路径</dt><dd>{evidence.activity}{evidence.trafficAt && ' · ' + displayTime(evidence.trafficAt)}</dd></div>
        {current.name && <div><dt>绑定节点</dt><dd>{current.name}</dd></div>}
      </dl>
      <div className="device-tailnet-actions">
        <button className="btn" type="button" disabled={busy || device.paused}
          onClick={() => apply({ action: 'device_probe', deviceId: id })}>探寻设备</button>
        <button className="btn primary" type="button" disabled={busy || device.paused || device.connected !== false || attempt === 'waiting' || (!native && !current.bound)}
          onClick={() => apply({ action: 'device_connect', deviceId: id, route: current.route, node: current.node ?? '' })}>立即连接</button>
      </div>
      {(!device.connected || action === 'device_probe' || action === 'device_connect') && <small role="status">{action === 'device_probe' ? '正在查询原生发现记录并探测已绑定的 Tailnet 节点…'
        : action === 'device_connect' ? '正在请求引擎重新拨号…'
        : device.paused ? '设备已暂停，请先恢复。'
        : device.connected == null ? '等待引擎报告连接状态'
        : attempt === 'waiting' ? '已请求连接，等待引擎确认…'
        : attempt ? '20 秒内未确认连接，可查看连接历史或尝试其他通道。'
        : '同步未连接 · 可探寻设备或按所选通道重试'}</small>}
      {current.probe && <small role="status">
        上次探寻 · 原生发现缓存{current.discovery == null ? '暂不可读' : '有 ' + current.discovery + ' 个候选地址'} · Tailnet
        {current.probe === 'reachable' ? ' 探测有回应' : current.probe === 'unconfirmed' ? ' 暂未收到回应' : ' 无可探测的绑定节点'}
      </small>}
      {current.tailnetAutoBlocked ? <small role="status">已手动解除绑定。本机将保留此选择，如需恢复请手动绑定。</small>
        : current.node && !current.bound ? <small role="status">已保存的绑定在当前 Tailnet 中不可用。</small>
        : current.tailnetAutoBound ? <small role="status">Tailnet 已自动关联。传输通道可单独选择。</small>
        : !current.bound ? <small>双方在 SyncCat 授权同一 Tailnet 并核验身份后可自动关联，也可以手动绑定。</small> : null}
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
        {pending && device.connected && current.bound && <button type="button" className="btn" disabled={busy || device.paused}
          onClick={() => void apply({ action: 'device_route', deviceId: id, route: 'tailnet' })}>重试连接</button>}
      </div>
      {pending && <small role="status">{waitingMessage}</small>}
      {current.route === 'native' && onlyTailnet && <small role="status">当前仍经 Tailnet 连接。可以在对端也选择原生通道。</small>}
      {evidence.links.length > 1 && <details>
        <summary>各连接收发流量</summary>
        <dl className="device-tailnet-facts">
          {evidence.links.map(({ link: connection, label }, index) => connection && <div key={index}>
            <dt>{label} · {index === 0 ? '主连接' : `次连接 ${index}`}</dt>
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
        {node && <button type="button" className="btn" disabled={busy || current.route === 'tailnet'}
          onClick={() => void apply({ action: 'tailnet_bind', deviceId: id, node })}>确认绑定</button>}
        {current.node && <button type="button" className="btn" disabled={busy}
          onClick={() => void apply({ action: 'tailnet_unbind', deviceId: id })}>解除绑定</button>}
      </div>}
      {current.node && <small>{current.route === 'tailnet' && '解绑会切回原生通道。'}解除后，本机将停止自动关联此设备。</small>}
    </>}
    <button type="button" className="btn" disabled={busy} onClick={() => setCompression(true)}>设置传输压缩</button>
    {compression && <PolicyDialog device={id} web={web} close={() => setCompression(false)} />}
    <ConnectionHistory id={id} web={web} revision={historyRevision} />
    <details className="device-rate-limits">
      <summary>{web && native ? '收发限速与固定地址' : '收发限速'}</summary>
      <small className="muted">适用于该设备的全部连接，包括局域网与 Tailnet。输入 0 表示不限速。</small>
      {web ? <ServerPeerSettings deviceId={id} native={native} refresh={refresh} />
        : <DesktopRateLimits deviceId={id} enabled disabled={busy} />}
    </details>
    {!web && <div className="device-policy-option"><span>设备冻结</span><DisabledAction>冻结设备</DisabledAction></div>}
    {error && <p className="app-modal-problem" role="alert">{error}</p>}
    </div>
    <footer><button type="button" className="btn" disabled={busy} onClick={() => void apply({ action: 'device_network', deviceId: id })}>刷新节点</button></footer>
    {verifying && <VerifyDialog title="确认设备网络操作" close={() => setVerifying(undefined)} run={() => execute(verifying)}>
      {verifying.action === 'device_probe' && <p>查询 {device.name || id} 的原生发现缓存，探测已绑定的 Tailnet 节点。不会切换通道。</p>}
      {verifying.action === 'device_connect' && <p>通过{native ? '原生' : ' Tailnet '}通道重新连接 {device.name || id}。引擎会短暂暂停并恢复此设备。</p>}
    </VerifyDialog>}
  </section>;
}
