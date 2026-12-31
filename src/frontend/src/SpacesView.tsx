import { Fragment, useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { FocusControl, SpacePriority, FolderStats, NativeList, PolicyDialog } from './NativeTools';
import { spaceAccent, spaceMeter } from './spaceProgress';
import { scanProgress } from './model';
import { ResourceSettingsDialog } from './ResourceSettingsDialog';
import { Modal } from './Modal';
import { displayTime, formatBytes, spaceStatus } from './model';
import type { Space, SpaceStorage } from './model';
import { Badge, Blank, Card, Icon, Tip } from './ui';
import { useScanAll, type Workspace } from './useWorkspace';
import { useConflicts } from './useConflicts';
import type { ConflictNotice } from './useConflicts';
import { SpaceActivity, SpaceInvitations, SpaceSharing } from './SpaceSharing';
import { SpaceAccess } from './sharing/SpaceAccess';
import { SpacePath } from './SpacePath';
import { SpaceStorageSelect } from './SpaceStorageSelect';
import { SyncModeSettings } from './SyncModeSettings';
import { desktop } from './runtime';
import { SpaceBackupPlans } from './web/BackupPage';
import type { VersionSettings } from './runtime';
import { api } from './web/requests';
import { consoleURL, ResultNotice, useResourceQuery, VerifyDialog } from './web/consoleState';

type Props = {
  ws: Workspace; selectedId: string | null; onSelect: (id: string | null) => void;
  focusInvitations?: boolean; startCreating?: boolean; joinedSpace?: string;
  openDevice: (id?: string) => void; openQueue: (space: string) => void;
  showConflict: (notice: ConflictNotice) => void; openBrowser: (id: string) => void;
  openActivity: (id: string, action?: string, path?: string) => void;
};
type Change = { kind: 'rename' | 'remove' | 'pause' | 'scan' | 'policy' | 'changes' | 'errors' | 'resources' | 'ignore' | 'versions'; space: Space };

function indexedSize(space: Space) {
  return [
    space.localFiles == null ? '' : space.localFiles.toLocaleString('zh-CN') + ' 个文件',
    space.localBytes == null ? '' : formatBytes(space.localBytes),
  ].filter(Boolean).join(' · ');
}

function ChangeDialog({ change, ws, dismiss }: { change: Change; ws: Workspace; dismiss: () => void }) {
  const [name, setName] = useState(change.space.label || change.space.id);
  const [error, setError] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const removing = change.kind === 'remove';
  const pausing = change.kind === 'pause';
  const renaming = change.kind === 'rename';
  const ready = ws.snapshot?.engineState === 'ready';
  const live = ws.snapshot?.spaces.find(item => item.id === change.space.id);
  const changed = ready && (!live || live.path !== change.space.path || live.label !== change.space.label || (pausing && live.paused));
  const nameValue = name.trim();
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!ready || changed || submitting || (renaming && !nameValue)) return;
    setError('');
    setSubmitting(true);
    const result = removing ? await ws.remove(change.space.id)
      : pausing ? await ws.togglePause(change.space) : await ws.rename(change.space.id, nameValue);
    if (result.ok) {
      dismiss();
    } else {
      setError(result.error);
      setSubmitting(false);
    }
  }

  return <Modal title={removing ? '解除同步空间' : pausing ? '暂停此空间' : '重命名空间'} busy={submitting} onCancel={dismiss} onSubmit={submit} actions={<>
    <button type="button" className="btn" data-dialog-focus={renaming ? undefined : ''} disabled={submitting} onClick={dismiss}>取消</button>
    <button className={removing ? 'btn confirm-danger' : 'btn primary'} type="submit"
      disabled={!ready || changed || !!ws.pending || submitting || (renaming && (!nameValue || nameValue === change.space.label))}>
      {submitting ? '正在提交…' : removing ? '确认解除同步' : pausing ? '暂停同步' : '保存名称'}
    </button>
  </>}>
    {removing ? <>
      <div>
        <p className="sp-confirm-name">{change.space.label || change.space.id}</p>
        <p>解除后，本机将停止同步此目录。目录及其中的原始文件会保留在本地。</p>
        {ws.desktopConnected && <p>将还原由 SyncCat 设置且未经修改的文件夹图标。</p>}
      </div>
      <div className="sp-confirm-path"><small>本地目录</small><code>{change.space.path}</code></div>
    </> : pausing ? <p>「{change.space.label || change.space.id}」将停止同步，恢复后继续。</p> : <>
      <label className="app-modal-field">
        空间名称
        <input data-dialog-focus value={name} onChange={e => setName(e.currentTarget.value)} disabled={submitting} required />
      </label>
      <small>仅更改空间显示名称，本地目录路径保持不变。</small>
    </>}
    {error && <p role="alert" className="app-modal-problem">{error}</p>}
    {changed && <p role="alert" className="app-modal-problem">空间配置已变更，请关闭并重新选择。</p>}
    {!ready && <div className="sp-reconnect"><small>需要读取最新空间配置才能继续。</small>
      <button type="button" className="text-btn" disabled={!!ws.pending} onClick={() => void ws.refresh()}>刷新状态</button></div>}
  </Modal>;
}

