import { useState } from 'react';
import { canReviewExit, directAddressRule, exitLabel, exitTarget, isCurrentExitObservation, nativePathLabel, observedTailnetTransport } from './model';
import type { Device, ExitCheck } from './model';
import { desktop } from './runtime';
import { Badge, Blank, Card, Icon } from './ui';
import type { Workspace } from './useWorkspace';

const tailnetLabels = { direct: 'Tailnet 直连', 'peer-relay': 'Tailnet Peer Relay', derp: 'Tailnet DERP' };
const observationTime = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'short', timeStyle: 'medium' });

function ReviewExit({ sample, canIdentify, copy, save }: {
  sample: ExitCheck; canIdentify: boolean; copy: Workspace['copyValue']; save: (value: ExitCheck) => void;
}) {
  const [matched, setMatched] = useState(false);
  const [choice, setChoice] = useState<'keep' | 'guide'>();
  const ip = exitTarget(sample);
  const relay = sample.channel === 'relay' || sample.tailnetTransport === 'peer-relay' || sample.tailnetTransport === 'derp';
  const explicit = sample.exit === 'explicit-proxy';
  if (sample.exit === 'loopback') return <p>这条连接只经过本机环回，无需修改设置。</p>;
  if (sample.manual === 'direct') return <p role="status">已人工核对这次传输为本机直出，可以保持现有设置。{relay && '同步仍使用中继。'}</p>;
  if (sample.manual === 'proxied') return <div className="exit-review">
    <strong>这次传输经代理转发，是否保留当前设置？</strong>
    <div className="device-exit-actions">
      <button type="button" className="btn" aria-pressed={choice === 'keep'} onClick={() => setChoice('keep')}>保留当前代理</button>
      <button type="button" className="btn" aria-expanded={choice === 'guide'} onClick={() => setChoice(choice === 'guide' ? undefined : 'guide')}>查看直出设置</button>
    </div>
    {choice === 'keep' && <p role="status">可以继续使用当前代理，无需更改规则。</p>}
    {choice === 'guide' && <div className="exit-review">
      <p>在代理客户端的规则模式下，选择一种匹配方式，放在通用代理规则之前。SyncCat 不会修改网络配置。</p>
      {ip && <>
        <strong>按{relay ? '中继' : '目标'}地址匹配 · mihomo 示例</strong>
        <div className="exit-copy"><code>{directAddressRule(ip)}</code>
          <button type="button" className="btn" onClick={() => void copy(directAddressRule(ip), '地址规则')}>复制地址规则</button>
        </div>
        <small>该规则影响本机所有应用到此 IP 的连接，地址变化后需更新。{relay && '直出到中继仍会使用同步中继。'}</small>
      </>}
      <strong>按进程路径匹配</strong>
      <div className="exit-copy"><code>{sample.executable}</code>
        <button type="button" className="btn" onClick={() => void copy(sample.executable, '联网进程路径')}>复制进程路径</button>
      </div>
      <small>将完整路径设为 DIRECT 会影响该进程的其他连接。{sample.explicitProxy && '另需核对引擎的 ALL_PROXY 配置。'}</small>
      <p>保存后重建连接并传输文件。重新取样，按新目标核对实际出站为 DIRECT、传输字节增加，并比对接收文件的哈希。</p>
    </div>}
  </div>;

  return <div className="exit-review">
    <strong>{explicit ? '已连接显式代理，后续出口仍待核对' : '核对代理客户端的出站记录'}</strong>
    <p>{sample.channel === 'tailnet' ? '请查 SyncCat 后台的外层连接。Tailnet 直连只描述同步通道。'
      : sample.channel === 'quic' ? 'QUIC 使用 UDP，请查引擎的 UDP 记录。'
      : '系统代理开关和路由接口只能提供线索。'}{relay && '本次目标是中继，请核对中继地址。'}</p>
    <div className="device-exit-actions">
      {ip && <button type="button" className="btn" onClick={() => void copy(ip, '连接目标 IP')}>复制目标 IP</button>}
      <button type="button" className="btn" onClick={() => void copy(sample.executable, '联网进程路径')}>复制进程路径</button>
    </div>
    {!ip || !canIdentify ? <p role="status">{!ip ? '尚未取得可核对的原始目标地址。' : '无法核实主连接、进程或连续观测。'}请在传输期间重新取样，暂保留出口未知。</p> : <>
      <p>在客户端查找同一时段、进程和目标的连接，核对命中规则与实际出站。缺少记录或结果矛盾时保持未知。</p>
      <label className="exit-match"><input type="checkbox" checked={matched} onChange={event => setMatched(event.target.checked)} />
        已核对时间、进程、目标和实际出站，确认传输字节增加</label>
      <div className="device-exit-actions">
        <button type="button" className="btn" disabled={!matched} onClick={() => save({ ...sample, manual: 'direct' })}>记录为本机直出</button>
        <button type="button" className="btn" disabled={!matched} onClick={() => save({ ...sample, manual: 'proxied' })}>记录为代理转发</button>
      </div>
      <small>人工结果仅对应本次取样，保留在当前窗口。重新取样或切换链路后失效。</small>
    </>}
  </div>;
}

