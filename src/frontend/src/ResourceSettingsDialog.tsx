import { useCallback, useState } from 'react';
import type { FormEvent } from 'react';
import { Modal } from './Modal';
import { desktop, type ResourceSettings, type ResourceValues } from './runtime';
import { api } from './web/requests';
import { consoleURL, errorMessage, ResultNotice, useAdministratorVerification, useResourceQuery } from './web/consoleState';
import type { Space } from './model';

const profiles = {
  节能: { fsWatcherDelayS: 20, fsWatcherTimeoutS: 60, copiers: 1, hashers: 1, pullerMaxPendingKiB: 16384 },
  均衡: { fsWatcherDelayS: 10, fsWatcherTimeoutS: 0, copiers: 0, hashers: 0, pullerMaxPendingKiB: 0 },
  高性能: { fsWatcherDelayS: 5, fsWatcherTimeoutS: 0, copiers: 8, hashers: 4, pullerMaxPendingKiB: 65536 },
};
const same = (a: ResourceValues, b: ResourceValues) => Object.keys(a).length === Object.keys(b).length &&
  Object.keys(a).every(key => a[key] === b[key]);
const profileOf = (values: ResourceValues) => Object.entries(profiles).find(([, preset]) => same(preset, values))?.[0] ?? '自定义';

export function ResourceSettingsDialog({ web, space, close }: { web: boolean; space?: Space; close: () => void }) {
  const id = space?.id;
  const url = consoleURL('resources', { space: id });
  const read = useCallback((signal: AbortSignal) => web ? api<ResourceSettings>(url, undefined, signal) : desktop.resources(id), [web, url, id]);
  const { value, error } = useResourceQuery(read);
  const [draft, setDraft] = useState<ResourceValues>();
  const [custom, setCustom] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState('');
  const verify = useAdministratorVerification();
  const next = draft ?? value?.current;
  const profile = custom || !next ? '自定义' : profileOf(next);
  const writable = value && !value.readOnly;
  const changed = !!(writable && next && !same(value.current, next));
  const restoring = !!(next && value?.undo && same(value.undo, next));
  const invalid = space && next && !restoring && (next.fsWatcherTimeoutS > 0 && next.fsWatcherTimeoutS < next.fsWatcherDelayS
    ? '最长等待不能小于合并延迟。' : next.pullerMaxPendingKiB > 0 && next.pullerMaxPendingKiB < 16384
      ? '待处理额度请填 0 或至少 16384 KiB。' : '');
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || !value || !next || !changed || invalid) return;
    const password = new FormData(event.currentTarget).get('password');
    setBusy(true);
    setProblem('');
    try {
      if (web && !await verify(password)) return;
      const update = { previous: value.current, next };
      if (web) await api(url, update);
      else await desktop.resources(id, update);
      close();
    } catch (reason) { setProblem(errorMessage(reason)); }
    finally { setBusy(false); }
  }
  function field(key: string, title: string, max: number, min = 0, step: number | 'any' = 1) {
    if (!next) return null;
    return <label className="app-modal-field">{title}
      <input type="number" required min={restoring ? undefined : min} max={restoring ? undefined : max} step={step}
        value={Number.isFinite(next[key]) ? next[key] : ''} disabled={!writable || busy || !!space && profile !== '自定义'}
        onChange={event => setDraft({ ...next, [key]: event.target.valueAsNumber })} />
    </label>;
  }
  return <Modal title={space ? '空间资源策略' : '本机空间并发'} size="medium" busy={busy} onCancel={close} onSubmit={submit}
    actions={<>
      {value?.undo && writable && <button type="button" className="btn" disabled={busy} title="载入本次服务运行期间的上一次设置，保存后生效"
        onClick={() => { setDraft(value.undo); setCustom(false); }}>恢复上次设置</button>}
      <button type="button" className="btn" disabled={busy} onClick={close}>取消</button>
      <button type="submit" className="btn primary" disabled={busy || !changed || !!invalid}>保存</button>
    </>}>
    <ResultNotice pending={!value && !error} error={error} />
    {next && value && (space ? <>
      <label className="app-modal-field">{space.label || space.id} · 仅本机生效
        <select value={profile} disabled={!writable || busy} onChange={event => {
          const name = event.target.value;
          setCustom(name === '自定义');
          if (name !== '自定义') setDraft(profiles[name as keyof typeof profiles]);
        }}>{[...Object.keys(profiles), '自定义'].map(name => <option key={name}>{name}</option>)}</select>
      </label>
      <small>{profile === '节能' ? '合并密集变化，降低并发，文件送达可能更晚。' : profile === '高性能'
        ? '提高复制并发，可能增加 CPU 和磁盘负载。' : profile === '均衡' ? '沿用引擎默认并发，合并 10 秒内的变化。' : '手动调整此空间的监听和并发。'}
        {space.fsWatcherEnabled === false && ' 监听已关闭，延迟设置将在启用监听后生效。'}</small>
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(145px, 1fr))', gap: 10 }}>
        {field('fsWatcherDelayS', '合并延迟（秒）', 3600, 1, 'any')}
        {field('fsWatcherTimeoutS', '最长等待（秒）', 86400, 0, 'any')}
        {field('pullerMaxPendingKiB', '待处理额度（KiB）', 1048576)}
        {field('copiers', '复制并发', 32)}
        {field('hashers', '哈希并发', 32)}
      </div>
      <small>除合并延迟外，0 表示自动。待处理额度只控制拉取中的数据量。保存不会更改定期扫描。</small>
    </> : <>
      {field('maxFolderConcurrency', '同时处理的空间数', 64)}
      <small>0 表示由引擎决定。设为 1 可减少多个空间同时争用磁盘，但其他空间可能需要等待。此设置影响本机所有空间。</small>
    </>)}
    {value?.readOnly && <small>当前为只读模式，修改设置需要开放此空间的网页写入。</small>}
    {writable && web && <label className="app-modal-field">管理员密码<input name="password" type="password" required autoComplete="current-password" disabled={busy} /></label>}
    {(invalid || problem) && <p className="app-modal-problem" role="alert">{invalid || problem}</p>}
  </Modal>;
}
