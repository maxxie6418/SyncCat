import { Fragment, useEffect, useRef, useState } from 'react';
import type { Conflicts } from './useConflicts';
import { navigation } from './layout';
import type { Page } from './layout';
import { engineStatus, spaceStatus } from './model';
import { Badge, Icon } from './ui';
import type { Workspace } from './useWorkspace';

import type { Snapshot } from './model';
import { desktop } from './runtime';
import { useResourceQuery } from './web/consoleState';
import { webNetwork } from './web/requests';

function syncLabel(snapshot: Snapshot) {
  const { spaces, transferPaused } = snapshot;
  if (transferPaused) return '已暂停';
  if (!spaces.length) return '暂无空间';
  const states = spaces.map(spaceStatus);
  if (states.some(state => state.tone === 'error')) return '空间异常';
  if (spaces.every(space => space.paused)) return '已暂停';
  if (spaces.some(space => space.paused)) return '部分暂停';
  if (spaces.some(space => space.state === 'syncing')) return '同步中';
  return states.find(state => state.tone !== 'good')?.label ?? '空闲';
}

export function Sidebar({ ws, page, navigate, conflicts }: { conflicts?: Conflicts; ws: Workspace, page: Page, navigate: (page: Page) => void }) {
  const { snapshot } = ws;
  const count = conflicts?.items.length;
  const items = navigation.filter(item => ws.web || !('webOnly' in item));
  const currentTitle = items.find(item => item.id === page)?.title;
  const status = engineStatus(snapshot, ws.readError, ws.connected);
  const ready = snapshot?.engineState === 'ready';
  const problems = ready ? snapshot.spaces.filter(space => spaceStatus(space).tone === 'error').length : 0;
  const navStatus = problems ? { tone: 'error' as const, label: `${problems} 异常` } : { ...status, label: ready ? '正常' : status.label };
  const [menuOpen, setMenuOpen] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const sidebar = useRef<HTMLElement>(null);
  const menuButton = useRef<HTMLButtonElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLElement>(null);
  const closeButton = useRef<HTMLButtonElement>(null);
  const online = ready && ws.connected && !ws.readError;
  const badge = { ...status, label: online ? '在线' : status.label };
  const network = ws.web ? webNetwork : desktop;
  const tailnet = useResourceQuery(online ? network.tailnetStatus : null, 15000);
  const address = online && tailnet.value?.state === 'connected' ? tailnet.value.address : undefined;
  const tailnetLabel = address || (!online || tailnet.error ? 'Tailnet 未知'
    : !tailnet.value ? '正在读取' : 'Tailnet 未连接');
  const localIPs = [...new Set(snapshot?.localInterfaces?.flatMap(item => item.addresses))].join('、');
  const info = [
    { label: 'Device ID', value: snapshot?.deviceId },
    { label: '本地 IP', value: localIPs },
    { label: 'Tailscale IP', value: address },
    { label: 'SyncCat 版本', value: snapshot?.appVersion },
    { label: 'Syncthing 版本', value: snapshot?.engineVersion },
    ...(snapshot?.expectedEngineVersion && snapshot.expectedEngineVersion !== snapshot.engineVersion
      ? [{ label: '锁定引擎版本', value: snapshot.expectedEngineVersion }] : []),
    { label: 'Tailscale 版本', value: snapshot?.tailnetVersion },
    { label: '服务端口', value: snapshot?.dataPorts?.join('、') },
    ...(ws.desktopConnected && !ws.web ? [{ label: '配置目录', value: snapshot?.configDirectory }] : []),
  ];
  const name = snapshot?.deviceName;
  const available = Boolean(name || info.some(field => field.value));
  const [copied, setCopied] = useState('');
  const feedback = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(feedback.current), []);

  async function copyField(value: string, label: string) {
    if (await ws.copyValue(value, label)) {
      window.clearTimeout(feedback.current);
      setCopied(label);
      feedback.current = window.setTimeout(() => setCopied(''), 500);
    }
  }

  function closePanel() {
    setExpanded(false);
    trigger.current?.focus();
  }
  useEffect(() => {
    if (!expanded) return;
    if (!available) { setExpanded(false); return; }
    closeButton.current?.focus({ preventScroll: true });
    function outside(event: Event) {
      if (event.target instanceof Node && !panel.current?.contains(event.target) && !trigger.current?.contains(event.target)) setExpanded(false);
    }
    function escape(event: KeyboardEvent) {
      if (event.key === 'Escape') { event.preventDefault(); closePanel(); }
    }
    document.addEventListener('pointerdown', outside);
    document.addEventListener('focusin', outside);
    document.addEventListener('keydown', escape);
    return () => {
      document.removeEventListener('pointerdown', outside);
      document.removeEventListener('focusin', outside);
      document.removeEventListener('keydown', escape);
    };
  }, [expanded, available]);

  function copyAll() {
    const fields = name ? [{ label: '设备名称', value: name }, ...info] : info;
    void ws.copyValue(fields.filter(field => field.value).map(field => field.label + '：' + field.value).join('\n'), '本机身份信息');
  }
  function closeMenu() {
    setMenuOpen(false);
    menuButton.current?.focus();
  }

  useEffect(() => {
    if (!menuOpen) return;
    function outside(event: Event) {
      if (event.target instanceof Node && !sidebar.current?.contains(event.target)) setMenuOpen(false);
    }
    document.addEventListener('pointerdown', outside);
    document.addEventListener('focusin', outside);
    return () => {
      document.removeEventListener('pointerdown', outside);
      document.removeEventListener('focusin', outside);
    };
  }, [menuOpen]);

  return <aside className="sidebar" ref={sidebar} onKeyDown={event => {
    if (event.key === 'Escape' && menuOpen) closeMenu();
  }}>
    {ws.web ? <button type="button" className="mobile-nav-toggle btn" ref={menuButton}
      aria-label={`页面导航，当前页面：${currentTitle}`}
      aria-expanded={menuOpen} aria-controls="primary-navigation" onClick={() => setMenuOpen(open => !open)}>
      <span>{currentTitle}</span><Icon name="next" />
    </button> : null}
    <nav id="primary-navigation" aria-label="主导航" data-open={menuOpen}><div className="nav-list">{items.map((item, index) => <Fragment key={item.id}>
      {item.group !== items[index - 1]?.group ? <div className="nav-label">{item.group}</div> : null}
      <button type="button" aria-current={page === item.id ? 'page' : undefined} className="nav-item" onClick={() => {
        if (menuOpen) closeMenu();
        navigate(item.id);
      }}>
        <span>{item.title}</span>
        {item.id === 'recovery' && count ? <span aria-hidden="true" title="近期活动中确认仍待处理的冲突">
          <Badge status={{ tone: 'warning', label: String(count) + (conflicts?.partial ? '+' : '') }} />
        </span> : null}
        {item.id === 'overview' ? <Badge status={navStatus} /> : null}
      </button>
    </Fragment>)}</div></nav>
    <button type="button" className="identity" ref={trigger} aria-label="本机身份详情" aria-haspopup="dialog"
      aria-controls={expanded ? 'identity-popover' : undefined} aria-expanded={expanded} disabled={!available} onClick={() => {
        setMenuOpen(false);
        setExpanded(value => !value);
      }}>
      <span className="identity-row"><span className="node-name"><i className={`indicator tone-${status.tone}`} /><span title={name}>{name || '本机节点'}</span></span>
        <Badge status={badge} /></span>
      <span className="identity-row"><span className="node-id mono" title={tailnetLabel}>{tailnetLabel}</span>
        <span>{online && ws.currentObservation ? syncLabel(snapshot) : '状态未知'}</span></span>
    </button>
    {expanded && available ? <section ref={panel} id="identity-popover" className="identity-popover" role="dialog" aria-label="本机身份详情">
      <header className="identity-popover-head">
        {name ? <button className="copy-name" type="button" title={`复制设备名称：${name}`} onClick={() => void copyField(name, '设备名称')}>
          <span>{name}</span><Badge status={badge} /><Icon name="copy" />
        </button> : <strong>本机身份</strong>}
        <button type="button" ref={closeButton} className="win-btn" aria-label="关闭本机身份详情" onClick={closePanel}>✕</button>
      </header>
      <div className="identity-fields">{info.map(({ label, value }) => <button key={label} type="button"
        disabled={!value} title={value ? `复制${label}：${value}` : undefined} className={copied === label ? 'copied' : ''}
        onClick={() => value && void copyField(value, label)}>
        <span>{label}</span><span className="mono">{value || '—'}</span><Icon name="copy" />
      </button>)}</div>
      <footer><small>点击名称或任意条目即可复制</small><button type="button" className="btn primary" onClick={copyAll}>复制全部</button></footer>
    </section> : null}
  </aside>;
}