function ScanSettings({ space, ws, dismiss }: { space: Space; ws: Workspace; dismiss: () => void }) {
  const [watcher, setWatcher] = useState(space.fsWatcherEnabled ?? false);
  const [interval, setInterval] = useState(String(space.rescanIntervalS ?? ''));
  const [error, setError] = useState('');
  const current = ws.snapshot?.spaces.find(item => item.id === space.id);
  const changed = !current || current.fsWatcherEnabled !== space.fsWatcherEnabled || current.rescanIntervalS !== space.rescanIntervalS;
  const pending = Boolean(ws.pending);
  const value = Number(interval);
  const valid = interval !== '' && Number.isInteger(value) && value >= 0 && value <= 31536000;
  return <Modal title="文件监听与扫描" busy={pending} onCancel={dismiss} onSubmit={event => {
    event.preventDefault();
    if (!valid || changed || pending) return;
    setError('');
    void ws.setScanOptions(space.id, watcher, value).then(result => result.ok ? dismiss() : setError(result.error));
  }} actions={<>
    <button type="button" className="btn" disabled={pending} onClick={dismiss}>取消</button>
    <button type="submit" className="btn primary" disabled={!valid || changed || pending}>保存</button>
  </>}>
    <label><input type="checkbox" checked={watcher} disabled={pending} onChange={event => setWatcher(event.target.checked)} /> 监听文件变化</label>
    <label className="app-modal-field">定期扫描间隔（秒）<input data-dialog-focus type="number" required min={0} max={31536000} step={1}
      value={interval} disabled={pending} onChange={event => setInterval(event.target.value)} /></label>
    <small>设为 0 关闭定期扫描，仍可手动扫描。{!watcher && value === 0 ? '当前也关闭了文件监听。' : ''}</small>
    {changed && <p role="alert" className="app-modal-problem">扫描设置已变更，请重新打开。</p>}
    {error && <p role="alert" className="app-modal-problem">{error}</p>}
  </Modal>;
}

function IgnoreSettings({ space, web, dismiss }: { space: Space; web: boolean; dismiss: () => void }) {
  const url = consoleURL('space/ignores', { space: space.id });
  const read = useCallback((signal: AbortSignal) => web ? api<string[]>(url, undefined, signal) : desktop.spaceIgnores(space.id), [space.id, url, web]);
  const current = useResourceQuery(read);
  const [draft, setDraft] = useState<string>();
  const save = async () => {
    if (!current.value) throw new Error('请等待读取现有规则后再保存。');
    if (draft === undefined) return;
    const rules = draft === '' ? [] : draft.split('\n');
    if (web) await api<string[]>(url, { previousIgnore: current.value, ignore: rules });
    else await desktop.spaceIgnores(space.id, current.value, rules);
  };
  return <VerifyDialog title="编辑忽略规则" verify={web} close={dismiss} run={save}>
    <label className="app-modal-field">每行一条规则<textarea aria-label="忽略规则" className="file-editor" maxLength={65536}
      value={draft ?? current.value?.join('\n') ?? ''} disabled={!current.value} onChange={event => setDraft(event.target.value)} /></label>
    <small>内置目录标记由应用维护。可在本机目录管理 #include 和 #escape 指令。</small>
    <ResultNotice pending={!current.value} error={current.error} />
  </VerifyDialog>;
}

