import { useEffect, useRef, useState } from 'react';
import { Badge, Card } from '../ui';
import { errorMessage } from '../web/consoleState';
import { openCloudflare } from '../web/cloudflare';
import { CopyLine } from './Fields';
import { dateText, tunnelBadge } from './model';
import type { Job, Panel, TunnelStatus } from './model';
import { desktop } from '../runtime';
import { api, RequestError } from '../web/requests';
import { consoleURL, useAdministratorVerification } from '../web/consoleState';
import { Modal } from '../Modal';
import './sharing.css';

function Check({ name, ok, checked }: { name: string; ok: boolean; checked: boolean }) {
  return <div><span>{name}</span><Badge status={ok ? { label: '通过', tone: 'good' } :
    checked ? { label: '未通过', tone: 'warning' } : { label: '待检查', tone: 'neutral' }} /></div>;
}

type Result = { admin: boolean; tunnel: TunnelStatus };
type Review = { title: string; message: React.ReactNode; job: Job };

export function NodeTunnel({ web, copy }: { web: boolean; copy: Panel['copy'] }) {
  const [view, setView] = useState<Result>();
  const [review, setReview] = useState<Review>();
  const [unlock, setUnlock] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [authError, setAuthError] = useState('');
  const verifyPassword = useAdministratorVerification();
  const sequence = useRef(0);
  const locked = useRef(false);
  const [mode, setMode] = useState<'auto' | 'manual'>('auto');
  const [clientId, setClientId] = useState<string>();
  const [authDomain, setAuthDomain] = useState<string>();
  const [saved, setSaved] = useState(false);
  const [token, setToken] = useState('');
  const [zone, setZone] = useState('');
  const [problem, setProblem] = useState('');
  const [loginLink, setLoginLink] = useState('');
  async function launch(popup: Window | null, href: string) {
    if (!popup) { setProblem('浏览器已阻止弹窗，请点击重新打开。'); return; }
    setProblem('');
    try { await openCloudflare(popup, new URL(href), view?.tunnel.authDomain); }
    catch (e) { popup.close(); setProblem(errorMessage(e)); }
  }
  const [manualConfirm, setManualConfirm] = useState(false);
  async function run(job: Job) {
    const request = job.tunnel ?? { op: 'status' };
    const n = ++sequence.current;
    const writing = request.op !== 'status';
    if (writing) { locked.current = true; setBusy(true); }
    try {
      const result = await (web ? api<Result>(consoleURL('node-tunnel'), request)
        : desktop.sharing<Result>({ op: 'node-tunnel', tunnel: request }));
      if (sequence.current === n) { setView(result); setError(''); }
      return result;
    } catch (e) {
      if (e instanceof RequestError && e.status === 428) { setView(undefined); setUnlock(true); }
      throw e;
    } finally { if (writing) { locked.current = false; setBusy(false); } }
  }
  useEffect(() => {
    let alive = true;
    let timer: number;
    const refresh = async () => {
      if (!locked.current && !document.hidden) {
        try { await run({ op: 'status' }); }
        catch (e) { if (alive) setError(errorMessage(e)); }
      }
      if (alive) timer = window.setTimeout(refresh, 4000);
    };
    void refresh();
    return () => { alive = false; sequence.current++; window.clearTimeout(timer); };
  }, [web]);
  const confirm = (title: string, message: React.ReactNode, job: Job) => setReview({ title, message, job });
  const verify = () => { setAuthError(''); setUnlock(true); };
  const disabled = busy;
  const t = view?.tunnel;
  const authDialog = unlock && <Modal title="验证本机管理员" busy={busy} onCancel={() => setUnlock(false)} onSubmit={async event => {
    event.preventDefault();
    const password = new FormData(event.currentTarget).get('password');
    setBusy(true);
    try {
      if (await verifyPassword(password)) { await run({ op: 'status' }); setUnlock(false); }
    } catch (e) { setAuthError(errorMessage(e)); } finally { setBusy(false); }
  }} actions={<><button type="button" className="btn" onClick={() => setUnlock(false)}>取消</button>
    <button type="submit" className="btn primary" disabled={busy}>验证</button></>}>
    <label className="app-modal-field">管理员密码<input data-dialog-focus required type="password" autoComplete="current-password" name="password" /></label>
    {authError && <p role="alert">{authError}</p>}
  </Modal>;
  if (!view || !t) return <Card title="Cloudflare Tunnel">{error || '正在读取隧道设置…'}{authDialog}</Card>;
  const selected = t.zones?.find(z => z.id === zone) ?? t.zones?.find(z => t.pending?.endsWith('.' + z.name)) ?? t.zones?.[0];
  const client = (clientId ?? t.clientId ?? '').trim();
  const dirty = (clientId !== undefined && client !== (t.clientId ?? '')) ||
    (authDomain !== undefined && authDomain.trim() !== (t.authDomain ?? ''));
  const waiting = t.phase === 'checking' || t.phase === 'authorizing' || t.phase === 'exchanging' || t.phase === 'creating';

  async function apply(request: NonNullable<Job['tunnel']>) {
    setProblem('');
    // Open the browsing context during the user gesture, before awaiting
    // the server. The actual provider URL is checked before navigation.
    const popup = web && request.op === 'authorize' ? window.open('about:blank', '_blank') : null;
    try {
      if (request.op === 'authorize') setLoginLink('');
      const result = await run({ op: 'tunnel', tunnel: request });
      if (web && request.op === 'authorize') {
        const href = result.tunnel.url || '';
        setLoginLink(href);
        await launch(popup, href);
      }
      if (request.op === 'save-oauth') { setAuthDomain(undefined); setClientId(undefined); setSaved(true); }
      if (request.op === 'manual-node') { setToken(''); setManualConfirm(false); }
      if (request.op === 'cancel') setLoginLink('');
    } catch (reason) { popup?.close(); setProblem(errorMessage(reason)); }
  }
  return <>
    <Card title="Cloudflare Tunnel" tip="同一服务节点的多个空间共用这条隧道。启停会影响全部外部访问，设备间文件同步和本地管理保持独立。"
      action={<Badge status={t.configured && t.enabled && t.running && t.connected ? { label: '已连接', tone: 'good' } : tunnelBadge(t)} />}>
      <div className="access-group">
        <p className="muted">先在本机连接一条隧道，再到各空间的「共享设置 → 域名」分配子域名。无需提前创建空间。</p>
        <div className="access-checks">
          <Check name="连接程序" ok={t.running} checked={t.enabled} />
          <Check name="隧道连接" ok={t.connected} checked={t.running} />

        </div>
        {t.notice && <p className="access-warning">{t.notice}</p>}
        <div className="access-row"><small className="access-grow">{t.checked ? '最近检查 ' + dateText(t.checked) : '仅开放访客分享与 AI 接口'}</small>
          {!view.admin ? <button className="btn primary" onClick={verify}>验证管理员并配置</button> :
            t.configured && (t.enabled ? <>
              <button className="btn" disabled={disabled} onClick={() => void apply({ op: 'check' })}>重新检查</button>
              <button className="btn danger" disabled={disabled} onClick={() => confirm('停用整条隧道',
                '该节点所有空间的公网访问将中断，分享授权和同步配置会保留。', { op: 'tunnel', tunnel: { op: 'stop' } })}>停用隧道</button>
            </> : <button className="btn primary" disabled={disabled} onClick={() => void apply({ op: 'start' })}>启用隧道</button>)}
        </div>
      </div>
    </Card>
    {view.admin && <Card title="Cloudflare 接入" tip="登录后选择账户并连接节点隧道。域名在各个同步空间中分配。">
      <div className="access-group">
        {t.pending && <div className="access-warning">
          上次配置 · {t.pending} · {t.steps?.length ? '已完成 ' + t.steps.join('、') : '已登记，等待创建'}
          {t.phase !== 'creating' && t.phase !== 'checking' && <button className="text-btn" onClick={() => confirm('清除本机进度',
            '保留 Cloudflare 已创建的隧道和 DNS，仅清除本次未完成的配置记录。', { op: 'tunnel', tunnel: { op: 'discard' } })}>清除进度</button>}
        </div>}
        {mode === 'auto' ? <>
          <ol className="access-steps">
            {['登录授权', '选择账户', '连接隧道'].map((text, index) => <li key={text} data-current={
              index === (t.phase === 'creating' ? 2 : t.phase === 'choose' || t.phase === 'checking' ? 1 : 0)
            }><span>{index + 1}</span>{text}</li>)}
          </ol>
          {!t.phase || t.phase === 'failed' ? <>
            {saved && <p role="status">授权设置已保存到本机。</p>}
            <div className="access-actions">
              {t.phase === 'failed' && <button className="btn" disabled={disabled} onClick={() => void apply({ op: 'cancel' })}>取消</button>}
              <button className="btn primary" disabled={disabled || dirty || !client || !t.redirect}
                onClick={() => void apply({ op: 'authorize', clientId: clientId?.trim() || undefined })}>登录 Cloudflare</button>
            </div>
            <details className="access-help" key={t.clientId || 'empty'} open={!t.clientId}>
              <summary>{t.clientId ? '授权设置' : '首次配置 Cloudflare'}</summary>
              <label className="app-modal-field">OAuth 客户端 ID
                <input value={clientId ?? t.clientId ?? ''} autoComplete="off" placeholder="Cloudflare Client ID" onChange={e => { setClientId(e.target.value); setSaved(false); }} />
              </label>
              {web && <>
                <label className="app-modal-field">授权域名（可选）
                  <input autoComplete="off" spellCheck={false} placeholder="auth.example.org" value={authDomain ?? t.authDomain ?? ''}
                    onChange={e => { setAuthDomain(e.target.value); setSaved(false); }} />
                </label>
                <p>只填写你控制的授权站域名。远程 HTTPS 管理页会通过该站传递授权码。留空使用当前管理地址，本机 HTTP 登录始终直连。</p>
              </>}
              <button className="btn" disabled={disabled || !dirty} onClick={() => void apply({ op: 'save-oauth',
                clientId: client, authDomain: authDomain ?? t.authDomain ?? '' })}>保存授权设置</button>
              {t.redirect && <CopyLine label={dirty ? "当前已生效的回调地址" : "应用回调地址"} value={t.redirect} copy={copy} />}
              <p>使用授权码和 PKCE，保存后在 Cloudflare 登记回调地址。仅填写 Client ID，请勿粘贴密钥或令牌。</p>
              <button className="btn" disabled={disabled || !!t.phase} onClick={() => setMode('manual')}>手动接入</button>
            </details>
          </> : waiting ? <>
            <div className="access-row"><strong className="access-grow" role="status">{t.phase === 'creating' ? '正在配置隧道…' :
              t.phase === 'checking' ? '正在检查 DNS 记录…' : t.phase === 'exchanging' ? '正在读取可用域名…' : '请在系统浏览器完成授权'}</strong>
              {t.phase === 'authorizing' && web && loginLink && <button className="text-btn" onClick={() => void launch(window.open('about:blank', '_blank'), loginLink)}>重新打开</button>}
              <button className="btn" disabled={disabled} onClick={() => void apply({ op: 'cancel' })}>取消配置</button>
            </div>
          </> : <>
            <div className="access-row"><Badge status={{ tone: 'good', label: '已登录 Cloudflare' }} />
              <span className="muted">临时授权仅用于配置，到期后已连接的隧道继续运行。</span></div>
            {!t.configured ? <>
              <label className="app-modal-field">通过已授权区域选择所属账户<select value={selected?.id ?? ''} onChange={e => setZone(e.target.value)}>
                {t.zones?.map(z => <option value={z.id} key={z.id}>{z.name}</option>)}
              </select></label>
              <p className="muted">此步骤只创建节点隧道，不会添加 DNS 记录。</p>
              <button className="btn primary" disabled={busy || !selected} onClick={() => selected &&
                confirm('创建并连接节点隧道', '在所选账户创建一条专用隧道。域名将在空间中单独分配。',
                  { op: 'tunnel', tunnel: { op: 'create-node', zone: selected.id } })}>{t.pending ? '继续配置' : '创建并连接'}</button>
            </> : <button className="btn" onClick={() => window.dispatchEvent(new Event('synccat:role-spaces'))}>前往同步空间分配域名</button>}
            <button className="text-btn" disabled={busy} onClick={() => void apply({ op: 'cancel' })}>结束本次授权</button>
          </>}
        </> : <>
          <button className="text-btn" disabled={disabled} onClick={() => { setToken(''); setManualConfirm(false); setMode('auto'); }}>自动配置</button>
          <CopyLine label="现有隧道应指向的专用入口" value={t.ingress} copy={copy} />
          <small className="muted">输入已有专用 Tunnel 的运行令牌。之后为每个空间分别设置指向上方入口的主机名。</small>
          <label className="app-modal-field">隧道运行令牌<input type="password" autoComplete="off" placeholder="Tunnel token" value={token} onChange={e => setToken(e.target.value)} /></label>
          <label className="access-check"><input type="checkbox" checked={manualConfirm} onChange={e => setManualConfirm(e.target.checked)} />
            已确认这是专用隧道，仅配置上述入口和未匹配路径 404</label>
          <div className="access-actions"><button className="btn primary" disabled={!manualConfirm || !token.trim() || disabled || !!Object.keys(t.domains ?? {}).length}
            onClick={() => void apply({ op: 'manual-node', token: token.trim() })}>{t.configured ? '替换并连接' : '保存并连接'}</button></div>
        </>}
        {(problem || t.problem) && <p role="alert" className="app-modal-problem">{problem || t.problem}</p>}
      </div>
    </Card>}
    {view.admin && Object.keys(t.domains ?? {}).length > 0 && <Card title="空间域名">
      {Object.entries(t.domains ?? {}).map(([domain, id]) => <div key={domain} className="setting-row"><strong>{domain}</strong><span>{id}</span></div>)}
      <small>请在对应空间的共享设置中解除分配后再更换隧道。</small>
    </Card>}
    {authDialog}
    {error && <p role="alert">{error}</p>}
    {review && <Modal title={review.title} busy={busy} onCancel={() => setReview(undefined)} onSubmit={e => {
      e.preventDefault(); setReview(undefined); if (review.job.tunnel) void apply(review.job.tunnel);
    }} actions={<><button type="button" className="btn" onClick={() => setReview(undefined)}>取消</button>
      <button type="submit" className="btn primary" disabled={busy}>确认</button></>}>{review.message}</Modal>}
  </>;
}

