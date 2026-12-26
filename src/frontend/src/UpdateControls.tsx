import { invoke } from '@tauri-apps/api/core';
import { useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { Modal } from './Modal';
import { UpdateCredentialDialog } from './UpdateCredentialDialog';
import { api, request, RequestError } from './web/requests';
import { errorMessage } from './web/consoleState';
import { useDrafts } from './FileDrafts';

type Phase = 'idle' | 'checking' | 'current' | 'available' | 'downloading' | 'waiting' | 'installing' | 'complete';

interface UpdateStatus {
  supported: boolean;
  available?: boolean;
  canCheck?: boolean;
  canInstall?: boolean;
  localCheck?: boolean;
  offlineImport?: boolean;
  pinnedUpdate?: boolean;
  kind?: 'installer' | 'portable';
  retryAt?: number;
  hostError?: string;
  phase: Phase;
  version: string;
  downloaded: number;
  total: number;
  error: string;
}

function readUpdate(web: boolean, signal: AbortSignal) {
  return web ? api<UpdateStatus>('/api/console/update', undefined, signal) : invoke<UpdateStatus>('update_status');
}

function OfflineFiles({ disabled }: { disabled: boolean }) {
  return <>
    <p>请选择同一正式版的两个原始文件。宿主机验证通过后会在同步空闲时安装，页面会短暂断开。</p>
    <label className="app-modal-field">签名清单 · synccat-update.json
      <input required name="manifest" type="file" accept=".json" disabled={disabled} />
    </label>
    <label className="app-modal-field">Docker 离线包 · .tar.gz
      <input required name="package" type="file" accept=".tar.gz,.gz" disabled={disabled} />
    </label>
  </>;
}

async function uploadOffline(form: FormData): Promise<UpdateStatus> {
  const manifest = form.get('manifest');
  const archive = form.get('package');
  const password = form.get('password');
  if (!(manifest instanceof File) || manifest.name !== 'synccat-update.json' || !manifest.size || manifest.size > 32 * 1024) {
    throw new Error('请选择原名为 synccat-update.json 的签名清单，文件应非空且不超过 32 KiB。');
  }
  if (!(archive instanceof File) || !/^SyncCat-v\d+\.\d+\.\d+-linux-amd64-docker\.tar\.gz$/.test(archive.name)
    || !archive.size || archive.size > 256 * 1024 * 1024) {
    throw new Error('请选择未改名的 Docker 正式版离线包，文件应非空且不超过 256 MiB。');
  }
  if (typeof password !== 'string' || !password) throw new Error('请输入管理员密码。');
  // The server verifies the administrator before reading the signed manifest and archive.
  const body = new FormData();
  body.append('password', password);
  body.append('manifest', manifest);
  body.append('package', archive);
  const response = await request('/api/console/update/offline', { method: 'POST', body });
  return response.json();
}

export function UpdateControls({ web = false }: { web?: boolean }) {
  const dirty = useDrafts().files.some(file => file.dirty);
  const [status, setStatus] = useState<UpdateStatus>();
  const [checked, setChecked] = useState<Pick<UpdateStatus, 'phase' | 'version'>>();
  const [problem, setProblem] = useState('');
  const [confirming, setConfirming] = useState<'offline' | { version: string; pinned: boolean }>();
  const [starting, setStarting] = useState(false);
  const [refresh, setRefresh] = useState(false);
  const [retryAt, setRetryAt] = useState(0);
  const [editingCredential, setEditingCredential] = useState(false);
  const [credentialNotice, setCredentialNotice] = useState('');
  const [copyNotice, setCopyNotice] = useState('');
  const installCommand = 'sudo python3 ./install-updater.py';
  const [setupOpen, setSetupOpen] = useState(false);
  const [statusRefresh, setStatusRefresh] = useState(0);
  const revision = useRef(0);
  const phase = status?.phase;
  const active = phase === 'checking' || phase === 'downloading' || phase === 'waiting' || phase === 'installing';
  const shown = !active && checked ? checked : status;
  const legacyHost = web && status?.available && (!status.offlineImport || !status.pinnedUpdate);
  const offline = confirming === 'offline';
  const desktopPackage = status?.kind === 'installer' ? '安装版 .exe' : '免安装版 .zip';
  const submitLabel = !offline ? (starting ? '正在验证…' : '验证并安装')
    : web ? (starting ? '正在上传并验证…' : '上传并安装')
      : (starting ? '正在导入…' : '选择文件并安装');

  function rememberLimit(until?: number) {
    if (until && until * 1000 > Date.now()) setRetryAt(until);
  }

  useEffect(() => {
    if (!retryAt) return;
    const timer = window.setTimeout(() => setRetryAt(0), Math.max(0, retryAt * 1000 - Date.now()));
    return () => window.clearTimeout(timer);
  }, [retryAt]);

  useEffect(() => {
    const controller = new AbortController();
    let timer = 0;
    async function read() {
      const generation = revision.current;
      try {
        const result = await readUpdate(web, controller.signal);
        if (!controller.signal.aborted && generation === revision.current) {
          setStatus(result);
          // A host's previous check may have used a different Web credential.
          if (!web || active) rememberLimit(result.retryAt);
          setProblem('');
        }
      } catch {
        if (!controller.signal.aborted && generation === revision.current && phase !== 'installing') {
          setProblem('暂时无法读取更新状态');
        }
      }
      if (!controller.signal.aborted && active) timer = window.setTimeout(read, web ? 2000 : 750);
    }
    void read();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [active, phase, statusRefresh, web]);

  async function start(action: 'check' | 'install' | 'offline', form = new FormData()) {
    if (starting || active || (action !== 'check' && dirty) || (action !== 'offline' && retryAt)) return;
    const operation = ++revision.current;
    setStarting(true);
    setProblem('');
    setCredentialNotice('');
    try {
      let result: UpdateStatus;
      if (action === 'offline') {
        result = web ? await uploadOffline(form) : await invoke<UpdateStatus>('update_import');
      } else if (!web) {
        result = await invoke<UpdateStatus>('update_start', { refresh });
      } else if (action === 'check') {
        result = await api<UpdateStatus>('/api/console/update/check' + (refresh ? '?refresh=1' : ''), {});
      } else {
        // A status poll must not change the selected release while the password dialog is open.
        if (!confirming || confirming === 'offline') return;
        result = await api<UpdateStatus>('/api/console/update', {
          password: form.get('password'), version: confirming.version, requirePinned: confirming.pinned || undefined,
        });
      }
      if (operation === revision.current) {
        setChecked(result.localCheck ? { phase: result.phase, version: result.version } : undefined);
        setStatus(result);
        rememberLimit(result.retryAt);
        setConfirming(undefined);
      }
    } catch (reason) {
      if (operation === revision.current) {
        if (action === 'check') setChecked({ phase: 'idle', version: '' });
        if (reason instanceof RequestError) rememberLimit(reason.retryAt);
        setProblem(errorMessage(reason));
      }
    } finally {
      if (operation === revision.current) {
        setStarting(false);
        setRefresh(false);
      }
    }
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!confirming || starting) return;
    const form = new FormData(event.currentTarget);
    const password = event.currentTarget.elements.namedItem('password');
    if (password instanceof HTMLInputElement) password.value = '';
    void start(offline ? 'offline' : 'install', form);
  }

  function closeConfirmation() {
    setProblem('');
    setConfirming(undefined);
  }

  function credentialChanged(message: string) {
    ++revision.current;
    setProblem('');
    setRetryAt(0);
    setRefresh(false);
    setStatus(current => current && { ...current, phase: 'idle', version: '', retryAt: undefined, error: '' });
    setChecked(web ? { phase: 'idle', version: '' } : undefined);
    setStatusRefresh(current => current + 1);
    setCredentialNotice(message);
    setEditingCredential(false);
  }

  const usable = status?.supported && status.available !== false;
  const canCheck = status?.canCheck ?? usable;
  const canInstall = status?.canInstall ?? usable;
  const busy = starting || active;
  const onlineBlocked = busy || !!retryAt;
  const canRefresh = !onlineBlocked && (shown?.phase === 'current' || shown?.phase === 'available');
  const unavailable = !status ? (problem || '正在读取更新状态…')
    : !status.supported ? (web ? '未接入宿主机更新器' : '当前安装暂不支持在线更新') : status.error;
  const percent = status && phase === 'downloading' && status.total > 0
    ? Math.floor(status.downloaded * 100 / status.total)
    : null;
  const button = phase === 'checking' ? '正在检查'
    : phase === 'downloading' ? (percent === null ? '正在下载' : '下载中 ' + percent + '%')
    : phase === 'waiting' ? '等待同步空闲'
    : phase === 'installing' ? '正在更新'
    : '检查并更新';
  const result = shown?.phase === 'current' ? '已是最新版本'
    : shown?.phase === 'available' ? '发现新版 ' + shown.version
    : phase === 'complete' && status ? '已更新至 ' + status.version
    : active && status?.version ? status.version + ' · ' + (phase === 'checking' ? '正在核验' : button) : '';
  const cooldown = retryAt && !active && phase !== 'complete'
    ? 'GitHub 暂时限制了更新请求，预计 ' + new Date(retryAt * 1000).toLocaleString('zh-CN', { hour12: false }) + ' 后可重试。' : '';
  const message = web || usable ? ((!confirming && problem) || credentialNotice || (!checked && status?.error)
    || cooldown || result || (!status ? unavailable : '')) : unavailable;
  return <div className="about-update">
    {dirty && <small className="about-update-message" data-copyable>安装更新前，请先保存或取消编辑文件草稿。</small>}
    {message ? <small className="about-update-message mono" role="status">{message}</small> : null}
    {web && status && <small className="about-update-message" data-copyable>
      {status.hostError || (legacyHost ? '宿主机更新器版本较旧' : status.available ? '宿主机更新器已接入' : '宿主机更新器状态未知')}
    </small>}
    <div className="about-update-actions">
      {web ? <>
        <button type="button" className="btn primary about-update-start" disabled={onlineBlocked || !canCheck}
          onClick={() => void start('check')}>{phase === 'checking' || starting && !confirming ? '正在检查' : '检查更新'}</button>
        <button type="button" className="btn" disabled={dirty || onlineBlocked || !canInstall || shown?.phase !== 'available' || !shown.version}
          onClick={() => {
            if (shown?.version) {
              setProblem('');
              setConfirming({ version: shown.version, pinned: !!status?.pinnedUpdate });
            }
          }}>
          {phase === 'downloading' || phase === 'waiting' || phase === 'installing' ? button : '安装更新'}
        </button>
      </> : <button type="button" className="btn primary about-update-start" disabled={dirty || onlineBlocked || !usable}
        onClick={() => void start('install')}>{button}</button>}
      {usable && status?.offlineImport && <button type="button" className="btn" disabled={dirty || busy}
        onClick={() => { setProblem(''); setConfirming('offline'); }}>离线导入</button>}
      {(web || status?.supported) && <button type="button" className="btn" disabled={busy}
        onClick={() => setEditingCredential(true)}>更新凭据</button>}
      {canRefresh && <label className="about-update-refresh" title="下次检查直接获取发布信息">
        <input type="checkbox" checked={refresh} onChange={event => setRefresh(event.currentTarget.checked)} />跳过缓存
      </label>}
      {web && (status?.hostError || legacyHost) && <button type="button" className="text-btn"
        onClick={() => { setCopyNotice(''); setSetupOpen(true); }}>{legacyHost ? '升级说明' : '接入说明'}</button>}
      {!usable && (status || problem) && <button type="button" className="text-btn" onClick={() => setStatusRefresh(current => current + 1)}>刷新状态</button>}
    </div>
    {web && setupOpen && <Modal title="宿主机更新器" size="medium" busy={false} onCancel={() => setSetupOpen(false)}
      onSubmit={event => event.preventDefault()} actions={<button type="button" className="btn" onClick={() => setSetupOpen(false)}>关闭</button>}>
      {status?.hostError && <p>{status.hostError}</p>}
      {legacyHost ? <>
        <p>离线导入和按指定版本安装需要新版宿主机更新器。更新容器不会替换它。</p>
        <p>请在独立目录解压并校验正式版 Docker 离线包。同步空闲时停止更新器，替换原位置的 <code>synccat-updater</code>，再按原配置重启更新器。保留原部署目录和数据卷。</p>
      </> : !status?.supported ? <>
        <p>检查版本可由容器完成。安装更新需要宿主机重建容器，请在 Linux 宿主机上单独解压并校验含安装脚本的正式 Docker 离线包，进入解压目录执行以下命令。</p>
        <label className="app-modal-field">补装命令<input readOnly value={installCommand} onFocus={event => event.target.select()} /></label>
        <button type="button" className="btn" onClick={async () => {
          try {
            await navigator.clipboard.writeText(installCommand);
            setCopyNotice('已复制');
          } catch {
            setCopyNotice('请选中上方命令手动复制');
          }
        }}>复制安装命令</button> <small role="status">{copyNotice}</small>
        <p>适用于使用 systemd 的标准 Compose 项目。请勿覆盖原部署目录。补装将短暂重启空闲节点，完成后刷新状态。</p>
      </> : <p>请在宿主机检查更新器服务和 compose.update.yaml 挂载。使用网页凭据时，宿主机更新器也需支持该功能。</p>}
    </Modal>}
    {editingCredential && <UpdateCredentialDialog web={web} close={() => setEditingCredential(false)}
      onSaved={() => credentialChanged('更新凭据已验证并保存')}
      onCleared={() => credentialChanged('已清除应用内更新凭据')} />}
    {confirming && <Modal title={offline ? '离线导入更新' : '安装服务节点更新'} size={web && offline ? 'medium' : 'small'}
      busy={starting} onSubmit={submit} onCancel={closeConfirmation} actions={<>
        <button type="button" className="btn" disabled={starting} onClick={closeConfirmation}>取消</button>
        <button type="submit" className="btn primary" aria-busy={starting} disabled={busy || dirty || (!offline && !!retryAt)}>
          {submitLabel}
        </button>
      </>}>
      {offline && web && <OfflineFiles disabled={starting} />}
      {offline && !web && <>
        <p>请先选签名清单 <code>synccat-update.json</code>，再选同一正式版的 {desktopPackage} 文件。</p>
        <p>验证通过后，SyncCat 将在同步空闲时安装并重启。</p>
      </>}
      {!offline && <p>{confirming.pinned
        ? <>宿主机将在同步空闲时安装 <span className="mono">{confirming.version}</span>。页面会短暂断开。</>
        : '旧版宿主机更新器会重新检查并安装届时的最新版本，可能与本次检查结果不同。建议先升级宿主机更新器。'}</p>}
      {web && <label className="app-modal-field">管理员密码<input autoFocus={!offline} required readOnly={starting}
        name="password" type="password" autoComplete="current-password" /></label>}
      {problem && <p className="app-modal-problem" role="alert" ref={node => { node?.scrollIntoView({ block: 'nearest' }); }}>{problem}</p>}
    </Modal>}
  </div>;
}
