import { NodeTunnel } from './sharing/Connection';
import { useNodeRole } from './NodeRole';
import { PeerStats } from './NativeTools';
import { NetworkInterfaces } from './NetworkInterfaces';
import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import type { FormEvent, ReactNode } from 'react';
import { Modal } from './Modal';
import { DeviceExitView } from './DeviceExitView';
import { DeviceNetworkDialog } from './DeviceNetworkDialog';
import { usePeerActions } from './PeerSessions';
import { resourceRates } from './EngineActivity';
import type { useTrafficHistory } from './EngineActivity';
import { deviceEvidence, deviceSyncStatus, displayTime, engineStatus, engineUptime, formatBytes, tailnetPresenceStatus } from './model';
import type { Device, ExitCheck, PendingDevice, ResourceHour } from './model';
import { PeerConfirm, useInvalidation } from './PeerConfirm';
import { shareStatus } from './spaceProgress';
import { TailnetCard } from './TailnetCard';
import { Badge, Blank, Card, Icon, Tip } from './ui';
import type { Workspace } from './useWorkspace';
import { usePairing } from './usePairing';

function TailnetPresenceBadge({ device }: { device: Device }) {
  const status = tailnetPresenceStatus(device);
  if (device.tailnetAutoBlocked) return <small>Tailnet 已手动解绑</small>;
  if (!status) return device.tailnetBound === false ? <small>Tailnet 未绑定</small> : null;
  const probe = device.tailnetProbe;
  return <>
    <Badge status={status} />
    {device.tailnetAutoBound && <small>Tailnet 已自动关联</small>}
    {probe === 'checking' ? <span role="status">Tailnet 探查中</span> : null}
    {probe === 'unconfirmed' ? <span>Tailnet 探查未确认可达</span> : null}
  </>;
}

function ResourceTrends({ ws }: { ws: Workspace }) {
  const trend = ws.snapshot?.observation?.resources;
  const metrics = [
    ['cpu', 'CPU', (value: number) => value.toFixed(1) + '%'],
    ['memory', '驻留内存', formatBytes],
    ['read', ws.web ? '磁盘读取' : '进程读取', (value: number) => formatBytes(value) + '/s'],
    ['write', ws.web ? '磁盘写入' : '进程写入', (value: number) => formatBytes(value) + '/s'],
  ] as const;
  const hours = trend?.hours ?? [];
  const seconds = trend?.mean.seconds ?? 0;
  const time = (at: number) => new Date(at).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' });
  return <Card title="引擎资源趋势" tip="最近 24 小时按小时汇总，每分钟采样。仅计算有效时段，空白表示缺少数据。服务重启后重新累计。CPU 100% 相当于占用一个逻辑核。"
    action={<small className="muted mono">近 24 小时 · 有效 {Math.floor(seconds / 60)} 分钟</small>}>
    {trend && seconds > 0 ? <div className="resource-history">
      {metrics.map(([key, label, format]) => {
        const peak = Math.max(1, ...hours.map(hour => hour[key] ?? 0));
        const mean = trend.mean[key];
        return <div className="resource-series" key={key}>
          <span>{label}</span>
          <div className="resource-hours" role="img" aria-label={label + '每小时均值'}>
            {hours.map((hour: ResourceHour) => {
              const value = hour[key];
              const title = time(hour.at) + ' – ' + time(hour.at + 3600000) + ' · ' + (value == null ? '无样本' : format(value));
              return <span key={hour.at} title={title}>{value != null &&
                <i style={{ height: Math.max(6, 100 * value / peak) + '%' }} />}</span>;
            })}
          </div>
          <span className="mono">均值 {mean == null ? '未知' : format(mean)}</span>
        </div>;
      })}
      <div className="resource-axis mono"><span>{time(hours[0].at)}</span><span>12 小时前</span><span>{time(trend.mean.at)}</span></div>
    </div> : <small className="muted">{ws.snapshot?.observation?.disabled ? '常规观测已关闭' : '等待连续的分钟样本'}</small>}
  </Card>;
}

