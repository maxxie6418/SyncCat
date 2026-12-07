import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { Modal } from './Modal';
import { dockerInviteLink } from './linkInvite';
import type { CreatedLinkInvite, LinkInviteInfo } from './linkInvite';
import type { SpaceStorage } from './model';
import { SpaceStorageSelect } from './SpaceStorageSelect';
import type { Workspace } from './useWorkspace';

function message(error: unknown) {
  return error instanceof Error ? error.message : String(error);
}

export function SendLinkInvite({ folderId, ws, disabled }: { folderId: string; ws: Workspace; disabled: boolean }) {
  const [settings, setSettings] = useState(false);
  const [busy, setBusy] = useState(false);
  const [mode, setMode] = useState<LinkInviteInfo['mode']>('sendreceive');
  const [password, setPassword] = useState('');
  const [receiveAt, setReceiveAt] = useState('');
  const [issued, setIssued] = useState('');
  const [error, setError] = useState('');

  async function create(selectedMode: LinkInviteInfo['mode'], selectedPassword: string, website?: string) {
    if (busy || disabled) return;
    setError('');
    setIssued('');
    setBusy(true);
    try {
      if (website) dockerInviteLink(website, '');
      const result = await ws.commands.linkInvite<CreatedLinkInvite>({
        action: 'create', folderId, mode: selectedMode, password: selectedPassword,
      });
      const link = website ? dockerInviteLink(website, result.code) : result.link;
      setIssued(link);
      if (!await ws.copyValue(link, '邀请链接')) setSettings(true);
    } catch (reason) {
      setError(message(reason));
      if (!settings) ws.reportError(message(reason));
    } finally {
      setBusy(false);
    }
  }

  async function revoke() {
    setBusy(true);
    setError('');
    try {
      await ws.commands.linkInvite({ action: 'revoke', folderId });
      setIssued('');
      setSettings(false);
    } catch (reason) {
      setError(message(reason));
    } finally {
      setBusy(false);
    }
  }

  return <>
    <button className="btn" type="button" title="使用空间当前可用的同步模式，生成 15 分钟一次性邀请"
      disabled={busy || disabled} onClick={() => void create('sendreceive', '')}>复制邀请链接</button>
    <button className="btn" type="button" disabled={busy || disabled} onClick={() => { setError(''); setSettings(true); }}>链接设置</button>
    {settings ? <Modal title="空间邀请链接" busy={busy} onCancel={() => setSettings(false)}
      onSubmit={event => { event.preventDefault(); void create(mode, password, receiveAt || undefined); }}
      actions={<>
        <button className="btn" type="button" disabled={busy} onClick={() => void revoke()}>撤销未使用链接</button>
        <button className="btn primary" type="submit" disabled={busy || disabled}>生成并复制</button>
      </>}>
      <label className="app-modal-field">同步模式
        <select value={mode} onChange={event => setMode(event.target.value === 'receiveonly' ? 'receiveonly' : 'sendreceive')}>
          <option value="sendreceive">双向同步</option>
          <option value="receiveonly">接收端仅接收</option>
        </select>
      </label>
      {mode === 'receiveonly' ? <small>接收端的 SyncCat 将保留本地改动。此设置由接收端执行。</small> : null}
      <label className="app-modal-field">邀请口令（可选）
        <input type="password" inputMode="numeric" pattern="[0-9]{4,12}" maxLength={12}
          autoComplete="off" value={password} onChange={event => setPassword(event.target.value)} placeholder="4 至 12 位数字" />
      </label>
      <label className="app-modal-field">接收方 Docker 管理地址（可选）
        <input type="url" value={receiveAt} onChange={event => setReceiveAt(event.target.value)} placeholder="用于生成直达接收节点的链接" />
      </label>
      <small>链接有效期 15 分钟，可供一台设备加入。</small>
      {issued ? <label className="app-modal-field">已生成的链接
        <input value={issued} readOnly onFocus={event => event.currentTarget.select()} />
      </label> : null}
      {error ? <p className="app-modal-problem" role="alert">{error}</p> : null}
    </Modal> : null}
  </>;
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

  useEffect(() => {
    if (!initial) return;
    let current = true;
    commands.linkInvite<LinkInviteInfo>({ action: 'inspect', link: initial })
      .then(result => { if (current) setInfo(result); })
      .catch(reason => { if (current) setError(message(reason)); })
      .finally(() => { if (current) setBusy(false); });
    return () => { current = false; };
  }, [commands, initial]);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !link.trim()) return;
    setBusy(true);
    setError('');
    try {
      if (!info || needPassword) {
        const confirmed = await commands.linkInvite<LinkInviteInfo>({ action: 'inspect', link, password });
        if (password) setPasswordAccepted(true);
        setInfo(confirmed);
      } else {
        const folderId = await commands.linkInvite<string | null>({ action: 'join', link, password, directory, storage: web ? storage : undefined });
        if (folderId) onJoined(folderId);
      }
    } catch (reason) {
      setError(message(reason));
    } finally {
      setBusy(false);
    }
  }

  const ready = info && !needPassword;
  return <Modal title="通过链接加入" busy={busy} onCancel={onClose} onSubmit={submit} actions={<>
    <button className="btn" type="button" disabled={busy} onClick={onClose}>取消</button>
    <button className="btn primary" type="submit" disabled={busy || !link.trim() || Boolean(needPassword && !password) || Boolean(ready && web && !directory.trim())}>
      {!info ? '查看邀请' : needPassword ? '验证口令' : web ? '确认加入' : '选择文件夹并加入'}
    </button>
  </>}>
    {!info ? <label className="app-modal-field">邀请链接
      <input value={link} onChange={event => setLink(event.target.value)} maxLength={9216} autoFocus autoComplete="off" placeholder="粘贴 SyncCat 邀请链接" disabled={busy} />
    </label> : null}
    {info ? <p><strong>{info.label || info.folderId}</strong> · {info.mode === 'receiveonly' ? '仅接收' : '双向同步'}</p> : null}
    {needPassword ? <label className="app-modal-field">邀请口令
      <input value={password} onChange={event => setPassword(event.target.value)} type="password" inputMode="numeric" maxLength={12} autoComplete="off" autoFocus disabled={busy} />
    </label> : null}
    {ready && web ? <>
      <SpaceStorageSelect value={storage} onChange={setStorage} available={ws.snapshot?.nasStorage} disabled={busy} />
      <label className="app-modal-field">服务器目录名
        <input value={directory} onChange={event => setDirectory(event.target.value)} maxLength={120} placeholder="选择空目录或输入新目录名" autoFocus disabled={busy} />
      </label>
    </> : null}
    {ready && !web ? <small>请选择已有空文件夹或新建文件夹。</small> : null}
    {busy ? <small role="status">正在处理邀请…</small> : null}
    {error ? <p className="app-modal-problem" role="alert">{error}</p> : null}
  </Modal>;
}
