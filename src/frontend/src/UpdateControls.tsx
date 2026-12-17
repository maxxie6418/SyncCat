import { invoke } from '@tauri-apps/api/core';
import { useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { Modal } from './Modal';
import { UpdateCredentialDialog } from './UpdateCredentialDialog';
import { api } from './web/requests';
import { useDrafts } from './FileDrafts';

type Phase = 'idle' | 'checking' | 'current' | 'available' | 'downloading' | 'waiting' | 'installing' | 'complete';

interface UpdateStatus {
  supported: boolean;
  available?: boolean;
  canCheck?: boolean;
  canInstall?: boolean;
  localCheck?: boolean;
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

export function UpdateControls({ web = false }: { web?: boolean }) {
  const dirty = useDrafts().files.some(file => file.dirty);
  const [status, setStatus] = useState<UpdateStatus>();
  const [checked, setChecked] = useState<Pick<UpdateStatus, 'phase' | 'version'>>();
  const [problem, setProblem] = useState('');
  const [confirming, setConfirming] = useState(false);
  const [starting, setStarting] = useState(false);
  const [editingCredential, setEditingCredential] = useState(false);
  const [credentialNotice, setCredentialNotice] = useState('');
  const [copyNotice, setCopyNotice] = useState('');
  const installCommand = 'sudo python3 ./install-updater.py';
  const [setupOpen, setSetupOpen] = useState(false);
  const [statusRefresh, setStatusRefresh] = useState(0);
  const revision = useRef(0);
  const phase = status?.phase;
  const active = phase === 'checking' || phase === 'downloading' || phase === 'waiting' || phase === 'installing';

  useEffect(() => {
    const controller = new AbortController();
    let timer = 0;
    async function read() {
      const request = revision.current;
      try {
        const result = await readUpdate(web, controller.signal);
        if (!controller.signal.aborted && request === revision.current) {
          setStatus(result);
          setProblem('');
        }
      } catch {
        if (!controller.signal.aborted && request === revision.current && phase !== 'installing') {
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

  async function start(action: 'check' | 'install', password?: FormDataEntryValue | null) {
    const request = ++revision.current;
    setStarting(true);
    setProblem('');
    setCredentialNotice('');
    try {
      const result = !web ? await invoke<UpdateStatus>('update_start') : action === 'check'
        ? await api<UpdateStatus>('/api/console/update/check', {})
        : await api<UpdateStatus>('/api/console/update', { password });
      if (request === revision.current) {
        setChecked(result.localCheck ? { phase: result.phase, version: result.version } : undefined);
        setStatus(result);
        setConfirming(false);
      }
    } catch (reason) {
      if (request === revision.current) {
        setProblem(web && reason instanceof Error ? reason.message : '更新未能开始，请重试');
      }
    } finally {
      if (request === revision.current) setStarting(false);
    }
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!starting) void start('install', new FormData(event.currentTarget).get('password'));
  }

  function credentialChanged(message: string) {
    ++revision.current;
    setProblem('');
    setStatus(current => current && { ...current, error: '' });
    if (web) {
      setChecked({ phase: 'idle', version: '' });
      setStatusRefresh(current => current + 1);
    }
    setCredentialNotice(message);
    setEditingCredential(false);
  }

  const usable = status?.supported && status.available !== false;
  const canCheck = status?.canCheck ?? usable;
  const canInstall = status?.canInstall ?? usable;
  const shown = !active && checked ? checked : status;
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
    : active ? status?.version : '';
  const message = web || usable ? ((!confirming && problem) || credentialNotice || status?.error || result || (!status ? unavailable : '')) : unavailable;
  return <div className="about-update">
    {dirty && <small className="about-update-message">安装更新前，请先保存或取消编辑文件草稿。</small>}
    {message ? <small className="about-update-message" role="status">{message}</small> : null}
    {web && status && <small className="about-update-message">
      {status.hostError || (status.available ? '宿主机更新器已接入' : '宿主机更新器状态未知')}
    </small>}
    <div className="about-update-actions">
      {web ? <>
        <button type="button" className="btn primary about-update-start" disabled={starting || active || !canCheck}
          onClick={() => void start('check')}>{phase === 'checking' || starting && !confirming ? '正在检查' : '检查更新'}</button>
        <button type="button" className="btn" disabled={dirty || starting || active || !canInstall || shown?.phase !== 'available'}
          onClick={() => { setProblem(''); setConfirming(true); }}>
          {phase === 'downloading' || phase === 'waiting' || phase === 'installing' ? button : '安装更新'}
        </button>
      </> : <button type="button" className="btn primary about-update-start" disabled={dirty || starting || active || !usable}
        onClick={() => void start('install')}>{button}</button>}
      {(web || status?.supported) && <button type="button" className="btn" disabled={active || starting}
        onClick={() => setEditingCredential(true)}>更新凭据</button>}
      {web && status?.hostError && <button type="button" className="text-btn" onClick={() => { setCopyNotice(''); setSetupOpen(true); }}>接入说明</button>}
      {!usable && (status || problem) && <button type="button" className="text-btn" onClick={() => setStatusRefresh(current => current + 1)}>刷新状态</button>}
    </div>
    {web && setupOpen && <Modal title="宿主机更新器" size="medium" busy={false} onCancel={() => setSetupOpen(false)}
      onSubmit={event => event.preventDefault()} actions={<button type="button" className="btn" onClick={() => setSetupOpen(false)}>关闭</button>}>
      <p>{status?.hostError}</p>
      {!status?.supported ? <>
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
    {web && confirming && <Modal title="安装服务节点更新" busy={starting} onSubmit={submit}
      onCancel={() => { setProblem(''); setConfirming(false); }} actions={<>
        <button type="button" className="btn" disabled={starting} onClick={() => { setProblem(''); setConfirming(false); }}>取消</button>
        <button type="submit" className="btn primary" disabled={starting}>验证并安装</button>
      </>}>
      <p>有新版时，宿主机将在同步空闲后更新服务。页面会短暂断开。</p>
      <label className="app-modal-field">管理员密码<input autoFocus required name="password" type="password" autoComplete="current-password" /></label>
      {problem && <p className="app-modal-problem" role="alert">{problem}</p>}
    </Modal>}
  </div>;
}
