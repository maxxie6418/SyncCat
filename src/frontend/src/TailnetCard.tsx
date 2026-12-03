import { useEffect, useState } from 'react';
import type { Status, TailnetStatus } from './model';
import { desktop } from './runtime';
import { Badge, Card } from './ui';

const states: Record<TailnetStatus['state'], Status> = {
  off: { label: '未启用', tone: 'neutral' },
  starting: { label: '正在接入', tone: 'active' },
  needsLogin: { label: '等待授权', tone: 'warning' },
  needsApproval: { label: '等待管理员审批', tone: 'warning' },
  connected: { label: '已授权', tone: 'good' },
  expired: { label: '授权过期', tone: 'warning' },
  unavailable: { label: '不可用', tone: 'error' },
};

export function TailnetCard({ desktopConnected }: { desktopConnected: boolean }) {
  const [current, setCurrent] = useState<TailnetStatus>();
  const [busy, setBusy] = useState(false);
  const [feedback, setFeedback] = useState('');

  useEffect(() => {
    if (!desktopConnected || busy) return;
    let cancelled = false;
    let pending = false;
    async function refresh() {
      if (document.hidden || pending) return;
      pending = true;
      try {
        const result = await desktop.tailnetStatus();
        if (!cancelled) setCurrent(result);
      } catch {
        if (!cancelled) setCurrent(previous => ({ enabled: previous?.enabled ?? false, state: 'unavailable' }));
      } finally {
        pending = false;
      }
    }
    void refresh();
    const interval = window.setInterval(refresh, 2500);
    return () => {
      cancelled = true;
      window.clearInterval(interval);
    };
  }, [desktopConnected, busy]);

  async function change(operation: 'enable' | 'disable' | 'authorize') {
    setBusy(true);
    setFeedback('');
    try {
      if (operation === 'authorize') {
        const opened = await desktop.authorizeTailnet();
        if (!opened) setFeedback('授权链接正在准备，请稍后重试。');
      } else {
        setCurrent(await desktop.setTailnetEnabled(operation === 'enable'));
      }
    } catch (error) {
      setFeedback(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  }

  const status: Status = current ? states[current.state] : { label: '待读取', tone: 'neutral' };
  const needsAuthorization = current?.state === 'needsLogin' || current?.state === 'expired';
  const disabled = busy || !desktopConnected || !current;
  return <Card title="Tailnet 授权" action={<Badge status={status} />}>
    <div className="device-tailnet-content">
      <dl className="device-tailnet-facts">
        <div><dt>Tailnet 地址</dt><dd className="mono">{current?.address || '—'}</dd></div>
        <div><dt>接入方式</dt><dd>SyncCat 内嵌</dd></div>
        {current?.node && <div><dt>节点名称</dt><dd>{current.node}</dd></div>}
      </dl>
      <div className="device-tailnet-actions">
        {needsAuthorization && <button type="button" className="btn primary" disabled={disabled} onClick={() => void change('authorize')}>
          {current.authorizationReady ? '打开浏览器授权' : '获取授权链接'}
        </button>}
        {current?.enabled && <button type="button" className="btn" disabled={disabled} onClick={() => void change('disable')}>
          {current.state === 'connected' ? '停用接入' : '取消接入'}
        </button>}
        {(!current?.enabled || current.state === 'unavailable') && <button type="button" className="btn" disabled={disabled} onClick={() => void change('enable')}>
          {current?.state === 'unavailable' ? '重试接入' : '启用 Tailnet'}
        </button>}
      </div>
    </div>
    {(current?.problem || feedback) && <p className="device-tailnet-feedback" role="status">{current?.problem || feedback}</p>}
  </Card>;
}
