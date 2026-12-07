import { useState } from 'react';
import { displayTime, exitObservationLabels, isCurrentExitObservation, nativePathLabel, observedTailnetTransport } from './model';
import type { Device, ExitObservation } from './model';
import { desktop } from './runtime';
import { Badge, Blank, Card, Icon } from './ui';
import type { Workspace } from './useWorkspace';

const tailnetLabels = { direct: 'Tailnet 直连', 'peer-relay': 'Tailnet Peer Relay', derp: 'Tailnet DERP' };

function ExitDetails({ ws, device, record, saveRecord }: {
  ws: Workspace; device: Device; record?: ExitObservation; saveRecord: (deviceId: string, value?: ExitObservation) => void;
}) {
  const [checking, setChecking] = useState(false);
  const [guide, setGuide] = useState(false);
  const [error, setError] = useState('');
  const observation = ws.snapshot?.observation;
  const active = isCurrentExitObservation(record, device, observation) ? record : undefined;

  async function inspect() {
    setChecking(true);
    saveRecord(device.id);
    setError('');
    setGuide(false);
    try {
      saveRecord(device.id, await desktop.inspectExit(device.id));
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      setChecking(false);
    }
  }

  const tailnet = device.path === 'tailnet' ? active?.tailnetTransport ?? observedTailnetTransport(device.id, observation) : undefined;
  const channel = tailnet ? tailnetLabels[tailnet] : nativePathLabel(active?.channel || device.path);
  return <section className="device-exit-details" aria-label="所选连接的线路与操作">
    <div className="device-exit-actions">
      <div><small>{device.name || device.id.split('-')[0]} · {channel}</small>
        <h3>{active ? exitObservationLabels[active.exit] : '出口待读取'}</h3></div>
      <button className="btn" disabled={checking || !!ws.pending} onClick={() => void inspect()}>{checking ? '正在核对…' : '核对当前连接'}</button>
    </div>
    <dl className="device-route-diagram">
      <div><dt>主机环境</dt><dd>{active?.systemProxy == null ? '系统代理待读取' : active.systemProxy ? '系统代理已开启' : '系统代理已关闭'}</dd></div>
      <Icon name="next" />
      <div><dt>同步通道</dt><dd>{channel}</dd></div>
      <Icon name="next" />
      <div><dt>本机出口</dt><dd>{active ? exitObservationLabels[active.exit] : '待读取'}</dd></div>
    </dl>
    {error ? <p className="app-modal-problem" role="alert">{error}</p> : null}
    {record && !active ? <p role="status">连接已有变化，请重新核对。</p> : null}
    {active ? <>
      <dl className="device-facts device-exit-facts">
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
  </section>;
}

export function DeviceExitView({ ws, initialDevice, records, saveRecord }: {
  ws: Workspace; initialDevice?: string; records: Record<string, ExitObservation | undefined>;
  saveRecord: (deviceId: string, value?: ExitObservation) => void;
}) {
  const [selected, setSelected] = useState(initialDevice ?? '');
  const connected = (ws.snapshot?.devices ?? []).filter(device => device.connected);
  const device = connected.find(node => node.id === selected) ?? connected[0];
  return <Card title="本机同步线路" tip="同步通道与本机出口分别显示。选择连接后可以核对本机出口。">
    {device ? <div className="device-exit-workspace">
      <div className="device-exit-picker" role="group" aria-label="已连接设备">
        <small>已连接设备</small>
        {connected.map(node => <button key={node.id} type="button" className="btn" aria-pressed={node.id === device.id} onClick={() => setSelected(node.id)}>
          <strong>{node.name || node.id.split('-')[0]}</strong><Badge status={{ label: nativePathLabel(node.path), tone: 'neutral' }} />
        </button>)}
      </div>
      <ExitDetails key={device.id} ws={ws} device={device} record={records[device.id]} saveRecord={saveRecord} />
    </div> : <Blank title="暂无已连接设备" />}
  </Card>;
}
