import { useLayoutEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { formatBytes } from '../model';
import { Modal } from '../Modal';
import { Badge, Blank, Card, Tabs, Tip } from '../ui';
import type { Workspace } from '../useWorkspace';
import { api, downloadFile } from './requests';
import { consoleURL, errorMessage, ResultNotice, useAdministratorVerification, useConsoleQuery, VerifyDialog } from './consoleState';

type Outcome = { at: number; status: 'success' | 'failed' };
type Task = { id: string; name: string; space: string; backend: 'local' | 's3' | 'webdav'; target: string; credential: string;
  everyHours: number; keep: number; enabled: boolean; lastRun?: number; lastAttempt?: number; lastStatus?: Outcome['status']; lastRestored?: string;
  lastSuccess?: number; lastCheck?: Outcome; lastRestore?: Outcome };
type Snapshot = { id: string; time: string; summary?: { total_bytes_processed?: number } };
type Verification = Outcome & { id: string };
type BackupState = { verified?: Record<string, Verification>; tasks: Task[]; running: string; restic: boolean; webdav: boolean; saveFailed?: boolean };
type Action = { task: Task; kind: 'run' | 'check' | 'restore' | 'verify-snapshot'; snapshot?: Snapshot };
function samePlan(a: Task, b?: Task) {
  return !!b && a.id === b.id && a.space === b.space && a.name === b.name && a.backend === b.backend
    && a.target === b.target && a.credential === b.credential && a.everyHours === b.everyHours
    && a.keep === b.keep && a.enabled === b.enabled;
}

const backendLabels = { local: '独立磁盘', s3: 'S3 兼容存储', webdav: 'WebDAV' };
const timeLabel = (at: number) => new Date(at).toLocaleString('zh-CN');
const resultLabel = (result: Outcome) => `${result.status === 'success' ? '成功' : '失败'} · ${timeLabel(result.at)}`;

function available(state: BackupState, task: Task) {
  return state.restic && (task.backend !== 'webdav' || state.webdav);
}

function usePlanCheck() {
  const alive = useRef(true);
  useLayoutEffect(() => {
    alive.current = true;
    return () => { alive.current = false; };
  }, []);
  return async (task: Task, kind: Action['kind'] | 'edit') => {
    const editing = kind === 'edit';
    const latest = await api<BackupState>(consoleURL('backups'));
    if (!alive.current) return false;
    const current = latest.tasks.find(item => item.id === task.id);
    if (!current || !samePlan(task, current)) throw new Error('备份计划已变化，请关闭后重新核对。');
    if (!editing && !available(latest, current)) throw new Error('当前节点缺少备份工具。');
    if (kind === 'run' && (current.lastRun !== task.lastRun || current.lastAttempt !== task.lastAttempt ||
      current.lastSuccess !== task.lastSuccess || current.lastStatus !== task.lastStatus)) {
      throw new Error('已有新的备份记录，请关闭后核对结果。');
    }
    if (latest.running && (!editing || latest.running === task.id)) throw new Error('备份任务运行中，请稍后重试。');
    return true;
  };
}

function TaskEditor({ ws, task, webdav, close, saved, scope }: { ws: Workspace; scope?: string; task?: Task; webdav: boolean; close: () => void; saved: () => void }) {
  const verifyAdministrator = useAdministratorVerification();
  const checkPlan = usePlanCheck();
  const spaces = (ws.snapshot?.spaces ?? []).filter(space => !scope || space.id === scope);
  const [backend, setBackend] = useState<Task['backend']>(task?.backend ?? 'local');
  const [busy, setBusy] = useState(false);
  const [probe, setProbe] = useState('');
  const change = useRef(0);
  function invalidateProbe() { change.current++; setProbe(''); setError(''); }
  const [error, setError] = useState('');
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const values = new FormData(event.currentTarget);
    const testing = (event.nativeEvent as SubmitEvent).submitter?.getAttribute('value') === 'preflight';
    const revision = change.current;
    setProbe('');
    setError('');
    setBusy(true);
    try {
      if (!await verifyAdministrator(values.get('password'))) return;
      if (change.current !== revision) return;
      if (testing) {
        const result = await api<{ status: string }>(consoleURL('backups/preflight'), {
          backend, target: values.get('target'), credential: values.get('credential'),
        });
        if (revision === change.current) setProbe(result.status === 'readable' ? '仓库配置可读取，未测试写入。'
          : '目标尚未初始化，未测试写入。');
        return;
      }
      if (task && !await checkPlan(task, 'edit')) return;
      if (revision !== change.current) return;
      await api<Task>(consoleURL('backups'), {
        id: task?.id ?? '', name: values.get('name'), space: task?.space ?? values.get('space'), backend: task?.backend ?? backend,
        target: task?.target ?? values.get('target'), credential: task?.credential ?? values.get('credential'), everyHours: Number(values.get('everyHours')),
        keep: Number(values.get('keep')), enabled: values.has('enabled'),
      });
      saved();
      close();
    } catch (reason) {
      setError(errorMessage(reason));
    } finally { setBusy(false); }
  }
  return <Modal title={task ? '编辑备份计划' : '新建备份计划'} busy={busy} size="medium" onCancel={close} onSubmit={event => void submit(event)} actions={<>
    <button type="button" className="btn" onClick={close} disabled={busy}>取消</button>
    <button type="submit" className="btn primary" disabled={busy || (!task && !spaces.length)}>保存计划</button>
    <button className="btn" type="submit" value="preflight" formNoValidate disabled={busy}>预检备份目标</button>
  </>}>
    {task && <p className="muted">如需更换来源空间、备份目标或部署凭据名，请新建计划。旧计划仍可用于恢复快照。</p>}
    <div className="console-form-grid" onChange={invalidateProbe}>
      <label className="app-modal-field">任务名称<input name="name" required autoFocus defaultValue={task?.name} /></label>
      <label className="app-modal-field">来源空间<select name="space" defaultValue={task?.space} required disabled={!!task}>
        {task && !spaces.some(space => space.id === task.space) && <option value={task.space}>{task.space}</option>}
        {spaces.map(space => <option key={space.id} value={space.id}>{space.label || space.id}</option>)}
      </select></label>
      <label className="app-modal-field">备份目标<select value={backend} disabled={!!task} onChange={event => setBackend(event.target.value as Task['backend'])}>
        {Object.entries(backendLabels).map(([key, label]) => <option key={key} value={key} disabled={key === 'webdav' && !webdav}>{label}</option>)}
      </select></label>
      <label className="app-modal-field">{backend === 'local' ? '仓库目录名' : '仓库 HTTPS 地址'}<input key={backend} name="target" type={backend === 'local' ? 'text' : 'url'} placeholder={backend === 'local' ? '仓库目录名' : 'https://'} required readOnly={!!task} defaultValue={task?.target} /></label>
      <label className="app-modal-field">部署凭据名<input name="credential" required readOnly={!!task} defaultValue={task?.credential} autoComplete="off" /></label>
      <label className="app-modal-field">每隔多少小时<input name="everyHours" type="number" required min="1" max="720" defaultValue={task?.everyHours ?? 24} /></label>
      <label className="app-modal-field">保留快照数量<input name="keep" type="number" required min="1" max="365" defaultValue={task?.keep ?? 10} /></label>
      <label className="app-modal-field">管理员密码<input name="password" type="password" required autoComplete="current-password" /></label>
    </div>
    {probe && <small role="status">{probe}</small>}
    <label><input onChange={invalidateProbe} name="enabled" type="checkbox" defaultChecked={task?.enabled ?? true} /> 启用定时备份</label>
    <ResultNotice error={error} />
  </Modal>;
}

