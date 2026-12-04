import { useEffect, useState, type FormEvent } from 'react';
import { createRoot } from 'react-dom/client';
import logo from '../assets/synccat-logo.svg';
import '../tokens.css';
import './web.css';

type Session = { signedIn: boolean; mustChange?: boolean; lockedUntil?: number };
type Status = {
  deviceName: string;
  deviceId: string;
  appVersion: string;
  engineVersion: string;
  engineState: string;
  spaceCount: number;
  deviceCount: number;
};

class RequestError extends Error {
  constructor(message: string, readonly status: number, readonly lockedUntil?: number) {
    super(message);
  }
}

async function api<T>(path: string, body?: Record<string, unknown>, signal?: AbortSignal): Promise<T> {
  let response: Response;
  try {
    response = await fetch(path, body ? {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
      signal,
    } : { signal });
  } catch {
    throw new Error('暂时无法连接 SyncCat。');
  }
  const payload = await response.json().catch(() => ({}));
  if (!response.ok) {
    throw new RequestError(payload.error ?? '请求失败，请重试。', response.status, payload.lockedUntil);
  }
  return payload;
}

const toMessage = (reason: unknown) => reason instanceof Error ? reason.message : '请求失败，请重试。';

function SignIn({ onSession, initialLock }: { onSession: (session: Session) => void; initialLock?: number }) {
  const [lockedUntil, setLockedUntil] = useState(initialLock);
  const [error, setError] = useState('');
  const [pending, setPending] = useState(false);

  useEffect(() => {
    if (!lockedUntil) return;
    const timer = window.setTimeout(() => setLockedUntil(undefined), Math.max(0, lockedUntil - Date.now()));
    return () => window.clearTimeout(timer);
  }, [lockedUntil]);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending || lockedUntil) return;
    setPending(true);
    setError('');
    const form = event.currentTarget;
    const fields = new FormData(form);
    try {
      onSession(await api<Session>('/api/auth/login', {
        username: fields.get('username'),
        password: fields.get('password'),
      }));
    } catch (reason) {
      if (reason instanceof RequestError && reason.lockedUntil) {
        setLockedUntil(reason.lockedUntil);
      } else {
        setError(toMessage(reason));
      }
      const password = form.elements.namedItem('password');
      if (password instanceof HTMLInputElement) password.value = '';
    } finally {
      setPending(false);
    }
  }

  const feedback = lockedUntil
    ? `登录已锁定，${new Date(lockedUntil).toLocaleTimeString('zh-CN', { hour12: false })} 后可重试。`
    : error;
  return (
    <section className="card">
      <h1>登录节点</h1>
      <form onSubmit={submit}>
        <label htmlFor="username">账号</label>
        <input id="username" name="username" autoComplete="username" defaultValue="admin" required />
        <label htmlFor="password">密码</label>
        <input id="password" name="password" type="password" autoComplete="current-password" required />
        <p className="feedback" role="alert">{feedback}</p>
        <button className="primary" type="submit" disabled={pending || !!lockedUntil}>
          {pending ? '正在登录…' : '登录'}
        </button>
      </form>
    </section>
  );
}

function ChangePassword({ onSession }: { onSession: (session: Session) => void }) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending) return;
    const fields = new FormData(event.currentTarget);
    const password = fields.get('password');
    if (password !== fields.get('confirm')) {
      setError('两次输入的密码不一致。');
      return;
    }
    setPending(true);
    setError('');
    try {
      onSession(await api<Session>('/api/auth/password', { password }));
    } catch (reason) {
      if (reason instanceof RequestError && reason.status === 401) {
        onSession({ signedIn: false });
      } else {
        setError(toMessage(reason));
      }
    } finally {
      setPending(false);
    }
  }

  return (
    <section className="card">
      <h1>修改初始密码</h1>
      <p id="password-rule">新密码至少 8 位，须同时包含英文字母和数字。</p>
      <form onSubmit={submit}>
        <label htmlFor="new-password">新密码</label>
        <input id="new-password" name="password" type="password" minLength={8} required aria-describedby="password-rule" autoComplete="new-password" />
        <label htmlFor="confirm-password">确认新密码</label>
        <input id="confirm-password" name="confirm" type="password" required autoComplete="new-password" />
        <p className="feedback" role="alert">{error}</p>
        <button className="primary" type="submit" disabled={pending}>{pending ? '正在保存…' : '保存并进入'}</button>
      </form>
    </section>
  );
}

function Overview({ onSession }: { onSession: (session: Session) => void }) {
  const [status, setStatus] = useState<Status>();
  const [error, setError] = useState('');
  const [refresh, setRefresh] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    api<Status>('/api/status', undefined, controller.signal).then(setStatus).catch(reason => {
      if (controller.signal.aborted) return;
      if (reason instanceof RequestError && reason.status === 401) {
        onSession({ signedIn: false });
      } else {
        setError(toMessage(reason));
      }
    });
    return () => controller.abort();
  }, [onSession, refresh]);

  const stateLabel = status?.engineState === 'ready' ? '运行中' : status?.engineState === 'starting' ? '正在启动' : '不可用';
  return (
    <section className="card overview">
      <div className="overview-heading">
        <h1>节点状态</h1>
        <button className="secondary" onClick={() => { setError(''); setRefresh(value => value + 1); }}>刷新</button>
      </div>
      {error ? <p className="feedback" role="alert">{error}</p> : null}
      {status ? (
        <>
          <p className={`engine ${status.engineState === 'ready' ? 'ready' : ''}`}>{stateLabel}</p>
          <dl>
            <div><dt>节点名称</dt><dd>{status.deviceName || '—'}</dd></div>
            <div><dt>同步空间</dt><dd>{status.spaceCount}</dd></div>
            <div><dt>SyncCat</dt><dd>{status.appVersion}</dd></div>
            <div><dt>已配对设备</dt><dd>{status.deviceCount}</dd></div>
            <div><dt>Syncthing</dt><dd>{status.engineVersion || '—'}</dd></div>
            <div className="device-id"><dt>设备 ID</dt><dd>{status.deviceId || '—'}</dd></div>
          </dl>
        </>
      ) : error ? null : <p role="status">正在读取节点状态…</p>}
    </section>
  );
}

function App() {
  const [session, setSession] = useState<Session>();
  const [error, setError] = useState('');
  const [leaving, setLeaving] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    api<Session>('/api/auth/session', undefined, controller.signal).then(setSession).catch(reason => {
      if (!controller.signal.aborted) setError(toMessage(reason));
    });
    return () => controller.abort();
  }, []);

  async function logout() {
    setLeaving(true);
    setError('');
    try {
      setSession(await api<Session>('/api/auth/logout', {}));
    } catch (reason) {
      setError(toMessage(reason));
    } finally {
      setLeaving(false);
    }
  }

  return (
    <main className={session?.signedIn && !session.mustChange ? 'wide' : undefined}>
      <header>
        <div className="brand"><img alt="" src={logo} /><span>SyncCat</span></div>
        {session?.signedIn ? <button className="secondary" onClick={logout} disabled={leaving}>退出登录</button> : null}
      </header>
      {error ? <p className="alert" role="alert">{error}</p> : null}
      {session ? (
        !session.signedIn ? <SignIn onSession={setSession} initialLock={session.lockedUntil} />
          : session.mustChange ? <ChangePassword onSession={setSession} /> : <Overview onSession={setSession} />
      ) : error ? <button className="secondary" onClick={() => window.location.reload()}>重试</button>
        : <p role="status">正在连接 SyncCat…</p>}
    </main>
  );
}

createRoot(document.getElementById('root')!).render(<App />);
