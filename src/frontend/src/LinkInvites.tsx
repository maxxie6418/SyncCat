import { useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { Modal } from './Modal';
import { dockerInviteLink } from './linkInvite';
import type { CreatedLinkInvite, LinkInviteInfo } from './linkInvite';
import type { SpaceStorage } from './model';
import { SpaceStorageSelect } from './SpaceStorageSelect';
import type { Workspace } from './useWorkspace';

function message(error: unknown, ...secrets: string[]) {
  const text = error instanceof Error ? error.message : String(error);
  if (secrets.some(secret => secret && text.includes(secret)) || /synccat:\/\/|#(?:join|invite)=/i.test(text)) {
    return '邀请处理失败，请检查输入后重试。';
  }
  return text;
}

function InviteSummary({ info }: { info: LinkInviteInfo }) {
  const expires = new Date(info.expiresAt);
  return <>
    <p><strong>{info.label || info.folderId}</strong> · {info.mode === 'receiveonly' ? '接收端仅接收' : '双向同步'}
      {info.requiresPassword ? ' · 已设口令' : ' · 无口令'}</p>
    <p>仅供一台设备加入 · {Number.isFinite(expires.getTime())
      ? <time dateTime={info.expiresAt}>{expires.toLocaleString('zh-CN')} 到期</time> : '到期时间未知'}</p>
    {info.mode === 'receiveonly' && <small>仅接收由接收端执行。加入后模式锁定，接收端的修改不会发回。</small>}
  </>;
}

type SendProps = { folderId: string; ws: Workspace; disabled: boolean };

// Keep the link and credentials only while this space's dialog is open.
export function SendLinkDialog({ folderId, ws, disabled, close }: SendProps & { close: () => void }) {
  const space = ws.snapshot?.spaces.find(item => item.id === folderId);
  const onlyReceive = !!space?.type && space.type !== 'sendreceive';
  const [busy, setBusy] = useState(false);
  const [mode, setMode] = useState<LinkInviteInfo['mode']>('sendreceive');
  const [password, setPassword] = useState('');
  const [receiveAt, setReceiveAt] = useState('');
  const [issued, setIssued] = useState<CreatedLinkInvite>();
  const [view, setView] = useState<'edit' | 'result' | 'revoke'>('edit');
  const [copied, setCopied] = useState(false);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const active = useRef(true);
  useEffect(() => {
    active.current = true;
    return () => { active.current = false; };
  }, []);

  function changeView(next: typeof view) {
    setError('');
    setNotice('');
    setView(next);
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || disabled || view === 'revoke') return;
    const website = receiveAt.trim();
    setError('');
    setNotice('');
    setBusy(true);
    try {
      if (view === 'result' && issued) {
        setCopied(await ws.copyValue(issued.link, '邀请链接'));
        return;
      }
      if (website) {
        try { dockerInviteLink(website, ''); }
        catch { setError('请输入接收方 Docker 管理地址，如 https://sync.example.com。'); return; }
      }
      const result = await ws.commands.linkInvite<CreatedLinkInvite>({
        action: 'create', folderId, mode: onlyReceive ? 'receiveonly' : mode, password,
      });
      if (!active.current) return;
      const link = website ? dockerInviteLink(website, result.code) : result.link;
      setPassword('');
      setIssued({ ...result, link });
      setView('result');
      setCopied(await ws.copyValue(link, '邀请链接'));
    } catch (reason) {
      setError(message(reason, password, website));
    } finally {
      setBusy(false);
    }
  }

  async function revoke() {
    if (busy || disabled) return;
    setBusy(true);
    setError('');
    try {
      await ws.commands.linkInvite({ action: 'revoke', folderId });
      setIssued(undefined);
      setPassword('');
      setView('edit');
      setNotice('此空间已无未使用的邀请链接。已加入的设备不受影响。');
    } catch (reason) {
      setError(message(reason));
    } finally {
      setBusy(false);
    }
  }

  return <Modal title="空间邀请链接" size="medium" busy={busy} onCancel={close} onSubmit={submit}
    actions={view === 'revoke' ? <>
      <button className="btn" type="button" disabled={busy} onClick={() => changeView(issued ? 'result' : 'edit')}>取消</button>
      <button className="btn confirm-danger" type="button" disabled={busy || disabled} onClick={() => void revoke()}>确认撤销</button>
    </> : <>
      <button className="btn danger" type="button" disabled={busy || disabled} onClick={() => changeView('revoke')}>撤销未使用链接</button>
      {issued && <button className="btn" type="button" disabled={busy} onClick={() => changeView(view === 'result' ? 'edit' : 'result')}>
        {view === 'result' ? '重新设置' : '返回已生成链接'}
      </button>}
      <button className="btn primary" type="submit" disabled={busy || disabled}>
        {view === 'result' ? '再次复制' : '生成并复制'}
      </button>
    </>}>
    {notice && <p role="status">{notice}</p>}
    {view === 'revoke' ? <>
      <p>撤销「{space?.label || folderId}」的未使用链接？撤销后，收件人无法再用它加入。</p>
      <p>已使用的链接和现有共享不受影响。若要停止分享，请在同步信息中选择对应设备。</p>
    </> : view === 'result' && issued ? <>
      <InviteSummary info={issued} />
      {!busy && (copied ? <p role="status">已复制邀请链接。再次复制不会生成新链接。</p> : <>
        <p role="alert">已生成邀请，自动复制失败。请手动复制下方链接。</p>
        <label className="app-modal-field">已生成的链接
          <input value={issued.link} readOnly autoComplete="off" spellCheck={false} onFocus={event => event.currentTarget.select()} />
        </label>
      </>)}
      <small>请仅发给可信设备，关闭窗口后不再显示此链接。{issued.requiresPassword && '请另行告知口令。'}</small>
    </> : <>
      <p>「{space?.label || folderId}」的链接有效期为 15 分钟，仅供一台设备加入。<strong>生成新链接会替换此空间未使用的旧链接。</strong></p>
      <label className="app-modal-field">同步模式
        <select disabled={busy || onlyReceive} value={onlyReceive ? 'receiveonly' : mode} onChange={event => setMode(event.target.value === 'receiveonly' ? 'receiveonly' : 'sendreceive')}>
          <option value="sendreceive">双向同步</option>
          <option value="receiveonly">接收端仅接收</option>
        </select>
      </label>
      {(onlyReceive || mode === 'receiveonly') && <small>{onlyReceive && '当前空间只支持邀请对方仅接收。'}此限制由接收端执行。</small>}
      <label className="app-modal-field">邀请口令（可选）
        <input type="password" inputMode="numeric" pattern="[0-9]{4,12}" maxLength={12} disabled={busy}
          autoComplete="off" value={password} onChange={event => setPassword(event.target.value)} placeholder="4 至 12 位数字" />
      </label>
      {issued?.requiresPassword && !password && <small>上次的口令不会沿用。留空将生成无口令链接。</small>}
      <label className="app-modal-field">接收方 Docker 管理地址（可选）
        <input type="url" value={receiveAt} disabled={busy} autoComplete="off" onChange={event => setReceiveAt(event.target.value)} placeholder="用于生成直达接收节点的链接" />
      </label>
    </>}
    {error && <p className="app-modal-problem" role="alert">{error}</p>}
  </Modal>;
}