function DeviceSummary({ ws, samples, rename, roleLabel }: { roleLabel: string; ws: Workspace; samples: ReturnType<typeof useTrafficHistory>; rename: ReactNode }) {
  const { snapshot } = ws;
  const name = snapshot?.deviceName;
  const memory = snapshot?.engineState === 'ready' ? snapshot.engineMemoryBytes : undefined;
  const usage = resourceRates(snapshot, samples);
  const rate = (value?: number) => value == null ? '未知' : formatBytes(value) + '/s';
  return <section className="card device-summary" aria-label="当前设备与资源用量">
    <div className="device-identity">
      <span className="folder-mark"><Icon name="monitor" /></span>
      <div>
        <div className="device-local-name">
          <h2>{name ? <button type="button" title="复制设备名称" className="device-copy-name"
            onClick={() => void ws.copyValue(name, '设备名称')}>{name}</button> : '本机设备'}</h2>
          {rename}
        </div>
        <div className="device-summary-caption">
          <small>{roleLabel} · 同步引擎</small>
          <Badge status={engineStatus(snapshot, ws.readError, ws.connected)} />
        </div>
      </div>
    </div>
    <dl className="device-metrics">
      <div><dt>CPU</dt><dd className="mono">{usage.cpu == null ? '未知' : usage.cpu.toFixed(1) + '%'}</dd></div>
      <div><dt>引擎内存</dt><dd className="mono">{memory == null ? '—' : formatBytes(memory)}</dd></div>
      <div><dt>{ws.web ? '磁盘 I/O' : '进程 I/O'}</dt><dd className="mono device-io"><span>读 {rate(usage.read)}</span><span>写 {rate(usage.write)}</span></dd></div>
    </dl>
  </section>;
}

function LocalDeviceId({ id, copy }: { id: string; copy: () => Promise<boolean> }) {
  const [showFull, setShowFull] = useState(false);
  const dismiss = () => setShowFull(false);

  return <>
    <span className="device-id-actions">
      <button type="button" className="sp-copy mono" aria-label="复制本机设备 ID" title="复制完整设备 ID"
        onClick={() => void copy()}>{id}</button>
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

function PairingIdentity({ ws }: { ws: Workspace }) {
  const [copied, setCopied] = useState<boolean>();
  const id = ws.snapshot?.deviceId;
  useEffect(() => {
    if (copied === undefined) return;
    const timer = window.setTimeout(() => setCopied(undefined), 3600);
    return () => window.clearTimeout(timer);
  }, [copied]);
  return <div className="pairing-identity">
    <div>
      <button className="btn" type="button" disabled={!id} onClick={async () => setCopied(await ws.copyDeviceId())}>
        复制本机设备 ID
      </button>
      <small role="status">{copied === undefined ? '' : copied ? '已复制' : '请手动复制下方 ID'}</small>
    </div>
    <code className="mono device-id-value">{id || '本机设备 ID 待读取'}</code>
  </div>;
}

function DeviceForm({ ws, initial, requests, dismiss, onAdded }: {
  ws: Workspace; initial: PendingDevice | null; requests?: PendingDevice[]; dismiss: () => void; onAdded: () => void;
}) {
  const { snapshot } = ws;
  const [windowEnd] = useState(snapshot?.pairingClosesAt);
  const [localId] = useState(snapshot?.deviceId);
  const [id, setId] = useState(initial?.id ?? '');
  const [alias, setAlias] = useState('');
  const [error, setError] = useState('');
  const busy = Boolean(ws.pending);
  const current = initial && requests?.find(item => item.id === initial.id);
  const invalid = useInvalidation(!initial ? ''
    : !windowEnd || snapshot?.pairingClosesAt !== windowEnd || Date.now() >= windowEnd
      ? '配对窗口已关闭或已更换，请关闭弹窗后重新核对。'
    : snapshot.deviceId !== localId || !snapshot.devices || !current || current.name !== initial.name
      ? '配对请求已变化或暂时无法确认，请关闭弹窗后重新核对。' : '');
  const blocked = busy || Boolean(invalid) || !id.trim() || snapshot?.engineState !== 'ready';
  const actionLabel = initial ? '确认配对' : '添加设备';
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (blocked || (initial && (!windowEnd || Date.now() >= windowEnd))) return;
    setError('');
    const result = initial
      ? await ws.confirmDevice(initial.id, alias.trim())
      : await ws.addDevice(id.trim(), alias.trim());
    if (result.ok) onAdded();
    else setError(result.error);
  }

  return <Modal title={actionLabel} size="medium" busy={busy} onCancel={dismiss} onSubmit={submit} actions={<>
    <button type="button" className="btn" disabled={busy} onClick={dismiss}>取消</button>
    <button type="submit" className="btn primary" disabled={blocked}>{initial ? '确认配对' : '添加'}</button>
  </>}>
    <label className="app-modal-field">
      对端设备 ID
      <input className="mono" autoComplete="off" spellCheck={false} data-dialog-focus value={id}
        onChange={event => setId(event.target.value)} required disabled={busy} readOnly={Boolean(initial)} />
    </label>
    {initial && <p>对端上报名称　{initial.name || '暂未收到'}</p>}
    <label className="app-modal-field">
      本机备注（可选）
      <input value={alias} onChange={event => setAlias(event.target.value)} maxLength={80} disabled={busy}
        placeholder="仅本机可见，留空使用对端名称" />
    </label>
    {!initial && <PairingIdentity key={ws.snapshot?.deviceId} ws={ws} />}
    <small>{initial ? '确认前请核对对方的完整设备 ID。' : '请对方开启 10 分钟配对窗口，收到请求后核对本机设备 ID 并确认。'}</small>
    {invalid || error ? <p className="app-modal-problem" role="alert">{invalid || error}</p> : null}
  </Modal>;
}

