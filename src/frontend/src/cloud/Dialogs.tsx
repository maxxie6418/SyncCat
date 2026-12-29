import { useState, type ReactNode } from 'react';
import { Modal } from '../Modal';
import { desktop } from '../runtime';
import { errorMessage } from '../web/consoleState';
import { CredentialGuide, dropboxRedirect } from './CredentialGuide';
import { providers, type Account, type CloudRequest, type Provider } from './model';

type Submit = (form: FormData) => CloudRequest;
type CommandProps = {
  title: string; confirm: string; close: () => void; complete: () => void;
  request: Submit; danger?: boolean; disabled?: boolean; children: ReactNode;
};

export function CommandDialog({ title, confirm, request, close, complete, danger, disabled, children }: CommandProps) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState('');
  async function submit(form: HTMLFormElement) {
    if (busy || disabled) return;
    setBusy(true);
    setProblem('');
    try {
      const command = request(new FormData(form));
      if (await desktop.cloud<boolean>(command)) {
        complete();
        close();
      }
    } catch (reason) {
      setProblem(errorMessage(reason));
    } finally {
      setBusy(false);
    }
  }
  return <Modal title={title} size="medium" className="cloud-dialog" busy={busy} onCancel={close}
    onSubmit={event => { event.preventDefault(); void submit(event.currentTarget); }}
    actions={<>
      <button type="button" data-dialog-focus={danger || undefined} className="btn" disabled={busy} onClick={close}>取消</button>
      <button className={danger ? 'btn confirm-danger' : 'btn primary'} disabled={busy || disabled}>{busy ? '处理中…' : confirm}</button>
    </>}>
    <fieldset disabled={busy}>{children}</fieldset>
    {problem && <p role="alert" className="app-modal-problem">{problem}</p>}
  </Modal>;
}

export function OverwriteOption() {
  return <>
    <label className="cloud-overwrite"><input name="overwrite" type="checkbox" />覆盖目标中的同名文件</label>
    <small>默认跳过同名文件。勾选后会替换同名文件，已有的同名文件夹不会自动合并。</small>
  </>;
}

export type AccountAction = 'add' | 'edit' | 'reauth' | 'remove';

export function AccountDialog({ action, account, dropbox, close, complete }: {
  action: AccountAction; account?: Account; dropbox?: boolean; close: () => void; complete: () => void;
}) {
  const [kind, setKind] = useState<Provider>(account?.kind ?? 'webdav');
  const [guide, setGuide] = useState(false);
  const oauth = kind !== 'webdav';
  if (account && (action === 'reauth' || action === 'remove')) {
    const remove = action === 'remove';
    return <CommandDialog title={remove ? '移除账号' : '重新授权'} confirm={remove ? '移除本机关联' : '前往浏览器授权'}
      close={close} complete={complete} danger={remove} request={() => ({ action, id: account.id, accountRevision: account.revision })}>
      <p>{providers[account.kind]} · <strong>{account.name}</strong></p>
      {remove ? <p>仅移除这台电脑上的账号和凭据。云端文件和已下载的本地文件会保留。</p>
        : <p>请在浏览器中选择原账号并允许访问已有文件。</p>}
    </CommandDialog>;
  }
  function save(form: FormData): CloudRequest {
    const name = String(form.get('name')).trim();
    if (!name) throw new Error('请填写账号名称。');
    const fields = { action: 'save' as const, id: account?.id, accountRevision: account?.revision, kind, name };
    if (oauth) return account ? fields : {
      ...fields, clientId: String(form.get('clientId')).trim(), clientSecret: String(form.get('clientSecret')).trim(),
    };
    const url = String(form.get('url')).trim();
    let address: URL;
    try { address = new URL(url); } catch { throw new Error('请输入完整的 HTTPS 地址。'); }
    if (address.protocol !== 'https:' || address.username || address.password || address.search || address.hash) {
      throw new Error('请使用 HTTPS 地址，移除网址中的凭据、参数和片段。');
    }
    const user = String(form.get('user')).trim();
    const password = String(form.get('password'));
    if (!password && (account?.url !== url || account.user !== user)) {
      throw new Error('更换服务器或用户名后，请重新输入密码。');
    }
    return { ...fields, url, user, password };
  }

  return <><CommandDialog title={account ? '编辑账号' : '添加网盘账号'} close={close} complete={complete}
    request={save} confirm={oauth ? account ? '保存' : '前往浏览器授权' : '验证并保存'}>
    <div className="cloud-fields">
      <label className="app-modal-field">网盘服务<select value={kind} disabled={!!account}
        onChange={event => setKind(event.target.value as Provider)}>
        <option value="webdav">WebDAV</option><option value="drive">Google Drive</option>
        {(dropbox || kind === 'dropbox') && <option value="dropbox">Dropbox</option>}
      </select></label>
      <label className="app-modal-field">账号名称<input name="name" data-dialog-focus required maxLength={60}
        autoComplete="off" defaultValue={account?.name} placeholder="本机显示名称" /></label>
    </div>
    {oauth ? account ? <p>只更改本机显示名称，更新登录凭据请使用「重新授权」。</p> : <div key={kind} className="cloud-oauth">
      <div className="cloud-fields">
        <label className="app-modal-field">{kind === 'drive' ? 'Client ID' : 'App Key'}
          <input name="clientId" required autoComplete="off" spellCheck={false} /></label>
        <label className="app-modal-field">{kind === 'drive' ? 'Client Secret' : 'App Secret'}
          <input name="clientSecret" type="password" required autoComplete="new-password" /></label>
      </div>
      <div className="cloud-guide-hint">
        <small>{kind === 'drive' ? '请在创建桌面应用凭据的同一项目中启用 Google Drive API。'
          : <>请将 Dropbox 回调地址设为 <span className="mono">{dropboxRedirect}</span></>}</small>
        <button type="button" className="text-btn" aria-haspopup="dialog" onClick={() => setGuide(true)}>如何获取？</button>
      </div>
      <p>无需填写网盘密码。在浏览器中授权后，回到「云端任务」查看结果。</p>
    </div> : <>
      <label className="app-modal-field">WebDAV 地址<input name="url" type="url" required placeholder="https://nas.example.com/dav/"
        defaultValue={account?.url} autoComplete="off" spellCheck={false} /></label>
      <div className="cloud-fields">
        <label className="app-modal-field">用户名<input name="user" required defaultValue={account?.user} autoComplete="off" /></label>
        <label className="app-modal-field">密码<input name="password" type="password" required={!account} autoComplete="new-password"
          placeholder={account ? '留空沿用原密码' : '密码或应用密码'} /></label>
      </div>
      <small>飞牛等 NAS 需先开启 HTTPS WebDAV。请选择普通文件目录，避开独立冷备仓库。</small>
    </>}
  </CommandDialog>
  {guide && oauth && <CredentialGuide kind={kind} close={() => setGuide(false)} />}</>;
}
