import { useCallback, useEffect, useRef, useState } from 'react';
import type { FormEvent, SyntheticEvent } from 'react';
import { Modal } from './Modal';
import { dockerInviteLink, inviteChannels, resolveInvite } from './linkInvite';
import type { CreatedLinkInvite, InviteChannel, InviteFolder, LinkInviteInfo } from './linkInvite';
import type { SpaceStorage } from './model';
import { desktop } from './runtime';
import { SpaceStorageSelect } from './SpaceStorageSelect';
import type { Workspace } from './useWorkspace';
import { consoleURL, useResourceQuery } from './web/consoleState';
import { api } from './web/requests';
import './link-invites.css';

function message(error: unknown, ...secrets: string[]) {
  const text = error instanceof Error ? error.message : String(error);
  if (secrets.some(secret => secret && text.includes(secret)) || /synccat:\/\/|#(?:join|invite)=/i.test(text)) {
    return '邀请处理失败，请检查输入后重试。';
  }
  return text;
}

const validCode = (value: string) => /^[0-9]{4}$/.test(value);

function CodeField({ value, disabled, change, focus }: {
  value: string; disabled: boolean; change: (code: string) => void; focus?: boolean;
}) {
  // Do not truncate pasted codes. A fifth digit must invalidate the submission.
  return <label className="app-modal-field">识别码（4 位数字）
    <input type="password" inputMode="numeric" pattern="[0-9]{4}" required disabled={disabled}
      data-dialog-focus={focus ? '' : undefined} autoComplete="off" value={value} aria-invalid={!!value && !validCode(value)}
      onChange={event => change(event.target.value)} placeholder="请输入识别码" />
  </label>;
}

function useExpired(expiresAt?: string) {
  const [, update] = useState(0);
  const expires = expiresAt ? Date.parse(expiresAt) : NaN;
  const expired = Number.isFinite(expires) && expires <= Date.now();
  useEffect(() => {
    if (!Number.isFinite(expires) || expired) return;
    const timer = window.setTimeout(() => update(n => n + 1), Math.max(0, expires - Date.now()) + 1);
    return () => window.clearTimeout(timer);
  }, [expired, expires]);
  return expired;
}

function InviteSummary({ info, recipient, unconfirmed }: {
  info: LinkInviteInfo; recipient?: boolean; unconfirmed?: boolean;
}) {
  const expires = new Date(info.expiresAt);
  return <div className="link-summary">
    <p><strong>{info.label || info.folderId}</strong> · {info.mode === 'receiveonly' ? '接收端仅接收' : '双向同步'}</p>
    {recipient && <>
      <p>来源设备　<strong>{info.sourceName || info.sourceDeviceId || '未知'}</strong>
        {' · '}{unconfirmed || info.sourceOnline == null ? '在线状态待核实' : info.sourceOnline ? '核验时在线' : '核验时离线'}</p>
      {info.sourceDeviceId && info.sourceName && <code>{info.sourceDeviceId}</code>}
    </>}
    <small>{inviteChannels[info.channel] || '旧版邀请'} · {Number.isFinite(expires.getTime())
      ? <time className="mono" dateTime={info.expiresAt}>{expires.toLocaleString('zh-CN')} 到期</time> : '到期时间未知'}</small>
    {info.mode === 'receiveonly' && <small>仅接收由接收端执行，加入后同步模式锁定。</small>}
  </div>;
}

function Problem({ text }: { text: string }) {
  const element = useRef<HTMLParagraphElement>(null);
  useEffect(() => { element.current?.scrollIntoView({ block: 'nearest' }); }, [text]);
  return <p ref={element} className="app-modal-problem" role="alert">{text}</p>;
}

type SendProps = { folderId: string; ws: Workspace; disabled: boolean };