function DeviceRemoval({ ws, device, busy, dismiss }: {
  ws: Workspace; device: Device; busy: boolean; dismiss: () => void;
}) {
  const { snapshot } = ws;
  const current = snapshot?.devices?.find(item => item.id === device.id);
  // Membership includes pending shares. Connection and progress samples can change independently.
  const spaces = snapshot?.spaces.filter(space => space.peers?.some(peer => peer.deviceId === device.id))
    .map(space => [space.id, space.label, space.path]).sort(([a], [b]) => a.localeCompare(b));
  const scope = JSON.stringify([snapshot?.deviceId, spaces]);
  const [original] = useState(scope);
  const invalid = snapshot?.engineState !== 'ready' || !current || current.name !== device.name
    ? '设备已变化或暂时无法确认，请关闭弹窗后重新核对。'
    : scope !== original ? '设备关联的空间已变化，请关闭弹窗后重新核对。' : '';
  return <PeerConfirm title="移除设备"
    detail={`与「${device.name || device.id.split('-')[0]}」的共享将停止。双方已有文件保留。`}
    busy={busy} invalidReason={invalid} onCancel={dismiss} onConfirm={async () => {
      const result = await ws.removeDevice(device.id);
      if (result.ok) dismiss();
      return result;
    }} />;
}

function DeviceSyncConfirm({ ws, device, dismiss }: { ws: Workspace; device: Device; dismiss: () => void }) {
  const [error, setError] = useState('');
  const current = ws.snapshot?.devices?.find(item => item.id === device.id);
  const invalid = useInvalidation(!current || current.name !== device.name || current.paused !== device.paused ||
    ws.snapshot?.engineState !== 'ready' || ws.readError ? '设备状态已变化或暂时无法确认，请关闭后重新核对。' : '');
  const busy = Boolean(ws.pending);
  const title = device.paused ? '恢复同步' : '暂停同步';
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || invalid) return;
    setError('');
    const result = await ws.setDevicePaused(device.id, !device.paused);
    if (result.ok) dismiss();
    else setError(result.error);
  }
  return <Modal title={title} busy={busy} onCancel={dismiss} onSubmit={submit} actions={<>
    <button type="button" className="btn" data-dialog-focus disabled={busy} onClick={dismiss}>取消</button>
    <button type="submit" className="btn primary" disabled={busy || !!invalid}>{title}</button>
  </>}>
    <p>确认{device.paused ? '恢复' : '暂停'}本机与「{device.name || device.id.split('-')[0]}」之间所有共享空间的同步？</p>
    <code className="mono device-id-value">{device.id}</code>
    {invalid || error ? <p role="alert" className="app-modal-problem">{invalid || error}</p> : null}
  </Modal>;
}

// A legacy snapshot has a single, locally configured name. Do not prefill
// a new alias from an effective name that came from the other device.
function localAlias(device: Device) {
  return device.alias ?? (device.reportedName ? '' : device.name);
}

type NameTarget = { id: string; name: string; local: boolean };