function RetentionSettings({ space, web, dismiss }: { space: Space; web: boolean; dismiss: () => void }) {
  const url = consoleURL('space/version-settings', { space: space.id });
  const read = useCallback((signal: AbortSignal) => web ? api<VersionSettings>(url, undefined, signal) : desktop.spaceVersionSettings(space.id), [space.id, url, web]);
  const current = useResourceQuery(read);
  const [count, setCount] = useState<string>();
  const [days, setDays] = useState<string>();
  const [choice, setChoice] = useState<string>();
  const [archive, setArchive] = useState<string>();
  const location = archive ?? current.value?.archive ?? '';
  const strategy = choice ?? current.value?.strategy ?? 'off';
  const simple = strategy === 'simple';
  const maxCount = simple ? count ?? String(current.value?.count || 5) : '0';
  const maxDays = strategy === 'off' ? '0' : days ?? String(current.value?.days ?? 0);
  const names: Record<string, string> = { off: '关闭', simple: '简单保留', staggered: '阶梯保留', trashcan: '回收站', external: '外部归档（只读）', custom: '自定义（只读）' };
  return <VerifyDialog size="medium" disabled={!current.value?.editable} title="同步版本保留" verify={web} close={dismiss} run={async () => {
    if (!current.value?.editable || maxCount === '' || maxDays === '') throw new Error('请先核对现有策略。');
    const settings = { count: Number(maxCount), days: Number(maxDays), strategy, previous: current.value.previous, archive };
    if (web) await api<VersionSettings>(url, settings);
    else await desktop.spaceVersionSettings(space.id, settings);
  }}>
    <label className="app-modal-field">版本策略<select value={strategy} disabled={!current.value?.editable} onChange={event => {
      setChoice(event.target.value); setCount(undefined);
      setDays(event.target.value === 'staggered' ? '365' : '0');
    }}>{Object.entries(names).filter(([key]) => key === strategy || !['external', 'custom'].includes(key)).map(([key, label]) => <option key={key} value={key}>{label}</option>)}</select></label>
    {simple && <label className="app-modal-field">每个文件最多保留的版本数<input type="number" min={1} max={1000} step={1} required
      value={maxCount} disabled={!current.value?.editable} onChange={event => setCount(event.target.value)} /></label>}
    {['simple', 'trashcan', 'staggered'].includes(strategy) && <label className="app-modal-field">版本保留天数<input type="number" min={strategy === 'staggered' ? 1 : 0} max={36500} step={1} required
      value={maxDays} disabled={!current.value?.editable} onChange={event => setDays(event.target.value)} /></label>}
    {current.value?.editable && <>
      <label className="app-modal-field">归档位置{web
        ? <select value={location} onChange={event => setArchive(event.target.value)}>
          <option value="">原位置（空间内同步版本、应用数据内操作归档）</option>
          <option value="default">默认存储 · 独立目录</option>
          {(current.value.hasNAS || location === 'nas') && <option value="nas">NAS 存储 · 独立目录</option>}
        </select>
        : <input value={location} placeholder="已有目录的绝对路径，留空使用原位置" onChange={event => setArchive(event.target.value)} />}</label>
      <small>独立目录按空间自动创建。旧归档不会搬迁，切回原位置可查看。目标盘离线或空间不足可能中断归档。保留期限仅适用于同步版本。</small>
    </>}
    <small>{strategy === 'trashcan'  ? '同一路径只留最近一份，0 天表示不按时间清理。' : strategy === 'staggered' ? '近期版本密集保留，旧版本按时间间隔逐步清理。'
      : strategy === 'simple' ? '0 天表示仅按数量保留。' : strategy === 'external' ? '外部程序独立管理归档，需通过该程序恢复。' : ''}
      切换策略或缩短期限可能清理旧版，改回设置无法找回已清理的文件。冷备计划独立运行。</small>
    {current.value && !current.value.editable && <p role="status" className="muted">当前策略或权限仅允许查看。</p>}
    <ResultNotice pending={!current.value} error={current.error} />
  </VerifyDialog>;
}