function SnapshotFileCheck({ task, snapshot, path }: { task: Task; snapshot: Snapshot; path: string }) {
  const [check, setCheck] = useState(false);
  const { value, error, refresh } = useConsoleQuery<{ found: boolean }>(check
    ? consoleURL('backups/file', { id: task.id, space: task.space, snapshot: snapshot.id, path }) : null);
  if (value) return <small role="status">{value.found ? '冷备中有此文件' : '此路径未找到'}</small>;
  return <button type="button" className="btn" title={error || path} disabled={check && !error} onClick={() => check ? refresh() : setCheck(true)}>
    {error ? '查询失败，重试' : check ? '查询中…' : '查询此文件'}
  </button>;
}

function TaskDetails({ task, busy, run, verified, file }: { file?: string; task: Task; busy: boolean; verified?: Verification;
  run: (snapshot: Snapshot, kind: 'restore' | 'verify-snapshot') => void }) {
  const snapshots = useConsoleQuery<Snapshot[]>(consoleURL('backups/snapshots', { id: task.id }), busy ? undefined : 15000);
  const [query, setQuery] = useState('');
  const ordered = [...(snapshots.value ?? [])].sort((a, b) => Date.parse(b.time) - Date.parse(a.time));
  const rows = ordered.filter(item => item.id.toLowerCase().includes(query.toLowerCase().trim()));
  return <Card title={`${task.name} · 快照`} action={<button className="btn" onClick={snapshots.refresh}>刷新</button>}>
    <ResultNotice error={snapshots.error} pending={!snapshots.value} />
    {snapshots.value && <div className="console-actions">
      <input className="setting-select" type="search" aria-label="按快照 ID 筛选" placeholder="搜索快照 ID" value={query} onChange={event => setQuery(event.target.value)} />
      <span className="mono">{rows.length} / {ordered.length} 个快照</span>
    </div>}
    {snapshots.value && !rows.length && <Blank title={ordered.length ? '没有匹配的快照' : '此计划暂无快照'} />}
    <ul className="console-list">{rows.map(snapshot => <li key={snapshot.id} className="console-row">
      <strong className="mono" title={snapshot.id}>{snapshot.id.slice(0, 12)}</strong><time className="mono">{new Date(snapshot.time).toLocaleString('zh-CN')}</time>
      <span className="mono" title="快照包含的文件总量，不代表去重后占用">{snapshot.summary?.total_bytes_processed == null
        ? '大小未知' : formatBytes(snapshot.summary.total_bytes_processed)}</span>
      {file && <SnapshotFileCheck key={file} task={task} snapshot={snapshot} path={file} />}
      <button className="btn" disabled={busy} onClick={() => run(snapshot, 'verify-snapshot')}>校验快照</button>
      <button className="btn" disabled={busy} onClick={() => run(snapshot, 'restore')}>恢复到隔离目录</button>
      {verified?.id === snapshot.id && <small role="status">本次服务最近校验{resultLabel(verified)}</small>}
    </li>)}</ul>
    {task.lastRestored && <p className="muted">上次成功恢复目录 <code>{task.lastRestored}</code></p>}
  </Card>;
}