function DeviceNameForm({ ws, device, dismiss }: {
  ws: Workspace; device: NameTarget; dismiss: () => void;
}) {
  const [name, setName] = useState(device.name);
  const [error, setError] = useState('');
  const { snapshot } = ws;
  const [localId] = useState(snapshot?.deviceId);
  const peer = snapshot?.devices?.find(item => item.id === device.id);
  const currentName = device.local ? snapshot?.deviceName ?? '' : peer && localAlias(peer);
  const invalid = useInvalidation(snapshot?.engineState !== 'ready' || snapshot.deviceId !== localId || currentName !== device.name
    ? '设备信息已变化或暂时无法确认，请关闭后重新核对。' : '');
  const busy = Boolean(ws.pending);
  const disabled = busy || !!invalid || name.trim() === device.name;
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (disabled) return;
    setError('');
    const result = await ws.renameDevice(device.id, name.trim());
    if (result.ok) dismiss();
    else setError(result.error);
  }

  return <Modal title={device.local ? '修改本机名称' : '修改本机备注'} busy={busy} onCancel={dismiss} onSubmit={submit} actions={<>
    <button type="button" className="btn" disabled={busy} onClick={dismiss}>取消</button>
    <button type="submit" className="btn primary" disabled={disabled}>保存</button>
  </>}>
    {!device.local && <p>对端上报名称　{peer?.reportedName || '暂未收到'} · {device.id.split('-')[0]}</p>}
    <label className="app-modal-field">
      {device.local ? '本机名称' : '本机备注'}
      <input data-dialog-focus value={name} onChange={event => setName(event.target.value)} maxLength={80} disabled={busy || !!invalid} />
    </label>
    <small>{device.local ? '留空恢复系统主机名。对端收到新名称后仍优先显示各自的备注。'
      : '备注只在本机显示。清空后使用对端最近上报的名称，未收到时显示设备 ID。'}</small>
    {invalid || error ? <p className="app-modal-problem" role="alert">{invalid || error}</p> : null}
  </Modal>;
}

const shortConnectionDate = new Intl.DateTimeFormat('zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false });
const fullConnectionDate = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'medium', timeStyle: 'short' });

function ConnectionTime({ value, short }: { value?: string; short?: boolean }) {
  if (!value) return '暂无记录';
  const at = new Date(value);
  if (!Number.isFinite(at.getTime())) return '暂无记录';
  const full = fullConnectionDate.format(at);
  return <time className="mono" dateTime={value} title={short ? full : undefined}>{short ? shortConnectionDate.format(at) : full}</time>;
}

