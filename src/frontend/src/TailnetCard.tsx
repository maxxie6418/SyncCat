import { useEffect, useState } from 'react';
import type { Status, TailnetStatus } from './model';
import { Modal } from './Modal';
import { desktop } from './runtime';
import { Badge, Card } from './ui';
import { VerifyDialog } from './web/consoleState';
import { webNetwork } from './web/requests';

const states: Record<TailnetStatus['state'], Status> = {
  off: { label: '未启用', tone: 'neutral' },
  starting: { label: '正在接入', tone: 'active' },
  needsLogin: { label: '等待授权', tone: 'warning' },
  needsApproval: { label: '等待管理员审批', tone: 'warning' },
  connected: { label: '已授权', tone: 'good' },
  expired: { label: '授权过期', tone: 'warning' },
  unavailable: { label: '不可用', tone: 'error' },
};

type Operation = 'enable' | 'disable' | 'authorize' | 'logout';

export function TailnetCard({ connected, web }: { connected: boolean; web: boolean }) {
  const [current, setCurrent] = useState<TailnetStatus>();
  const [busy, setBusy] = useState(false);
  const [feedback, setFeedback] = useState('');
  const [confirmingStop, setConfirmingStop] = useState(false);
  const [logout, setLogout] = useState(false);
  const [verifying, setVerifying] = useState<Operation>();
  const [authorization, setAuthorization] = useState('');
  const commands = web ? webNetwork : desktop;

  useEffect(() => {
    if (!connected || busy) return;
    let cancelled = false;
    let pending = false;
    async function refresh() {
      if (document.hidden || pending) return;
      pending = true;
      try {
        const result = await commands.tailnetStatus();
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
  }, [commands, connected, busy]);

  async function execute(operation: Operation) {
    setBusy(true);
    setFeedback('');
    try {
      if (operation === 'authorize') {
        const opened = await commands.authorizeTailnet();
        if (typeof opened === 'string') setAuthorization(opened);
        if (!opened) setFeedback('授权链接正在准备，请稍后重试。');
      } else {
        const next = operation === 'logout'
          ? await commands.logoutTailnet()
          : await commands.setTailnetEnabled(operation === 'enable');
        setCurrent(next);
        setAuthorization('');
        setConfirmingStop(false);
      }
    } finally {
      setBusy(false);
    }
  }

  function change(operation: Operation) {
    if (web) {
      setConfirmingStop(false);
      setVerifying(operation);
      return;
    }
    void execute(operation).catch(error => setFeedback(error instanceof Error ? error.message : String(error)));
  }

  const status: Status = current ? states[current.state] : { label: '待读取', tone: 'neutral' };
  const needsAuthorization = current?.state === 'needsLogin' || current?.state === 'expired';
  const disabled = busy || !connected || !current;
  return <Card title="Tailnet 授权" action={<Badge status={status} />}>
    <div className="device-tailnet-content">
      <dl className="device-tailnet-facts">
        <div><dt>Tailnet 地址</dt><dd className="mono">{current?.address || '—'}</dd></div>
        <div><dt>接入方式</dt><dd>SyncCat 内嵌</dd></div>
        {current?.node && <div><dt>节点名称</dt><dd>{current.node}</dd></div>}
      </dl>
      <div className="device-tailnet-actions">
        {needsAuthorization && (web && authorization
          ? <a className="btn primary" href={authorization} target="_blank" rel="noreferrer">打开浏览器授权</a>
          : <button type="button" className="btn primary" disabled={disabled} onClick={() => change('authorize')}>
            {!web && current.authorizationReady ? '打开浏览器授权' : '获取授权链接'}
          </button>)}
        {current?.enabled && <button type="button" className="btn" disabled={disabled} onClick={() => {
          if (current.state === 'connected') {
            setLogout(false);
            setFeedback('');
            setConfirmingStop(true);
          } else {
            void change('disable');
          }
        }}>
          {current.state === 'connected' ? '停用接入' : '取消接入'}
        </button>}
        {(!current?.enabled || current.state === 'unavailable') && <button type="button" className="btn" disabled={disabled} onClick={() => void change('enable')}>
          {current?.state === 'unavailable' ? '重试接入' : '启用 Tailnet'}
        </button>}
      </div>
    </div>
    {!confirmingStop && (current?.problem || feedback) ? <p className="device-tailnet-feedback" role="status">{current?.problem || feedback}</p> : null}
    {confirmingStop ? <Modal title="停用 Tailnet 接入" busy={busy} onCancel={() => setConfirmingStop(false)}
      onSubmit={event => {
        event.preventDefault();
        if (!busy) void change(logout ? 'logout' : 'disable');
      }}
      actions={<>
        <button className="btn" type="button" disabled={busy} onClick={() => setConfirmingStop(false)}>取消</button>
        <button className="btn primary" type="submit" disabled={busy}>停用接入</button>
      </>}>
      <p>停用后，经此节点的 Tailnet 同步连接会断开。</p>
      <label className="device-tailnet-checkbox">
        <input type="checkbox" checked={logout} disabled={busy} onChange={event => setLogout(event.target.checked)} />
        同时注销本机的 SyncCat 节点
      </label>
      {logout ? <small>下次启用需要重新授权。设备条目的移除可在 Tailscale 后台操作。</small> : null}
      {feedback ? <p className="app-modal-problem" role="alert">{feedback}</p> : null}
    </Modal> : null}
    {verifying && <VerifyDialog title="确认 Tailnet 操作" close={() => setVerifying(undefined)} run={() => execute(verifying)} />}
  </Card>;
}
