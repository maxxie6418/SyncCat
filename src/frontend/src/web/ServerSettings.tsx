import { useState } from 'react';
import type { FormEvent } from 'react';
import type { Device } from '../model';
import { nativePathLabel } from '../model';
import { Card } from '../ui';
import { api } from './requests';
import { consoleURL, errorMessage, ResultNotice, useConsoleQuery, verifyAdministrator } from './consoleState';

type Limits = { maxSendKbps: number; maxRecvKbps: number };
type Policy = Limits & { address: string };

function LimitsFields({ current }: { current: Limits }) {
  return <>
    <label className="app-modal-field">上传上限（KiB/s）<input name="maxSendKbps" type="number" min="0" max="100000000" defaultValue={current.maxSendKbps} required /></label>
    <label className="app-modal-field">下载上限（KiB/s）<input name="maxRecvKbps" type="number" min="0" max="100000000" defaultValue={current.maxRecvKbps} required /></label>
  </>;
}

function rates(data: FormData) {
  return { maxSendKbps: Number(data.get('maxSendKbps')), maxRecvKbps: Number(data.get('maxRecvKbps')) };
}

function CredentialForm({ action, children, label }: { action: (data: FormData) => Promise<void>; children: React.ReactNode; label: string }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [updated, setUpdated] = useState(false);
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const form = event.currentTarget;
    const data = new FormData(form);
    setBusy(true);
    setError('');
    setUpdated(false);
    try {
      await verifyAdministrator(data.get('currentPassword'));
      await action(data);
      for (const field of form.elements) if (field instanceof HTMLInputElement && field.type === 'password') field.value = '';
      setUpdated(true);
    } catch (reason) { setError(errorMessage(reason)); }
    finally { setBusy(false); }
  }
  return <form onSubmit={event => void submit(event)} className="console-page">
    {children}
    <label className="app-modal-field">当前管理员密码<input name="currentPassword" type="password" required autoComplete="current-password" /></label>
    <div className="console-actions"><button className="btn primary" disabled={busy} type="submit">{busy ? '正在保存…' : label}</button>
      {updated && <span role="status">已保存</span>}</div>
    <ResultNotice error={error} />
  </form>;
}

export function TransferSettings() {
  const url = consoleURL('settings/limits');
  const limits = useConsoleQuery<Limits>(url);
  return <Card title="全局传输限速" tip="输入 0 表示不限速。">
    <ResultNotice error={limits.error} pending={!limits.value} />
    {limits.value && <CredentialForm label="保存限速" action={async data => { await api(url, rates(data)); limits.refresh(); }}>
      <div className="console-form-grid"><LimitsFields current={limits.value} /></div>
    </CredentialForm>}
  </Card>;
}

export function AdministratorSettings() {
  return <Card title="管理员密码"><CredentialForm label="修改密码" action={async data => {
    if (data.get('newPassword') !== data.get('confirmedPassword')) throw new Error('两次输入的新密码不一致。');
    await api(consoleURL('settings/password'), { password: data.get('newPassword') });
  }}>
    <div className="console-form-grid">
      <label className="app-modal-field">新密码<input name="newPassword" type="password" minLength={8} required autoComplete="new-password" /></label>
      <label className="app-modal-field">确认新密码<input name="confirmedPassword" type="password" minLength={8} required autoComplete="new-password" /></label>
    </div>
  </CredentialForm></Card>;
}

export function ServerPeerPolicy({ device, dismiss, refresh }: { device: Device; dismiss: () => void; refresh: () => Promise<void> }) {
  const url = consoleURL('devices/policy', { device: device.id });
  const policy = useConsoleQuery<Policy>(url);
  const observed = (device.paths ?? [device.path]).filter(Boolean).map(nativePathLabel).join(' / ');
  return <section id="device-policy-panel" className="device-policy" aria-label="设备策略" onKeyDown={event => { if (event.key === 'Escape') dismiss(); }}>
    <header><h3>{device.name || device.id.split('-')[0]}</h3><button className="win-btn" type="button" onClick={dismiss} aria-label="关闭策略面板">×</button></header>
    <div className="device-policy-body">
      <p className="muted">实际路径 {observed || (device.connected ? '未知' : '未连接')}</p>
      <ResultNotice error={policy.error} pending={!policy.value} />
      {policy.value && <CredentialForm label="保存策略" action={async data => {
      await api(url, { ...rates(data), address: String(data.get('address')).trim() });
      policy.refresh();
      await refresh();
      }}>
        <label className="app-modal-field">固定同步地址<input name="address" placeholder="留空使用自动发现" defaultValue={policy.value.address} /></label>
        <div className="console-form-grid"><LimitsFields current={policy.value} /></div>
      </CredentialForm>}
    </div>
  </section>;
}
