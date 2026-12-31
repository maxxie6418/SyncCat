import { useEffect, useId, useRef, useState } from 'react';
import type { KeyboardEvent, ReactNode } from 'react';
import { createPortal } from 'react-dom';
import type { Status } from './model';

const paths = {
  copy: 'M9 9h12v12H9z M5 15H3V3h12v2',
  plus: 'M12 5v14M5 12h14',
  refresh: 'M20 7v5h-5M4 17v-5h5M5.4 8a7.5 7.5 0 0 1 12.4-2L20 9M4 15l2.2 3A7.5 7.5 0 0 0 18.6 16',
  folderOpen: 'm6 14 1.5-2.9A2 2 0 0 1 9.24 10H20a2 2 0 0 1 1.94 2.5l-1.54 6a2 2 0 0 1-1.95 1.5H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H18a2 2 0 0 1 2 2v2',
  aiFolder: 'M18 8h-6l-2-3H5a2 2 0 0 0-2 2v11a2 2 0 0 0 2 2h8M18 11c.5 3.2 1.5 4.3 4 5-2.5.7-3.5 1.8-4 5-.5-3.2-1.5-4.3-4-5 2.5-.7 3.5-1.8 4-5zM19 3v4m-2-2h4',
  folder: 'M3 7a2 2 0 0 1 2-2h5l2 3h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z',
  spaces: 'M4 7h6l2 3h8v9H4zM6 4h6l2 3h6',
  overview: 'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z',
  monitor: 'M3 4h18v13H3zM12 17v3M8 20h8',
  next: 'm9 5 7 7-7 7',
  search: 'M21 21l-4.4-4.4M18 10.5a7.5 7.5 0 1 1-15 0 7.5 7.5 0 0 1 15 0',
  pause: 'M8 5v14M16 5v14',
  play: 'M7 4l12 8-12 8z',
  bell: 'M18 8a6 6 0 0 0-12 0c0 7-3 7-3 9h18c0-2-3-2-3-9M10 21h4',
  mail: 'M3 5h18v14H3zM3 6l9 7 9-7',
  file: 'M6 3h8l4 4v14H6zM14 3v5h4',
  download: 'M12 3v12m-5-5 5 5 5-5M4 16v4h16v-4',
};
export type IconName = keyof typeof paths;

export function Icon({ name }: { name: IconName }) {
  return <svg className="icon" aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round"><path d={paths[name]} /></svg>;
}

export function Badge({ status }: { status: Status }) {
  return <span className={`badge tone-${status.tone}`}><i aria-hidden="true" />{status.label}</span>;
}

export function Card({ title, action, children, tip }: { title: string, action?: ReactNode, children: ReactNode, tip?: string }) {
  return <section className="card"><div className="card-head"><div className="page-title-wrap"><h2>{title}</h2>{tip && <Tip text={tip} />}</div>{action}</div>{children}</section>;
}

export function Tip({ text, children }: { text: ReactNode; children?: ReactNode }) {
  const id = useId();
  const [position, setPosition] = useState<{ left: number; top: number; above: boolean } | null>(null);
  const closing = useRef<number | undefined>(undefined);
  function keepOpen() { window.clearTimeout(closing.current); }
  function hideSoon() {
    // Allow time to cross the gap between the trigger and the selectable tooltip.
    keepOpen();
    closing.current = window.setTimeout(() => setPosition(null), 250);
  }
  function show(element: HTMLElement) {
    keepOpen();
    const rect = element.getBoundingClientRect();
    const above = rect.bottom + 104 > window.innerHeight;
    setPosition({
      left: Math.max(12, Math.min(rect.left, window.innerWidth - 276)),
      top: above ? rect.top - 8 : rect.bottom + 8,
      above,
    });
  }

  const visible = Boolean(position);
  useEffect(() => {
    if (!visible) return;
    const hide = () => setPosition(null);
    function escape(event: globalThis.KeyboardEvent) { if (event.key === 'Escape') hide(); }
    window.addEventListener('scroll', hide, true);
    window.addEventListener('resize', hide);
    window.addEventListener('keydown', escape);
    return () => {
      keepOpen();
      window.removeEventListener('scroll', hide, true);
      window.removeEventListener('resize', hide);
      window.removeEventListener('keydown', escape);
    };
  }, [visible]);

  return <>
    <span className={children ? undefined : 'tip-icon'} aria-label={children ? undefined : '帮助'} aria-describedby={visible ? id : undefined} tabIndex={0}
      onPointerEnter={event => show(event.currentTarget)} onPointerLeave={hideSoon}
      onFocus={event => show(event.currentTarget)} onBlur={event => { if (event.relatedTarget?.id !== id) setPosition(null); }}>{children ?? '?'}</span>
    {position && createPortal(<span id={id} className="global-tooltip" role="tooltip" data-above={position.above}
      tabIndex={-1} onPointerEnter={keepOpen} onPointerLeave={hideSoon}
      style={{ left: position.left, top: position.top }}>{text}</span>, document.body)}
  </>;
}

export function Placeholder({ children }: { children: ReactNode }) {
  return <p className="feature-placeholder">{children}</p>;
}

export function DisabledAction({ children, label }: { children: ReactNode; label?: string }) {
  return <button type="button" className={label ? 'icon-btn' : 'btn'} disabled aria-label={label} title={label ? label + '（暂未接入）' : '暂未接入'}>{children}</button>;
}

export function Tabs({ label, items, className = '', initial, selection }: {
  label: string;
  items: { id: string; label: string; content: ReactNode; actions?: ReactNode }[];
  className?: string;
  initial?: string;
  selection?: { id: string; change: (id: string) => void };
}) {
  const prefix = useId();
  const [internal, setInternal] = useState(initial ?? items[0].id);
  const selected = selection?.id ?? internal;
  const setSelected = selection?.change ?? setInternal;
  const current = items.find(item => item.id === selected) ?? items[0];

  function move(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    const count = items.length;
    const positions: Record<string, number> = { ArrowLeft: (index + count - 1) % count, ArrowRight: (index + 1) % count, Home: 0, End: count - 1 };
    const next = positions[event.key];
    if (next === undefined) return;
    event.preventDefault();
    setSelected(items[next].id);
    document.getElementById(`${prefix}-tab-${items[next].id}`)?.focus();
  }

  return <div className={`tabs ${className}`}>
    <div className="tabs-bar">
      <div className="tab-list" role="tablist" aria-label={label}>
        {items.map((item, index) => <button type="button" role="tab" key={item.id} id={`${prefix}-tab-${item.id}`}
          aria-controls={`${prefix}-pane-${item.id}`} aria-selected={item === current} tabIndex={item === current ? 0 : -1}
          onKeyDown={event => move(event, index)} onClick={() => setSelected(item.id)}>{item.label}</button>)}
      </div>
      {current.actions}
    </div>
    {items.map(item => <section key={item.id} className="tab-pane" id={`${prefix}-pane-${item.id}`} role="tabpanel"
      aria-labelledby={`${prefix}-tab-${item.id}`} tabIndex={0} hidden={item !== current}>{item === current ? item.content : null}</section>)}
  </div>;
}

export function Blank({ title, detail }: { title: string, detail?: string }) {
  return <div className="blank"><span className="folder-mark"><Icon name="folder" /></span><strong>{title}</strong>{detail ? <p>{detail}</p> : null}</div>;
}
