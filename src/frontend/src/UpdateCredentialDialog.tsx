import { invoke } from '@tauri-apps/api/core';
import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { Modal } from './Modal';
import { api } from './web/requests';

type CredentialSource = 'saved' | 'environment' | 'none';

const sourceLabels: Record<CredentialSource, string> = {
  saved: '已保存在 Windows 凭据管理器',
  environment: '正在使用 Windows 环境变量',
  none: '尚未配置更新凭据',
};

const webSourceLabels: Record<CredentialSource, string> = {
  saved: '已保存在此服务节点',
  environment: '正在使用宿主机配置的凭据',
  none: '尚未在网页保存更新凭据',
};

const credentialPath = '/api/console/update/credential';

function credentialError(reason: unknown) {
  if (typeof reason === 'string') return reason;
  return reason instanceof Error ? reason.message : '更新凭据操作失败，请重试';
}

export function UpdateCredentialDialog({ web, close, onSaved, onCleared }: {
  web: boolean;
  close: () => void;
  onSaved: () => void;
  onCleared: () => void;
}) {
  const [source, setSource] = useState<CredentialSource>();
  const [loading, setLoading] = useState(true);
  const [action, setAction] = useState<'save' | 'clear'>();
  const [problem, setProblem] = useState('');

  useEffect(() => {
    let current = true;
    const controller = new AbortController();
    const request = web ? api<CredentialSource>(credentialPath, undefined, controller.signal)
      : invoke<CredentialSource>('update_credential_status');
    void request.then(value => {
      if (current) setSource(value);
    }, reason => {
      if (current) setProblem(credentialError(reason));
    }).finally(() => {
      if (current) setLoading(false);
    });
    return () => { current = false; controller.abort(); };
  }, [web]);

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (loading || action) return;
    const token = new FormData(event.currentTarget).get('token');
    if (typeof token !== 'string') return;
    setProblem('');
    setAction('save');
    try {
      if (web) await api<CredentialSource>(credentialPath, { token });
      else await invoke<CredentialSource>('update_credential_save', { token });
      onSaved();
    } catch (reason) {
      setProblem(credentialError(reason));
    } finally {
      setAction(undefined);
    }
  }

  async function clear() {
    if (loading || action) return;
    setProblem('');
    setAction('clear');
    try {
      if (web) await api<CredentialSource>(credentialPath + '/clear', {});
      else await invoke<CredentialSource>('update_credential_clear');
      onCleared();
    } catch (reason) {
      setProblem(credentialError(reason));
    } finally {
      setAction(undefined);
    }
  }

  return <Modal title="更新凭据" busy={!!action} onSubmit={event => void save(event)} onCancel={close} actions={<>
    {source === 'saved' && <button type="button" className="btn" disabled={!!action}
      onClick={() => void clear()}>{action === 'clear' ? '正在清除…' : '清除已保存凭据'}</button>}
    <button type="button" className="btn" disabled={!!action} onClick={close}>取消</button>
    <button type="submit" className="btn primary" disabled={loading || !!action}>
      {action === 'save' ? '正在验证…' : '验证并保存'}
    </button>
  </>}>
    <p role="status">{loading ? '正在读取凭据状态…' : source && (web ? webSourceLabels : sourceLabels)[source]}</p>
    <label className="app-modal-field">GitHub 细粒度令牌
      <input autoFocus required name="token" type="password" autoComplete="off" spellCheck={false} maxLength={2560} readOnly={!!action} />
    </label>
    <p className="muted">仓库选择 SyncCat，Contents 权限选择只读。</p>
    {problem && <p className="app-modal-problem" role="alert">{problem}</p>}
  </Modal>;
}
