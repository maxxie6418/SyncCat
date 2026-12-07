import { useState } from 'react';
import { desktop } from './runtime';
import { Badge, Card } from './ui';
import type { Workspace } from './useWorkspace';
import { useResourceQuery } from './web/consoleState';

const readTailnet = () => desktop.tailnetStatus();

export function FirstRunGuide({ ws, create, pair, share, network, dismiss }: {
  ws: Workspace; create: () => void; pair: () => void; share: (id: string) => void; network: () => void; dismiss: () => void;
}) {
  const [authError, setAuthError] = useState('');
  const [authorizing, setAuthorizing] = useState(false);
  const ready = ws.snapshot?.engineState === 'ready';
  const space = ws.snapshot?.spaces[0];
  const peers = ws.snapshot?.devices ?? [];
  const shared = ws.snapshot?.spaces.some(item => Boolean(item.peers?.length));
  const tailnet = useResourceQuery(ready ? readTailnet : null, 5000);
  const authorized = tailnet.value?.state === 'connected';
  async function authorize() {
    if (tailnet.value?.state !== 'needsLogin') { network(); return; }
    setAuthorizing(true);
    setAuthError('');
    try {
      if (!await desktop.authorizeTailnet()) throw new Error('授权地址尚未就绪，可从设备管理继续。');
      tailnet.refresh();
    } catch (reason) {
      setAuthError(reason instanceof Error ? reason.message : String(reason));
    } finally { setAuthorizing(false); }
  }
  const steps = [
    { title: '启动同步引擎', done: ready, action: '刷新状态', run: () => void ws.refresh(), disabled: !ws.connected },
    { title: '新建同步空间', done: Boolean(space), action: '新建空间', run: create, disabled: !ready },
    { title: '配对设备', done: peers.length > 0, action: '打开配对', run: pair, disabled: !ready },
    { title: '授权 Tailnet（可选）', done: authorized, action: tailnet.value?.state === 'needsLogin' ? '打开授权' : '查看 Tailnet',
      run: () => void authorize(), disabled: !ready || authorizing },
    { title: '向设备发出空间分享', done: shared, action: '打开空间', run: () => { if (space) share(space.id); }, disabled: !ready || !space || !peers.length },
  ];
  const complete = ready && Boolean(space) && peers.length > 0 && shared;
  return <Card title="首次使用" action={<button className="text-btn" type="button" onClick={dismiss}>{complete ? '完成引导' : '跳过引导'}</button>}>
    <ol className="console-list first-run-steps">{steps.map(step => <li key={step.title}>
      <div className="console-row"><strong>{step.title}</strong>
        {step.done ? <Badge status={{ tone: 'good', label: '已完成' }} />
          : <button className="btn" type="button" disabled={step.disabled || Boolean(ws.pending)} onClick={step.run}>{step.action}</button>}</div>
    </li>)}</ol>
    {authError || tailnet.error ? <p role="status" className="muted">{authError || tailnet.error}</p> : null}
  </Card>;
}