const actionTitles: Record<string, string> = { run: '立即备份', check: '验证仓库', restore: '恢复快照', 'verify-snapshot': '校验快照' };

function BackupConfirmation({ action, close, refresh }: { action: Action; close: () => void; refresh: () => void }) {
  const checkPlan = usePlanCheck();
  const { task, kind, snapshot } = action;
  return <VerifyDialog title={actionTitles[kind]} close={close} run={async () => {
    if (!await checkPlan(task, kind)) return;
    await api(consoleURL('backups/action'), { id: task.id, action: kind, snapshot: snapshot?.id });
    refresh();
  }}>
    <p className="archive-target">{task.name} · {backendLabels[task.backend]} · {task.space}</p>
    {snapshot && <>
      <p className="mono archive-target">{timeLabel(Date.parse(snapshot.time))} · {snapshot.id}</p>
      {kind === 'restore' ? <p>恢复到独立备份卷并校验内容，原空间文件保持不变。</p>
        : <p>完整读取快照，不写入恢复目录。远程仓库会产生下载流量。仅保留本次服务运行中此计划的最近一次校验结果。</p>}
    </>}
    {kind === 'run' && <p>备份成功后按计划保留 {task.keep} 份快照。</p>}
  </VerifyDialog>;
}

function exportSettings(ws: Workspace, state: BackupState) {
  const snapshot = ws.currentObservation ? ws.snapshot : null;
  const capturedAt = new Date();
  // Explicit allowlist: never copy workspace objects, task names, IDs, paths or credentials.
  const report = {
    capturedAt: capturedAt.toISOString(), nodeObservedAt: snapshot?.observedAt ?? null,
    scope: '当前服务节点 · 脱敏配置摘要，不含身份与恢复凭据',
    application: snapshot?.appVersion ?? null, engine: snapshot?.engineVersion ?? null,
    spaces: snapshot?.engineState === 'ready' ? snapshot.spaces.map(({ type, paused, fsWatcherEnabled, rescanIntervalS }) =>
      ({ type, paused, fsWatcherEnabled, rescanIntervalS })) : null,
    tools: { restic: state.restic, webdav: state.webdav },
    plans: state.tasks.map(({ backend, everyHours, keep, enabled }) => ({ backend, everyHours, keep, enabled })),
  };
  downloadFile(new Blob([JSON.stringify(report, null, 2)], { type: 'application/json' }),
    'SyncCat-settings-' + capturedAt.toISOString().replace(/[:.]/g, '-') + '.json');
}

