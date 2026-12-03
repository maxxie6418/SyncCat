import { useEffect, useId, useRef } from 'react';
import type { FormEventHandler, ReactNode } from 'react';
import './modal.css';

interface Props {
  title: string;
  size?: 'small' | 'medium';
  fitContent?: boolean;
  busy: boolean;
  onCancel: () => void;
  onSubmit: FormEventHandler<HTMLFormElement>;
  children: ReactNode;
  actions: ReactNode;
}

export function Modal({ title, size = 'small', fitContent, busy, onCancel, onSubmit, children, actions }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  useEffect(() => {
    const element = dialog.current;
    element?.showModal();
    return () => element?.close();
  }, []);

  return <dialog ref={dialog} className="app-modal" data-size={size} data-fit-content={fitContent} aria-labelledby={titleId}
    onCancel={event => { event.preventDefault(); if (!busy) onCancel(); }}>
    <form className="app-modal-frame" onSubmit={onSubmit}>
      <header><h2 id={titleId}>{title}</h2></header>
      <div className="app-modal-body">{children}</div>
      <footer>{actions}</footer>
    </form>
  </dialog>;
}