export function JoinLinkInvite({ initial, ws, onClose, onJoined }: {
  initial: string; ws: Workspace; onClose: () => void; onJoined: (folderId: string) => void;
}) {
  const [link, setLink] = useState(initial);
  const [info, setInfo] = useState<LinkInviteInfo>();
  const [password, setPassword] = useState('');
  const [passwordAccepted, setPasswordAccepted] = useState(false);
  const [directory, setDirectory] = useState('');
  const [storage, setStorage] = useState<SpaceStorage>('default');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(Boolean(initial));
  const { commands, web } = ws;
  const needPassword = info?.requiresPassword && !passwordAccepted;
  const ready = info && !needPassword;
  const blocked = busy || !link.trim() || Boolean(needPassword && !password) || Boolean(ready && web && !directory.trim());
  const active = useRef(true);

  useEffect(() => {
    active.current = true;
    let current = true;
    if (initial) commands.linkInvite<LinkInviteInfo>({ action: 'inspect', link: initial })
      .then(result => { if (current) setInfo(result); })
      .catch(reason => { if (current) setError(message(reason, initial)); })
      .finally(() => { if (current) setBusy(false); });
    return () => { active.current = false; current = false; };
  }, [commands, initial]);

  function changeLink() {
    setLink('');
    setInfo(undefined);
    setPassword('');
    setPasswordAccepted(false);
    setDirectory('');
    setStorage('default');
    setError('');
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (blocked) return;
    setBusy(true);
    setError('');
    try {
      if (!info || needPassword) {
        const confirmed = await commands.linkInvite<LinkInviteInfo>({ action: 'inspect', link: link.trim(), password });
        if (password) setPasswordAccepted(true);
        setInfo(confirmed);
      } else {
        const folderId = await commands.linkInvite<string | null>({ action: 'join', link: link.trim(), password, directory, storage: web ? storage : undefined });
        if (folderId && active.current) onJoined(folderId);
      }
    } catch (reason) {
      const detail = message(reason, link.trim(), password);
      if (needPassword || (info?.requiresPassword && detail.includes('口令'))) {
        setPasswordAccepted(false);
        setPassword('');
      }
      setError(detail);
    } finally {
      setBusy(false);
    }
  }

  return <Modal title="通过链接加入" size="medium" busy={busy} onCancel={onClose} onSubmit={submit} actions={<>
    <button className="btn" type="button" disabled={busy} onClick={onClose}>取消</button>
    {info && <button className="btn" type="button" disabled={busy} onClick={changeLink}>更换链接</button>}
    <button className="btn primary" type="submit" disabled={blocked}>
      {!info ? '查看邀请' : needPassword ? '验证口令' : web ? '确认加入' : '选择文件夹并加入'}
    </button>
  </>}>
    {!info ? <>
      <label className="app-modal-field">邀请链接
        <input value={link} onChange={event => { setLink(event.target.value); setError(''); }} maxLength={9216} autoFocus
          autoComplete="off" spellCheck={false} placeholder="粘贴 SyncCat 邀请链接" disabled={busy} />
      </label>
      <small>请确认发送方在线，可通过局域网、互通的 Tailnet 或 HTTPS 地址访问。查看邀请不会加入空间。</small>
    </> : <InviteSummary info={info} />}
    {needPassword ? <label className="app-modal-field">邀请口令
      <input value={password} onChange={event => { setPassword(event.target.value); setError(''); }} type="password" inputMode="numeric"
        pattern="[0-9]{4,12}" placeholder="4 至 12 位数字" maxLength={12} autoComplete="off" autoFocus disabled={busy} />
    </label> : null}
    {ready && web ? <>
      <SpaceStorageSelect value={storage} onChange={setStorage} available={ws.snapshot?.nasStorage} disabled={busy} />
      <label className="app-modal-field">服务器目录名
        <input value={directory} onChange={event => setDirectory(event.target.value)} maxLength={120} placeholder="输入已有空目录名或新目录名" autoFocus disabled={busy} />
      </label>
    </> : null}
    {ready && <small>{web ? '只填写存储位置下的目录名。' : '请选择已有空文件夹或新建文件夹。'}加入时会登记发送方设备并开始同步，请确认邀请来源可信。</small>}
    {busy ? <small role="status">正在处理邀请…</small> : null}
    {error ? <p className="app-modal-problem" role="alert">{error}</p> : null}
  </Modal>;
}