// Mounted only while the recovery tab is active. Reuse the same verification,
// snapshot and isolated restore flow as the backup management page.
export function SpaceBackups({ space, file }: { space: string; file?: string }) {
  const { value, error, refresh } = useConsoleQuery<BackupState>(consoleURL('backups'));
  const [selected, setSelected] = useState('');
  const [action, setAction] = useState<Action>();
  const plans = (value?.tasks ?? []).filter(task => task.space === space);
  const task = plans.find(item => item.id === selected);
  return <>
    <Card title="此空间的冷备" action={<button type="button" className="btn" onClick={refresh}>刷新</button>}>
      <ResultNotice error={error} pending={!value && !error} />
      {file && <p className="archive-target">Restic 冷备 · {file}。按快照查询当前路径。恢复会提取整个快照到隔离目录。</p>}
      <small>冷备快照按计划保存，恢复到隔离目录。可在「同步空间 → 版本与备份」中管理计划。</small>
      {value && !plans.length && <Blank title="此空间暂无关联的冷备计划" />}
      {plans.map(item => <div key={item.id} className="setting-row">
        <div><strong>{item.name}</strong><small>最近成功 · {item.lastSuccess ? timeLabel(item.lastSuccess) : '暂无记录'}</small></div>
        <button type="button" className="btn" disabled={!value || !available(value, item)} onClick={() => setSelected(item.id)}>查看快照</button>
      </div>)}
    </Card>
    {task && value && available(value, task) && <TaskDetails key={task.id} file={file} task={task} busy={!!value.running} verified={value.verified?.[task.id]}
      run={(snapshot, kind) => setAction({ task, kind, snapshot })} />}
    {action && <BackupConfirmation action={action} close={() => setAction(undefined)} refresh={refresh} />}
  </>;
}

export function SpaceBackupPlans({ ws, space, disabled }: { ws: Workspace; space: string; disabled: boolean }) {
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<Task | 'new'>();
  const { value, error, refresh } = useConsoleQuery<BackupState>(open ? consoleURL('backups') : null);
  const plans = value?.tasks.filter(task => task.space === space);
  return <>
    <button className="btn" disabled={disabled} onClick={() => setOpen(true)}>冷备计划</button>
    {open && !editing && <Modal title="空间冷备计划" size="medium" busy={false} onSubmit={event => event.preventDefault()} onCancel={() => setOpen(false)}
      actions={<button type="button" className="btn primary" disabled={!value?.restic} onClick={() => setEditing('new')}>新建备份计划</button>}>
      <ResultNotice pending={!value} error={error} />
      {value && !value.restic && <p>当前服务节点未安装 Restic。</p>}
      {plans?.length === 0 && <p>此空间暂无冷备计划。</p>}
      {plans?.map(task => <div className="console-actions" key={task.id}>
        <strong>{task.name}</strong><span>{task.enabled ? '每 ' + task.everyHours + ' 小时' : '已暂停'} · 保留 {task.keep} 份</span>
        <button type="button" className="btn" onClick={() => setEditing(task)}>编辑备份计划</button>
      </div>)}
    </Modal>}
    {editing && <TaskEditor scope={space} ws={ws} task={editing === 'new' ? undefined : editing} webdav={!!value?.webdav} close={() => setEditing(undefined)} saved={refresh} />}
  </>;
}

