import { useState } from 'react';
import { Badge, Card, Tip } from '../ui';
import { errorMessage } from '../web/consoleState';
import { CopyLine } from './Fields';
import { dateText, tunnelBadge } from './model';
import type { Job, Panel } from './model';

function Check({ name, ok, checked }: { name: string; ok: boolean; checked: boolean }) {
  return <div><span>{name}</span><Badge status={ok ? { label: '通过', tone: 'good' } :
    checked ? { label: '未通过', tone: 'warning' } : { label: '待检查', tone: 'neutral' }} /></div>;
}

export function Connection(panel: Panel) {
  const { view, verify, confirm, busy, run, copy, web } = panel;
  const t = view.tunnel;
  const [mode, setMode] = useState<'auto' | 'manual'>('auto');
  const [clientId, setClientId] = useState<string>();
  const [host, setHost] = useState('');
  const [token, setToken] = useState('');
  const [zone, setZone] = useState('');
  const [prefix, setSubdomain] = useState<string>();
  const [problem, setProblem] = useState('');
  const [loginLink, setLoginLink] = useState('');
  const [manualConfirm, setManualConfirm] = useState(false);
  const disabled = busy || !!view.offline;
  const selected = t.zones?.find(z => z.id === zone) ?? t.zones?.find(z => t.pending?.endsWith('.' + z.name)) ?? t.zones?.[0];
  const subdomain = prefix ?? t.pending?.split('.')[0] ?? 'share';
  const fullName = selected && subdomain.trim() ? subdomain.trim().toLowerCase() + '.' + selected.name : '';
  const canSubmit = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(subdomain.trim().toLowerCase()) && !!selected;
  const client = (clientId ?? t.clientId ?? '').trim();
  const checked = !!fullName && t.previewHost === fullName && !!t.previewName;
  const waiting = t.phase === 'checking' || t.phase === 'authorizing' || t.phase === 'exchanging' || t.phase === 'creating';

  async function apply(request: NonNullable<Job['tunnel']>) {
    setProblem('');
    // Open the browsing context during the user gesture, before awaiting
    // the server. The actual provider URL is checked before navigation.
    const popup = web && request.op === 'authorize' ? window.open('about:blank', '_blank') : null;
    try {
      if (popup) popup.opener = null;
      const result = await run({ op: 'tunnel', tunnel: request });
      if (web && request.op === 'authorize') {
        const url = new URL(result.tunnel.url || '');
        if (url.origin !== 'https://dash.cloudflare.com' || url.pathname !== '/oauth2/auth' || url.username || url.password) {
          throw new Error('官方授权地址无效，请重新发起。');
        }
        setLoginLink(url.href);
        if (popup) popup.location.replace(url.href);
      }
      if (request.op === 'manual') { setToken(''); setHost(''); setManualConfirm(false); }
      if (request.op === 'cancel') setLoginLink('');
    } catch (reason) { popup?.close(); setProblem(errorMessage(reason)); }
  }
  return <>
    <Card title="Cloudflare Tunnel" tip="同一服务节点的多个空间共用这条隧道。启停会影响全部外部访问，设备间文件同步和本地管理保持独立。"
      action={<Badge status={tunnelBadge(t)} />}>
      <div className="access-group">
        {t.host && <CopyLine label="固定域名" value={t.host} copy={copy} />}
        <div className="access-checks">
          <Check name="连接程序" ok={t.running} checked={t.enabled} />
          <Check name="隧道连接" ok={t.connected} checked={t.running} />
          <Check name="HTTPS 可达" ok={t.reachable} checked={!!t.checked} />
          <Check name="入口隔离" ok={t.isolated} checked={t.reachable} />
        </div>
        {t.notice && <p className="access-warning">{t.notice}</p>}
        <div className="access-row"><small className="access-grow">{t.checked ? '最近检查 ' + dateText(t.checked) : '仅开放访客分享与 AI 接口'}</small>
          {!view.admin ? <button className="btn primary" onClick={verify}>验证管理员</button> :
            t.configured && (t.enabled ? <>
              <button className="btn" disabled={disabled} onClick={() => void apply({ op: 'check' })}>重新检查</button>
              <button className="btn danger" disabled={disabled} onClick={() => confirm('停用整条隧道',
                '该节点所有空间的公网访问将中断，分享授权和同步配置会保留。', { op: 'tunnel', tunnel: { op: 'stop' } })}>停用隧道</button>
            </> : <button className="btn primary" disabled={disabled} onClick={() => void apply({ op: 'start' })}>启用隧道</button>)}
        </div>
      </div>
    </Card>
    {view.admin && <Card title="节点配置" tip="自动配置需要 Cloudflare 账户、已托管的域名和已登记的 OAuth 客户端。手动接入仅使用现有隧道的运行凭据。"
      action={<div className="segmented">
        <button aria-pressed={mode === 'auto'} onClick={() => setMode('auto')}>自动配置</button>
        <button aria-pressed={mode === 'manual'} disabled={!!t.phase} onClick={() => setMode('manual')}>手动接入</button>
      </div>}>
      <div className="access-group">
        {t.pending && <div className="access-warning">
          上次配置 · {t.pending} · {t.steps?.length ? '已完成 ' + t.steps.join('、') : '已登记，等待创建'}
          {t.phase !== 'creating' && t.phase !== 'checking' && <button className="text-btn" onClick={() => confirm('清除本机进度',
            '保留 Cloudflare 已创建的隧道和 DNS，仅清除本次未完成的配置记录。', { op: 'tunnel', tunnel: { op: 'discard' } })}>清除进度</button>}
        </div>}
        {mode === 'auto' ? <>
          <ol className="access-steps">
            {['授权', '选择域名', '创建并连接'].map((text, index) => <li key={text} data-current={
              index === (t.phase === 'creating' ? 2 : t.phase === 'choose' || t.phase === 'checking' ? 1 : 0)
            }><span>{index + 1}</span>{text}</li>)}
          </ol>
          {!t.phase || t.phase === 'failed' ? <>
            <label className="app-modal-field">OAuth 客户端 ID
              <input value={clientId ?? t.clientId ?? ''} autoComplete="off" placeholder="Cloudflare Client ID" onChange={e => setClientId(e.target.value)} />
            </label>
            {t.redirect && <CopyLine label="应用回调地址" value={t.redirect} copy={copy} />}
            <details className="access-help"><summary>首次使用如何登记应用</summary>
              <p>在 Cloudflare 的 OAuth clients 中登记桌面或浏览器应用，选择授权码与 PKCE，填写上方回调地址。</p>
              <p>只需域名读取、DNS 读写及 Tunnel 读写权限。将 Client ID 填回这里，无需客户端密钥。</p>
              <code>zone.read · dns.read · dns.write · argotunnel.read · argotunnel.write</code>
            </details>
            <div className="access-actions">
              {t.phase === 'failed' && <button className="btn" disabled={disabled} onClick={() => void apply({ op: 'cancel' })}>取消</button>}
              <button className="btn primary" disabled={disabled || !client || !t.redirect}
                onClick={() => void apply({ op: 'authorize', clientId: client })}>前往 Cloudflare 授权</button>
            </div>
          </> : waiting ? <>
            <div className="access-row"><strong className="access-grow" role="status">{t.phase === 'creating' ? '正在配置隧道与 DNS…' :
              t.phase === 'checking' ? '正在检查 DNS 记录…' : t.phase === 'exchanging' ? '正在读取可用域名…' : '请在系统浏览器完成授权'}</strong>
              {t.phase === 'authorizing' && web && loginLink && <a href={loginLink} target="_blank" rel="noreferrer" className="text-btn">重新打开</a>}
              <button className="btn" disabled={disabled} onClick={() => void apply({ op: 'cancel' })}>取消配置</button>
            </div>
          </> : <>
            <div className="access-domain">
              <label className="app-modal-field">子域名<input value={subdomain} spellCheck={false} onChange={e => setSubdomain(e.target.value)} /></label>
              <label className="app-modal-field">已授权域名<select value={selected?.id ?? ''} onChange={e => setZone(e.target.value)}>
                {t.zones?.map(z => <option value={z.id} key={z.id}>{z.name}</option>)}
              </select></label>
            </div>
            {checked ? <div className="access-group">
              <div className="access-row"><Badge status={{ label: '域名已核对', tone: 'good' }} /><code className="mono">{fullName}</code></div>
              <div className="access-row"><span>专用隧道</span><code className="mono">{t.previewName}</code></div>
              <p className="muted">固定域名使用代理 CNAME，未匹配的请求返回 404。</p>
            </div> : <div className="access-row"><span className="access-grow mono">{fullName || '请输入子域名'}</span>
              <button className="btn" disabled={!canSubmit || disabled || !selected} onClick={() => selected &&
                void apply({ op: 'check-domain', zone: selected.id, host: fullName })}>检查域名</button></div>}
            <div className="access-row"><span>专用路由</span><code className="mono">{t.ingress}</code></div>
            <div className="access-actions"><button className="btn" disabled={disabled} onClick={() => void apply({ op: 'cancel' })}>取消配置</button>
              <button className="btn primary" disabled={!checked || !canSubmit || disabled || !selected} onClick={() => {
                if (!selected) return;
                confirm('确认自动配置', <>将为 <strong>{fullName}</strong> 创建或继续配置专用隧道 <code>{t.previewName}</code>、路由和 CNAME 记录，完成后接入共享入口。已有 DNS 记录不会被覆盖。
                  {t.configured && <p>新配置将替换当前连接，请重新分发使用原域名的链接。</p>}</>,
                  { op: 'tunnel', tunnel: { op: 'create', zone: selected.id, host: fullName } });
              }}>{t.pending ? '继续配置' : '创建并连接'}</button></div>
          </>}
        </> : <>
          <CopyLine label="现有隧道应指向的专用入口" value={t.ingress} copy={copy} />
          <label className="app-modal-field">固定域名<input value={host} placeholder="share.example.com" autoComplete="off" onChange={e => setHost(e.target.value)} /></label>
          <label className="app-modal-field">隧道运行令牌<input type="password" autoComplete="off" placeholder="Tunnel token" value={token} onChange={e => setToken(e.target.value)} /></label>
          <label className="access-check"><input type="checkbox" checked={manualConfirm} onChange={e => setManualConfirm(e.target.checked)} />
            已确认这是专用隧道，仅配置上述入口和未匹配路径 404</label>
          <div className="access-actions"><button className="btn primary" disabled={!manualConfirm || !token.trim() || !host.trim() || disabled}
            onClick={() => void apply({ op: 'manual', host: host.trim(), token: token.trim() })}>{t.configured ? '替换并连接' : '保存并连接'}</button></div>
        </>}
        {(problem || t.problem) && <p role="alert" className="app-modal-problem">{problem || t.problem}</p>}
      </div>
    </Card>}
    {!view.admin && <p className="muted">完成管理员验证后，可自动配置或手动接入已有隧道。</p>}
    <div className="access-help muted">节点级设置 <Tip text="入口可达性和访问权限分别检查。域名配置成功后，请在每个空间单独开启普通分享或授权 AI。" /></div>
  </>;
}
