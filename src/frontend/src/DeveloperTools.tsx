import { useEffect, useState } from 'react';
import { displayTime } from './model';
import { ObservationHistory, observationReason } from './ObservationHistory';
import { peerName } from './Topology';
import { Badge, Card } from './ui';
import type { Workspace } from './useWorkspace';

function RemainingTime({ expiresAt }: { expiresAt: number }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);
  const seconds = Math.max(0, Math.ceil((expiresAt - now) / 1000));
  return <span className="mono" role="timer">{Math.floor(seconds / 60)}:{String(seconds % 60).padStart(2, '0')}</span>;
}

export function DeveloperTools({ ws }: { ws: Workspace }) {
  const devices = ws.snapshot?.devices ?? [];
  const observation = ws.snapshot?.observation;
  const session = observation?.session;
  const [selected, setSelected] = useState('');
  const [busy, setBusy] = useState(false);
  const activeDevice = devices.find(device => device.id === session?.deviceId);
  const picked = devices.find(device => device.id === selected);
  const lastEnd = observation?.lastEnd;
  const collecting = observation?.gap ? { label: '采样中断', tone: 'warning' as const }
    : { label: '采集中', tone: 'active' as const };
  const sessionStatus = session ? collecting
    : lastEnd?.reason === 'expired' ? { label: '已到期', tone: 'warning' as const }
      : { label: lastEnd ? '已结束' : '未运行', tone: 'neutral' as const };
  const version = ws.snapshot;
  useEffect(() => {
    if (session?.deviceId) setSelected(session.deviceId);
  }, [session?.deviceId]);

  async function change(device: string | null) {
    setBusy(true);
    try {
      await ws.commands.observationChange(device);
      await ws.refresh();
    } catch (error) {
      ws.reportError(typeof error === 'string' ? error : '无法更新本机诊断会话。');
    } finally { setBusy(false); }
  }

  return <div className="developer-tools-view">
    <header className="page-header">
      <div className="page-title-wrap"><h1>网络诊断</h1></div>
      {!!ws.snapshot?.listenerChanged && <small className="muted">引擎监听地址变更 · {new Date(ws.snapshot.listenerChanged).toLocaleString()}</small>}
    </header>
    <Card title="深度网络诊断" tip="采集所选设备的连接、通道切换及本机进程资源数据。可随时结束诊断。"
      action={session ? <RemainingTime key={session.expiresAt} expiresAt={session.expiresAt} /> : null}>
      <div className="diagnostic-controls">
        <label htmlFor="diagnostic-peer">诊断对端</label>
        <select className="setting-select" id="diagnostic-peer" value={session?.deviceId ?? picked?.id ?? ''}
          disabled={Boolean(session) || busy} onChange={event => setSelected(event.target.value)}>
          <option value="">选择对端设备</option>
          {session && !activeDevice ? <option value={session.deviceId}>当前诊断对端</option> : null}
          {devices.map(device => <option key={device.id} value={device.id}>{peerName(device)}</option>)}
        </select>
        {session ? <button className="btn" type="button" disabled={busy} onClick={() => void change(null)}>结束诊断</button>
          : <button className="btn primary" type="button" disabled={busy || !picked || !observation || observation.disabled || ws.snapshot?.engineState !== 'ready'}
            onClick={() => { if (picked) void change(picked.id); }}>开始诊断</button>}
      </div>
      <small className="muted">{!session && (ws.snapshot?.engineState !== 'ready' ? '等待同步引擎就绪。'
        : !observation || observation.disabled ? '网络观测暂不可用。' : !devices.length ? '暂无可选对端。' : '')}
        诊断最长 15 分钟，采样会增加后台开销。</small>
      <div className="diagnostic-status">
        <Badge status={sessionStatus} />
        {session && observation?.gap && <span role="status">{observationReason(observation.gap)}</span>}
        {observation?.at ? <span className="muted">{observation.gap ? '最近尝试' : '最近采样'} {displayTime(new Date(observation.at).toISOString())}</span> : null}
        {!session && lastEnd ? <span className="muted">结束于 {displayTime(new Date(lastEnd.at).toISOString())}</span> : null}
      </div>
      {observation?.writeGap ? <p className="muted" role="status">存储暂不可用，部分诊断记录可能缺失。</p> : null}
    </Card>
    <Card title="诊断记录" tip="CPU 与磁盘数值为观测时的进程累计值。导出时按所选时长回溯，缺失时段会写入导出摘要。">
      <ObservationHistory mode="diagnostic" available={ws.connected} commands={ws.commands}
        deviceId={session?.deviceId ?? picked?.id} sessionStart={session?.startedAt} sessionEnd={lastEnd?.at} />
    </Card>
    {version ? <dl className="diagnostic-versions muted">
      <div><dt>SyncCat</dt><dd>{version.appVersion}</dd></div>
      <div><dt>Syncthing</dt><dd>{version.engineVersion || '未知'}</dd></div>
      {version.tailnetVersion ? <div><dt>tsnet</dt><dd>{version.tailnetVersion}</dd></div> : null}
    </dl> : null}
  </div>;
}
