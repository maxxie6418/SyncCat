import { useCallback, useEffect, useState } from 'react';
import type { FormEvent, ReactNode } from 'react';
import { Modal } from '../Modal';
import { api } from './requests';

export const consolePath = '/api/console';
export const errorMessage = (reason: unknown) => reason instanceof Error ? reason.message : '操作失败，请重试。';

export function consoleURL(action: string, params: Record<string, string | number | undefined> = {}) {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== '') search.set(key, String(value));
  }
  return `${consolePath}/${action}${search.size ? '?' + search.toString() : ''}`;
}

export function useConsoleQuery<T>(url: string | null, interval?: number) {
  const [result, setResult] = useState<{ url: string; value?: T; error?: string }>();
  const [revision, setRevision] = useState(0);
  const refresh = useCallback(() => setRevision(value => value + 1), []);
  useEffect(() => {
    if (!url) return;
    const controller = new AbortController();
    void api<T>(url, undefined, controller.signal).then(value => {
      if (!controller.signal.aborted) setResult({ url, value });
    }, reason => {
      if (!controller.signal.aborted) setResult({ url, error: errorMessage(reason) });
    });
    return () => controller.abort();
  }, [revision, url]);
  useEffect(() => {
    if (!url || !interval) return;
    const timer = window.setInterval(() => { if (!document.hidden) refresh(); }, interval);
    return () => window.clearInterval(timer);
  }, [interval, refresh, url]);
  return { value: result?.url === url ? result.value : undefined, error: result?.url === url ? result.error : undefined, refresh };
}

export function verifyAdministrator(password: FormDataEntryValue | null) {
  return api<{ verifiedUntil: number }>(consoleURL('verify'), { password });
}

export function VerifyDialog({ title, children, run, close }: { title: string; children?: ReactNode; run: () => Promise<void>; close: () => void }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState('');
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const password = new FormData(event.currentTarget).get('password');
    setBusy(true);
    setProblem('');
    try {
      await verifyAdministrator(password);
      await run();
      close();
    } catch (reason) {
      setProblem(errorMessage(reason));
    } finally {
      setBusy(false);
    }
  }
  return <Modal title={title} busy={busy} onCancel={close} onSubmit={event => void submit(event)} actions={<>
    <button type="button" className="btn" onClick={close} disabled={busy}>取消</button>
    <button type="submit" className="btn primary" disabled={busy}>{busy ? '处理中…' : '确认'}</button>
  </>}>
    {children}
    <label className="app-modal-field">管理员密码<input required autoFocus name="password" type="password" autoComplete="current-password" /></label>
    {problem && <p role="alert" className="app-modal-problem">{problem}</p>}
  </Modal>;
}

export function ResultNotice({ error, pending }: { error?: string; pending?: boolean }) {
  return error ? <p role="alert" className="app-modal-problem">{error}</p> : pending ? <p role="status" className="muted">正在读取…</p> : null;
}