function PeerDetails({ ws, device, samples, dismiss, openSpace }: {
  ws: Workspace; device: Device; samples: ReturnType<typeof useTrafficHistory>; dismiss: () => void; openSpace: (id: string) => void;
}) {
  const snapshot = ws.snapshot;
  const ready = !ws.readError && snapshot?.engineState === 'ready';
  const current = ready ? snapshot.devices?.find(item => item.id === device.id) : undefined;
  const evidence = current && deviceEvidence(current, snapshot, samples);
  const speed = ws.currentObservation && ws.connected && !ws.readError ? evidence?.speed : undefined;
  const spaces = ready ? snapshot.spaces.flatMap(space => {
    const peer = space.peers?.find(item => item.deviceId === device.id);
    return peer ? [{ space, peer }] : [];
  }) : undefined;
  return <Modal className="peer-details" title={device.name || '设备 ' + device.id.split('-')[0]} size="medium" busy={false} onCancel={dismiss}
    onSubmit={event => { event.preventDefault(); dismiss(); }} actions={<>
      <button type="button" className="btn" onClick={() => void ws.copyValue(device.id, '设备 ID')}>复制完整 ID</button>
      <button type="button" className="btn primary" autoFocus onClick={dismiss}>关闭</button>
    </>}>
    <div className="peer-details-status">{current ? <>
      <Badge status={deviceSyncStatus(current)} /><TailnetPresenceBadge device={current} />
    </> : <small>当前设备连接状态未知</small>}</div>
    <dl className="device-facts peer-details-facts">
      <div><dt>设备 ID</dt><dd><code className="mono device-id-value">{device.id}</code></dd></div>
      <div><dt>对端上报名称</dt><dd>{device.reportedName || '暂未收到'}</dd></div>
      <div><dt>本机备注</dt><dd>{localAlias(device) || '未设置'}</dd></div>
      <div><dt>同步引擎版本</dt><dd className="mono">{device.engineVersion ? `Syncthing ${device.engineVersion}` : '暂无记录'}</dd></div>
      <div><dt>引擎资料更新时间</dt><dd><ConnectionTime value={device.engineVersionAt} /></dd></div>
      <div><dt>连接收发速率</dt><dd className="mono">{speed ? `↓ ${formatBytes(speed.incoming)}/s · ↑ ${formatBytes(speed.outgoing)}/s` : '未知'}</dd></div>
      <PeerStats web={ws.web} id={device.id} />
      {!!device.discoveredAt && <div><dt>局域网发现</dt><dd>{new Date(device.discoveredAt).toLocaleString()}</dd></div>}
      <div><dt>最近连接</dt><dd><ConnectionTime value={device.lastConnectedAt} /></dd></div>
      {evidence && <>
        <div><dt>所选通道</dt><dd>{evidence.route}</dd></div>
        <div><dt>同步状态观测时间</dt><dd className="mono">{displayTime(evidence.syncAt) || '暂无记录'}</dd></div>
        <div><dt>实际路径</dt><dd>{evidence.paths}{evidence.pathAt && <> · <time className="mono">{displayTime(evidence.pathAt)}</time></>}</dd></div>
        <div><dt>活跃路径</dt><dd>{evidence.activity}{evidence.trafficAt && <> · <time className="mono">{displayTime(evidence.trafficAt)}</time></>}</dd></div>
      </>}
    </dl>
    <section className="peer-spaces">
      <h3>本机已登记的同步空间</h3>
      {spaces?.length ? <ul>{spaces.map(({ space, peer }) =>
        <li key={space.id}>
          <button type="button" className="text-btn" title={space.id} onClick={() => { dismiss(); openSpace(space.id); }}>
            {space.label || space.id}
          </button>
          <small>{space.paused && '本机已暂停 · '}{shareStatus(!current?.connected && peer.observedAt ? { ...peer, stale: true } : peer)}</small>
        </li>)}</ul> : <small>{spaces ? '暂无与此设备关联的同步空间' : '空间状态待读取'}</small>}
    </section>
  </Modal>;
}

