import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import type { RateLimits } from './model';
import { desktop } from './runtime';

export function LimitsFields({ current }: { current: RateLimits }) {
  return <div className="rate-limit-fields">
    <label className="app-modal-field">上传上限（KiB/s）<input name="maxSendKbps" type="number" min="0" max="100000000" defaultValue={current.maxSendKbps} required /></label>
    <label className="app-modal-field">下载上限（KiB/s）<input name="maxRecvKbps" type="number" min="0" max="100000000" defaultValue={current.maxRecvKbps} required /></label>
  </div>;
}

export function readRates(data: FormData): RateLimits {
  return { maxSendKbps: Number(data.get('maxSendKbps')), maxRecvKbps: Number(data.get('maxRecvKbps')) };
}

export function DesktopRateLimits({ deviceId, enabled, disabled }: { deviceId?: string; enabled: boolean; disabled?: boolean }) {
  const [current, setCurrent] = useState<RateLimits>();
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState('');
  const [error, setError] = useState('');
  const [retries, setRetries] = useState(0);
  useEffect(() => {
    if (!enabled) return;
    let alive = true;
    setError('');
    void desktop.transferLimits(deviceId).then(limits => {
      if (alive) setCurrent(limits);
    }, reason => {
      if (alive) setError(typeof reason === 'string' ? reason : '无法读取限速设置。');
    });
    return () => { alive = false; };
  }, [deviceId, enabled, retries]);

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!enabled || saving || disabled) return;
    const rates = readRates(new FormData(event.currentTarget));
    setSaving(true);
    setMessage('');
    setError('');
    try {
      setCurrent(await desktop.transferLimits(deviceId, rates));
      setMessage('已保存');
    } catch (reason) {
      setError(typeof reason === 'string' ? reason : '无法保存限速设置。');
    } finally {
      setSaving(false);
    }
  }

  if (!enabled) return <small className="muted">引擎就绪后可设置限速。</small>;
  return <>
    {current ? <form className="rate-limit-form" onSubmit={save}>
      <fieldset disabled={saving || disabled}>
        <LimitsFields key={`${current.maxSendKbps}/${current.maxRecvKbps}`} current={current} />
        <div className="rate-limit-actions"><button className="btn primary" type="submit">{saving ? '正在保存…' : '保存限速'}</button>
          {message && <span role="status">{message}</span>}</div>
      </fieldset>
    </form> : error ? <button className="btn" type="button" onClick={() => setRetries(count => count + 1)}>重试读取</button>
      : <small className="muted" role="status">正在读取限速…</small>}
    {error && <p className="app-modal-problem" role="alert">{error}</p>}
  </>;
}
