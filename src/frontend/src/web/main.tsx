import { useEffect, useState, type FormEvent } from 'react';
import { createRoot } from 'react-dom/client';
import logo from '../assets/synccat-logo.svg';
import '../tokens.css';
import './web.css';

type Session = { signedIn: boolean; needsActivation?: boolean; lockedUntil?: number };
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

function Authenticate({ activation, onSession, initialLock }: {
  activation: boolean;
  onSession: (session: Session) => void;
  initialLock?: number;
}) {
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
    const form = event.currentTarget;
    const fields = new FormData(form);
    const username = fields.get('username');
    const password = fields.get('password');
    if (activation && password !== fields.get('confirm')) {
      setError('两次输入的密码不一致。');
      return;
    }
    setPending(true);
    setError('');
    try {
      const session = activation
        ? await api<Session>('/api/auth/activate', { code: fields.get('code'), username, password })
        : await api<Session>('/api/auth/login', { username, password });
      onSession(session);
    } catch (reason) {
      if (reason instanceof RequestError && reason.status === 409) {
        window.location.reload();
      } else if (reason instanceof RequestError && reason.lockedUntil) {
        setLockedUntil(reason.lockedUntil);
      } else {
        setError(toMessage(reason));
      }
      if (!activation) {
        const passwordInput = form.elements.namedItem('password');
        if (passwordInput instanceof HTMLInputElement) passwordInput.value = '';
      }
    } finally {
      setPending(false);
    }
  }

  const feedback = lockedUntil
    ? `尝试次数过多，${new Date(lockedUntil).toLocaleTimeString('zh-CN', { hour12: false })} 后可重试。`
    : error;
  return (
    <section className="card">
      <h1>{activation ? '设置管理员账号' : '登录节点'}</h1>
      <form onSubmit={submit}>
        {activation ? (
          <>
            <label htmlFor="code">部署时设置的激活码</label>
            <input id="code" name="code" type="password" inputMode="numeric" pattern="[0-9]{6}"
              minLength={6} maxLength={6} autoComplete="off" required />
          </>
        ) : null}
        <label htmlFor="username">账号</label>
        <input id="username" name="username" autoComplete="username" defaultValue={activation ? 'admin' : ''} maxLength={64} required />
        <label htmlFor="password">密码</label>
        <input id="password" name="password" type="password" autoComplete={activation ? 'new-password' : 'current-password'}
          minLength={activation ? 8 : undefined} aria-describedby={activation ? 'password-rule' : undefined} required />
        {activation ? (
          <>
            <p id="password-rule">密码至少 8 位，须同时包含英文字母和数字。</p>
            <label htmlFor="confirm-password">确认密码</label>
            <input id="confirm-password" name="confirm" type="password" minLength={8} required autoComplete="new-password" />
          </>
        ) : null}
        <p className="feedback" role="alert">{feedback}</p>
        <button className="primary" type="submit" disabled={pending || !!lockedUntil}>
          {activation ? (pending ? '正在保存…' : '保存并进入') : (pending ? '正在登录…' : '登录')}
        </button>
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
    <main className={session?.signedIn ? 'wide' : session?.needsActivation ? 'activation' : undefined}>
      <header>
        <div className="brand"><img alt="" src={logo} /><span>SyncCat</span></div>
        {session?.signedIn ? <button className="secondary" onClick={logout} disabled={leaving}>退出登录</button> : null}
      </header>
      {error ? <p className="alert" role="alert">{error}</p> : null}
      {session ? (
        session.signedIn ? <Overview onSession={setSession} />
          : <Authenticate activation={!!session.needsActivation} onSession={setSession} initialLock={session.lockedUntil} />
      ) : error ? <button className="secondary" onClick={() => window.location.reload()}>重试</button>
        : <p role="status">正在连接 SyncCat…</p>}
    </main>
  );
}

createRoot(document.getElementById('root')!).render(<App />);