function PeerMore({ disabled, children }: { disabled: boolean; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const close = () => {
    setOpen(false);
    trigger.current?.focus({ preventScroll: true });
  };
  useLayoutEffect(() => {
    const anchor = trigger.current;
    const menu = panel.current;
    if (!open || !anchor || !menu) return;
    if (disabled) { setOpen(false); return; }
    const position = () => {
      const rect = anchor.getBoundingClientRect();
      const height = menu.offsetHeight;
      const top = rect.bottom + height + 12 <= innerHeight ? rect.bottom + 4 : rect.top - height - 4;
      menu.style.top = Math.max(8, Math.min(top, innerHeight - height - 8)) + 'px';
      menu.style.left = Math.max(8, rect.right - menu.offsetWidth) + 'px';
    };
    const outside = (event: Event) => {
      if (event.target instanceof Node && !anchor.contains(event.target) && !menu.contains(event.target)) setOpen(false);
    };
    position();
    menu.querySelector('button')?.focus({ preventScroll: true });
    document.addEventListener('pointerdown', outside);
    document.addEventListener('focusin', outside);
    window.addEventListener('scroll', position, true);
    window.addEventListener('resize', position);
    return () => {
      document.removeEventListener('pointerdown', outside);
      document.removeEventListener('focusin', outside);
      window.removeEventListener('scroll', position, true);
      window.removeEventListener('resize', position);
    };
  }, [disabled, open]);
  return <div className="device-more" onKeyDown={event => {
    if (event.key === 'Escape' && open) { event.preventDefault(); close(); }
  }}>
    <button type="button" ref={trigger} className="btn" disabled={disabled} aria-expanded={open} aria-controls={open ? id : undefined}
      onClick={() => setOpen(!open)}>更多<Icon name="next" /></button>
    {open && <div ref={panel} className="device-more-panel" role="group" aria-label="更多设备操作" id={id}
      onClick={event => { if (event.target instanceof Element && event.target.closest('button')) close(); }}>{children}</div>}
  </div>;
}

export function DevicesView({ ws, showPairing, exitDevice, initialDevice, samples, exitRecords, saveExitRecord, openSpace }: {
  ws: Workspace; showPairing?: boolean; exitDevice?: string; samples: ReturnType<typeof useTrafficHistory>;
  initialDevice?: string;
  openSpace: (id: string) => void;
  exitRecords: Record<string, ExitCheck | undefined>; saveExitRecord: (deviceId: string, record?: ExitCheck) => void;
}) {
  const { state: nodeRole, label: roleLabel } = useNodeRole(ws.web, ws.web || ws.desktopConnected);
  const [panel, setPanel] = useState<'local' | 'remote'>(showPairing || initialDevice && initialDevice !== ws.snapshot?.deviceId ? 'remote' : 'local');
  const [adding, setAdding] = useState<PendingDevice | 'manual' | null>(null);
  const [localTab, setLocalTab] = useState<'identity' | 'exit'>(exitDevice ? 'exit' : 'identity');
  const [removal, setRemoval] = useState<Device | null>(null);
  const [syncChange, setSyncChange] = useState<Device | null>(null);
  const [renaming, setRenaming] = useState<NameTarget | null>(null);
  const [details, setDetails] = useState<Device | null>(() =>
    ws.snapshot?.devices?.find(device => device.id === initialDevice) ?? null);
  const [networkDevice, setNetworkDevice] = useState<string | null>(null);
  const [networkBusy, setNetworkBusy] = useState(false);
  const policyTrigger = useRef<HTMLButtonElement>(null);
  const snapshot = ws.snapshot;
  const { seconds: pairingSeconds, requests: pending } = usePairing(snapshot);
  const pairingOpen = pairingSeconds > 0;
  const pairingTime = `${Math.floor(pairingSeconds / 60)}:${String(pairingSeconds % 60).padStart(2, '0')}`;
  const ready = snapshot?.engineState === 'ready';
  const interfaces = snapshot?.localInterfaces ?? [];
  const peers = snapshot?.devices;
  const connectedCount = peers?.filter(device => !device.paused && device.connected === true).length;
  const knownConnections = peers?.every(device => device.paused || device.connected !== undefined);
  const busy = Boolean(ws.pending) || networkBusy;
  const disabled = !ready || busy;
  const configuring = snapshot?.devices?.find(device => device.id === networkDevice);
  const selectedDetails = details ? snapshot?.devices?.find(device => device.id === details.id) ?? details : null;
  const heading = useRef<HTMLHeadingElement>(null);
  const pendingPanel = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (showPairing || exitDevice) (pendingPanel.current ?? heading.current)?.focus();
  }, [showPairing, exitDevice]);
  useLayoutEffect(() => {
    if (networkDevice && !configuring) setNetworkDevice(null);
    if (!networkDevice && policyTrigger.current) {
      const trigger = policyTrigger.current;
      policyTrigger.current = null;
      if (trigger.isConnected) {
        trigger.scrollIntoView({ block: 'nearest' });
        trigger.focus({ preventScroll: true });
      }
    }
  }, [networkDevice, configuring]);

  const openPeer = usePeerActions();
  return <div className="devices-view">
    <header className="page-header">
      <div className="page-title-wrap"><h1 ref={heading} tabIndex={-1}>设备管理</h1><Tip text="查看本机资料，配对设备并管理对端连接。" /></div>
      <div className="page-actions">
        {openPeer && <button className="btn" type="button" disabled={busy} aria-haspopup="dialog" onClick={() => openPeer({ kind: 'list' })}>
          设备请求{snapshot?.peerRequests ? ' · ' + snapshot.peerRequests : ''}
        </button>}
        <button className="icon-btn" aria-label="刷新设备" title={ws.web ? '刷新设备' : '刷新设备并探查 Tailnet'} disabled={!ws.connected || busy}
          onClick={() => void ws.refresh(ws.desktopConnected)}><Icon name="refresh" /></button>
        {pairingOpen ? <span className="device-pairing-time" role="timer" aria-label="配对剩余时间">配对剩余 <span className="mono">{pairingTime}</span></span> : null}
        <div className="device-pairing-actions" role="group" aria-label="设备配对">
          <button className="btn" disabled={!ws.connected || busy || (!pairingOpen && !ready)} onClick={async () => {
            const result = await ws.setPairingOpen(!pairingOpen);
            if (result.ok && !pairingOpen) setPanel('remote');
          }}>{pairingOpen ? '关闭配对' : '允许配对 10 分钟'}</button>
          <button className="btn primary" disabled={disabled} aria-haspopup="dialog" onClick={() => setAdding('manual')}><Icon name="plus" />添加设备</button>
        </div>
      </div>
    </header>
    <div className="device-tabs">
      <div className="segmented device-scope" role="group" aria-label="设备范围">
        <button type="button" aria-pressed={panel === 'local'} disabled={networkBusy} onClick={() => { setNetworkDevice(null); setPanel('local'); }}>本机</button>
        <button type="button" aria-pressed={panel === 'remote'} onClick={() => setPanel('remote')}>已配对设备</button>
      </div>
    </div>
    {panel === 'local' ? <>
      <DeviceSummary roleLabel={roleLabel} ws={ws} samples={samples} rename={snapshot?.deviceId &&
        <button type="button" className="text-btn" disabled={disabled} aria-haspopup="dialog"
          onClick={() => setRenaming({ id: snapshot.deviceId, name: snapshot.deviceName ?? '', local: true })}>修改本机名称</button>} />
      {ws.desktopConnected && <div className="device-local-tabs" role="group" aria-label="本机设备分类">
        <button type="button" aria-pressed={localTab === 'identity'} onClick={() => setLocalTab('identity')}>本机资料</button>
        <button type="button" aria-pressed={localTab === 'exit'} onClick={() => setLocalTab('exit')}>代理与 TUN</button>
      </div>}
      <div key={localTab} className="device-pane">
        {localTab === 'exit' ? <DeviceExitView ws={ws} initialDevice={exitDevice} records={exitRecords} saveRecord={saveExitRecord} /> : <>
          <Card title="本机资料" tip="点击设备 ID 可复制。">
            <dl className="device-facts device-local-facts">
              <div><dt>设备 ID</dt><dd>{snapshot?.deviceId ? <LocalDeviceId id={snapshot.deviceId} copy={ws.copyDeviceId} /> : '—'}</dd></div>
              <div><dt>运行环境</dt><dd>{ws.web ? 'Docker' : ws.desktopConnected ? 'Windows' : '网页预览'}</dd></div>
              <div><dt>SyncCat 版本</dt><dd className="mono">{snapshot?.appVersion || '—'}</dd></div>
              <div><dt>同步引擎</dt><dd className="mono">{snapshot?.engineVersion || '—'}</dd></div>
              <div><dt>引擎运行时长</dt><dd className="mono">{engineUptime(snapshot)}</dd></div>
              <div><dt>同步数据端口</dt><dd className="mono">{snapshot?.dataPorts?.join('、') || '未知'}</dd></div>
              <div><dt>tsnet 版本</dt><dd className="mono">{snapshot?.tailnetVersion || '未知'}</dd></div>
            </dl>
          </Card>
          <NetworkInterfaces interfaces={interfaces} web={ws.web} copy={ws.copyValue} />
          {(ws.web || ws.desktopConnected) && <TailnetCard connected={ws.connected} web={ws.web} />}
          {nodeRole?.role === 'service' && <NodeTunnel web={ws.web} copy={ws.copyValue} />}
          <ResourceTrends ws={ws} />
        </>}
      </div>
    </> : <div className="device-pane">
      {pairingOpen ? <div ref={pendingPanel} tabIndex={-1}><Card title="待确认设备" tip="只有配对窗口打开时才能确认对方发来的请求。配对后需另行分享空间。"
        action={<button className="btn" disabled={!snapshot?.deviceId} onClick={() => void ws.copyDeviceId()}>复制本机设备 ID</button>}>
        {pending?.length ? <ul className="peer-rows">
          {pending.map(device => <li key={device.id}>
            <div className="peer-name"><strong>{device.name || device.id.split('-')[0]}</strong><span className="mono">{device.id.split('-')[0]}…{device.id.split('-').at(-1)}</span></div>
            <Badge status={{ label: '待本机确认', tone: 'warning' }} />
            <button className="btn" disabled={disabled} aria-haspopup="dialog" onClick={() => setAdding(device)}>确认设备</button>
          </li>)}
        </ul> : <Blank title={pending ? '等待配对请求' : '待确认设备待读取'}
          detail={pending ? '让对方在添加设备时输入本机设备 ID。' : undefined} />}
      </Card></div> : null}
      <Card title="已配对设备" tip="这里列出本机已登记的设备。同步连接由 Syncthing 报告。Tailnet 在线或有回应只说明组网状态，文件传输路径请看实际和活跃记录。"
        action={peers && <small>本机已登记 <span className="mono">{peers.length}</span> 台{knownConnections && <> · 同步已连接 <span className="mono">{connectedCount}</span> 台</>}</small>}>
        <div className={`device-peer-workspace${configuring ? ' has-policy' : ''}`}>
        {peers?.length ? <div className="device-peers">
          <div className="device-peer-head" aria-hidden="true"><span>设备</span><span>同步状态</span><span>实际路径</span><span>操作</span></div>
          <ul className="peer-rows">
          {peers.map(device => {
            const evidence = deviceEvidence(device, snapshot, samples);
            const expanded = configuring?.id === device.id;
            return <li key={device.id} data-selected={expanded}>
            <div className="peer-name">
              <button type="button" className="text-btn peer-details-link" title={device.name || device.id} aria-haspopup="dialog" onClick={() => setDetails(device)}>
                {device.name || '设备 ' + device.id.split('-')[0]}
              </button>
              <span>最近连接 <ConnectionTime value={device.lastConnectedAt} short /></span>
            </div>
            <div className="peer-status"><Badge status={evidence.sync} /></div>
            <div className="peer-path">
              <span title={device.address}><span className="device-path-label">实际路径 </span>{evidence.paths}</span>
              {evidence.links.length > 0 && <span>活跃 {evidence.activity}</span>}
            </div>
            <div className="peer-buttons">
              <button className="btn" disabled={disabled} aria-expanded={expanded}
                aria-controls={expanded ? 'device-policy-panel' : undefined}
                onClick={event => { policyTrigger.current = event.currentTarget; setNetworkDevice(expanded ? null : device.id); }}>管理策略</button>
              <PeerMore disabled={disabled}>
                <button type="button" className="btn" disabled={disabled} aria-haspopup="dialog"
                  onClick={() => setRenaming({ id: device.id, name: localAlias(device), local: false })}>修改备注</button>
                <button type="button" className="btn" disabled={disabled} onClick={() => void ws.copyValue(device.id, '设备 ID')}>复制设备 ID</button>
                <button type="button" className="btn" disabled={disabled} aria-haspopup={ws.web ? undefined : 'dialog'}
                  onClick={() => { if (ws.web) void ws.setDevicePaused(device.id, !device.paused); else setSyncChange(device); }}>{device.paused ? '恢复' : '暂停'}</button>
                <hr />
                <button type="button" className="btn danger" disabled={disabled} aria-haspopup="dialog" onClick={() => setRemoval(device)}>移除</button>
              </PeerMore>
            </div>
          </li>})}
          </ul>
        </div> : <Blank title={peers ? '尚无对端设备' : '设备状态待读取'} detail={peers ? '添加对方的设备 ID 开始配对。' : ws.problem} />}
        {configuring && <DeviceNetworkDialog key={configuring.id} device={configuring} evidence={deviceEvidence(configuring, snapshot, samples)} web={ws.web} busy={networkBusy} setBusy={setNetworkBusy}
          dismiss={() => setNetworkDevice(null)} refresh={ws.refresh} />}
        </div>
      </Card>
    </div>}
    {adding ? <DeviceForm ws={ws} initial={adding === 'manual' ? null : adding} requests={pending} dismiss={() => setAdding(null)}
      onAdded={() => { setAdding(null); setPanel('remote'); }} /> : null}
    {renaming ? <DeviceNameForm ws={ws} device={renaming} dismiss={() => setRenaming(null)} /> : null}
    {selectedDetails ? <PeerDetails ws={ws} device={selectedDetails} samples={samples} dismiss={() => setDetails(null)} openSpace={openSpace} /> : null}
    {syncChange && <DeviceSyncConfirm ws={ws} device={syncChange} dismiss={() => setSyncChange(null)} />}
    {removal && <DeviceRemoval ws={ws} device={removal} busy={busy} dismiss={() => setRemoval(null)} />}
  </div>;
}
