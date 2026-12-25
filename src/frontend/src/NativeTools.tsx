import { useCallback, useState } from 'react';
import { createPortal } from 'react-dom';
import { desktop } from './runtime';
import { Modal } from './Modal';
import { formatBytes, type Space } from './model';
import type { Workspace } from './useWorkspace';
import { api } from './web/requests';
import { consoleURL, ResultNotice, useResourceQuery, VerifyDialog } from './web/consoleState';

type Query = { kind: string; space?: string; device?: string; path?: string; page?: number };
type Change = { key: string; previous: string; value: string };
type Policy = { readOnly?: boolean; values: Record<string, string>; free?: number; total?: number; lastSeen?: string };
type Stats = { lastFile?: string; lastScan?: string; at?: string; deleted?: boolean };
type Network = { discovery: boolean; local: boolean; relay: boolean; custom: number; relayEntries: number };
type Page = { readOnly?: boolean; items: { path: string; directory?: boolean; detail?: string; size?: number }[]; more: boolean; filtered: boolean };
type ListKind = 'browse' | 'errors' | 'changes';

function useNative<T>(web: boolean, { kind, space, device, path, page }: Query, enabled = true) {
  const read = useCallback((signal: AbortSignal) => {
    const query = { kind, space, device, path, page };
    return web ? api<T>(consoleURL('native/query'), query, signal) : desktop.native<T>(query);
  }, [web, kind, space, device, path, page]);
  return useResourceQuery(enabled ? read : null);
}

function apply(web: boolean, query: Query, change?: Change) {
  const body = { ...query, change };
  return web ? api(consoleURL('native/apply'), body) : desktop.native(body);
}

export function PriorityButton({ web, space, path, refresh }: { web: boolean; space: string; path: string; refresh: () => void }) {
  const [open, setOpen] = useState(false);
  return <><button type="button" className="text-btn" onClick={() => setOpen(true)}>优先下载</button>
    {open && createPortal(<VerifyDialog title="优先下载" verify={web} close={() => setOpen(false)}
      run={async () => { await apply(web, { kind: 'priority', space, path }); refresh(); }}>
      <p>{path}</p><small>移到本空间接收队列前端，不会中断正在传输的文件。</small>
    </VerifyDialog>, document.body)}</>;
}

export function NativeList({ ws, space, kind, initial = '', close }: {
  ws: Workspace; space: string; kind: ListKind; initial?: string; close: () => void;
}) {
  const [path, setPath] = useState(initial);
  const [page, setPage] = useState(0);
  const result = useNative<Page>(ws.web, { kind, space, path, page });
  const data = result.value;
  function move(next: string) { setPage(0); setPath(next); }
  const title = { errors: '文件错误', changes: '检查本地改动', browse: '全局索引' }[kind];
  return <Modal title={title} size="medium" busy={false} onCancel={close} onSubmit={event => { event.preventDefault(); close(); }}
    actions={<>
      <button type="button" className="btn" disabled={!page} onClick={() => setPage(page - 1)}>上一页</button>
      <span>第 {page + 1} 页</span>
      <button type="button" className="btn" disabled={!data?.more} onClick={() => setPage(page + 1)}>下一页</button>
      <button type="submit" className="btn primary">关闭</button>
    </>}>
    <div className="console-actions">
      {kind === 'browse' && <button type="button" className="btn" disabled={!path} onClick={() => move(path.split('/').slice(0, -1).join('/'))}>上一级</button>}
      <button type="button" className="btn" onClick={result.refresh}>刷新</button>
      <small>{path || ws.snapshot?.spaces.find(s => s.id === space)?.label || space}</small>
    </div>
    <small>{kind === 'browse' ? '只读索引，文件可能尚未下载到本机。' : kind === 'changes'
      ? '仅列出只接收空间的本地差异。整空间撤销可能删除本地新增内容，目前仅供核对。' : '仅列出本机扫描或接收错误。请先处理原因，再扫描仍存在的文件。'}</small>
    <ResultNotice pending={!data && !result.error} error={result.error} />
    {data?.filtered && <small>已过滤不可展示的路径。</small>}
    {data?.items?.length === 0 && <p className="muted">本页没有可显示的记录。</p>}
    {data?.items?.map((row, i) => <div className="setting-row" key={row.path + i}>
      <div>{row.directory ? <button className="text-btn" type="button" onClick={() => move(row.path)}>{row.path}/</button> : <strong>{row.path}</strong>}
        <small>{row.detail ?? (row.directory ? '目录' : formatBytes(row.size ?? 0))}</small></div>
      {kind === 'errors' && !data.readOnly && <button className="btn" type="button" disabled={!!ws.pending} onClick={() => void ws.scan(space, row.path)}>重新扫描</button>}
    </div>)}
  </Modal>;
}

export function IndexButton({ ws, space, path }: { ws: Workspace; space: string; path: string }) {
  const [open, setOpen] = useState(false);
  return <><button className="btn" type="button" onClick={() => setOpen(true)}>全局索引</button>
    {open && <NativeList key={space} ws={ws} kind="browse" space={space} initial={path} close={() => setOpen(false)} />}</>;
}

