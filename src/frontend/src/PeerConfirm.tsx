import { useState } from 'react';
import type { FormEvent } from 'react';
import { Modal } from './Modal';

interface Props {
  title: string;
  detail: string;
  busy: boolean;
  confirmDisabled?: boolean;
  onCancel: () => void;
  onConfirm: () => Promise<{ ok: true } | { ok: false; error: string }>;
}

export function PeerConfirm({ title, detail, busy, confirmDisabled, onCancel, onConfirm }: Props) {
  const [error, setError] = useState('');

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || confirmDisabled) return;
    setError('');
    const result = await onConfirm();
    if (!result.ok) setError(result.error);
  }

  return <Modal title={title} busy={busy} onCancel={onCancel} onSubmit={submit} actions={<>
    <button type="button" className="btn" autoFocus disabled={busy} onClick={onCancel}>取消</button>
    <button type="submit" className="btn confirm-danger" disabled={busy || confirmDisabled}>{title}</button>
  </>}>
    <p>{detail}</p>
    {error ? <p role="alert" className="app-modal-problem">{error}</p> : null}
  </Modal>;
}
