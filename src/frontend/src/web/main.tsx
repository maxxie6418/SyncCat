import { useEffect, useState, type FormEvent } from 'react';
import { createRoot } from 'react-dom/client';
import { finishCloudflare, returningFromCloudflare } from './cloudflare';
import logo from '../assets/synccat-logo.svg';
import { App as Console } from '../App';
import { confirmLeavingSession } from '../FileDrafts';
import { appInviteLink, dockerInviteLink, inviteFromFragment } from '../linkInvite';
import { api, RequestError, sessionExpired } from './requests';
import '../tokens.css';
import '../styles.css';
import '../console.css';
import '../motion.css';
import './web.css';

type Session = { signedIn: boolean; needsActivation?: boolean; lockedUntil?: number; validForMillis?: number };
const toMessage = (reason: unknown) => reason instanceof Error ? reason.message : '请求失败，请重试。';

// Cookies are shared by tabs. Invalidate sibling consoles at each sign-in boundary
// even if their next workspace poll would already carry the new session cookie.
const sessionChanges = typeof BroadcastChannel === 'function' ? new BroadcastChannel('synccat-session') : undefined;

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
      sessionChanges?.postMessage('changed');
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
        {feedback && <p className="feedback" role="alert">{feedback}</p>}
        <button className="primary" type="submit" disabled={pending || !!lockedUntil}>
          {activation ? (pending ? '正在保存…' : '保存并进入') : (pending ? '正在登录…' : '登录')}
        </button>
      </form>
    </section>
  );
}

function InviteLanding({ code, leave }: { code: string; leave: () => void }) {
  const [address, setAddress] = useState('');
  const [error, setError] = useState('');
  const [copied, setCopied] = useState(false);

  function openDocker(event: React.FormEvent) {
    event.preventDefault();
    try {
      window.location.assign(dockerInviteLink(address, code));
    } catch {
      setError('请输入接收方 Docker 管理端的完整地址。');
    }
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(window.location.origin + '/#invite=' + code);
      setCopied(true);
    } catch {
      setError('可从浏览器地址栏复制邀请链接。');
    }
  }

  return <main className="web-gate">
    <header><div className="brand"><img alt="" src={logo} /><span>SyncCat</span></div></header>
    <section className="card">
      <h1>加入同步空间</h1>
      <p><a className="btn primary" href={appInviteLink(code)}>打开桌面 SyncCat</a></p>
      <form onSubmit={openDocker}>
        <label className="app-modal-field">接收方 Docker 管理地址
          <input type="url" value={address} onChange={event => setAddress(event.target.value)} placeholder="https://sync.example.com" />
        </label>
        <button className="btn" type="submit" disabled={!address.trim()}>打开接收节点</button>
        <button className="btn" type="button" onClick={() => void copy()}>{copied ? '已复制' : '复制邀请链接'}</button>
      </form>
      <p>也可在自己的 Docker 管理端打开「同步空间 → 通过链接加入」。</p>
      {error ? <p className="alert" role="alert">{error}</p> : null}
      <button className="btn" type="button" onClick={leave}>返回管理端</button>
    </section>
  </main>;
}

