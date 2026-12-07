import { useEffect, useState } from 'react';
import { formatBytes, nativePathLabel } from './model';
import type { ObservationPage, ObservationQuery, ObservationRecord, ObservationUsage } from './model';
import { desktop } from './runtime';
import './observation.css';

const timeRanges = [
  { label: '最近 15 分钟', duration: 15 * 60_000 },
  { label: '最近 1 小时', duration: 60 * 60_000 },
  { label: '最近 24 小时', duration: 24 * 60 * 60_000 },
  { label: '最近 7 天', duration: 7 * 24 * 60 * 60_000 },
  { label: '最近 14 天', duration: 14 * 24 * 60 * 60_000 },
];

const recordLabels: Record<string, string> = {
  traffic: '链路流量', connected: '检测到连接', disconnected: '连接断开', path_changed: '路径变化',
  gap: '记录缺口', resumed: '恢复采集', diagnostic_started: '诊断已开启', diagnostic_ended: '诊断已结束',
  route_requested: '请求切换', route_applied: '切换设置已写入', route_failed: '切换失败', resources: '进程资源',
  exit_observed: '已核对出口', bridge_opened: '同步桥打开', bridge_closed: '同步桥关闭',
  engine_connected: '引擎已建连', engine_disconnected: '引擎已断开',
};

const reasonLabels: Record<string, string> = {
  source_unavailable: '连接状态暂不可读', sample_boundary: '采样中断或引擎重启', counter_reset: '连接计数归零',
  storage_unavailable: '记录写入中断', event_queue_full: '部分事件缺失', manual: '手动结束', expired: '已到期',
  shutdown: '后台退出', direct: '直出', loopback: '本机环回', 'explicit-proxy': '经显式代理', unknown: '出口未知',
};

export function observedPathLabel(channel?: string, path?: string) {
  if (channel === 'tailnet') {
    if (path === 'direct') return 'Tailnet · 直连';
    if (path === 'derp') return 'Tailnet · DERP';
    if (path === 'peer-relay') return 'Tailnet · Peer Relay';
    return 'Tailnet · 路径未知';
  }
  if (path === 'tcp' || path === 'quic' || path === 'relay') return nativePathLabel(path);
  return channel === 'native' ? '原生 · 路径未知' : '未知';
}

function resourceText(usage?: ObservationUsage) {
  if (!usage) return '未知';
  const number = (value?: number) => value == null ? '—' : formatBytes(value);
  const cpu = usage.cpuMillis == null ? '—' : `${(usage.cpuMillis / 1000).toFixed(1)} s`;
  return `CPU ${cpu} · 内存 ${number(usage.workingSetBytes)} · 读 ${number(usage.readBytes)} / 写 ${number(usage.writtenBytes)}`;
}

function evidenceText(record: ObservationRecord) {
  if (record.kind === 'traffic') return `收 ${formatBytes(record.inBytes ?? 0)} / 发 ${formatBytes(record.outBytes ?? 0)}`;
  if (record.kind === 'resources') return <><div>Go　{resourceText(record.agent)}</div><div>引擎　{resourceText(record.engine)}</div></>;
  return record.reason ? reasonLabels[record.reason] ?? '未知' : '—';
}

export function ObservationHistory({ mode, deviceId, available, commands = desktop }: {
  mode: ObservationQuery['mode']; deviceId?: string; available: boolean;
  commands?: Pick<typeof desktop, 'observationQuery' | 'observationExport'>;
}) {
  const [range, setRange] = useState(mode === 'regular' ? timeRanges[1].duration : timeRanges[0].duration);
  const [windowEnd, setWindowEnd] = useState(() => Date.now());
  const [state, setState] = useState<{ scope: string; page?: ObservationPage; error?: string }>({ scope: '' });
  const [more, setMore] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [feedback, setFeedback] = useState('');
  const scope = `${mode}/${deviceId ?? ''}/${range}/${windowEnd}`;
  const current = state.scope === scope ? state : null;

  useEffect(() => {
    if (!available) return;
    let ignore = false;
    void commands.observationQuery({ mode, deviceId, from: windowEnd - range, to: windowEnd }).then(
      page => { if (!ignore) setState({ scope, page }); },
      () => { if (!ignore) setState({ scope, error: '无法查询本机网络记录。' }); },
    );
    return () => { ignore = true; };
  }, [available, commands, deviceId, mode, range, scope, windowEnd]);

  async function earlier() {
    if (!current?.page?.next || more) return;
    setMore(true);
    setFeedback('');
    try {
      const page = await commands.observationQuery({ mode, deviceId, from: windowEnd - range, to: windowEnd, cursor: current.page.next });
      setState(value => value.scope === scope ? { scope, page } : value);
    } catch {
      setFeedback('无法读取更早的记录。');
    } finally { setMore(false); }
  }

  async function exportRecords() {
    setFeedback('');
    setExporting(true);
    try {
      const count = await commands.observationExport({ mode, deviceId, from: windowEnd - range, to: windowEnd });
      if (count != null) setFeedback(`已导出 ${count} 条记录。`);
    } catch {
      setFeedback('导出失败，请检查目标位置或稍后重试。');
    } finally { setExporting(false); }
  }

  if (!available) return <p className="muted observation-empty">历史记录可在桌面客户端查看。</p>;
  return <div className="observation-history">
    <div className="observation-actions">
      <select className="setting-select" aria-label="记录时间范围" value={range}
        onChange={event => { setRange(Number(event.target.value)); setWindowEnd(Date.now()); setFeedback(''); }}>
        {timeRanges.slice(0, mode === 'regular' ? 4 : 5).map(option => <option key={option.duration} value={option.duration}>{option.label}</option>)}
      </select>
      <button className="btn" type="button" onClick={() => { setWindowEnd(Date.now()); setFeedback(''); }}>刷新记录</button>
      {current?.page?.next ? <button className="btn" type="button" onClick={() => void earlier()} disabled={more}>更早一页</button> : null}
      {mode === 'diagnostic' ? <button className="btn" type="button" disabled={!current?.page || exporting}
        onClick={() => void exportRecords()}>{exporting ? '正在导出' : '导出脱敏 JSONL'}</button> : null}
    </div>
    {mode === 'diagnostic' ? <small className="muted">导出包含组件版本、活动时间、设备代号和网络路径类型。存储缺口会写入导出摘要。</small> : null}
    {feedback ? <p role="status" className="muted">{feedback}</p> : null}
    {current?.page?.gap ? <p role="status" className="muted">部分存储记录存在缺口。</p> : null}
    <div className="network-table-scroll"><table className="network-table">
      <thead><tr>{['时间', '事件', '设备代号', '通道 / 路径', '观测数据'].map(label => <th scope="col" key={label}>{label}</th>)}</tr></thead>
      <tbody>{current?.page?.records.length ? current.page.records.map((item, index) =>
        <tr key={`${item.at}/${item.kind}/${index}`}>
          <td className="mono">{new Date(item.at).toLocaleString('zh-CN', { hour12: false })}</td>
          <td>{recordLabels[item.kind] ?? '网络事件'}</td><td className="mono">{item.device ?? '—'}</td>
          <td>{item.channel ? observedPathLabel(item.channel, item.path) : '—'}</td><td className="mono">{evidenceText(item)}</td>
        </tr>) : <tr><td className="network-empty" colSpan={5}>{current?.error ?? (current ? '当前范围暂无观测记录' : '正在查询网络记录')}</td></tr>}</tbody>
    </table></div>
  </div>;
}
