import { useState } from 'react';
import type { FormEvent } from 'react';
import { Modal } from './Modal';
import { syncModeLabels } from './model';
import type { Space, SyncMode } from './model';
import type { Workspace } from './useWorkspace';

const twoWayModes: SyncMode[] = ['sendreceive', 'sendonly'];
const allModes: SyncMode[] = ['sendreceive', 'sendonly', 'receiveonly'];

export function SyncModeSelect({ mode, change, locked, allowReceive = false }: {
  mode: SyncMode; change: (mode: SyncMode) => void; locked: boolean; allowReceive?: boolean;
}) {
  const choices = allowReceive ? allModes : twoWayModes;
  return <label className="app-modal-field">同步模式
    <select value={mode} onChange={event => change(event.currentTarget.value as SyncMode)} disabled={locked}>
      {choices.map(choice => <option key={choice} value={choice}>{syncModeLabels[choice]}</option>)}
    </select>
  </label>;
}

export function SyncModeSettings({ space, ws }: { space: Space; ws: Workspace }) {
  const current = space.type ?? 'sendreceive';
  const [selected, setSelected] = useState<SyncMode>('sendreceive');
  const [editing, setEditing] = useState(false);
  const [error, setError] = useState('');
  const busy = Boolean(ws.pending);

  async function save(event: FormEvent) {
    event.preventDefault();
    if (busy || selected === current) return;
    setError('');
    const result = await ws.setSpaceMode(space.id, selected);
    if (result.ok) setEditing(false);
    else setError(result.error);
  }

  return <div>
    <div><strong>同步模式</strong><small>{current === 'receiveencrypted' ? '加密接收' : syncModeLabels[current]}</small>
      {current === 'receiveonly' ? <small>更改模式需解除同步，再用新建或空目录重新加入。原文件会保留。</small> : null}</div>
    {current === 'sendreceive' || current === 'sendonly' ?
      <button className="btn" disabled={busy} onClick={() => { setSelected(current); setError(''); setEditing(true); }}>更改模式</button> : null}
    {editing ? <Modal title="更改同步模式" busy={busy} onCancel={() => setEditing(false)} onSubmit={save} actions={<>
      <button type="button" className="btn" autoFocus disabled={busy} onClick={() => setEditing(false)}>取消</button>
      <button type="submit" className="btn primary" disabled={busy || selected === current}>保存模式</button>
    </>}>
      <SyncModeSelect mode={selected} change={setSelected} locked={busy} />
      <small>{selected === 'sendonly' ? '本机变更会发送给已连接的共享成员，其他设备的变更留在对端。' : '两端变更可以互相传输，请先核对两边尚未同步的修改。'}</small>
      {error ? <p className="app-modal-problem" role="alert">{error}</p> : null}
    </Modal> : null}
  </div>;
}
