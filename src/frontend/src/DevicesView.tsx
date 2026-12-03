import { useState } from 'react';
import type { FormEvent } from 'react';
import { Modal } from './Modal';
import { DeviceExitView } from './DeviceExitView';
import { DeviceNetworkDialog } from './DeviceNetworkDialog';
import { deviceStatus, nativePathLabel } from './model';
import type { Device, PendingDevice } from './model';
import { PeerConfirm } from './PeerConfirm';
import { TailnetCard } from './TailnetCard';
import { Badge, Blank, Card, Icon } from './ui';
import type { Workspace } from './useWorkspace';
import './devices.css';

function DeviceForm({ ws, initial, dismiss, onAdded }: {
  ws: Workspace; initial: PendingDevice | null; dismiss: () => void; onAdded: () => void;
}) {
  const [id, setId] = useState(initial?.id ?? '');
  const [name, setName] = useState(initial?.name ?? '');
  const [error, setError] = useState('');
  const busy = Boolean(ws.pending);
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !id.trim()) return;
    const result = await ws.addDevice(id.trim(), name.trim());
    if (result.ok) onAdded();
    else setError(result.error);
  }

  return <Modal title="添加设备" size="medium" busy={busy} onCancel={dismiss} onSubmit={submit} actions={<>
    <button type="button" className="btn" disabled={busy} onClick={dismiss}>取消</button>
    <button type="submit" className="btn primary" disabled={busy || !id.trim()}>添加</button>
  </>}>
    <label className="app-modal-field">
      设备 ID
      <input className="mono" autoComplete="off" spellCheck={false} autoFocus value={id} onChange={event => setId(event.target.value)} required disabled={busy} />
    </label>
    <label className="app-modal-field">
      设备名称（可选）
      <input value={name} onChange={event => setName(event.target.value)} maxLength={80} disabled={busy} />
    </label>
    <small>两端都添加对方的设备 ID 后建立连接。</small>
    {error ? <p className="app-modal-problem" role="alert">{error}</p> : null}
  </Modal>;
}

export function DevicesView({ ws }: { ws: Workspace }) {
  const [panel, setPanel] = useState<'local' | 'remote'>('local');
  const [adding, setAdding] = useState<PendingDevice | 'manual' | null>(null);
  const [localTab, setLocalTab] = useState<'identity' | 'exit'>('identity');
  const [removal, setRemoval] = useState<Device | null>(null);
  const [networkDevice, setNetworkDevice] = useState<string | null>(null);
  const snapshot = ws.snapshot;
  const ready = snapshot?.engineState === 'ready';
  const busy = Boolean(ws.pending);
  const disabled = !ready || busy;
  const configured = new Set(snapshot?.devices?.map(device => device.id));
  const pending = snapshot?.pendingDevices?.filter(device => !configured.has(device.id));
  const configuring = snapshot?.devices?.find(device => device.id === networkDevice);

  return <div className="devices-view">
    <header className="page-header">
      <h1>设备管理</h1>
      <div className="page-actions">
        <button className="icon-btn" aria-label="刷新设备" disabled={!ws.desktopConnected || busy} onClick={() => void ws.refresh()}><Icon name="refresh" /></button>
        <button className="btn primary" disabled={disabled} onClick={() => setAdding('manual')}><Icon name="plus" />添加设备</button>
      </div>
    </header>
    <div className="device-tabs">
      {panel === 'local' ? <div className="device-local-tabs" role="group" aria-label="本机设备分类">
        <button type="button" aria-pressed={localTab === 'identity'} onClick={() => setLocalTab('identity')}>本机资料</button>
        <button type="button" aria-pressed={localTab === 'exit'} onClick={() => setLocalTab('exit')}>代理与 TUN</button>
      </div> : <span />}
      <div className="device-segment" role="group" aria-label="设备范围">
        <button type="button" aria-pressed={panel === 'local'} onClick={() => setPanel('local')}>本机设备</button>
        <button type="button" aria-pressed={panel === 'remote'} onClick={() => setPanel('remote')}>云端设备</button>
      </div>
    </div>
    {panel === 'local' ? (localTab === 'exit' ? <DeviceExitView ws={ws} /> : <><Card title={snapshot?.deviceName || '本机设备'}>
      {snapshot?.deviceId ? <dl className="device-facts">
        <div><dt>设备 ID</dt><dd><button className="sp-copy mono" aria-label="复制本机设备 ID" title={snapshot.deviceId} onClick={() => void ws.copyDeviceId()}>{snapshot.deviceId}</button></dd></div>
        <div><dt>同步引擎</dt><dd className="mono">{snapshot.engineVersion || '待读取'}</dd></div>
      </dl> : <Blank title="本机身份待读取" detail={ws.problem} />}
    </Card><TailnetCard desktopConnected={ws.desktopConnected} /></>) : <>
      {pending?.length ? <Card title="待确认设备">
        <ul className="peer-rows">
          {pending.map(device => <li key={device.id}>
            <div className="peer-name"><strong>{device.name || device.id.split('-')[0]}</strong><span className="mono">{device.id.split('-')[0]}</span></div>
            <button className="btn" disabled={disabled} onClick={() => setAdding(device)}>确认设备</button>
          </li>)}
        </ul>
      </Card> : null}
      <Card title="已添加设备" action={snapshot?.devices ? <small>{snapshot.devices.length} 台</small> : undefined}>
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
              <button className="btn" disabled={disabled} onClick={() => setNetworkDevice(device.id)}>通道设置</button>
              <button className="btn" disabled={disabled} onClick={() => void ws.setDevicePaused(device.id, !device.paused)}>{device.paused ? '恢复' : '暂停'}</button>
              <button className="btn danger" disabled={disabled} onClick={() => setRemoval(device)}>移除</button>
            </div>
          </li>)}
        </ul> : <Blank title={snapshot?.devices ? '尚无对端设备' : '设备状态待读取'} detail={snapshot?.devices ? '添加对方的设备 ID 开始配对。' : ws.problem} />}
      </Card>
    </>}
    {configuring && <DeviceNetworkDialog key={configuring.id} device={configuring} dismiss={() => setNetworkDevice(null)} refresh={ws.refresh} />}
    {adding ? <DeviceForm ws={ws} initial={adding === 'manual' ? null : adding} dismiss={() => setAdding(null)}
      onAdded={() => { setAdding(null); setPanel('remote'); }} /> : null}
    {removal ? <PeerConfirm title="移除设备" detail={`与「${removal.name || removal.id.split('-')[0]}」的共享将停止。双方已有文件保留。`}
      busy={busy} confirmDisabled={!ready} onCancel={() => setRemoval(null)} onConfirm={async () => {
        const result = await ws.removeDevice(removal.id);
        if (result.ok) setRemoval(null);
        return result;
      }} /> : null}
  </div>;
}
