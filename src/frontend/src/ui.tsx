import type { ReactNode } from 'react';
import type { Status } from './model';

const paths = {
  plus: 'M12 5v14M5 12h14',
  refresh: 'M20 7v5h-5M4 17v-5h5M5.4 8a7.5 7.5 0 0 1 12.4-2L20 9M4 15l2.2 3A7.5 7.5 0 0 0 18.6 16',
  folder: 'M3 7a2 2 0 0 1 2-2h5l2 3h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z',
  spaces: 'M4 7h6l2 3h8v9H4zM6 4h6l2 3h6',
  overview: 'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z',
  monitor: 'M3 4h18v13H3zM12 17v3M8 20h8',
  next: 'm9 5 7 7-7 7',
};
export type IconName = keyof typeof paths;

export function Icon({ name }: { name: IconName }) {
  return <svg className="icon" aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round"><path d={paths[name]} /></svg>;
}

export function Badge({ status }: { status: Status }) {
  return <span className={`badge tone-${status.tone}`}><i aria-hidden="true" />{status.label}</span>;
}

export function DeviceIdButton({ id, copy, className, children }: {
  id?: string, copy: () => Promise<void>, className: string, children: ReactNode
}) {
  if (!id) return <span className={className}>{children}</span>;
  return <button type="button" className={`copy-id ${className}`} aria-label="复制本机 Device ID" title="复制本机 Device ID" onClick={() => void copy()}>{children}</button>;
}

export function Card({ title, action, children }: { title: string, action?: ReactNode, children: ReactNode }) {
  return <section className="card"><div className="card-head"><h2>{title}</h2>{action}</div>{children}</section>;
}

export function Blank({ title, detail }: { title: string, detail?: string }) {
  return <div className="blank"><span className="folder-mark"><Icon name="folder" /></span><strong>{title}</strong>{detail ? <p>{detail}</p> : null}</div>;
}