function App() {
  const [incoming, setIncoming] = useState(() => inviteFromFragment(window.location.hash));
  const [session, setSession] = useState<Session>();
  const [error, setError] = useState('');
  const [leaving, setLeaving] = useState(false);

  useEffect(() => {
    const change = () => {
      const next = inviteFromFragment(window.location.hash);
      if ((next?.code !== incoming?.code || next?.mode !== incoming?.mode) && !confirmLeavingSession()) {
        window.history.replaceState(null, '', window.location.pathname + window.location.search);
        return;
      }
      setIncoming(next);
    };
    window.addEventListener('hashchange', change);
    return () => window.removeEventListener('hashchange', change);
  }, [incoming]);

  useEffect(() => {
    if (incoming?.mode === 'invite') return;
    const controller = new AbortController();
    api<Session>('/api/auth/session', undefined, controller.signal).then(result => {
      if (!controller.signal.aborted) setSession(result);
    }).catch(reason => {
      if (!controller.signal.aborted) setError(toMessage(reason));
    });
    const expire = () => { controller.abort(); setSession({ signedIn: false }); };
    const restore = (event: PageTransitionEvent) => { if (event.persisted) expire(); };
    window.addEventListener(sessionExpired, expire);
    window.addEventListener('pageshow', restore);
    sessionChanges?.addEventListener('message', expire);
    return () => {
      controller.abort();
      window.removeEventListener(sessionExpired, expire);
      window.removeEventListener('pageshow', restore);
      sessionChanges?.removeEventListener('message', expire);
    };
  }, [incoming?.mode]);

  const validForMillis = session?.validForMillis;
  useEffect(() => {
    if (!session?.signedIn || validForMillis === undefined) return;
    const controller = new AbortController();
    let deadline = Date.now() + validForMillis;
    let checkTimer = 0;
    let activityTimer = 0;
    let lastActivityRequest = -Infinity;
    let revision = 0;

    function scheduleCheck() {
      window.clearTimeout(checkTimer);
      checkTimer = window.setTimeout(() => void readSession(false), Math.max(0, deadline - Date.now()));
    }

    async function readSession(activity: boolean) {
      const request = ++revision;
      try {
        const result = await api<Session>(activity ? '/api/auth/activity' : '/api/auth/session',
          activity ? {} : undefined, controller.signal);
        if (controller.signal.aborted || request !== revision) return;
        if (!result.signedIn || result.validForMillis === undefined) {
          setSession(result);
          return;
        }
        deadline = Date.now() + result.validForMillis;
        scheduleCheck();
      } catch {
        if (!controller.signal.aborted && request === revision && Date.now() >= deadline) {
          setSession({ signedIn: false });
        }
      }
    }

    function reportActivity(event: Event) {
      if (!event.isTrusted || document.hidden || activityTimer) return;
      const send = () => {
        activityTimer = 0;
        if (document.hidden) return;
        lastActivityRequest = Date.now();
        void readSession(true);
      };
      const delay = 5000 - (Date.now() - lastActivityRequest);
      if (delay > 0) activityTimer = window.setTimeout(send, delay);
      else send();
    }

    function recheckVisible() {
      if (!document.hidden) void readSession(false);
    }

    const activityEvents = ['pointerdown', 'keydown', 'wheel'];
    for (const event of activityEvents) window.addEventListener(event, reportActivity, { passive: true });
    document.addEventListener('visibilitychange', recheckVisible);
    window.addEventListener('pageshow', recheckVisible);
    scheduleCheck();
    return () => {
      controller.abort();
      window.clearTimeout(checkTimer);
      window.clearTimeout(activityTimer);
      for (const event of activityEvents) window.removeEventListener(event, reportActivity);
      document.removeEventListener('visibilitychange', recheckVisible);
      window.removeEventListener('pageshow', recheckVisible);
    };
  }, [session?.signedIn, validForMillis]);

  useEffect(() => {
    if (session?.signedIn && incoming?.mode === 'join') {
      window.history.replaceState(null, '', window.location.pathname + window.location.search);
    }
  }, [incoming, session?.signedIn]);

  async function logout() {
    if (!confirmLeavingSession()) return;
    setLeaving(true);
    setError('');
    try {
      setSession(await api<Session>('/api/auth/logout', {}));
      sessionChanges?.postMessage('changed');
    } catch (reason) {
      setError(toMessage(reason));
    } finally {
      setLeaving(false);
    }
  }

  if (incoming?.mode === 'invite') {
    return <InviteLanding code={incoming.code} leave={() => {
      window.history.replaceState(null, '', window.location.pathname + window.location.search);
      setIncoming(null);
    }} />;
  }

  if (session?.signedIn) {
    return <Console key={incoming?.code} web initialInvite={incoming ? appInviteLink(incoming.code) : undefined}
      toolbar={error ? <span className="muted" role="alert">{error}</span> : null}
      sessionAction={<button className="btn" type="button" onClick={() => void logout()} disabled={leaving}>退出登录</button>} />;
  }

  return (
    <main className={session?.needsActivation ? 'web-gate activation' : 'web-gate'}>
      <header>
        <div className="brand"><img alt="" src={logo} /><span>SyncCat</span></div>
      </header>
      {error ? <p className="alert" role="alert">{error}</p> : null}
      {session ? (
        <Authenticate activation={!!session.needsActivation} onSession={setSession} initialLock={session.lockedUntil} />
      ) : error ? <button className="secondary" onClick={() => window.location.reload()}>重试</button>
        : <p role="status">正在连接 SyncCat…</p>}
    </main>
  );
}

const root = createRoot(document.getElementById('root')!);
if (returningFromCloudflare()) {
  void finishCloudflare().then(message => root.render(<main className="web-gate"><h2>SyncCat</h2><p role="status">{message}</p></main>));
} else {
  root.render(<App />);
}