export function BackupPage({ ws }: { ws: Workspace }) {
  const { value, error, refresh } = useConsoleQuery<BackupState>(consoleURL('backups'), 3000);
  const [editing, setEditing] = useState<Task | 'new'>();
  const [selected, setSelected] = useState('');
  const [action, setAction] = useState<Action>();
  const canCreate = value?.restic && !!ws.snapshot?.spaces.length;
  const [managing, setManaging] = useState<string>();
  const [snapshots, setSnapshots] = useState('');
  const task = value?.tasks.find(item => item.id === selected) ?? value?.tasks[0];
  const source = (item: Task) => (ws.snapshot?.spaces.find(space => space.id === item.space)?.label ?? item.space) + ' · ' + backendLabels[item.backend];
  const plans = <div className="management-split backup-split">
    <Card title="备份任务" action={<small className="mono">{value?.tasks.length ?? 0} 项</small>}>
      {!value?.restic && value && <Blank title="此节点未安装 Restic" />}
      {value?.restic && !value.tasks.length && <Blank title="暂无备份计划" detail="为已有同步空间配置独立加密仓库。" />}
      <ul className="console-list">{value?.tasks.map(item => <li key={item.id}>
        <button className="console-list-button" aria-current={item.id === task?.id ? 'true' : undefined}
          onClick={() => { setSelected(item.id); setManaging(undefined); setSnapshots(''); }}>
          <span><strong>{item.name}</strong><small>{source(item)}</small></span>
          <Badge status={value.running === item.id ? { tone: 'active', label: '运行中' }
            : !item.enabled ? { tone: 'neutral', label: '已暂停' }
            : item.lastStatus === 'failed' ? { tone: 'error', label: '上次失败' }
            : { tone: 'good', label: item.lastStatus === 'success' ? '最近成功' : '已启用' }} />
        </button>
      </li>)}</ul>
    </Card>
    {task && value && <div className="backup-detail">
      <Card title={task.name}>
        <small>{source(task)}</small>
        <small className="mono">每 {task.everyHours} 小时 · 保留 {task.keep} 份快照</small>
        {task.lastStatus === 'failed' && <small role="status">请核对来源空间、仓库可用性和剩余容量后重试。</small>}
        {task.lastAttempt && task.lastStatus && <small className={task.lastStatus === 'failed' ? 'app-modal-problem' : undefined}>
          最近备份尝试{resultLabel({ at: task.lastAttempt, status: task.lastStatus })}
        </small>}
        <small>最近备份成功 · {task.lastSuccess ? timeLabel(task.lastSuccess) : '暂无可确认记录'}</small>
        {task.lastCheck && <small>最近验证{resultLabel(task.lastCheck)}</small>}
        {task.lastRestore && <small>最近恢复{resultLabel(task.lastRestore)}</small>}
        <div className="result-tools">
          <button className="btn" aria-expanded={managing === task.id} onClick={() => setManaging(managing === task.id ? undefined : task.id)}>
            {managing === task.id ? '收起维护' : '维护'}
          </button>
          <button className="btn" disabled={!available(value, task)} onClick={() => setSnapshots(task.id)}>查看快照</button>
          <button className="btn primary" disabled={!!value.running || !available(value, task)} onClick={() => setAction({ task, kind: 'run' })}>{task.lastStatus === 'failed' ? '重试备份' : '立即备份'}</button>
        </div>
        {managing === task.id && <div className="console-actions">
          <button className="btn" onClick={() => setEditing(task)} disabled={value.running === task.id}>编辑</button>
          <button className="btn" disabled={!!value.running || !available(value, task)} onClick={() => setAction({ task, kind: 'check' })}>验证仓库</button>
        </div>}
      </Card>
      {snapshots === task.id && available(value, task) && <TaskDetails key={task.id} task={task} busy={!!value?.running} verified={value.verified?.[task.id]} run={(snapshot, kind) => setAction({ task, kind, snapshot })} />}
    </div>}
  </div>;
  return <section className="console-page">
    <header className="page-header"><div className="page-title-wrap"><h1>容灾与备份</h1><Tip text="备份任务在当前服务节点执行。查看快照时才会访问相应仓库。" /></div>
      <div className="page-actions"><button className="btn" disabled={!value} onClick={() => value && exportSettings(ws, value)}>导出脱敏配置</button>
      <button className="btn primary" disabled={!canCreate} onClick={() => setEditing('new')}>新建备份计划</button></div></header>
    <ResultNotice error={error} pending={!value} />
    {value?.saveFailed && <p role="alert" className="app-modal-problem">备份状态写入失败，重启后可能丢失最近记录。请检查服务节点存储。</p>}
    <Tabs label="备份管理分类" items={[
      { id: 'plans', label: '备份任务', content: plans },
      { id: 'config', label: '配置快照', content: <Card title="当前节点配置摘要">
        <div className="console-row">执行节点 · {ws.snapshot?.deviceName || ws.snapshot?.deviceId || '未知'}
          {value && <span className="mono">{value.tasks.filter(item => item.enabled).length} / {value.tasks.length} 个计划启用</span>}
        </div>
        <small>包含版本、空间策略和计划摘要。离线字段为 null，不含凭据与路径。</small>
      </Card> },
    ]} />
    {editing && <TaskEditor ws={ws} task={editing === 'new' ? undefined : editing} webdav={!!value?.webdav} close={() => setEditing(undefined)} saved={refresh} />}
    {action && <BackupConfirmation action={action} close={() => setAction(undefined)} refresh={refresh} />}
  </section>;
}

