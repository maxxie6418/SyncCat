import { useCallback, useState } from 'react';
import { Modal } from './Modal';
import { formatBytes } from './model';
import { desktop } from './runtime';
import { Card } from './ui';
import type { Workspace } from './useWorkspace';
import { consoleURL, ResultNotice, useResourceQuery } from './web/consoleState';
import { api } from './web/requests';
import './sync-history.css';

type Batch = { id: number; space: string; device: string; started: number; at: number; state: string;
  initial: number; bytes: number | null; remaining: number; deletes: number; gap: boolean };
type Listing = { batches?: Batch[]; next?: number };
const labels: Record<string, string> = { pending: '待同步', checking: '核验中', unknown: '待核验', interrupted: '已中断', complete: '已追平' };
const stamp = (at: number) => new Date(at).toLocaleString('sv-SE');

function useBatches(ws: Workspace, batches: string, space: string, device = '', from?: number, to?: number, offset = 0) {
  const web = ws.web;
  const read = useCallback((signal: AbortSignal) => {
    const params = { batches, space, device, from, to, offset };
    return web ? api<Listing>(consoleURL('activity', params), undefined, signal)
      : desktop.activity<Listing>({ ...params, action: '', q: '' });
  }, [web, batches, space, device, from, to, offset]);
  return useResourceQuery(ws.connected && batches ? read : null, 10000);
}

export function useLastBatches(ws: Workspace, space: string) {
  const result = useBatches(ws, space && ws.snapshot?.activityAvailable ? 'latest' : '', space);
  return new Map(result.value?.batches?.map(row => [row.device, (row.state === 'complete' ? '上次追平' : '本批' + labels[row.state]) + ' · ' + stamp(row.at).slice(5, 16)]));
}

function day(value: string, end = false) {
  if (!value) return;
  const date = new Date(value + 'T00:00:00');
  if (end) date.setDate(date.getDate() + 1);
  return date.getTime() - (end ? 1 : 0);
}

export function SyncHistory({ ws, initialSpace }: { ws: Workspace; initialSpace?: string }) {
  const [filter, set] = useState({ space: initialSpace ?? '', device: '', from: '', to: '', offset: 0 });
  const { space, device, from, to, offset } = filter;
  const valid = !from || !to || from <= to;
  const records = useBatches(ws, valid ? 'history' : '', space, device, day(from), day(to, true), offset);
  const spaces = new Map(ws.snapshot?.spaces.map(s => [s.id, s.label || s.id]));
  const devices = new Map(ws.snapshot?.devices?.map(d => [d.id, d.name || d.id.split('-')[0]]));
  return <Card title="同步批次" tip="按目标设备记录待同步项变化。追平时间取自本机核验，初始大小为估算值。"
    action={<button className="btn" onClick={records.refresh}>刷新</button>}>
    <div className="batch-filters">
      <select className="setting-select" aria-label="批次空间" value={space} onChange={e => set({ ...filter, space: e.target.value, offset: 0 })}>
        <option value="">全部空间</option>{[...spaces].map(([id, name]) => <option key={id} value={id}>{name}</option>)}</select>
      <select className="setting-select" aria-label="批次目标设备" value={device} onChange={e => set({ ...filter, device: e.target.value, offset: 0 })}>
        <option value="">全部目标设备</option>{[...devices].map(([id, name]) => <option key={id} value={id}>{name}</option>)}</select>
      <input className="setting-select" type="date" aria-label="最近观测起始日期" value={from} onChange={e => set({ ...filter, from: e.target.value, offset: 0 })} />
      <input className="setting-select" type="date" aria-label="最近观测截止日期" value={to} onChange={e => set({ ...filter, to: e.target.value, offset: 0 })} />
    </div>
    <ResultNotice pending={valid && ws.connected && !records.value && !records.error}
      error={!valid ? '起始日期不能晚于截止日期' : !ws.connected ? '管理服务未连接' : records.error} />
    {records.value && !records.value.batches?.length && <p className="muted">暂无符合条件的同步批次</p>}
    <div>{records.value?.batches?.map(row => <div key={row.id} className="batch-row">
      <div><strong>{spaces.get(row.space) ?? row.space}</strong><small>目标 · {devices.get(row.device) ?? row.device.split('-')[0]}</small></div>
      <div>初始待同步 {row.initial} 项{row.bytes != null && ' · 约 ' + formatBytes(row.bytes)}
        <small>剩余 {row.remaining} 项 · 待删除 {row.deletes} 项</small></div>
      <div><span className="mono">{stamp(row.at)}</span><small>开始于 {stamp(row.started)}</small></div>
      <div><strong data-state={row.state}>{labels[row.state]}</strong>{row.gap && <small>观测曾中断</small>}</div>
    </div>)}</div>
    {(offset > 0 || records.value?.next) && <div className="console-actions">
      <button className="btn" disabled={!offset} onClick={() => set({ ...filter, offset: offset - 100 })}>上一页</button>
      <button className="btn" disabled={!records.value?.next} onClick={() => set({ ...filter, offset: offset + 100 })}>下一页</button>
    </div>}
  </Card>;
}

