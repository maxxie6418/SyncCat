import { useState } from 'react';
import type { FormEvent } from 'react';
import { Modal } from '../Modal';
import { Badge, Blank, Card } from '../ui';
import type { Workspace } from '../useWorkspace';
import { api } from './requests';
import { consoleURL, errorMessage, ResultNotice, useConsoleQuery, VerifyDialog, verifyAdministrator } from './consoleState';

type Task = { id: string; name: string; space: string; backend: 'local' | 's3' | 'webdav'; target: string; credential: string;
  everyHours: number; keep: number; enabled: boolean; lastRun?: number; lastStatus?: 'success' | 'failed'; lastRestored?: string };
type Snapshot = { id: string; time: string };
type BackupState = { tasks: Task[]; running: string; restic: boolean; webdav: boolean };
const backendLabels = { local: '独立磁盘', s3: 'S3 兼容存储', webdav: 'WebDAV' };

function TaskEditor({ ws, task, webdav, close, saved }: { ws: Workspace; task?: Task; webdav: boolean; close: () => void; saved: () => void }) {
  const spaces = ws.snapshot?.spaces ?? [];
  const [backend, setBackend] = useState<Task['backend']>(task?.backend ?? 'local');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const values = new FormData(event.currentTarget);
    setError('');
    setBusy(true);
    try {
      await verifyAdministrator(values.get('password'));
      await api<Task>(consoleURL('backups'), {
        id: task?.id ?? '', name: values.get('name'), space: values.get('space'), backend,
        target: values.get('target'), credential: values.get('credential'), everyHours: Number(values.get('everyHours')),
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
    <button type="submit" className="btn primary" disabled={busy || !spaces.length}>保存计划</button>
  </>}>
    <div className="console-form-grid">
      <label className="app-modal-field">任务名称<input name="name" required autoFocus defaultValue={task?.name} /></label>
      <label className="app-modal-field">来源空间<select name="space" defaultValue={task?.space} required>
        {spaces.map(space => <option key={space.id} value={space.id}>{space.label || space.id}</option>)}
      </select></label>
      <label className="app-modal-field">备份目标<select value={backend} onChange={event => setBackend(event.target.value as Task['backend'])}>
        {Object.entries(backendLabels).map(([key, label]) => <option key={key} value={key} disabled={key === 'webdav' && !webdav}>{label}</option>)}
      </select></label>
      <label className="app-modal-field">{backend === 'local' ? '仓库目录名' : '仓库 HTTPS 地址'}<input name="target" required defaultValue={task?.target} /></label>
      <label className="app-modal-field">部署凭据名<input name="credential" required defaultValue={task?.credential} autoComplete="off" /></label>
      <label className="app-modal-field">每隔多少小时<input name="everyHours" type="number" required min="1" max="720" defaultValue={task?.everyHours ?? 24} /></label>
      <label className="app-modal-field">保留快照数量<input name="keep" type="number" required min="1" max="365" defaultValue={task?.keep ?? 10} /></label>
      <label className="app-modal-field">管理员密码<input name="password" type="password" required autoComplete="current-password" /></label>
    </div>
    <label><input name="enabled" type="checkbox" defaultChecked={task?.enabled ?? true} /> 启用定时备份</label>
    <ResultNotice error={error} />
  </Modal>;
}

function TaskDetails({ task, busy, run }: { task: Task; busy: boolean; run: (action: string, snapshot?: string) => void }) {
  const snapshots = useConsoleQuery<Snapshot[]>(consoleURL('backups/snapshots', { id: task.id }), busy ? undefined : 15000);
  return <Card title={`${task.name} · 快照`} action={<button className="btn" onClick={snapshots.refresh}>刷新</button>}>
    <ResultNotice error={snapshots.error} pending={!snapshots.value} />
    {snapshots.value && !snapshots.value.length && <Blank title="仓库暂无快照" />}
    <ul className="console-list">{snapshots.value?.map(snapshot => <li key={snapshot.id} className="console-row">
      <strong className="mono">{snapshot.id.slice(0, 12)}</strong><time>{new Date(snapshot.time).toLocaleString('zh-CN')}</time>
      <button className="btn" disabled={busy} onClick={() => run('restore', snapshot.id)}>恢复到隔离目录</button>
    </li>)}</ul>
    {task.lastRestored && <p className="muted">最近恢复目录 <code>{task.lastRestored}</code></p>}
  </Card>;
}

const actionTitles: Record<string, string> = { run: '立即备份', check: '验证仓库', restore: '恢复快照' };

export function BackupPage({ ws }: { ws: Workspace }) {
  const { value, error, refresh } = useConsoleQuery<BackupState>(consoleURL('backups'), 3000);
  const [editing, setEditing] = useState<Task | 'new'>();
  const [selected, setSelected] = useState('');
  const [action, setAction] = useState<{ id: string; kind: string; snapshot?: string }>();
  const canCreate = value?.restic && !!ws.snapshot?.spaces.length;
  const task = value?.tasks.find(item => item.id === selected);
  return <section className="console-page">
    <header className="page-header"><h1>容灾与备份</h1><button className="btn primary" disabled={!canCreate} onClick={() => setEditing('new')}>新建备份计划</button></header>
    <ResultNotice error={error} pending={!value} />
    <Card title="独立冷备计划">
      {value && !value.restic && <Blank title="此节点未安装 Restic" />}
      {value?.restic && !value.tasks.length && <Blank title="暂无备份计划" detail="为已有同步空间配置独立加密仓库。" />}
      <ul className="console-list">{value?.tasks.map(item => <li className="console-backup-task" key={item.id}>
        <div className="console-row"><strong>{item.name}</strong><Badge status={value.running === item.id ? { tone: 'warning', label: '运行中' }
          : item.lastStatus === 'failed' ? { tone: 'error', label: '上次失败' } : { tone: item.enabled ? 'good' : 'neutral', label: item.enabled ? '已启用' : '已暂停' }} /></div>
        <small>{backendLabels[item.backend]} · {ws.snapshot?.spaces.find(space => space.id === item.space)?.label ?? item.space}
          {item.lastStatus && item.lastRun ? ` · 上次备份 ${new Date(item.lastRun).toLocaleString('zh-CN')}` : ''}</small>
        <div className="console-actions">
          <button className="btn" onClick={() => setEditing(item)} disabled={value.running === item.id}>编辑</button>
          <button className="btn" onClick={() => setSelected(item.id)}>查看快照</button>
          <button className="btn" disabled={!!value.running} onClick={() => setAction({ id: item.id, kind: 'check' })}>验证仓库</button>
          <button className="btn primary" disabled={!!value.running} onClick={() => setAction({ id: item.id, kind: 'run' })}>立即备份</button>
        </div>
      </li>)}</ul>
    </Card>
    {task && <TaskDetails key={task.id} task={task} busy={!!value?.running} run={(kind, snapshot) => setAction({ id: task.id, kind, snapshot })} />}
    {editing && <TaskEditor ws={ws} task={editing === 'new' ? undefined : editing} webdav={!!value?.webdav} close={() => setEditing(undefined)} saved={refresh} />}
    {action && <VerifyDialog title={actionTitles[action.kind]} close={() => setAction(undefined)} run={async () => {
      await api(consoleURL('backups/action'), { id: action.id, action: action.kind, snapshot: action.snapshot }); refresh();
    }}>{action.kind === 'restore' && <p>快照会写入独立备份卷的隔离目录，并校验恢复内容。</p>}</VerifyDialog>}
  </section>;
}

export function ExtensionsPage({ ws, navigate }: { ws: Workspace; navigate: (page: 'backup' | 'activity' | 'diagnostics') => void }) {
  const backups = useConsoleQuery<BackupState>(consoleURL('backups'));
  const [search, setSearch] = useState('');
  const [category, setCategory] = useState('');
  const [status, setStatus] = useState('');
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
    <div className="console-actions">
      <input className="setting-select" type="search" aria-label="搜索功能拓展" placeholder="搜索拓展" value={search} onChange={event => setSearch(event.target.value)} />
      <select className="setting-select" aria-label="拓展分类" value={category} onChange={event => setCategory(event.target.value)}>
        <option value="">全部分类</option>{Object.entries(categories).map(([id, label]) => <option key={id} value={id}>{label}</option>)}
      </select>
      <select className="setting-select" aria-label="拓展状态" value={status} onChange={event => setStatus(event.target.value)}>
        <option value="">全部状态</option>{Object.entries(statuses).map(([id, label]) => <option key={id} value={id}>{label}</option>)}
      </select>
    </div>
    {!visible.length && <Blank title="没有符合筛选条件的拓展" />}
    <div className="console-two-columns">{visible.map(item => <Card key={item.title} title={item.title} action={
      <Badge status={{ tone: item.state === 'available' ? 'good' : 'neutral', label: statuses[item.state] }} />
    }><p className="muted">{item.detail}</p><div className="console-actions"><button className="btn" onClick={() => navigate(item.id)}>查看管理</button></div></Card>)}</div>
  </section>;
}
