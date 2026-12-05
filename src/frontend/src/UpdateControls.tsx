import { invoke } from '@tauri-apps/api/core';
import { useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { Modal } from './Modal';
import { UpdateCredentialDialog } from './UpdateCredentialDialog';
import { api } from './web/requests';

type Phase = 'idle' | 'checking' | 'current' | 'downloading' | 'waiting' | 'installing' | 'complete';

interface UpdateStatus {
  supported: boolean;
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
  const [status, setStatus] = useState<UpdateStatus>();
  const [problem, setProblem] = useState('');
  const [confirming, setConfirming] = useState(false);
  const [starting, setStarting] = useState(false);
  const [editingCredential, setEditingCredential] = useState(false);
  const [credentialNotice, setCredentialNotice] = useState('');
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
          if (active) setProblem('');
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
  }, [active, phase, web]);

  async function start(password?: FormDataEntryValue | null) {
    const request = ++revision.current;
    setStarting(true);
    setProblem('');
    setCredentialNotice('');
    try {
      const result = web ? await api<UpdateStatus>('/api/console/update', { password })
        : await invoke<UpdateStatus>('update_start');
      if (request === revision.current) {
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
    if (!starting) void start(new FormData(event.currentTarget).get('password'));
  }

  function credentialChanged(message: string) {
    ++revision.current;
    setProblem('');
    setStatus(current => current && { ...current, error: '' });
    setCredentialNotice(message);
    setEditingCredential(false);
  }

  if (status && !status.supported) return web
    ? <small className="muted">未接入宿主机更新器</small>
    : null;

  const percent = status && phase === 'downloading' && status.total > 0
    ? Math.floor(status.downloaded * 100 / status.total)
    : null;
  const button = phase === 'checking' ? '正在检查'
    : phase === 'downloading' ? (percent === null ? '正在下载' : '下载中 ' + percent + '%')
    : phase === 'waiting' ? '等待同步空闲'
    : phase === 'installing' ? '正在更新'
    : '检查并更新';
  const result = phase === 'current' ? '已是最新版本'
    : phase === 'complete' && status ? '已更新至 ' + status.version
    : active ? status?.version : '';
  const message = (!confirming && problem) || status?.error || credentialNotice || result;
  return <div className="about-update">
    <div className="about-update-actions">
      {!web && status?.supported && <button type="button" className="btn" disabled={active || starting}
        onClick={() => setEditingCredential(true)}>更新凭据</button>}
      <button type="button" className="btn primary about-update-start" disabled={starting || active || (!status && !problem)}
        onClick={() => {
          if (web) {
            setProblem('');
            setConfirming(true);
          } else {
            void start();
          }
        }}>{button}</button>
    </div>
    <small className="about-update-message" role="status" title={message || undefined}>{message}</small>
    {!web && editingCredential && <UpdateCredentialDialog close={() => setEditingCredential(false)}
      onSaved={() => credentialChanged('更新凭据已验证并保存')}
      onCleared={() => credentialChanged('已清除应用内更新凭据')} />}
    {web && confirming && <Modal title="检查并更新服务节点" busy={starting} onSubmit={submit}
      onCancel={() => { setProblem(''); setConfirming(false); }} actions={<>
        <button type="button" className="btn" disabled={starting} onClick={() => { setProblem(''); setConfirming(false); }}>取消</button>
        <button type="submit" className="btn primary" disabled={starting}>检查并更新</button>
      </>}>
      <p>有新版时，宿主机将在同步空闲后更新服务。页面会短暂断开。</p>
      <label className="app-modal-field">管理员密码<input autoFocus required name="password" type="password" autoComplete="current-password" /></label>
      {problem && <p className="app-modal-problem" role="alert">{problem}</p>}
    </Modal>}
  </div>;
}
