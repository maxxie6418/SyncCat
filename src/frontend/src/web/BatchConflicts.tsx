import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { Modal } from '../Modal';
import { Badge } from '../ui';
import { formatBytes, type Status } from '../model';
import type { Version } from './archive';
import { errorMessage, useAdministratorVerification } from './consoleState';
import { commitReview, exportConflicts, readReview, revisions, type Conflict, type Review } from './RecoveryAccess';

type Decision = 'export' | 'original' | 'conflict';
type Row = Conflict & { review?: Review; status: 'waiting' | 'ready' | 'failed' | 'skipped' | 'done' | 'running'; detail?: string };
const states: Record<Row['status'], Status> = {
  waiting: { tone: 'neutral', label: '未执行' }, ready: { tone: 'good', label: '已核对' },
  running: { tone: 'active', label: '处理中' }, done: { tone: 'good', label: '成功' },
  failed: { tone: 'error', label: '失败' }, skipped: { tone: 'neutral', label: '跳过' },
};
export const maxPairs = 50;

type Props = {
  web: boolean; space: string; writable: boolean; items: Conflict[];
  close: (archives?: Version[]) => void;
};

function pathKey(path: string) {
  return path.normalize('NFC').toLowerCase();
}

function describe(revision: string, size?: number, modified?: number) {
  return [size == null ? '' : formatBytes(size), modified == null ? '' : new Date(modified).toLocaleString('zh-CN', { hour12: false }),
    revision.slice(0, 10)].filter(Boolean).join(' · ');
}

function safe(path: string) {
  return !/[\\:]/.test(path) && path.split('/').every(part => part && part !== '.' && part !== '..');
}

function validate(selected: Conflict[]) {
  const originals = new Set(selected.map(item => pathKey(item.original)));
  const distinct = new Set<string>();
  for (const { path, original } of selected) {
    if (!safe(path) || !safe(original)) return '存在无效路径，请重新选择。';
    if (distinct.has(pathKey(path)) || originals.has(pathKey(path))) return '所选路径重复或重叠，请重新选择。';
    distinct.add(pathKey(path));
  }
  return '';
}

