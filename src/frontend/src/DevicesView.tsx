import { useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { Modal } from './Modal';
import { DeviceExitView } from './DeviceExitView';
import { DeviceNetworkDialog } from './DeviceNetworkDialog';
import { ServerPeerPolicy } from './web/ServerSettings';
import { deviceStatus, engineStatus, formatBytes, nativePathLabel } from './model';
import type { Device, PendingDevice } from './model';
import { PeerConfirm } from './PeerConfirm';
import { TailnetCard } from './TailnetCard';
import { Badge, Blank, Card, Icon, Tip } from './ui';
import type { Workspace } from './useWorkspace';
import { usePairing } from './usePairing';
import './devices.css';

function DeviceSummary({ ws }: { ws: Workspace }) {
  const { snapshot } = ws;
  const memory = snapshot?.engineState === 'ready' ? snapshot.engineMemoryBytes : undefined;
  return <section className="card device-summary" aria-label="当前设备与资源用量">
    <div className="device-identity">
      <span className="folder-mark"><Icon name="monitor" /></span>
      <div><div className="device-summary-caption"><small>当前设备</small><Badge status={engineStatus(snapshot, ws.readError, ws.connected)} /></div>
        <h2>{snapshot?.deviceName || '本机设备'}</h2><small>{ws.web ? 'HomeLab 服务节点' : ws.desktopConnected ? '桌面节点' : '网页预览'}</small>
      </div>
    </div>
    <dl className="device-metrics">
      <div><dt>CPU</dt><dd className="muted">暂未采集</dd></div>
      <div><dt>引擎内存</dt><dd className="mono">{memory == null ? '—' : formatBytes(memory)}</dd></div>
      <div><dt>磁盘 I/O</dt><dd className="muted">暂未采集</dd></div>
    </dl>
  </section>;
}

function LocalDeviceId({ id, copy }: { id: string; copy: () => Promise<boolean> }) {
  const [showFull, setShowFull] = useState(false);
  const dismiss = () => setShowFull(false);
  const shortId = id.length > 7 ? `${id.slice(0, 7)}…` : id;

  return <>
    <span className="device-id-actions">
      <button type="button" className="sp-copy mono" aria-label="复制本机设备 ID" title="复制完整设备 ID"
        onClick={() => void copy()}>{shortId}</button>
      <button type="button" className="text-btn" aria-haspopup="dialog" onClick={() => setShowFull(true)}>查看完整 ID</button>
    </span>
    {showFull ? <Modal title="本机设备 ID" busy={false} onCancel={dismiss} onSubmit={async event => {
      event.preventDefault();
      if (await copy()) dismiss();
    }} actions={<>
      <button type="button" className="btn" onClick={dismiss}>关闭</button>
      <button type="submit" className="btn primary" autoFocus>复制完整 ID</button>
    </>}>
      <code className="mono device-id-value">{id}</code>
    </Modal> : null}
  </>;
}

function DeviceForm({ ws, initial, pairingOpen, dismiss, onAdded }: {
  ws: Workspace; initial: PendingDevice | null; pairingOpen: boolean; dismiss: () => void; onAdded: () => void;
}) {
  const [id, setId] = useState(initial?.id ?? '');
  const [name, setName] = useState(initial?.name ?? '');
  const [error, setError] = useState('');
  const busy = Boolean(ws.pending);
  const closed = Boolean(initial) && !pairingOpen;
  const blocked = busy || closed || !id.trim() || ws.snapshot?.engineState !== 'ready';
  const actionLabel = initial ? '确认配对' : '添加设备';
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (blocked) return;
    setError('');
    const result = initial
      ? await ws.confirmDevice(initial.id, name.trim())
      : await ws.addDevice(id.trim(), name.trim());
    if (result.ok) onAdded();
    else setError(result.error);
  }

  return <Modal title={actionLabel} size="medium" busy={busy} onCancel={dismiss} onSubmit={submit} actions={<>
    <button type="button" className="btn" disabled={busy} onClick={dismiss}>取消</button>
    <button type="submit" className="btn primary" disabled={blocked}>{initial ? '确认配对' : '添加'}</button>
  </>}>
    <label className="app-modal-field">
      设备 ID
      <input className="mono" autoComplete="off" spellCheck={false} autoFocus value={id}
        onChange={event => setId(event.target.value)} required disabled={busy} readOnly={Boolean(initial)} />
    </label>
    <label className="app-modal-field">
      设备名称（可选）
      <input value={name} onChange={event => setName(event.target.value)} maxLength={80} disabled={busy} />
    </label>
    <small>{initial ? '确认前请核对对方的完整设备 ID。' : '请让对方允许配对，然后确认本机的请求。'}</small>
    {closed || error ? <p className="app-modal-problem" role="alert">{error || '配对已关闭，请关闭此窗口后重新允许配对。'}</p> : null}
  </Modal>;
}