function Details({ space, ws, change, openBrowser, openActivity, showConflict, openDevice, openQueue, back }: Pick<Props, 'ws' | 'openBrowser' | 'openActivity' | 'showConflict' | 'openDevice' | 'openQueue'> & {
  space: Space; change: (value: Change) => void; back?: () => void;
}) {
  const conflicts = useConflicts(ws);
  const [access, setAccess] = useState(false);
  const canShare = space.type !== 'receiveencrypted';
  if (access && canShare) return <SpaceAccess ws={ws} space={space} close={() => setAccess(false)} />;
  const matches = conflicts.value?.items.filter(item => item.space === space.id) ?? [];
  const disabled = !!ws.pending;
  const status = spaceStatus(space);
  const time = displayTime(ws.snapshot?.observedAt);
  return <section className="sp-detail" aria-label="当前空间">
    <header className="sp-head">
      {back && <button type="button" className="btn sp-back" onClick={back}><Icon name="next" />返回目录</button>}
      <div className="sp-title"><i aria-hidden="true" style={{ background: spaceAccent(ws.snapshot!.spaces.indexOf(space)) }} /><h1 title={space.label || space.id}>{space.label || space.id}</h1><Badge status={status} /></div>
      <div className="sp-tools">
        {canShare && <button type="button" className="btn" disabled={disabled} onClick={() => setAccess(true)}>共享设置</button>}
        <button className="btn sp-square" title="扫描此空间" aria-label="扫描此空间" disabled={disabled || space.paused} onClick={() => void ws.scan(space.id)}><Icon name="refresh" /></button>
        <button className="btn sp-square" title="浏览空间" aria-label="浏览空间" disabled={disabled}
          onClick={() => openBrowser(space.id)}><Icon name="folder" /></button>
        <button className="btn sp-square" title={space.paused ? '恢复同步' : '暂停同步'} aria-label={space.paused ? '恢复同步' : '暂停同步'}
          disabled={disabled} onClick={() => space.paused ? void ws.togglePause(space) : change({ kind: 'pause', space })}><Icon name={space.paused ? 'play' : 'pause'} /></button>
      </div>
    </header>
    {(space.issue || status.tone === 'issue' || space.state === 'unknown' && !space.paused) && <p className="sp-inline-issue" role="status">{space.issue || (status.tone === 'issue' ? '引擎报告空间异常，未返回详细原因。' : '尚未取得此空间的引擎状态。')}</p>}
    {space.scan && <small role="status">{scanProgress(space)}</small>}
    {space.watchFailed && <div className="sp-inline-issue">监听异常。{space.rescanIntervalS ? '定期扫描已启用。' : '请检查扫描设置。'}
      <button className="text-btn" disabled={disabled || space.paused} onClick={() => void ws.scan(space.id)}>手动扫描</button></div>}
    {!!space.watchRecovered && <small className="muted">监听已恢复 · {new Date(space.watchRecovered).toLocaleString()}</small>}
    {(space.errorsPending || !!space.errorCount) && <button className="text-btn" onClick={() => change({ kind: 'errors', space })}>
      {space.errorsPending ? '核对文件状态' : `查看 ${space.errorCount} 项文件错误`}
    </button>}
    {(matches.length > 0 || conflicts.error || conflicts.value?.partial) && <Card title="近期冲突" tip="近 30 天内记录且仍存在的冲突副本。">
      <ul className="space-conflicts">{matches.map(item => <li key={item.id}>
        <button type="button" className="text-btn" onClick={() => showConflict(item)}>{item.path}</button>
        <time className="mono">{new Date(item.at).toLocaleString('zh-CN')}</time>
      </li>)}</ul>
      {(conflicts.error || conflicts.value?.partial) && <small role="status" className="muted">{conflicts.error || '仅显示可核对的近期冲突'}</small>}
    </Card>}
    <Card title="空间详情" action={!ws.web && <button type="button" className="text-btn" disabled={disabled} onClick={() => void ws.open(space.id)}>打开目录</button>}>
      <dl className="sp-facts">
        <div className="sp-location">
          <dt>{!ws.web ? '本地路径' : !space.containerPath ? '目录名称' : space.containerPath === space.path ? '容器路径' : '宿主机路径'}
            {space.storage === 'default' && <span> · Docker 卷 {ws.snapshot?.volumeName || 'space-data'}</span>}
            <button type="button" className="text-btn" aria-label="复制本地路径" onClick={() => void ws.copyValue(space.path, '空间路径')}>复制路径</button>
          </dt>
          <dd>
            <SpacePath space={space} web={ws.web} openBrowser={openBrowser} />
            {space.containerPath && space.containerPath !== space.path && <small>容器路径 · {space.containerPath}</small>}
          </dd>
        </div>
        <FolderStats key={space.id} web={ws.web} id={space.id} />
        <div><dt>Folder ID</dt><dd><button className="sp-copy mono" title={'点击复制：' + space.id} aria-label="复制 Folder ID" onClick={() => void ws.copyValue(space.id, 'Folder ID')}>{space.id}</button></dd></div>
        <div><dt>本机索引规模</dt><dd className="mono">{indexedSize(space) || '未取得索引数据'}</dd></div>
        <div><dt>最近观测</dt><dd className="mono">{time || '尚无观测'}</dd></div>
      </dl>
    </Card>
    <SpaceSharing space={space} ws={ws} openDevice={openDevice} openQueue={openQueue} showConflict={showConflict}>
      <SpaceActivity ws={ws} space={space} openActivity={openActivity} conflicts={matches} showConflict={showConflict} />
    </SpaceSharing>
    <Card title="基础设置">
      <div className="sp-settings">
        <div><div><strong>空间名称</strong><small>{space.label || space.id}</small></div>
          <button className="btn" disabled={disabled} onClick={() => change({ kind: 'rename', space })}>重命名</button></div>
        <SyncModeSettings key={space.id} space={space} ws={ws} />
        <div><div><strong>文件监听与扫描</strong><small>{space.fsWatcherEnabled == null || space.rescanIntervalS == null
          ? '等待读取设置' : `监听${space.fsWatcherEnabled ? '开启' : '关闭'} · 定期扫描${space.rescanIntervalS ? `每 ${space.rescanIntervalS} 秒` : '关闭'}`}</small></div>
          <button className="btn" disabled={disabled || space.fsWatcherEnabled == null || space.rescanIntervalS == null}
            onClick={() => change({ kind: 'scan', space })}>编辑扫描设置</button></div>
        <div><div><strong>接收与磁盘策略</strong><small>{space.type === 'sendonly' ? '最低剩余空间' : '下载顺序、磁盘保护与复制方法'}</small></div>
          <button className="btn" disabled={disabled} onClick={() => change({ kind: 'policy', space })}>编辑策略</button></div>
        {space.type === 'receiveonly' && <div><div><strong>只接收差异</strong><small>只读检查本地新增、修改和删除</small></div>
          <button className="btn" disabled={disabled || space.paused} onClick={() => change({ kind: 'changes', space })}>检查本地改动</button></div>}
        {(space.priorityCandidate || !!space.priorityUntil) && <SpacePriority ws={ws} space={space} />}
        <div><div><strong>空间资源策略</strong><small>调整监听延迟、复制和哈希并发</small></div>
          <button className="btn" disabled={disabled} onClick={() => change({ kind: 'resources', space })}>编辑资源策略</button></div>
        <div><div><strong>忽略规则</strong><small>.stignore</small></div>
          <button className="btn" disabled={disabled} onClick={() => change({ kind: 'ignore', space })}>编辑忽略规则</button></div>
        <div><div><strong>版本与备份</strong><small>设置同步版本、归档位置{ws.web && '与冷备计划'}</small></div>
          {ws.web && <SpaceBackupPlans key={space.id} ws={ws} space={space.id} disabled={disabled} />}
          <button className="btn" disabled={disabled} onClick={() => change({ kind: 'versions', space })}>编辑保留策略</button></div>
        <div><div><strong>解除同步</strong><small>移除本机空间配置并保留本地文件。</small></div>
          <button className="btn danger" disabled={disabled} onClick={() => change({ kind: 'remove', space })}>解除同步</button></div>
      </div>
    </Card>
  </section>;
}

