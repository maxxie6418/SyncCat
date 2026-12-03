import { invoke } from '@tauri-apps/api/core';
import { useEffect, useRef, useState } from 'react';
import { Icon } from './ui';

type Phase = 'idle' | 'checking' | 'current' | 'available' | 'downloading' | 'ready' | 'waiting' | 'installing';
interface UpdateStatus {
  supported: boolean;
  phase: Phase;
  version: string;
  autoInstall: boolean;
  downloaded: number;
  total: number;
  error: string;
}

const labels: Partial<Record<Phase, string>> = {
  checking: '正在检查更新',
  current: '已是最新版本',
  waiting: '等待同步完成',
  installing: '正在安装并重启',
};

export function UpdateControls() {
  const [status, setStatus] = useState<UpdateStatus>();
  const [problem, setProblem] = useState('');
  const revision = useRef(0);
  const phase = status?.phase;
  const active = phase === 'checking' || phase === 'downloading' || phase === 'waiting' || phase === 'installing';

  useEffect(() => {
    let done = false;
    let timer: number | undefined;
    async function read() {
      const request = revision.current;
      try {
        const current = await invoke<UpdateStatus>('update_status');
        if (!done && request === revision.current) setStatus(current);
      } catch {
        if (!done && request === revision.current) setProblem('无法读取更新状态');
      }
      if (!done && active) timer = window.setTimeout(read, 750);
    }
    void read();
    return () => {
      done = true;
      window.clearTimeout(timer);
    };
  }, [active]);

  async function command(action: string, args?: { value: boolean }) {
    const request = ++revision.current;
    setProblem('');
    try {
      const current = await invoke<UpdateStatus>(action, args);
      if (request === revision.current) setStatus(current);
    } catch {
      if (request === revision.current) setProblem('更新操作未能开始，请重试');
    }
  }

  if (status && !status.supported) return null;
  const ready = phase === 'ready';
  const downloading = phase === 'downloading';
  const percent = downloading && status && status.total > 0 ? Math.floor(status.downloaded * 100 / status.total) : null;
  const button = downloading ? percent == null ? '下载中' : `下载中 ${percent}%`
    : ready ? '安装重启' : phase === 'waiting' ? '等待同步完成' : phase === 'installing' ? '安装中' : '下载更新';
  const message = problem || status?.error || (phase && labels[phase]) ||
    (status?.version ? `${ready ? '已下载' : '可用版本'} ${status.version}` : '');

  return <div className="about-update">
    <div className="about-update-actions">
      <button type="button" className="about-check-update" aria-label="检查更新" title="检查更新"
        disabled={!status || active || ready} onClick={() => void command('update_check')}>
        <Icon name="refresh" />
      </button>
      <button type="button" className="btn primary about-download" disabled={!ready && phase !== 'available'}
        onClick={() => void command(ready ? 'update_install' : 'update_download')}>{button}</button>
      <label className="about-update-option">
        <input type="checkbox" checked={status?.autoInstall ?? false}
          disabled={!status || ready || phase === 'waiting' || phase === 'installing'}
          onChange={event => void command('update_auto', { value: event.currentTarget.checked })} />
        <span>下载完自动安装</span>
      </label>
    </div>
    <small className="about-update-message" role="status" title={message}>{message}</small>
  </div>;
}