export function BatchConflicts({ web, space, writable, items, close }: Props) {
  const [rows, setRows] = useState<Row[]>(() => [...items].sort((a, b) =>
    a.original.localeCompare(b.original) || a.path.localeCompare(b.path)).map(item => ({ ...item, status: 'waiting' })));
  const [phase, setPhase] = useState<'preview' | 'ready' | 'running' | 'report'>('preview');
  const [decision, setDecision] = useState<Decision>('export');
  const [round, setRound] = useState(0);
  const [problem, setProblem] = useState('');
  const [stopping, setStopping] = useState(false);
  const stop = useRef(false);
  const changed = useRef(false);
  const archived = useRef<Version[]>([]);
  const verify = useAdministratorVerification();
  const busy = phase === 'running';
  const writing = decision !== 'export';
  const ready = rows.filter((row): row is Row & { review: Review } => row.status === 'ready' && !!row.review);
  const repeated = new Set(ready.map(row => pathKey(row.original))).size < ready.length;
  const invalid = decision === 'conflict' && repeated ? '同一原件选了多个副本。请为每个原件只选一份要保留的副本。'
    : decision !== 'conflict' && ready.some(row => row.review.target === 'missing') ? '部分原件已不存在，请重新选择或保留冲突副本。' : '';
  function patch(path: string, change: Partial<Row>) {
    setRows(current => current.map(row => row.path === path ? { ...row, ...change } : row));
  }

  // A new attempt always obtains fresh evidence. Successful items are final.
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    async function prepare() {
      for (const row of rows) {
        if (row.status === 'done') continue;
        try {
          const review = await readReview(web, space, { path: row.path }, signal);
          if (signal.aborted) return;
          if (!review?.source || !review.target) throw new Error('无法核对双方版本。');
          patch(row.path, { status: 'ready', review, detail: undefined });
        } catch (error) {
          if (signal.aborted) return;
          patch(row.path, { status: 'failed', detail: errorMessage(error) });
        }
      }
      if (!signal.aborted) setPhase('ready');
    }
    const error = validate(items);
    if (error) { setProblem(error); setPhase('ready'); }
    else void prepare();
    return () => controller.abort();
  }, [round, web, space]);
  useLayoutEffect(() => () => { stop.current = true; }, []);

  function retry() {
    setRows(current => current.map(row => row.status === 'done' ? row : { ...row, review: undefined, status: 'waiting', detail: undefined }));
    setPhase('preview');
    setProblem('');
    setRound(n => n + 1);
  }
  function finish() { close(changed.current ? archived.current : undefined); }
  async function run(form: HTMLFormElement) {
    if (phase !== 'ready' || !ready.length || invalid || (writing && !writable)) return;
    stop.current = false;
    setPhase('running');
    setProblem('');
    try {
      if (!writing) {
        const saved = await exportConflicts(web, space, ready.map(row => ({ path: row.path, review: revisions(row.review) })));
        for (const { path } of ready) patch(path, saved
          ? { status: 'done', detail: web ? '已提交浏览器下载' : '已保存 ZIP' }
          : { status: 'skipped', detail: '已取消保存' });
      } else {
        if (web) {
          const password = new FormData(form).get('password');
          form.reset();
          if (!await verify(password)) return;
        }
        for (const { path, review } of ready) {
          if (stop.current) break;
          patch(path, { status: 'running' });
          try {
            const current = await readReview(web, space, { path });
            if (stop.current) { patch(path, { status: 'waiting' }); break; }
            if (review.source !== current.source || review.target !== current.target) {
              throw new Error('预览后文件已改变。请重新核对后再处理。');
            }
            // The Go service checks these same two revisions at commit time.
            changed.current = true;
            const result = await commitReview(web, space, { path, keep: decision }, review);
            const archives = result.archives ?? [];
            archived.current.push(...archives.map((entry, i) => ({ ...entry, conflictSource: i === 0 ? '冲突副本' : '原文件' })));
            patch(path, { status: 'done', detail: '已归档 ' + archives.length + ' 份' });
          } catch (reason) {
            patch(path, { status: 'failed', detail: errorMessage(reason) });
          }
        }
        setRows(current => current.map(row => row.status === 'ready' ? { ...row, status: 'waiting' } : row));
      }
      setPhase('report');
    } catch (error) {
      setProblem(errorMessage(error));
      if (writing) setPhase('ready');
      else {
        for (const { path } of ready) patch(path, { status: 'failed' });
        setPhase('report');
      }
    } finally {
      setStopping(false);
    }
  }

  const completed = rows.filter(row => row.status === 'done').length;
  const failed = rows.filter(row => row.status === 'failed').length;
  return <Modal title={phase === 'report' ? '批量操作结果' : '批量冲突预览'} busy={busy} size="medium" className="batch-dialog"
    onCancel={finish} onSubmit={event => { event.preventDefault(); void run(event.currentTarget); }}
    actions={<>
      {busy && writing && <button type="button" className="btn" disabled={stopping} onClick={() => {
        stop.current = true; setStopping(true);
      }}>{stopping ? '正在停止…' : '停止后续操作'}</button>}
      {!busy && <button type="button" className="btn" onClick={finish}>{phase === 'report' ? '完成' : '关闭'}</button>}
      {phase === 'report' && completed !== rows.length && <button type="button" className="btn" onClick={retry}>重新预览未完成项</button>}
      {phase === 'ready' && <button className="btn primary" disabled={!ready.length || !!invalid}>
        {writing ? '确认处理' : '导出 ZIP'}（{ready.length} 项）</button>}
    </>}>
    <div className="console-row">
      <strong>空间 {space} · {rows.length} 项</strong>
      {phase === 'ready' ? <select className="setting-select" value={decision} aria-label="批量操作"
        onChange={event => { setDecision(event.target.value as Decision); setProblem(''); }}>
        <option value="export">打包导出两份</option>
        {writable && <><option value="original">保留当前文件</option><option value="conflict">保留冲突副本</option></>}
      </select> : <span role="status">{phase === 'preview' ? '正在核对…' : '成功 ' + completed + ' · 失败 ' + failed}</span>}
    </div>
    {phase === 'ready' && <small>{writing
      ? '仅处理已核对的项目。先归档被替换或移除的内容，结果将按空间规则同步。'
      : '按原路径打包，重复的原件仅保存一次。总大小上限 1 GiB，导出后仍保留冲突。'}</small>}
    {phase === 'ready' && writing && web && <label className="app-modal-field">管理员密码
      <input name="password" type="password" required autoComplete="current-password" /></label>}
    {phase === 'ready' && invalid && <p className="app-modal-problem" role="alert">{invalid}</p>}
    {problem && <p className="app-modal-problem" role="alert">{problem}</p>}
    <div className="batch-items">{rows.map(row => <div className="batch-item" key={row.path}>
      <div><strong>{row.original}</strong>
        {row.review && <small>{row.review.target === 'missing' ? '原件不存在'
          : '当前 · ' + describe(row.review.target, row.review.targetSize, row.review.targetModified)}</small>}
        <small>{row.path}</small>
        {row.review && <small>副本 · {describe(row.review.source, row.review.sourceSize, row.review.sourceModified)}</small>}
        {row.detail && <small>{row.detail}</small>}</div>
      <Badge status={states[row.status]} />
    </div>)}</div>
  </Modal>;
}