export function ExtensionsPage({ ws, navigate }: { ws: Workspace; navigate: (page: 'backup' | 'activity' | 'diagnostics') => void }) {
  const backups = useConsoleQuery<BackupState>(consoleURL('backups'));
  const [search, setSearch] = useState('');
  const [category, setCategory] = useState('');
  const [status, setStatus] = useState('');
  const [expanded, setExpanded] = useState(false);
  const categories = { storage: '备份与存储', activity: '日志与诊断' };
  const statuses = { available: '可用', unavailable: '当前不可用', unknown: '状态未知' };
  const entries = [
    { id: 'backup', category: 'storage', title: 'Restic 加密冷备', enabled: backups.value?.restic, detail: '独立快照、定时计划和隔离恢复。' },
    { id: 'backup', category: 'storage', title: 'WebDAV 仓库', enabled: backups.value && Boolean(backups.value.restic && backups.value.webdav), detail: '通过 Rclone 将加密快照保存到 WebDAV。' },
    { id: 'activity', category: 'activity', title: 'SQLite 文件活动', enabled: ws.snapshot ? Boolean(ws.snapshot.activityAvailable) : undefined, detail: '保存节点实际观测到的文件变化和同步应用记录。' },
    { id: 'diagnostics', category: 'activity', title: '网络诊断记录', enabled: ws.snapshot?.observation && !ws.snapshot.observation.disabled, detail: '采集链路、进程及传输证据，提供脱敏 JSONL 导出。' },
  ] as const;
  const term = search.trim().toLowerCase();
  const visible = entries.map(item => ({ ...item, state: item.enabled === undefined ? 'unknown' as const
    : item.enabled ? 'available' as const : 'unavailable' as const })).filter(item =>
    (!term || `${item.title} ${item.detail}`.toLowerCase().includes(term)) && (!category || category === item.category) && (!status || status === item.state));
  return <section className="console-page">
    <header className="page-header"><h1>功能拓展</h1></header>
    <div className="filter-bar">
      <input className="setting-select" type="search" aria-label="搜索功能拓展" placeholder="搜索拓展" value={search} onChange={event => setSearch(event.target.value)} />
      <button className="btn" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
        {expanded ? '收起筛选' : category || status ? '已筛选' : '筛选'}
      </button>
      {(category || status || search) && <button className="text-btn" onClick={() => {
        setStatus(''); setCategory(''); setSearch('');
      }}>清空筛选</button>}
    </div>
    {expanded && <div className="filter-fields">
      <select className="setting-select" aria-label="拓展分类" value={category} onChange={event => setCategory(event.target.value)}>
        <option value="">全部分类</option>{Object.entries(categories).map(([id, label]) => <option key={id} value={id}>{label}</option>)}
      </select>
      <select className="setting-select" aria-label="拓展状态" value={status} onChange={event => setStatus(event.target.value)}>
        <option value="">全部状态</option>{Object.entries(statuses).map(([id, label]) => <option key={id} value={id}>{label}</option>)}
      </select>
    </div>}
    {!visible.length && <Blank title="没有符合筛选条件的拓展" />}
    {Object.entries(categories).map(([id, label]) => {
      const group = visible.filter(item => item.category === id);
      return group.length > 0 && <section key={id} className="extension-group">
        <h2>{label}</h2>
        <div className="console-two-columns">{group.map(item => <Card key={item.title} title={item.title} action={
          <Badge status={{ tone: item.state === 'available' ? 'good' : 'neutral', label: statuses[item.state] }} />
        }>
          <p className="muted">{item.detail}</p>
          <button className="text-btn" onClick={() => navigate(item.id)}>查看管理</button>
        </Card>)}</div>
      </section>;
    })}
  </section>;
}