export function FolderStats({ web, id }: { web: boolean; id: string }) {
  const [open, setOpen] = useState(false);
  const { value, error } = useNative<Stats>(web, { kind: 'stats', space: id }, open);
  return <div><dt>引擎统计</dt><dd>
    <button className="text-btn" type="button" onClick={() => setOpen(!open)}>{open ? '收起' : '查看最近扫描与文件'}</button>
    {open && <ResultNotice error={error} pending={!error && !value} />}
    {open && value && <div>最近扫描 {value.lastScan ? new Date(value.lastScan).toLocaleString() : '暂无记录'}<br />
      最近文件 {value.lastFile ?? '暂无记录'} {value.deleted && '（已删除）'} {value.at && new Date(value.at).toLocaleString()}</div>}
  </dd></div>;
}

export function PeerStats({ web, id }: { web: boolean; id: string }) {
  const { value } = useNative<Policy>(web, { kind: 'peer', device: id });
  return value?.lastSeen ? <div><dt>引擎最近见到</dt><dd>{new Date(value.lastSeen).toLocaleString()}</dd></div> : null;
}

export function NetworkSummary({ web }: { web: boolean }) {
  const { value, error } = useNative<Network>(web, { kind: 'network' });
  return value && typeof value.discovery === 'boolean' ? <>
    <p>局域网发现 {value.local ? '开启' : '关闭'} · 全局发现 {value.discovery ? '开启' : '关闭'} · 同步中继 {value.relay ? '开启' : '关闭'}</p>
    <small>自定义发现条目 {value.custom} 项，显式中继条目 {value.relayEntries} 项。实际连接路径请查看网络状态。</small>
  </> : <ResultNotice pending={!error && !value} error={error} />;
}

const choices: Record<string, Record<string, string>> = {
  order: { random: '随机', alphabetic: '文件名', smallestFirst: '小文件优先', largestFirst: '大文件优先', oldestFirst: '较早修改优先', newestFirst: '最近修改优先' },
  blockPullOrder: { standard: '引擎默认', random: '随机', inOrder: '按顺序' },
  copyRangeMethod: { standard: '标准复制', all: '尝试系统支持的复制方式' },
  compression: { metadata: '仅元数据', always: '全部', never: '不压缩' },
};
const labels: Record<string, string> = { order: '下载顺序', blockPullOrder: '文件内块顺序', copyRangeMethod: '本地复制方法', minDiskFree: '磁盘空间保护', compression: '传输压缩' };

export function PolicyDialog({ web, space, device, close }: { web: boolean; space?: Space; device?: string; close: () => void }) {
  const query = { kind: device ? 'peer' : 'policy', device, space: space?.id };
  const { value, error } = useNative<Policy>(web, query);
  const keys = device ? ['compression'] : space?.type === 'sendonly' ? ['minDiskFree'] : ['order', 'minDiskFree', 'blockPullOrder', 'copyRangeMethod'];
  const [key, setKey] = useState(keys[0]);
  const [draft, setDraft] = useState<string>();
  const prev = value?.values?.[key];
  const next = draft ?? prev ?? '';
  const disk = key === 'minDiskFree';
  const limit = value?.values?.minDiskFree;
  const low = limit && value?.free != null && value.total && (limit.endsWith('%') ? value.free / value.total * 100 < parseFloat(limit)
    : limit.endsWith('G') && value.free < parseFloat(limit) * 1e9);
  const locked = !!value?.readOnly || key === 'copyRangeMethod' && prev !== 'standard' && prev !== 'all';
  return <VerifyDialog size="medium" disabled={locked || prev == null || next === prev} title={device ? '设备传输压缩' : '接收与磁盘策略'} verify={web} close={close} run={async () => {
    if (prev == null || locked) throw new Error('当前策略暂不可编辑。');
    if (prev !== next) await apply(web, query, { key, previous: prev, value: next });
  }}>
    {!device && <label className="app-modal-field">调整项目<select value={key} onChange={e => { setKey(e.target.value); setDraft(undefined); }}>
      {keys.map(k => <option key={k} value={k}>{labels[k]}</option>)}</select></label>}
    <ResultNotice error={error} pending={!value && !error} />
    {value?.readOnly && <small>此空间仅允许网页查看，调整策略需要写入权限。</small>}
    {prev != null && <small>当前值 {choices[key]?.[prev] ?? prev} · 仅修改所选项目</small>}
    {disk ? <>
      <label className="app-modal-field">最低剩余空间<input value={next} disabled={locked} placeholder="例如 5% 或 10G" required onChange={e => setDraft(e.target.value)} /></label>
      <small>填写 1–99% 或正整数 GB（如 10G）。{value?.free != null ? '当前可用 ' + formatBytes(value.free) : '容量未知'}{low ? '，已低于当前保护阈值' : ''}。过高会暂停接收。</small>
    </> : <>
      <label className="app-modal-field">{labels[key]}<select disabled={locked || prev == null} value={next} onChange={e => setDraft(e.target.value)}>
        {prev && !choices[key][prev] && <option value={prev}>{prev}</option>}
        {Object.entries(choices[key]).map(([v, text]) => <option key={v} value={v}>{text}</option>)}
      </select></label>
      <small>{device ? '压缩文本可能节省带宽。图片和压缩包通常收益有限，可能增加 CPU 开销并触发重连。' : locked && !value?.readOnly ? '保留当前平台专用复制方法。'
        : key === 'order' ? '仅改变本空间等待接收的文件顺序。' : '高级选项。实际效果取决于文件系统和数据来源，建议保留默认值。'}</small>
    </>}
  </VerifyDialog>;
}