function ExitDetails({ ws, device, record, saveRecord }: {
  ws: Workspace; device: Device; record?: ExitCheck; saveRecord: (deviceId: string, value?: ExitCheck) => void;
}) {
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState('');
  const observation = ws.snapshot?.observation;
  const active = isCurrentExitObservation(record, device, observation) ? record : undefined;

  async function inspect() {
    setChecking(true);
    saveRecord(device.id);
    setError('');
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
        <h3>{active ? exitLabel(active) : '出口待读取'}</h3></div>
      <button className="btn" disabled={checking || !!ws.pending} onClick={() => void inspect()}>{checking ? '正在核对…' : record ? '重新取样' : '核对当前连接'}</button>
    </div>
    <dl className="device-route-diagram">
      <div><dt>应用接入</dt><dd>{active?.exit === 'explicit-proxy' ? '已连接显式代理' : active?.exit === 'loopback' ? '本机环回' : active ? '未确认' : '待读取'}</dd></div>
      <Icon name="next" />
      <div><dt>同步通道</dt><dd>{channel}</dd></div>
      <Icon name="next" />
      <div><dt>本次出口</dt><dd>{active ? exitLabel(active) : '待读取'}</dd></div>
    </dl>
    {error ? <p className="app-modal-problem" role="alert">{error}</p> : null}
    {record && !active ? <p role="status">连接或观测已有变化，请重新取样。</p> : null}
    {active ? <>
      <dl className="device-facts device-exit-facts">
        <div><dt>{active.channel === 'tailnet' ? 'Tailnet 外层目标' : '引擎报告的连接目标'}</dt><dd className="mono">{active.target || active.tailnetRegion || '未知'}</dd></div>
        <div><dt>联网进程</dt><dd className="mono">{active.executable} · PID {active.pid}</dd></div>
        <div><dt>Windows 路由接口</dt><dd>{active.routeInterface || '未知'}</dd></div>
        {active.channel !== 'tailnet' && active.channel !== 'quic' && <div><dt>进程 TCP 套接字</dt><dd>{active.proxySocketMatched ? '存在到代理的连接' : active.tcpSocketMatched ? '已匹配连接目标' : '缺少匹配记录'}</dd></div>}
        <div><dt>Windows 用户代理开关</dt><dd>{active.systemProxy == null ? '未取得' : active.systemProxy ? '已开启' : '已关闭'}</dd></div>
        {active.channel !== 'tailnet' && <div><dt>引擎显式代理</dt><dd className="mono">{active.explicitProxy || '未配置'}</dd></div>}
        <div><dt>核对时间</dt><dd className="mono">{observationTime.format(new Date(active.observedAt))}</dd></div>
      </dl>
      <ReviewExit key={active.observedAt} sample={active} copy={ws.copyValue}
        canIdentify={canReviewExit(active, device, observation)}
        save={value => saveRecord(device.id, value)} />
    </> : null}
  </section>;
}

export function DeviceExitView({ ws, initialDevice, records, saveRecord }: {
  ws: Workspace; initialDevice?: string; records: Record<string, ExitCheck | undefined>;
  saveRecord: (deviceId: string, value?: ExitCheck) => void;
}) {
  const connected = (ws.snapshot?.devices ?? []).filter(device => device.connected);
  const [selected, setSelected] = useState(initialDevice ?? connected[0]?.id ?? '');
  const device = selected ? connected.find(node => node.id === selected) : connected[0];
  return <Card title="本机同步线路" tip="同步通道与本机出口分别显示。选择连接后可以核对本机出口。">
    {connected.length ? <div className="device-exit-workspace">
      <div className="device-exit-picker" role="group" aria-label="已连接设备">
        <small>已连接设备</small>
        {connected.map(node => <button key={node.id} type="button" className="btn" aria-pressed={node.id === device?.id} onClick={() => setSelected(node.id)}>
          <strong>{node.name || node.id.split('-')[0]}</strong><Badge status={{ label: nativePathLabel(node.path), tone: 'neutral' }} />
        </button>)}
      </div>
      {device ? <ExitDetails key={device.id} ws={ws} device={device} record={records[device.id]} saveRecord={saveRecord} />
        : <Blank title="所选设备已断开，请选择其他连接" />}
    </div> : <Blank title="暂无已连接设备" />}
  </Card>;
}
