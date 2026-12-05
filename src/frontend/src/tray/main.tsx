import { useCallback, useEffect, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { invoke } from '@tauri-apps/api/core';
import logo from '../assets/synccat-logo.svg';
import { trafficRates, useTrafficHistory } from '../EngineActivity';
import { displayTime, engineStatus, engineUptime, formatBytes, spaceStatus } from '../model';
import type { Snapshot, Space, TailnetStatus } from '../model';
import { desktop } from '../runtime';
import { Badge, Icon } from '../ui';
import '../tokens.css';
import './tray.css';

interface Transfer { space: string; path: string; at: string }
interface TrayState extends Snapshot { pausedByTray: boolean; residentMemoryBytes?: number; recent: Transfer[] }
type Action = { action: 'dismiss' | 'quit' } | { action: 'open'; space?: string } | { action: 'pause'; paused: boolean };
type Confirmation = 'restart' | 'quit';

const period = 5_000;
const range = 60_000;
const trayAction = (action: Action) => invoke<void>('tray_action', { action });

const colors = {
  incoming: { label: '下载', symbol: '↓ ', dash: undefined },
  outgoing: { label: '上传', symbol: '↑ ', dash: '6 3' },
  memory: { label: '托盘常驻', symbol: '', dash: '1 3' },
};
type Metric = keyof typeof colors;

function Trend({ samples, rates }: { samples: ReturnType<typeof useTrafficHistory>; rates: ReturnType<typeof trafficRates> }) {
  const end = samples.at(-1)?.time ?? 0;
  const memory = samples.flatMap(sample => end - sample.time <= range && sample.memory != null ? [{ time: sample.time, value: sample.memory }] : []);
  const speedMax = Math.max(1, ...rates.map(rate => Math.max(rate.incoming, rate.outgoing)));
  const memoryMax = Math.max(1, ...memory.map(point => point.value));
  const series = {
    incoming: rates.map(rate => ({ time: rate.time, value: rate.incoming / speedMax })),
    outgoing: rates.map(rate => ({ time: rate.time, value: rate.outgoing / speedMax })),
    memory: memory.map(point => ({ time: point.time, value: point.value / memoryMax })),
  };
  return <section className="tray-trend" id="tray-trend" aria-label="运行趋势">
    <header><strong>运行趋势</strong><small>近 60 秒 · 每 5 秒</small></header>
    {rates.length ? <svg viewBox="0 0 280 70" role="img" aria-label="下载、上传速率与常驻工作集趋势，速率与内存分别标尺">
      <path className="trend-grid" d="M0 16h280M0 36h280M0 56h280" />
      {Object.keys(series).map(key => {
        const metric = key as Metric;
        return <polyline className={`metric-${metric}`} key={key} strokeDasharray={colors[metric].dash}
          points={series[metric].map(point => `${280 * (1 - (end - point.time) / range)},${56 - 40 * point.value}`).join(' ')} />;
      })}
      <text x="0" y="10">{formatBytes(speedMax)}/s</text>
      <text x="280" y="10" textAnchor="end">{memory.length ? formatBytes(memoryMax) : ''}</text>
      <text x="0" y="68">60 秒前</text><text x="280" y="68" textAnchor="end">现在</text>
    </svg> : <p className="tray-empty">等待连续采样</p>}
  </section>;
}

function setupTheme() {
  const dark = window.matchMedia('(prefers-color-scheme: dark)');
  function apply() {
    let preference: string | null = null;
    try { preference = localStorage.getItem('synccat.theme'); } catch { /* Use system colors. */ }
    document.documentElement.dataset.theme = preference === 'light' || preference === 'dark' ? preference : dark.matches ? 'dark' : 'light';
  }
  apply();
  dark.addEventListener('change', apply);
  window.addEventListener('storage', apply);
}

function TrayMenu() {
  const [snapshot, setSnapshot] = useState<TrayState | null>(null);
  const [readError, setReadError] = useState('');
  const [actionError, setActionError] = useState('');
  const [about, setAbout] = useState(false);
  const [tailnet, setTailnet] = useState<TailnetStatus | null>(null);
  const [trend, setTrend] = useState(false);
  const [confirm, setConfirm] = useState<Confirmation | null>(null);
  const [operation, setOperation] = useState('');
  const working = useRef(false);
  const reading = useRef(false);
  const generation = useRef(0);
  const panel = useRef<HTMLElement>(null);
  const cancelButton = useRef<HTMLButtonElement>(null);
  const confirmationTrigger = useRef<HTMLButtonElement | null>(null);

  const samples = useTrafficHistory(snapshot, snapshot?.residentMemoryBytes);
  const rates = trafficRates(snapshot, samples, undefined, range);
  const latest = rates.at(-1);
  const ready = snapshot?.engineState === 'ready' && !readError;
  const paused = Boolean(snapshot?.pausedByTray);
  const spaces = snapshot?.spaces ?? [];
  const canPause = spaces.some(space => !space.paused);
  const status = operation === '重启中' ? { label: operation, tone: 'active' as const }
    : ready && paused ? { label: canPause ? '部分传输暂停' : '传输已暂停', tone: 'warning' as const } : engineStatus(snapshot, readError, true);
  const byId = new Map(spaces.map(space => [space.id, space]));
  const tasks = ready ? spaces.filter(space => ['active', 'warning', 'error'].includes(spaceStatus(space).tone)) : [];
  const recent = ready ? snapshot?.recent.filter(item => byId.has(item.space)) ?? [] : [];

  const refresh = useCallback(async () => {
    const version = generation.current;
    try {
      const state = await invoke<TrayState>('tray_state');
      if (version !== generation.current) return;
      setSnapshot(state);
      setReadError('');
    } catch (error) {
      if (version !== generation.current) return;
      setReadError(String(error));
      setSnapshot(null);
    }
  }, []);

  useEffect(() => {
    async function poll() {
      if (document.hidden || working.current || reading.current) return;
      reading.current = true;
      try { await refresh(); } finally { reading.current = false; }
    }
    void poll();
    const timer = window.setInterval(poll, period);
    document.addEventListener('visibilitychange', poll);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', poll);
    };
  }, [refresh]);

  useEffect(() => { panel.current?.focus(); }, []);
  useEffect(() => { if (confirm) cancelButton.current?.focus(); }, [confirm]);

  function cancelConfirmation() {
    setConfirm(null);
    requestAnimationFrame(() => confirmationTrigger.current?.focus());
  }

  async function run(label: string, execute: () => Promise<unknown>, reload = false) {
    if (working.current) return;
    working.current = true;
    ++generation.current;
    setActionError('');
    setOperation(label);
    try { await execute(); } catch (error) { setActionError(String(error)); }
    finally {
      if (reload) await refresh();
      working.current = false;
      setOperation('');
    }
  }

  function showAbout() {
    setAbout(!about);
    setConfirm(null);
    if (!about) void desktop.tailnetStatus().then(setTailnet, () => setTailnet(null));
  }

  const readings: Record<Metric, string> = {
    incoming: latest ? formatBytes(latest.incoming) + '/s' : '—',
    outgoing: latest ? formatBytes(latest.outgoing) + '/s' : '—',
    memory: ready && snapshot.residentMemoryBytes != null ? formatBytes(snapshot.residentMemoryBytes) : '—',
  };

  function row(space: Space, item?: Transfer, key = space.id) {
    return <li key={key} className="tray-row">
      <button className="tray-task" disabled={Boolean(operation)} title={item?.path ?? space.label}
        onClick={() => void run('正在打开', () => trayAction({ action: 'open', space: space.id }))}>
        <Icon name={item ? 'file' : space.paused ? 'pause' : 'refresh'} />
        <span><strong>{item ? item.path.split(/[\\/]/).at(-1) : space.label}</strong>
          <small>{item ? space.label : '同步空间'}</small></span>
        <span className="tray-task-status"><Badge status={item ? { label: '已接收', tone: 'good' } : spaceStatus(space)} />
          {item ? <small>{displayTime(item.at)}</small> : null}</span>
      </button>
      <button className="tray-directory" disabled={Boolean(operation)} title="打开本机目录" aria-label={`打开 ${space.label} 的本机目录`}
        onClick={() => void run('正在打开目录', () => desktop.open(space.id))}><Icon name="folder" /></button>
    </li>;
  }

  return <main className="tray-panel" ref={panel} tabIndex={-1} aria-label="SyncCat 托盘菜单" onKeyDown={event => {
    const key = event.key;
    if (key === 'Escape') {
      event.preventDefault();
      if (confirm) cancelConfirmation();
      else void trayAction({ action: 'dismiss' });
      return;
    }
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(key)) return;
    const buttons = Array.from(event.currentTarget.querySelectorAll<HTMLButtonElement>('button:not(:disabled)'));
    const current = buttons.findIndex(button => button === document.activeElement);
    let next = key === 'ArrowUp' ? current - 1 : current + 1;
    if (key === 'Home') next = 0;
    if (key === 'End' || next < 0) next = buttons.length - 1;
    event.preventDefault();
    buttons[next % buttons.length]?.focus();
  }}>
    <header className="tray-header">
      <button className="tray-brand" aria-label={about ? '返回托盘菜单' : '关于 SyncCat'} aria-pressed={about} onClick={showAbout}>
        <img src={logo} alt="" />
      </button>
      <div className="tray-heading"><strong>{about ? '关于 SyncCat' : 'SyncCat'}{!about && snapshot ? <small> {snapshot.appVersion}</small> : null}</strong>
        {!about && ready ? <span>服务运行 {engineUptime(snapshot)}</span> : null}</div>
      {!about ? <span role="status"><Badge status={status} /></span> : null}
      <button className="tray-dismiss" aria-label="关闭托盘菜单" onClick={() => void trayAction({ action: 'dismiss' })}>×</button>
    </header>
    {about ? <div className="tray-about"><p>在自己的设备间同步文件和文件夹。</p><dl>
      <div><dt>应用版本</dt><dd>{snapshot?.appVersion || '—'}</dd></div>
      <div><dt>同步引擎</dt><dd>Syncthing {snapshot?.engineVersion || snapshot?.expectedEngineVersion || ''}</dd></div>
      <div><dt>引擎许可</dt><dd>MPL-2.0</dd></div>
      <div><dt>组网方式</dt><dd>{tailnet?.state === 'connected' ? '原生 / Tailnet' : tailnet ? '原生同步' : '—'}</dd></div>
      <div><dt>当前设备</dt><dd>{snapshot?.deviceName || '—'}</dd></div>
    </dl></div> : <>
      <div className="tray-queue-title"><strong>最近队列</strong><small>{ready ? `${tasks.length} 项任务 · ${recent.length} 项已接收` : ''}</small></div>
      <section className={`tray-queue-stage${trend && !confirm ? ' has-trend' : ''}`}>
        <ol className="tray-queue" aria-label="最近同步队列">
          {tasks.map(space => row(space))}
          {recent.map((item, index) => row(byId.get(item.space)!, item, `${item.space}-${index}`))}
          {!tasks.length && !recent.length ? <li className="tray-empty">{ready ? '暂无同步任务' : '等待读取任务状态'}</li> : null}
        </ol>
        {trend && !confirm ? <Trend samples={samples} rates={rates} /> : null}
      </section>
      <footer className="tray-footer">
        {actionError || readError || snapshot?.error ? <div className="tray-error" role="alert">{actionError || readError || snapshot?.error}</div> : null}
        {confirm ? <div className="tray-confirm" role="group" aria-label={confirm === 'restart' ? '重启服务确认' : '退出确认'}>
          <strong>{confirm === 'restart' ? '重启同步服务？' : '退出 SyncCat？'}</strong>
          <p>{confirm === 'restart' ? '传输会短暂停止，服务启动后重新连接设备。' : '退出后，本机后台同步会停止。重新打开 SyncCat 后继续同步。'}</p>
          <div><button ref={cancelButton} onClick={cancelConfirmation}>取消</button>
            <button className="primary" onClick={() => {
              const restarting = confirm === 'restart';
              setConfirm(null);
              void run(restarting ? '重启中' : '正在退出', restarting ? desktop.restart : () => trayAction({ action: 'quit' }), restarting);
            }}>{confirm === 'restart' ? '确认重启' : '退出应用'}</button></div>
        </div> : <>
          <div className="tray-metrics">
            {Object.entries(colors).map(([key, metric]) => <button key={key} className={`metric-${key}`} aria-expanded={trend}
              aria-controls={trend ? 'tray-trend' : undefined} title={key === 'memory' ? '桌面宿主、Go 后台和引擎的工作集之和' : `${metric.label} · ${trend ? '收起' : '查看'}运行趋势`}
              onClick={() => setTrend(current => !current)}><small>{metric.label}</small><b>{metric.symbol}{readings[key as Metric]}</b></button>)}
          </div>
          <div className="tray-actions">
            <button className="primary" disabled={Boolean(operation)} onClick={() => void run('正在打开', () => trayAction({ action: 'open' }))}>
              <Icon name="monitor" />打开主窗口</button>
            <button disabled={Boolean(operation) || !ready || (!paused && !canPause)}
              onClick={() => void run(paused ? '正在恢复' : '正在暂停', () => trayAction({ action: 'pause', paused: !paused }), true)}>
              <Icon name={paused ? 'play' : 'pause'} />{operation === '正在恢复' || operation === '正在暂停' ? operation : paused ? '恢复传输' : '暂停传输'}</button>
            <button disabled={Boolean(operation)} onClick={event => { confirmationTrigger.current = event.currentTarget; setConfirm('restart'); }}>
              <Icon name="refresh" />{operation === '重启中' ? operation : '重启服务'}</button>
          </div>
          <button className="tray-quit" disabled={Boolean(operation)} onClick={event => { confirmationTrigger.current = event.currentTarget; setConfirm('quit'); }}>
            退出 SyncCat</button>
        </>}
      </footer>
    </>}
  </main>;
}

setupTheme();
createRoot(document.getElementById('root')!).render(<TrayMenu />);
