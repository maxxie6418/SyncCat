import { useState } from 'react';
import { Modal } from '../Modal';
import { desktop } from '../runtime';
import { errorMessage } from '../web/consoleState';
import { providers, type GuidePage } from './model';

export const dropboxRedirect = 'http://127.0.0.1:53682/';

function SetupLink({ page, children }: { page: GuidePage; children: string }) {
  const [error, setError] = useState('');
  async function open() {
    setError('');
    try {
      await desktop.cloud({ action: 'open_guide', id: page });
    } catch (reason) {
      setError(errorMessage(reason));
    }
  }
  return <>
    <button className="cloud-guide-link" type="button" role="link" title="在默认浏览器中打开" onClick={open}>
      {children}<span aria-hidden="true">↗</span>
    </button>
    {error && <span role="alert" className="app-modal-problem">{error}</span>}
  </>;
}

function CallbackAddress() {
  const [result, setResult] = useState('');
  async function copy() {
    try {
      await navigator.clipboard.writeText(dropboxRedirect);
      setResult('已复制');
    } catch {
      setResult('请手动复制');
    }
  }
  return <div className="cloud-guide-address">
    <code>{dropboxRedirect}</code>
    <button type="button" className="text-btn" aria-label="复制回调地址" onClick={copy}>
      <span aria-live="polite">{result || '复制地址'}</span>
    </button>
  </div>;
}

function GoogleSteps() {
  return <ol>
    <li><strong>创建桌面应用</strong>
      <p>用要连接的 Google 账号打开 <SetupLink page="google-personal">个人模式</SetupLink>，新建或选择项目，类型选 Desktop app。确认条款后点 Continue。个人模式仅限创建者使用。</p>
    </li>
    <li><strong>保存 Client ID 和 Client Secret</strong>
      <p>在创建成功的弹窗中复制两项，关闭前点 Download JSON 备份。密钥只完整显示一次。已有应用可在 <SetupLink page="google-clients">客户端列表</SetupLink> 核对项目或添加新密钥。</p>
    </li>
    <li><strong>在同一项目中启用 API</strong>
      <p>打开 <SetupLink page="google-drive-api">Google Drive API</SetupLink>，选中创建该 Client ID 的项目，点 Enable。刚启用时请稍等几分钟再授权。</p>
    </li>
    <li><strong>返回 SyncCat 授权</strong>
      <p>填好凭据，点「前往浏览器授权」。选择创建应用的账号，允许管理所有云端硬盘文件。</p>
    </li>
  </ol>;
}

function DropboxSteps() {
  return <ol>
    <li><strong>选择 Full Dropbox，允许访问已有文件</strong>
      <p>打开 <SetupLink page="dropbox-create">创建应用</SetupLink>，选 Scoped access 和 Full Dropbox，起名后点 Create app。</p>
    </li>
    <li><strong>在 Permissions 勾选以下权限，点 Submit</strong>
      <p className="cloud-guide-scopes"><code>account_info.read</code> <code>files.metadata.read</code> <code>files.metadata.write</code> <code>files.content.read</code> <code>files.content.write</code></p>
    </li>
    <li><strong>在 Settings → OAuth 2 启用 Allow public clients</strong>
      <p>将完整回调地址填入 Redirect URIs，保留末尾斜杠，点 Add。</p>
      <CallbackAddress />
    </li>
    <li><strong>获取 App Key 和 App Secret</strong>
      <p>在 <SetupLink page="dropbox-apps">应用控制台</SetupLink> 打开应用的 Settings，点 Show 显示密钥。将两项填回 SyncCat，点「前往浏览器授权」。</p>
    </li>
  </ol>;
}

export function CredentialGuide({ kind, close }: { kind: 'drive' | 'dropbox'; close: () => void }) {
  return <Modal title={`如何获取 ${providers[kind]} 凭据？`} size="medium" className="cloud-guide"
    busy={false} onCancel={close} onSubmit={event => event.preventDefault()}
    actions={<button type="button" className="btn primary" data-dialog-focus onClick={close}>返回填写</button>}>
    {kind === 'drive' ? <GoogleSteps /> : <DropboxSteps />}
  </Modal>;
}