export function Connection({ view, confirm, busy, verify, copy }: Panel) {
  const [host, setHost] = useState('');
  const [zone, setZone] = useState('');
  const [manual, setManual] = useState(false);
  const t = view.tunnel;
  const selected = t.zones?.find(z => z.id === zone) ?? t.zones?.[0];
  const auto = !manual && t.managed && !view.device;
  const value = host.trim().toLowerCase();
  const domain = auto ? value + '.' + selected?.name : value;
  const label = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
  const valid = auto ? !!selected && label.test(value) && t.phase === 'choose' :
    value.includes('.') && value.split('.').every(part => label.test(part));
  const settings = !view.device && <button className="text-btn" onClick={() => window.dispatchEvent(new Event('synccat:node-devices'))}>前往设备管理</button>;
  return <Card title="空间域名" action={<Badge status={tunnelBadge(t)} />}>
    <div className="access-group">
      {!view.admin ? <button className="btn" onClick={verify}>验证管理员</button> :
        !t.configured ? <p>请先在托管节点的设备管理中接入 Cloudflare Tunnel。{settings}</p> :
        t.host ? <>
          <CopyLine label="本空间专用域名" value={t.host} copy={copy} />
          <p className="muted">此域名只接受当前空间的分享链接与 AI 凭据。更换域名前请先解除分配。</p>
          <div className="access-actions">{settings}
            <button className="btn danger" disabled={busy || view.offline} onClick={() =>
              confirm('解除域名分配', '此域名将停止访问本空间。云端 DNS 和路由仍保留，其他空间不受影响。',
                { op: 'tunnel', tunnel: { op: 'unassign', host: t.host } })}>解除分配</button></div>
        </> : <>
          {t.managed && !view.device && <div className="segmented">
            <button aria-pressed={!manual} onClick={() => setManual(false)}>自动配置</button>
            <button aria-pressed={manual} onClick={() => setManual(true)}>已有域名</button>
          </div>}
          {auto && !selected ? <p>请在设备管理中登录 Cloudflare，授权后返回此处。{settings}</p> : <>
            <div className={auto ? 'access-domain' : 'access-group'}>
              <label className="app-modal-field">{auto ? '子域名' : '已配置的完整域名'}
                <input value={host} onChange={e => setHost(e.target.value)} placeholder={auto ? 'project' : 'project.example.com'} />
              </label>
              {auto && <label className="app-modal-field">已授权区域<select value={selected?.id} onChange={e => setZone(e.target.value)}>
                {t.zones?.map(z => <option value={z.id} key={z.id}>{z.name}</option>)}
              </select></label>}
            </div>
            {!auto && <CopyLine label="先在 Cloudflare 将此主机名路由到本节点隧道的专用入口" value={t.ingress} copy={copy} />}
            <div className="access-actions">{settings}<button className="btn primary" disabled={!valid || busy || view.offline || t.phase === 'creating'}
              onClick={() => confirm('为当前空间分配域名', <><strong>{domain}</strong><p>{auto ?
                '检查 DNS 冲突后，在本节点隧道添加路由和代理 CNAME。' : '请确认此域名已指向本节点的专用隧道。此操作仅保存本地映射。'}</p>现有分享与 AI 授权将可通过此域名使用。</>,
                { op: 'tunnel', tunnel: { op: auto ? 'publish' : 'assign', host: domain, zone: auto ? selected?.id : undefined } })}>
              {t.phase === 'creating' ? '正在分配…' : '分配域名'}</button></div>
          </>}
        </>}
      {t.problem && <p role="alert" className="app-modal-problem">{t.problem}</p>}
    </div>
  </Card>;
}