// Keep the link and credentials only while this space's dialog is open.
export function SendLinkDialog({ folderId, ws, disabled, close }: SendProps & { close: () => void }) {
  const space = ws.snapshot?.spaces.find(item => item.id === folderId);
  const onlyReceive = !!space?.type && space.type !== 'sendreceive';
  const [busy, setBusy] = useState(false);
  const [mode, setMode] = useState<LinkInviteInfo['mode']>('sendreceive');
  const [channel, setChannel] = useState<InviteChannel>(ws.web ? 'https' : 'lan');
  const [password, setPassword] = useState('');
  const [receiveAt, setReceiveAt] = useState('');
  const [issued, setIssued] = useState<CreatedLinkInvite>();
  const [view, setView] = useState<'edit' | 'result' | 'revoke'>('edit');
  const [copied, setCopied] = useState(false);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const expired = useExpired(issued?.expiresAt);
  const blocked = busy || disabled || (view === 'result' ? expired : !validCode(password));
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
    if (blocked || view === 'revoke') return;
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
        action: 'create', folderId, mode: onlyReceive ? 'receiveonly' : mode, channel, password,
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
      setNotice('已撤销此空间所有未使用的链接，已加入的设备不受影响。');
    } catch (reason) {
      setError(message(reason));
    } finally {
      setBusy(false);
    }
  }

  return <Modal title="空间邀请链接" className="link-invite" size="medium" busy={busy} onCancel={close} onSubmit={submit}
    actions={view === 'revoke' ? <>
      <button className="btn" type="button" disabled={busy} onClick={() => changeView(issued ? 'result' : 'edit')}>取消</button>
      <button className="btn confirm-danger" type="button" disabled={busy || disabled} onClick={() => void revoke()}>确认撤销</button>
    </> : <>
      <button className="btn danger" type="button" disabled={busy || disabled} onClick={() => changeView('revoke')}>撤销未使用链接</button>
      {issued && <button className="btn" type="button" disabled={busy} onClick={() => changeView(view === 'result' ? 'edit' : 'result')}>
        {view === 'result' ? '新建链接' : '返回链接'}
      </button>}
      <button className="btn primary" type="submit" disabled={blocked}>
        {view === 'result' ? '再次复制' : '生成并复制'}
      </button>
    </>}>
    {notice && <p role="status">{notice}</p>}
    {view === 'revoke' ? <>
      <p>撤销「{space?.label || folderId}」的所有未使用链接？撤销后，收件人无法再用这些链接加入。</p>
      <p>已加入的设备不受影响。若要停止分享，请在同步信息中选择对应设备。</p>
    </> : view === 'result' && issued ? <>
      <InviteSummary info={issued} />
      {expired ? <Problem text="邀请已到期，请新建链接。" /> : <>
        {!busy && (copied ? <p role="status">已复制邀请链接。请另行告知对方 4 位识别码。</p> : <>
          <p role="alert">自动复制失败，请手动复制链接并另行告知识别码。</p>
          <label className="app-modal-field">已生成的链接
            <input value={issued.link} readOnly autoComplete="off" spellCheck={false} onFocus={event => event.currentTarget.select()} />
          </label>
        </>)}
        <small>请保持 SyncCat 在线，退出{issued.channel === 'syncthing' && '或更改全局发现、同步中继设置'}后需重新生成链接。关闭此窗口后无法再次复制。</small>
      </>}
    </> : <>
      <p><strong>{space?.label || folderId}</strong> · 2 小时内有效，仅限一台设备加入。新链接不影响已有链接。</p>
      <div className="link-options">
        <label className="app-modal-field">邀请方式
          <select disabled={busy} value={channel} onChange={event => setChannel(event.target.value as InviteChannel)}>
            {Object.entries(inviteChannels).map(([value, name]) =>
              (ws.web || value !== 'https') && <option key={value} value={value}>{name}</option>)}
          </select>
        </label>
        <label className="app-modal-field">同步模式
          <select disabled={busy || onlyReceive} value={onlyReceive ? 'receiveonly' : mode} onChange={event => setMode(event.target.value === 'receiveonly' ? 'receiveonly' : 'sendreceive')}>
            <option value="sendreceive">双向同步</option>
            <option value="receiveonly">接收端仅接收</option>
          </select>
        </label>
      </div>
      {onlyReceive && <small>当前空间仅支持邀请对方接收，此限制由接收端执行。</small>}
      <CodeField value={password} disabled={busy} change={setPassword} />
      <small>请另行告知识别码，累计输错 5 次链接即失效。请保持 SyncCat 在线，退出后需重新生成链接。</small>
      <label className="app-modal-field">接收方 Docker 管理地址（可选）
        <input type="url" value={receiveAt} disabled={busy} autoComplete="off" onChange={event => setReceiveAt(event.target.value)} placeholder="用于生成直达接收节点的链接" />
      </label>
    </>}
    {error && <Problem text={error} />}
  </Modal>;
}

