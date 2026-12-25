import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { FormEvent, ReactNode } from 'react';
import { Modal } from '../Modal';
import { api } from './requests';

export const consolePath = '/api/console';
export const errorMessage = (reason: unknown) => reason instanceof Error ? reason.message
  : typeof reason === 'string' && reason ? reason : '操作失败，请重试。';

export function consoleURL(action: string, params: Record<string, string | number | undefined> = {}) {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== '') search.set(key, String(value));
  }
  return `${consolePath}/${action}${search.size ? '?' + search.toString() : ''}`;
}

export function useConsoleQuery<T>(url: string | null, interval?: number) {
  const read = useMemo(() => url ? (signal: AbortSignal) => api<T>(url, undefined, signal) : null, [url]);
  return useResourceQuery(read, interval);
}

export function useResourceQuery<T>(read: ((signal: AbortSignal) => Promise<T>) | null, interval?: number) {
  const [result, setResult] = useState<{ read: typeof read; value?: T; error?: string }>();
  const [revision, setRevision] = useState(0);
  const refresh = useCallback(() => setRevision(value => value + 1), []);
  useEffect(() => {
    if (!read) return;
    const controller = new AbortController();
    void read(controller.signal).then(value => {
      if (!controller.signal.aborted) setResult({ read, value });
    }, reason => {
      if (!controller.signal.aborted) setResult({ read, error: errorMessage(reason) });
    });
    return () => controller.abort();
  }, [revision, read]);
  useEffect(() => {
    if (!read || !interval) return;
    const timer = window.setInterval(() => { if (!document.hidden) refresh(); }, interval);
    return () => window.clearInterval(timer);
  }, [interval, refresh, read]);
  return { value: result?.read === read ? result.value : undefined, error: result?.read === read ? result.error : undefined, refresh };
}

// Navigation, a lost workspace or a session change can dismiss any privileged
// form while password verification is pending. Never resume its write afterwards.
export function useAdministratorVerification() {
  const mounted = useRef(false);
  useLayoutEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  return async (password: FormDataEntryValue | null) => {
    await api(consoleURL('verify'), { password });
    return mounted.current;
  };
}

export function VerifyDialog({ title, children, run, close, verify = true, size, disabled = false }: { disabled?: boolean; size?: 'small' | 'medium'; title: string; children?: ReactNode; run: () => Promise<void>; close: () => void; verify?: boolean }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState('');
  const verifyAdministrator = useAdministratorVerification();
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    event.stopPropagation();
    if (busy || disabled) return;
    const password = new FormData(event.currentTarget).get('password');
    setBusy(true);
    setProblem('');
    try {
      if (verify && !await verifyAdministrator(password)) return;
      await run();
      close();
    } catch (reason) {
      setProblem(errorMessage(reason));
    } finally {
      setBusy(false);
    }
  }
  return <Modal title={title} size={size} busy={busy} onCancel={close} onSubmit={event => void submit(event)} actions={<>
    <button type="button" className="btn" onClick={close} disabled={busy}>取消</button>
    <button type="submit" className="btn primary" disabled={busy || disabled}>{busy ? '处理中…' : '确认'}</button>
  </>}>
    {children}
    {verify && !disabled && <label className="app-modal-field">管理员密码<input required autoFocus name="password" type="password" autoComplete="current-password" /></label>}
    {problem && <p role="alert" className="app-modal-problem">{problem}</p>}
  </Modal>;
}

export function ResultNotice({ error, pending }: { error?: string; pending?: boolean }) {
  return error ? <p role="alert" className="app-modal-problem">{error}</p> : pending ? <p role="status" className="muted">正在读取…</p> : null;
}
