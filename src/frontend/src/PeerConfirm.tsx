import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { Modal } from './Modal';

interface Props {
  title: string;
  detail: string;
  busy: boolean;
  invalidReason?: string;
  onCancel: () => void;
  onConfirm: () => Promise<{ ok: true } | { ok: false; error: string }>;
}

// A later poll may show the same ID again. Require a fresh confirmation in that case.
export function useInvalidation(problem: string) {
  const [invalid, setInvalid] = useState('');
  useEffect(() => {
    if (problem && !invalid) setInvalid(problem);
  }, [problem, invalid]);
  return invalid || problem;
}

export function PeerConfirm({ title, detail, busy, invalidReason, onCancel, onConfirm }: Props) {
  const [error, setError] = useState('');
  const invalid = useInvalidation(invalidReason || '');

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || invalid) return;
    setError('');
    const result = await onConfirm();
    if (!result.ok) setError(result.error);
  }

  return <Modal title={title} busy={busy} onCancel={onCancel} onSubmit={submit} actions={<>
    <button type="button" className="btn" autoFocus disabled={busy} onClick={onCancel}>取消</button>
    <button type="submit" className="btn confirm-danger" disabled={busy || !!invalid}>{title}</button>
  </>}>
    <p>{invalid || detail}</p>
    {error && !invalid ? <p role="alert" className="app-modal-problem">{error}</p> : null}
  </Modal>;
}
