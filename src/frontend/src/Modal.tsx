import { useEffect, useId, useRef } from 'react';
import type { FormEventHandler, ReactNode } from 'react';
import './modal.css';

interface Props {
  title: string;
  className?: string;
  size?: 'small' | 'medium';
  busy: boolean;
  onCancel: () => void;
  onSubmit: FormEventHandler<HTMLFormElement>;
  children: ReactNode;
  actions: ReactNode;
}

export function Modal({ title, className, size = 'small', busy, onCancel, onSubmit, children, actions }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  useEffect(() => {
    const element = dialog.current;
    element?.showModal();
    element?.querySelector<HTMLElement>('[data-dialog-focus]')?.focus();
    return () => element?.close();
  }, []);

  return <dialog ref={dialog} className={className ? `app-modal ${className}` : 'app-modal'} data-size={size} aria-labelledby={titleId}
    onCancel={event => { event.preventDefault(); if (!busy) onCancel(); }}>
    <form className="app-modal-frame" onSubmit={onSubmit}>
      <header><h2 id={titleId}>{title}</h2><button type="button" className="win-btn" aria-label="关闭弹窗" disabled={busy} onClick={onCancel}>×</button></header>
      <div className="app-modal-body">{children}</div>
      <footer>{actions}</footer>
    </form>
  </dialog>;
}