export function DevicesView({ ws, showPairing, exitDevice }: { ws: Workspace; showPairing?: boolean; exitDevice?: string }) {
  const [panel, setPanel] = useState<'local' | 'remote'>(showPairing ? 'remote' : 'local');
  const [adding, setAdding] = useState<PendingDevice | 'manual' | null>(null);
  const [localTab, setLocalTab] = useState<'identity' | 'exit'>(exitDevice ? 'exit' : 'identity');
  const [removal, setRemoval] = useState<Device | null>(null);
  const [networkDevice, setNetworkDevice] = useState<string | null>(null);
  const [networkBusy, setNetworkBusy] = useState(false);
  const policyTrigger = useRef<HTMLButtonElement>(null);
  const snapshot = ws.snapshot;
  const { seconds: pairingSeconds, requests: pending } = usePairing(snapshot);
  const pairingOpen = pairingSeconds > 0;
  const pairingTime = `${Math.floor(pairingSeconds / 60)}:${String(pairingSeconds % 60).padStart(2, '0')}`;
  const ready = snapshot?.engineState === 'ready';
  const busy = Boolean(ws.pending) || networkBusy;
  const disabled = !ready || busy;
  const configuring = snapshot?.devices?.find(device => device.id === networkDevice);
  const heading = useRef<HTMLHeadingElement>(null);
  const pendingPanel = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (showPairing || exitDevice) (pendingPanel.current ?? heading.current)?.focus();
  }, [showPairing, exitDevice]);

  return <div className="devices-view">
    <header className="page-header">
      <div className="page-title-wrap"><h1 ref={heading} tabIndex={-1}>设备管理</h1><Tip text="查看本机资料，配对设备并管理对端连接。" /></div>
      <div className="page-actions">
        <button className="icon-btn" aria-label="刷新设备" disabled={!ws.connected || busy} onClick={() => void ws.refresh()}><Icon name="refresh" /></button>
        {pairingOpen ? <span className="device-pairing-time mono" role="timer" aria-label="配对剩余时间">{pairingTime}</span> : null}
        <button className="btn" disabled={!ws.connected || busy || (!pairingOpen && !ready)} onClick={async () => {
          const result = await ws.setPairingOpen(!pairingOpen);
          if (result.ok && !pairingOpen) setPanel('remote');
        }}>{pairingOpen ? '关闭配对' : '允许配对 10 分钟'}</button>
        <button className="btn primary" disabled={disabled} onClick={() => setAdding('manual')}><Icon name="plus" />添加设备</button>
      </div>
    </header>
    <div className="device-tabs">
      {panel === 'local' ? <div className="device-local-tabs" role="group" aria-label="本机设备分类">
        <button type="button" aria-pressed={localTab === 'identity'} onClick={() => setLocalTab('identity')}>本机资料</button>
        {ws.desktopConnected && <button type="button" aria-pressed={localTab === 'exit'} onClick={() => setLocalTab('exit')}>代理与 TUN</button>}
      </div> : <span />}
      <div className="segmented device-scope" role="group" aria-label="设备范围">
        <button type="button" aria-pressed={panel === 'local'} disabled={networkBusy} onClick={() => { setNetworkDevice(null); setPanel('local'); }}>本机设备</button>
        <button type="button" aria-pressed={panel === 'remote'} onClick={() => setPanel('remote')}>云端设备</button>
      </div>
    </div>
    {panel === 'local' ? <>
      <DeviceSummary ws={ws} />
      <div key={localTab} className="device-pane">
        {localTab === 'exit' ? <DeviceExitView ws={ws} initialDevice={exitDevice} /> : <>
          <Card title="本机资料" tip="点击设备 ID 的前 7 位可复制完整值。">
            <dl className="device-facts device-local-facts">
              <div><dt>设备 ID</dt><dd>{snapshot?.deviceId ? <LocalDeviceId id={snapshot.deviceId} copy={ws.copyDeviceId} /> : '—'}</dd></div>
              <div><dt>运行环境</dt><dd>{ws.web ? 'Docker 服务节点' : ws.desktopConnected ? '桌面客户端' : '网页预览'}</dd></div>
              <div><dt>同步引擎</dt><dd className="mono">{snapshot?.engineVersion || '—'}</dd></div>
              <div><dt>本地 IP</dt><dd className="mono">—</dd></div>
              <div><dt>网络接口</dt><dd>暂未采集</dd></div>
              <div><dt>同步数据端口</dt><dd className="mono">—</dd></div>
            </dl>
          </Card>
          {ws.desktopConnected && <TailnetCard desktopConnected={ws.desktopConnected} />}
        </>}
      </div>
    </> : <div className="device-pane">
      {pairingOpen ? <div ref={pendingPanel} tabIndex={-1}><Card title="待确认设备" action={<button className="btn" onClick={() => void ws.copyDeviceId()}>复制本机设备 ID</button>}>
        {pending?.length ? <ul className="peer-rows">
          {pending.map(device => <li key={device.id}>
            <div className="peer-name"><strong>{device.name || device.id.split('-')[0]}</strong><span className="mono">{device.id.split('-')[0]}</span></div>
            <button className="btn" disabled={disabled} onClick={() => setAdding(device)}>确认设备</button>
          </li>)}
        </ul> : <Blank title={pending ? '等待配对请求' : '待确认设备待读取'}
          detail={pending ? '让对方在添加设备时输入本机设备 ID。' : undefined} />}
      </Card></div> : null}
      <Card title="对端设备" action={snapshot?.devices ? <small>{snapshot.devices.length} 台</small> : undefined}>
        <div className={`device-peer-workspace${configuring ? ' has-policy' : ''}`}>
        {snapshot?.devices?.length ? <ul className="peer-rows">
          {snapshot.devices.map(device => <li key={device.id}>
            <div className="peer-name">
              <strong>{device.name || '设备 ' + device.id.split('-')[0]}</strong>
              <button className="sp-copy mono" aria-label={`复制 ${device.name || '对端'}设备 ID`} title={device.id}
                onClick={() => void ws.copyValue(device.id, '设备 ID')}>{device.id.split('-')[0]}…{device.id.split('-').at(-1)}</button>
            </div>
            <div className="peer-path"><Badge status={deviceStatus(device)} />{device.connected ? <>
              <span title={device.address}>{(device.paths ?? [device.path]).map(nativePathLabel).join(' / ')}</span>
            </> : null}</div>
            <div className="peer-buttons">
              <button className="btn" disabled={disabled} aria-expanded={configuring?.id === device.id}
                aria-controls={configuring?.id === device.id ? 'device-policy-panel' : undefined}
                onClick={event => { policyTrigger.current = event.currentTarget; setNetworkDevice(device.id); }}>管理策略</button>
              <button className="btn" disabled={disabled} onClick={() => void ws.setDevicePaused(device.id, !device.paused)}>{device.paused ? '恢复' : '暂停'}</button>
              <button className="btn danger" disabled={disabled} onClick={() => setRemoval(device)}>移除</button>
            </div>
          </li>)}
        </ul> : <Blank title={snapshot?.devices ? '尚无对端设备' : '设备状态待读取'} detail={snapshot?.devices ? '添加对方的设备 ID 开始配对。' : ws.problem} />}
        {configuring && (ws.web
          ? <ServerPeerPolicy key={configuring.id} device={configuring} refresh={ws.refresh} dismiss={() => { setNetworkDevice(null); policyTrigger.current?.focus(); }} />
          : <DeviceNetworkDialog key={configuring.id} device={configuring} busy={networkBusy} setBusy={setNetworkBusy}
            dismiss={() => { setNetworkDevice(null); policyTrigger.current?.focus(); }} refresh={ws.refresh} />)}
        </div>
      </Card>
    </div>}
    {adding ? <DeviceForm ws={ws} initial={adding === 'manual' ? null : adding} pairingOpen={pairingOpen} dismiss={() => setAdding(null)}
      onAdded={() => { setAdding(null); setPanel('remote'); }} /> : null}
    {removal ? <PeerConfirm title="移除设备" detail={`与「${removal.name || removal.id.split('-')[0]}」的共享将停止。双方已有文件保留。`}
      busy={busy} confirmDisabled={!ready} onCancel={() => setRemoval(null)} onConfirm={async () => {
        const result = await ws.removeDevice(removal.id);
        if (result.ok) setRemoval(null);
        return result;
      }} /> : null}
  </div>;
}
