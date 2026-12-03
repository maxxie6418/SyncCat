import { useState } from 'react';
import { displayTime, nativePathLabel } from './model';
import type { Device, ExitObservation } from './model';
import { desktop } from './runtime';
import { Blank, Card } from './ui';
import type { Workspace } from './useWorkspace';

const exitLabels = { unknown: '出口未知', 'explicit-proxy': '已连接显式代理', loopback: '本机环回' };
const tailnetLabels = { direct: 'Tailnet 直连', 'peer-relay': 'Tailnet Peer Relay', derp: 'Tailnet DERP' };

function ExitDetails({ ws, device }: { ws: Workspace; device: Device }) {
  const [record, setRecord] = useState<ExitObservation | null>(null);
  const [checking, setChecking] = useState(false);
  const [guide, setGuide] = useState(false);
  const [error, setError] = useState('');
  const primary = device.connections?.[0];
  const active = record && (record.channel || undefined) === device.path &&
    (!primary || record.connectionStarted === primary.startedAt) &&
    (record.channel === 'tailnet' || record.target === (device.address ?? '')) ? record : null;

  async function inspect() {
    setChecking(true);
    setRecord(null);
    setError('');
    setGuide(false);
    try {
      setRecord(await desktop.inspectExit(device.id));
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      setChecking(false);
    }
  }

  return <>
    <div className="device-exit-actions">
      <strong>{active ? exitLabels[active.exit] : '出口待读取'}</strong>
      <button className="btn" disabled={checking || !!ws.pending} onClick={() => void inspect()}>{checking ? '正在核对…' : '核对当前连接'}</button>
    </div>
    {error ? <p className="app-modal-problem" role="alert">{error}</p> : null}
    {record && !active ? <p role="status">连接已有变化，请重新核对。</p> : null}
    {active ? <>
      <dl className="device-facts device-exit-facts">
        <div><dt>同步通道</dt><dd>{active.tailnetTransport ? tailnetLabels[active.tailnetTransport] : nativePathLabel(active.channel || undefined)}</dd></div>
        <div><dt>{active.channel === 'tailnet' ? 'Tailnet 外层目标' : '引擎报告的连接目标'}</dt><dd className="mono">{active.target || active.tailnetRegion || '未知'}</dd></div>
        <div><dt>联网进程</dt><dd className="mono">{active.executable} · PID {active.pid}</dd></div>
        <div><dt>Windows 路由接口</dt><dd>{active.routeInterface || '未知'}</dd></div>
        {active.channel !== 'tailnet' && <div><dt>进程 TCP 套接字</dt><dd>{active.proxySocketMatched ? '已匹配显式代理' : active.tcpSocketMatched ? '已匹配连接目标' : '缺少匹配记录'}</dd></div>}
        <div><dt>Windows 用户代理开关</dt><dd>{active.systemProxy == null ? '未取得' : active.systemProxy ? '已开启' : '已关闭'}</dd></div>
        {active.channel !== 'tailnet' && <div><dt>引擎显式代理</dt><dd className="mono">{active.explicitProxy || '未配置'}</dd></div>}
        <div><dt>核对时间</dt><dd className="mono">{displayTime(active.observedAt)}</dd></div>
      </dl>
      {active.exit === 'loopback' ? <p>本机环回连接可以保持现状。</p> : <>
        <p>{active.exit === 'explicit-proxy'
          ? '已匹配引擎到显式代理的连接。可以保持现有设置。代理后段出口需结合代理客户端记录。'
          : '请在传输期间按进程和连接目标核对代理客户端的出站记录。路由接口和系统代理开关只提供排查线索。'}</p>
        {active.exit === 'explicit-proxy' ? <button type="button" className="btn device-exit-guide" aria-expanded={guide} onClick={() => setGuide(!guide)}>查看直出设置</button> : null}
        {active.exit === 'unknown' || guide ? <div className="device-exit-actions">
          {active.targetIp && active.target !== active.explicitProxy ? <button className="btn" onClick={() => void ws.copyValue(active.targetIp ?? '', '连接目标 IP')}>复制目标 IP</button> : null}
          <button className="btn" onClick={() => void ws.copyValue(active.executable, '联网进程路径')}>复制进程路径</button>
        </div> : null}
        {guide ? <p>在代理客户端核对该进程与原始对端或中继目标。按需要设置该进程或原始目标的直出规则，重连并传输文件后，以客户端出站记录复核。上方连接目标为代理地址时，请以客户端记录的原始目标生成目标规则。</p> : null}
      </>}
    </> : null}
  </>;
}

export function DeviceExitView({ ws }: { ws: Workspace }) {
  const [selected, setSelected] = useState('');
  const connected = (ws.snapshot?.devices ?? []).filter(device => device.connected);
  const device = connected.find(node => node.id === selected) ?? connected[0];
  return <Card title="代理与 TUN">
    {device ? <div className="device-exit-details">
      <label className="app-modal-field">已连接设备
        <select value={device.id} onChange={event => setSelected(event.currentTarget.value)}>
          {connected.map(node => <option key={node.id} value={node.id}>{node.name || node.id.split('-')[0]}</option>)}
        </select>
      </label>
      <ExitDetails key={device.id} ws={ws} device={device} />
    </div> : <Blank title="暂无已连接设备" />}
  </Card>;
}
