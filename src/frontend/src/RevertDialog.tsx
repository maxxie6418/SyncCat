import { useCallback, useState } from 'react';
import { Modal } from './Modal';
import { desktop } from './runtime';
import { formatBytes } from './model';
import type { Workspace } from './useWorkspace';
import { api } from './web/requests';
import { consoleURL, ResultNotice, useResourceQuery, VerifyDialog } from './web/consoleState';

type Plan = {
  items: { path: string; action: '删除' | '覆盖' | '恢复'; directory: boolean }[];
  bytes: number;
  revision: string;
  readOnly?: boolean;
};
type Receipt = { backup: string; verified: boolean };

export function RevertDialog({ ws, space, back, close }: {
  ws: Workspace; space: string; back: () => void; close: () => void;
}) {
  const web = ws.web;
  const label = ws.snapshot?.spaces.find(s => s.id === space)?.label || space;
  const [skip, setSkip] = useState(false);
  const [accept, setAccept] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [target, setTarget] = useState('');
  const [receipt, setReceipt] = useState<Receipt>();
  const query = useCallback((signal: AbortSignal) => {
    const request = { kind: 'revert', space };
    return web ? api<Plan>(consoleURL('native/query'), request, signal) : desktop.native<Plan>(request);
  }, [space, web]);
  const { value, error } = useResourceQuery(query);
  const rows = value?.items ?? [];
  const ready = !!value?.revision && rows.length > 0 && !value.readOnly && (!skip || accept);
  const counts = (['删除', '覆盖', '恢复'] as const).map(kind => kind + ' ' + rows.filter(row => row.action === kind).length + ' 项').join(' · ');
  function reset() {
    setConfirming(false);
    setTarget('');
  }
  if (receipt) return <Modal title="撤销结果" size="medium" busy={false} onCancel={close}
    onSubmit={e => { e.preventDefault(); close(); }} actions={<>
      <button type="button" className="btn" onClick={back}>复查差异</button>
      <button type="submit" className="btn primary">关闭</button>
    </>}>
    <strong>{receipt.verified ? '已核验，本地差异已清空。' : '请求已提交，尚未确认完成。请等待同步后复查差异。'}</strong>
    {receipt.backup ? <>
      <p>备份保存在{web ? '服务节点' : '本机'}应用数据目录下，按原相对路径保留。</p>
      <code>{receipt.backup}/files</code>
      <small>需要恢复时，请先将文件复制到同步空间外核对。将文件放回只接收空间会产生新的本地差异。</small>
    </> : <p>本次已跳过备份。</p>}
  </Modal>;
  if (confirming && value) return <VerifyDialog verify={web} title="确认撤销整个空间的本地改动" size="medium"
    disabled={!ready || target !== label} close={reset} run={async () => {
      const request = { kind: 'revert', space, revert: { revision: value.revision, confirm: space, skipBackup: skip, acceptLoss: accept } };
      const result = await (web ? api<Receipt>(consoleURL('native/apply'), request) : desktop.native<Receipt>(request));
      setReceipt(result);
    }}>
    <strong>{counts}</strong>
    <p>{skip ? '本次不备份。被删除或覆盖的本地内容可能无法恢复。' : '将先备份受影响的本地文件。备份失败时停止撤销。'}</p>
    <label className="app-modal-field">输入空间名称「{label}」确认
      <input required autoComplete="off" value={target} onChange={e => setTarget(e.target.value)} /></label>
  </VerifyDialog>;
  return <Modal title="预览整空间撤销" size="medium" busy={false} onCancel={back}
    onSubmit={e => { e.preventDefault(); if (ready) setConfirming(true); }} actions={<>
      <button type="button" className="btn" onClick={back}>返回差异</button>
      <button type="submit" className="btn confirm-danger" disabled={!ready}>继续确认</button>
    </>}>
    <strong>{label}</strong>
    <ResultNotice pending={!value && !error} error={error} />
    {value && (rows.length ? <>
      <strong>{counts}</strong>
      <small>只接收空间将按对端版本重新同步。以下包含所有页的差异，操作期间请勿编辑。备份约需 {formatBytes(value.bytes)}。</small>
      <label><input type="checkbox" checked={!skip} onChange={e => { setSkip(!e.target.checked); setAccept(false); }} /> 撤销前备份将删除或覆盖的文件到应用数据目录</label>
      {skip && <label className="app-modal-problem"><input type="checkbox" checked={accept} onChange={e => setAccept(e.target.checked)} /> 我了解可能永久丢失本地内容，仅本次跳过备份</label>}
      {rows.map(row => <div className="revert-entry" key={row.path}>
        <span className="mono">{row.path}{row.directory ? '/' : ''}</span>
        <span className={'badge ' + (row.action === '删除' ? 'tone-error' : 'tone-active')}>{row.action}</span>
      </div>)}
    </> : <p>没有可撤销的本地差异。</p>)}
  </Modal>;
}