type Availability = { at: number; state: string; devices?: Record<string, string> };
const reasons: Record<string, string> = { different: '本机与全局版本不同', invalid: '索引无效、已忽略或文件已删除',
  scanning: '文件已变更，等待索引更新', unknown: '引擎暂时无法核验' };

export function CheckFile({ ws, space, path }: { ws: Workspace; space: string; path: string }) {
  const [open, setOpen] = useState(false);
  const folder = ws.snapshot?.spaces.find(s => s.id === space);
  return <>
    <button type="button" className="text-btn" disabled={!ws.connected || !folder} onClick={() => setOpen(true)}>核验当前版本</button>
    {open && folder && <VersionDialog key={JSON.stringify([space, path])} ws={ws} space={space} path={path} close={() => setOpen(false)} />}
  </>;
}

function VersionDialog({ ws, space, path, close }: { ws: Workspace; space: string; path: string; close: () => void }) {
  const { web, snapshot } = ws;
  const [revision, refresh] = useState(0);
  const read = useCallback((signal: AbortSignal) => web
    ? api<Availability>(consoleURL('file/availability', { space, path }), undefined, signal)
    : desktop.localFile<Availability>({ action: 'availability', space, path }), [web, space, path, revision]);
  const result = useResourceQuery(ws.connected ? read : null);
  const folder = snapshot?.spaces.find(s => s.id === space);
  const data = result.value;
  return <Modal title="当前版本核验" busy={false} onCancel={close} onSubmit={e => { e.preventDefault(); close(); }}
      actions={<><button type="button" className="btn" disabled={!ws.connected || (!data && !result.error)} onClick={() => refresh(n => n + 1)}>重新核验</button><button className="btn primary">关闭</button></>}>
      <p style={{ overflowWrap: 'anywhere' }}>{path}</p>
      <ResultNotice pending={ws.connected && !data && !result.error} error={!ws.connected ? '管理服务未连接' : result.error} />
      {data && <><p className="muted">索引查询于 {stamp(data.at)} · 仅反映当前路径，不代表历史接收时间</p>
        {data.state !== 'matched' ? <p>{reasons[data.state] ?? '无法核验'}</p> : <>
          <p>本机与全局版本一致</p>
          {!folder?.peers?.length && <p>暂无可核验的目标设备</p>}
          {folder?.peers?.map(peer => {
            const id = peer.deviceId;
            const device = snapshot?.devices?.find(d => d.id === id);
            const state = data.devices?.[id];
            const text = !ws.currentObservation || !device || device.connected == null ? '连接待核验'
              : device.paused || folder.paused || peer.state === 'paused' ? '已暂停'
              : !device.connected ? '离线，无法核验' : state === 'available' ? '持有当前版本'
              : state === 'temporary' ? '仅有临时块' : '索引未列出，无法核验';
            return <div className="version-peer" key={id}><span>{device?.name || id.split('-')[0]}</span><strong>{text}</strong></div>;
          })}
        </>}
      </>}
    </Modal>;
}