function DiscoveryNotice({ web }: { web: boolean }) {
  type Network = { discovery?: { mode: string } };
  const read = useCallback((signal: AbortSignal) => web
    ? api<Network>(consoleURL('native/query'), { kind: 'network' }, signal)
    : desktop.native<Network>({ kind: 'network' }), [web]);
  const { value } = useResourceQuery(read);
  if (value?.discovery?.mode !== 'off') return null;
  return <small role="status">本机已关闭全局发现，加入后文件可能无法同步。若无法直连，
    {web ? '可在「设备管理 → 管理策略 → 收发限速与固定地址」设置对端的固定同步地址。'
      : '请与发送方核对全局发现设置，或请对方在 Web 端配置本机的固定同步地址。'}</small>;
}

export function JoinLinkInvite({ initial, ws, onClose, onJoined }: {
  initial: string; ws: Workspace; onClose: () => void; onJoined: (folderId: string) => void;
}) {
  const [link, setLink] = useState(initial);
  const [info, setInfo] = useState<LinkInviteInfo>();
  const [password, setPassword] = useState('');
  const [directory, setDirectory] = useState('');
  const [storage, setStorage] = useState<SpaceStorage>('default');
  const [folder, setFolder] = useState<InviteFolder>();
  const [error, setError] = useState('');
  const [operation, setOperation] = useState<'inspect' | 'pick' | 'join'>();
  const current = useRef<AbortController | null>(null);
  const preview = useRef<HTMLElement>(null);
  const { commands, web } = ws;
  const expired = useExpired(info?.expiresAt);
  const busy = !!operation;
  const validDirectory = storage === 'nas' ? ws.snapshot?.nasStorage && !!directory
    : directory && !directory.startsWith('.') && directory.trim() === directory && !/[/\\\p{Cc}]/u.test(directory);
  const blocked = busy || expired || !link.trim() || !validCode(password) || (info && !(web ? ws.snapshot && validDirectory : folder));

  useEffect(() => () => current.current?.abort(), []);
  useEffect(() => () => {
    if (folder) void desktop.releaseInviteFolder(folder.selectionId).catch(() => {});
  }, [folder]);
  useEffect(() => {
    if (directory || folder) preview.current?.scrollIntoView({ block: 'nearest' });
  }, [directory, folder]);

  function changeLink() {
    setLink('');
    setInfo(undefined);
    setPassword('');
    setDirectory('');
    setStorage('default');
    setFolder(undefined);
    setError('');
  }

  async function pick() {
    if (current.current || !info || expired) return;
    const task = new AbortController();
    current.current = task;
    setOperation('pick');
    setError('');
    try {
      const selection = await desktop.pickInviteFolder(link.trim());
      if (selection && task.signal.aborted) await desktop.releaseInviteFolder(selection.selectionId);
      else if (selection) setFolder(selection);
    } catch (reason) {
      if (!task.signal.aborted) setError(message(reason, link.trim(), password));
    } finally {
      current.current = null;
      setOperation(undefined);
    }
  }

  async function submit(event: SyntheticEvent) {
    event.preventDefault();
    if (current.current || blocked) return;
    const task = new AbortController();
    current.current = task;
    const credentials = { link: link.trim(), password };
    setError('');
    setOperation(info ? 'join' : 'inspect');
    try {
      if (!info) {
        const confirmed = await resolveInvite<LinkInviteInfo>(commands.linkInvite, { action: 'inspect', ...credentials }, task.signal);
        if (!task.signal.aborted) setInfo(confirmed);
      } else {
        const destination = web ? { directory, storage } : { selectionId: folder!.selectionId };
        const id = await resolveInvite<string>(commands.linkInvite, { action: 'join', ...credentials, ...destination }, task.signal);
        if (!task.signal.aborted) onJoined(id);
      }
    } catch (reason) {
      if (task.signal.aborted) return;
      if (!info) setPassword('');
      setError(message(reason, credentials.link, password));
    } finally {
      current.current = null;
      setOperation(undefined);
    }
  }

  // Enter in a directory field must not claim an invitation. Joining requires
  // activation of the confirmation button itself, by click or keyboard.
  return <Modal title="通过链接加入" className="link-invite" size="medium" busy={busy && operation !== 'inspect'} onCancel={onClose}
    onSubmit={event => info ? event.preventDefault() : void submit(event)} actions={<>
    <button className="btn" type="button" disabled={busy && operation !== 'inspect'} onClick={onClose}>取消</button>
    {info && <button className="btn" type="button" disabled={busy} onClick={changeLink}>更换链接</button>}
    <button className="btn primary" type={info ? 'button' : 'submit'} onClick={info ? submit : undefined} disabled={blocked}>
      {operation === 'inspect' ? '正在核验…' : operation === 'join' ? '正在加入…' : info ? '确认加入' : '核验邀请'}
    </button>
  </>}>
    {!info ? <>
      <label className="app-modal-field">邀请链接
        <input value={link} onChange={event => { setLink(event.target.value); setError(''); }} maxLength={9216} required
          data-dialog-focus={!initial ? '' : undefined} autoComplete="off" spellCheck={false} placeholder="粘贴 SyncCat 邀请链接" disabled={busy} />
      </label>
      <CodeField value={password} change={value => { setPassword(value); setError(''); }} disabled={busy} focus={!!initial} />
      <small>请向发送方单独获取 4 位识别码。累计输错 5 次，链接将失效。</small>
    </> : <>
      <InviteSummary info={info} recipient unconfirmed={!!error} />
      {info.channel === 'syncthing' && !expired && <DiscoveryNotice web={web} />}
      {web ? <>
        <SpaceStorageSelect value={storage} onChange={setStorage} snapshot={ws.snapshot} disabled={busy || expired}
          directory={directory} select={setDirectory} preview={preview} />
        {directory && !validDirectory && <Problem text={storage === 'nas' ? 'NAS 存储位置暂不可用。' : '请输入普通目录名，不能以点开头或包含路径分隔符和首尾空格。'} />}
      </> : <div className="link-folder">
        <div><strong>本地存储目录</strong>
          <button className="btn" type="button" disabled={busy || expired} onClick={() => void pick()}>{folder ? '重新选择' : '选择目录'}</button>
        </div>
        {folder && <code ref={preview}>{folder.path}</code>}
      </div>}
      {!expired && <small>请选择空文件夹或新建文件夹。确认后将登记来源设备并加入该空间。</small>}
    </>}
    {(operation === 'inspect' || operation === 'join') && <small role="status">正在联系发送方，请保持双方在线，最长约 90 秒。</small>}
    {expired ? <Problem text="邀请已到期，请向发送方索取新链接。" /> : error ? <Problem text={error} /> : null}
  </Modal>;
}
