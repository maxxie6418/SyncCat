import { Fragment, useEffect, useRef, useState } from 'react';
import type { Conflicts } from './useConflicts';
import { navigation } from './layout';
import type { Page } from './layout';
import { engineStatus, spaceStatus } from './model';
import { Badge, Icon } from './ui';
import type { Workspace } from './useWorkspace';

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
  const info = [
    { label: '引擎状态', value: status.label },
    { label: '传输状态', value: ready && !ws.readError && ws.connected
      ? snapshot.transferPaused ? '全局暂停' : `${snapshot.spaces.filter(item => item.paused).length} 个空间暂停` : '未知' },
    { label: 'Device ID', value: snapshot?.deviceId },
    { label: 'SyncCat 版本', value: snapshot?.appVersion },
    { label: '锁定引擎版本', value: snapshot?.expectedEngineVersion },
    { label: '实测引擎版本', value: snapshot?.engineVersion },
  ].flatMap(field => field.value ? [{ label: field.label, value: field.value }] : []);
  const name = snapshot?.deviceName;
  const available = Boolean(name || info.length);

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
    void ws.copyValue(fields.map(field => field.label + '：' + field.value).join('\n'), '本机身份信息');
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
      <span className="identity-row"><span className="node-name"><i className={`indicator tone-${status.tone}`} />{snapshot?.deviceName || '本机节点'}</span>
        <Badge status={{ ...status, label: ready ? '在线' : status.label }} /></span>
      <span className="identity-row"><span className="node-id mono">{snapshot?.deviceId?.split('-')[0] || '身份待读取'}</span>
        {ready ? <span>{snapshot.spaces.length} 个空间</span> : null}</span>
    </button>
    {expanded && available ? <section ref={panel} id="identity-popover" className="identity-popover" role="dialog" aria-label="本机身份详情">
      <header className="identity-popover-head">
        {name ? <button className="copy-name" title="复制设备名称" onClick={() => void ws.copyValue(name, '设备名称')}>{name}</button> : <strong>本机身份</strong>}
        <button type="button" ref={closeButton} className="win-btn" aria-label="关闭本机身份详情" onClick={closePanel}>✕</button>
      </header>
      <div className="identity-fields">{info.map(field => <button key={field.label} title={`复制${field.label}`} onClick={() => void ws.copyValue(field.value, field.label)}>
        <span>{field.label}</span><span className="mono">{field.value}</span>
      </button>)}</div>
      <footer><small>点击名称或条目即可复制</small><button type="button" className="btn primary" onClick={copyAll}>复制全部</button></footer>
    </section> : null}
  </aside>;
}