export function SpacesView({ ws, selectedId, onSelect, focusInvitations, startCreating, openBrowser, openActivity, showConflict, onJoinLink, joinedSpace, openDevice, openQueue }: Props & { onJoinLink: () => void }) {
  const view = useRef<HTMLDivElement>(null);
  const selectedEntry = useRef<HTMLButtonElement>(null);
  const [media] = useState(() => window.matchMedia('(max-width: 1059px), (max-height: 520px)'));
  const [compact, setCompact] = useState(media.matches);
  const [detail, setDetail] = useState(Boolean(selectedId && !focusInvitations));
  const returning = useRef(false);
  useEffect(() => {
    const resize = () => {
      // Keep the current operation mounted when switching to a single pane.
      // The submit button can disappear when a link is issued, leaving focus on body.
      if (media.matches && view.current?.querySelector('.sp-detail:focus-within, .sp-detail dialog[open]')) {
        setDetail(true);
      }
      setCompact(media.matches);
    };
    media.addEventListener('change', resize);
    return () => media.removeEventListener('change', resize);
  }, [media]);
  const { scanAll, disabled: scanDisabled, scanFailures } = useScanAll(ws);
  const [query, setQuery] = useState('');
  const [change, setChange] = useState<Change | null>(null);
  const [creating, setCreating] = useState(Boolean(startCreating));
  const [directory, setDirectory] = useState('');
  const [label, setLabel] = useState('');
  const [storage, setStorage] = useState<SpaceStorage>('default');
  const [creationError, setCreationError] = useState('');
  const ready = ws.snapshot?.engineState === 'ready';
  const spaces = ready ? ws.snapshot!.spaces : [];
  const accents = new Map(spaces.map((space, index) => [space.id, spaceAccent(index)]));
  const term = query.trim().toLowerCase();
  const visible = spaces.filter(space => !term || [space.label, space.path, space.id].some(value => value.toLowerCase().includes(term)));
  const [awaitingJoin, setAwaitingJoin] = useState(joinedSpace);
  const locating = awaitingJoin && awaitingJoin === selectedId && !spaces.some(item => item.id === awaitingJoin);
  const selected = visible.find(item => item.id === selectedId) ?? (locating ? undefined : visible[0]);
  const detailOnly = compact && detail && !!selected;
  function selectSpace(id: string) {
    onSelect(id);
    setDetail(true);
  }
  const fallbackId = spaces.find(item => item.id === selectedId)?.id ?? spaces[0]?.id ?? null;
  useEffect(() => {
    if (!ready || locating) return;
    if (awaitingJoin) setAwaitingJoin(undefined);
    if (selectedId !== fallbackId) {
      setDetail(false);
      onSelect(fallbackId);
    }
  }, [selectedId, fallbackId, onSelect, ready, awaitingJoin, locating]);
  useLayoutEffect(() => {
    const entry = selectedEntry.current;
    if (detailOnly || !entry?.parentElement) return;
    if (returning.current) {
      entry.focus({ preventScroll: true });
      returning.current = false;
    }
    const reveal = () => entry.scrollIntoView({ block: 'nearest' });
    reveal();
    // New invitations and viewport changes may reduce the visible directory.
    const observer = new ResizeObserver(reveal);
    observer.observe(entry.parentElement);
    return () => observer.disconnect();
  }, [selected?.id, query, detailOnly]);
  const knownTotal = spaces.length > 0 && spaces.every(space => space.localBytes != null);
  const sum = knownTotal ? formatBytes(spaces.reduce((bytes, space) => bytes + (space.localBytes ?? 0), 0)) : '';
  const inactive = !ws.connected || !!ws.pending;

  async function addSpace() {
    setCreationError('');
    const result = await ws.add(ws.web ? directory : undefined, storage, label.trim());
    if (!result.ok) { setCreationError(result.error); return; }
    setCreating(false);
    setDirectory('');
    setLabel('');
    setStorage('default');
    setQuery('');
    const { spaceId } = result.snapshot;
    if (selected?.id === spaceId) selectedEntry.current?.scrollIntoView({ block: 'nearest' });
    selectSpace(spaceId);
  }

  let emptyTitle = '尚无同步空间';
  let emptyDetail = ws.web ? '点击左侧加号，在服务节点新建空间。' : '点击左侧加号，选择要同步的本地目录。';
  if (!ws.connected) {
    emptyTitle = '等待连接桌面服务';
    emptyDetail = '请在 SyncCat 桌面端查看本机空间。';
  } else if (ws.readError || ws.snapshot?.engineState === 'unavailable') {
    emptyTitle = '无法读取同步空间';
    emptyDetail = ws.problem || '请恢复后台连接后刷新。';
  } else if (!ready) {
    emptyTitle = '等待读取同步空间';
    emptyDetail = '';
  } else if (locating) {
    emptyTitle = '已加入，正在读取空间';
    emptyDetail = '等待同步引擎更新列表，也可以刷新或选择其他空间。';
  } else if (spaces.length && !visible.length) {
    emptyTitle = '没有匹配的空间';
    emptyDetail = '可按空间名称、路径或 Folder ID 搜索。';
  }

  return <div ref={view} className="spaces-view" data-compact={compact} data-detail={detailOnly}>
    <aside className="sp-master" aria-label="空间目录">
      <div className="sp-master-top">
        <div className="sp-head"><div className="sp-title"><h2>同步文件夹</h2><Tip text="按名称、路径或 Folder ID 搜索。扫描全部会扫描所有未暂停的空间，不受搜索条件限制。" /></div><div className="sp-tools">
          <button type="button" className="text-btn" title="扫描全部未暂停的空间" aria-label="扫描全部空间" disabled={scanDisabled} onClick={() => void scanAll()}>扫描全部</button>
          <button className="btn sp-square" title="刷新空间列表" aria-label="刷新空间列表" disabled={inactive} onClick={() => void ws.refresh()}><Icon name="refresh" /></button>
          <button className="btn primary sp-square" title="新建同步空间" aria-label="新建同步空间" disabled={inactive || !ready} onClick={() => setCreating(true)}><Icon name="plus" /></button>
        </div></div>
        <label className="sp-search"><Icon name="search" /><input type="search" aria-label="搜索空间名称或路径" placeholder="搜索空间名称或路径…" value={query}
          onChange={e => { setQuery(e.currentTarget.value); setDetail(false); }} /></label>
        <div className="sp-access">
          <button type="button" className="btn" disabled={inactive || !ready} onClick={onJoinLink}>通过链接加入</button>
          <SpaceInvitations ws={ws} compact={compact} focusOnOpen={focusInvitations} onAccepted={id => { setQuery(''); selectSpace(id); }} />
        </div>
      </div>
      <div className="sp-list">
        {scanFailures.length > 0 && <div className="sp-inline-issue" role="status">扫描请求未提交
          {scanFailures.map(item => <button type="button" className="text-btn" key={item.id} onClick={() => { setQuery(''); selectSpace(item.id); }}>{item.label || item.id}</button>)}
        </div>}
        {visible.map(item => {
          const meter = spaceMeter(item, ws.snapshot);
          const status = !meter ? spaceStatus(item) : meter.done
            ? { label: '已追平', tone: 'good' as const }
            : { label: (item.state === 'scanning' ? '扫描中 ' : '对端 ') + Math.floor(meter.value) + '%', tone: 'active' as const };
          return <Fragment key={item.id}><button type="button" className="sp-entry" ref={selected?.id === item.id ? selectedEntry : undefined} aria-current={selected?.id === item.id ? 'true' : undefined} onClick={() => selectSpace(item.id)}>
            <span className="sp-entry-head"><span className="sp-name"><span style={{ color: accents.get(item.id) }}><Icon name="folderOpen" /></span><strong>{item.label || item.id}</strong></span><Badge status={status} /></span>
            <span className="sp-meta"><span className="mono" title={item.path}>{item.path}</span>{indexedSize(item) && <small>{indexedSize(item)}</small>}</span>
            {meter && <span className="sp-track" title={meter.label + ' · ' + Math.floor(meter.value) + '%'}>
              <span style={{ width: meter.value + '%', background: meter.done ? 'var(--green)' : 'var(--brand)' }} />
            </span>}
          </button>
          <FocusControl ws={ws} space={item.id} paused={item.paused} />
          </Fragment>;
        })}
        {compact && locating && <div role="status" className="sp-list-empty">{emptyTitle}</div>}
        {!visible.length && !locating && <div className="sp-list-empty">{compact ? emptyTitle : ready ? spaces.length ? '未找到匹配项' : '尚未添加文件夹' : '暂无可显示的目录'}
          {compact && ready && !!term && <button className="text-btn" onClick={() => setQuery('')}>清除搜索</button>}</div>}
      </div>
      <footer className="sp-count mono"><span>{ready ? term ? visible.length + ' / ' + spaces.length + ' 个空间' : spaces.length + ' 个空间' : '空间数待获取'}</span><span>{sum}</span></footer>
    </aside>
    {(!compact || detailOnly) && (selected ? <Details showConflict={showConflict} key={selected.id} space={selected} ws={ws} change={setChange} openBrowser={openBrowser} openActivity={openActivity} openDevice={openDevice} openQueue={openQueue}
      back={compact ? () => { returning.current = true; setDetail(false); } : undefined} /> :
      <section className="sp-empty"><Blank title={emptyTitle} detail={emptyDetail} />{ready && !!term && <button className="text-btn" onClick={() => setQuery('')}>清除搜索</button>}</section>)}
    {creating && <Modal title="新建同步空间" size="medium" busy={Boolean(ws.pending)} onCancel={() => setCreating(false)}
      onSubmit={event => {
        event.preventDefault();
        if (ready && !inactive && (!ws.web || directory)) void addSpace();
      }} actions={<>
        <button type="button" className="btn" disabled={Boolean(ws.pending)} onClick={() => setCreating(false)}>取消</button>
        <button type="submit" className="btn primary" disabled={!ready || inactive || ws.web && !directory}> {ws.web ? '创建空间' : '选择目录并创建'}</button>
      </>}>
      <label className="app-modal-field">空间名称<input autoFocus={!ws.web} placeholder="留空使用目录名称" maxLength={120}
        value={label} disabled={inactive} onChange={event => setLabel(event.target.value)} /></label>
      {ws.web ? <>
        <SpaceStorageSelect value={storage} onChange={setStorage} snapshot={ws.snapshot} disabled={Boolean(ws.pending)}
          directory={directory} select={setDirectory} />
      </> : <>
        <label className="app-modal-field">本机目录<input placeholder="通过目录选择器指定" disabled /></label>
      </>}
      <label className="app-modal-field">同步模式<select disabled><option>双向同步</option></select></label>
      <small>创建后可在基础设置中重命名或修改同步模式。</small>
      {creationError && <p role="alert" className="app-modal-problem">{creationError}</p>}
    </Modal>}
    {change?.kind === 'scan' ? <ScanSettings space={change.space} ws={ws} dismiss={() => setChange(null)} />
      : change?.kind === 'policy' ? <PolicyDialog web={ws.web} space={change.space} close={() => setChange(null)} />
      : change?.kind === 'errors' || change?.kind === 'changes' ? <NativeList kind={change.kind} ws={ws} space={change.space.id} close={() => setChange(null)} />
      : change?.kind === 'resources' ? <ResourceSettingsDialog space={change.space} web={ws.web} close={() => setChange(null)} />
      : change?.kind === 'ignore' ? <IgnoreSettings space={change.space} web={ws.web} dismiss={() => setChange(null)} />
      : change?.kind === 'versions' ? <RetentionSettings space={change.space} web={ws.web} dismiss={() => setChange(null)} />
      : change && <ChangeDialog change={change} ws={ws} dismiss={() => setChange(null)} />}
  </div>;
}
