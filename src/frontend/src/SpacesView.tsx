import { useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { Modal } from './Modal';
import { displayTime, formatBytes, spaceStatus } from './model';
import type { Space } from './model';
import { Badge, Blank, Card, DisabledAction, Icon, Placeholder, Tip } from './ui';
import type { Workspace } from './useWorkspace';
import { SpaceInvitations, SpaceSharing } from './SpaceSharing';
import { SyncModeSettings } from './SyncModeSettings';
import './spaces.css';

type Props = { ws: Workspace; selectedId: string | null; onSelect: (id: string | null) => void; focusInvitations?: boolean; startCreating?: boolean; openBrowser: (id: string) => void; openActivity: (id: string) => void };
type Change = { kind: 'rename' | 'remove'; space: Space };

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
  const ready = ws.snapshot?.engineState === 'ready';
  const live = ws.snapshot?.spaces.find(item => item.id === change.space.id);
  const changed = ready && (!live || live.path !== change.space.path || live.label !== change.space.label);
  const nameValue = name.trim();
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!ready || changed || submitting || (!removing && !nameValue)) return;
    setError('');
    setSubmitting(true);
    const result = removing
      ? await ws.remove(change.space.id)
      : await ws.rename(change.space.id, nameValue);
    if (result.ok) {
      dismiss();
    } else {
      setError(result.error);
      setSubmitting(false);
    }
  }

  return <Modal title={removing ? '解除同步空间' : '重命名空间'} busy={submitting} onCancel={dismiss} onSubmit={submit} actions={<>
    <button type="button" className="btn" autoFocus={removing} disabled={submitting} onClick={dismiss}>取消</button>
    <button className={removing ? 'btn confirm-danger' : 'btn primary'} type="submit"
      disabled={!ready || changed || !!ws.pending || submitting || (!removing && (!nameValue || nameValue === change.space.label))}>
      {submitting ? '正在提交…' : removing ? '确认解除同步' : '保存名称'}
    </button>
  </>}>
    {removing ? <>
      <div>
        <p className="sp-confirm-name">{change.space.label || change.space.id}</p>
        <p>解除后，本机将停止同步此目录。目录及其中的原始文件会保留在本地。</p>
      </div>
      <div className="sp-confirm-path"><small>本地目录</small><code>{change.space.path}</code></div>
    </> : <>
      <label className="app-modal-field">
        空间名称
        <input autoFocus value={name} onChange={e => setName(e.currentTarget.value)} disabled={submitting} required />
      </label>
      <small>仅更改空间显示名称，本地目录路径保持不变。</small>
    </>}
    {error && <p role="alert" className="app-modal-problem">{error}</p>}
    {changed && <p role="alert" className="app-modal-problem">空间配置已变更，请关闭并重新选择。</p>}
    {!ready && <div className="sp-reconnect"><small>需要读取最新空间配置才能继续。</small>
      <button type="button" className="text-btn" disabled={!!ws.pending} onClick={() => void ws.refresh()}>刷新状态</button></div>}
  </Modal>;
}

function Details({ space, ws, change, openBrowser, openActivity }: { space: Space; ws: Workspace; change: (value: Change) => void; openBrowser: (id: string) => void; openActivity: (id: string) => void }) {
  const disabled = !!ws.pending;
  const status = spaceStatus(space);
  const time = displayTime(ws.snapshot?.observedAt);
  return <section className="sp-detail" aria-label="当前空间">
    <header className="sp-head"><div className="sp-title"><i aria-hidden="true" /><h1 title={space.label || space.id}>{space.label || space.id}</h1><Badge status={status} /></div>
      <div className="sp-tools">
        <button className="btn sp-square" title="扫描此空间" aria-label="扫描此空间" disabled={disabled || space.paused} onClick={() => void ws.scan(space.id)}><Icon name="refresh" /></button>
        <button className="btn sp-square" title={ws.web ? '浏览空间' : '打开目录'} aria-label={ws.web ? '浏览空间' : '打开目录'} disabled={disabled}
          onClick={() => ws.web ? openBrowser(space.id) : void ws.open(space.id)}><Icon name="folder" /></button>
        <button className="btn sp-square" title={space.paused ? '恢复同步' : '暂停同步'} aria-label={space.paused ? '恢复同步' : '暂停同步'} disabled={disabled} onClick={() => void ws.togglePause(space)}><Icon name={space.paused ? 'play' : 'pause'} /></button>
      </div>
    </header>
    <Card title="空间详情">
      <dl className="sp-facts">
        <div><dt>本地路径</dt><dd><button className="sp-copy mono" title={'点击复制：' + space.path} aria-label="复制本地路径" onClick={() => void ws.copyValue(space.path, '空间路径')}>{space.path}</button></dd></div>
        <div><dt>Folder ID</dt><dd><button className="sp-copy mono" title={'点击复制：' + space.id} aria-label="复制 Folder ID" onClick={() => void ws.copyValue(space.id, 'Folder ID')}>{space.id}</button></dd></div>
        <div><dt>本机索引规模</dt><dd className="mono">{indexedSize(space) || '未取得索引数据'}</dd></div>
        <div><dt>最近观测</dt><dd className="mono">{time || '尚无观测'}</dd></div>
      </dl>
      {(space.issue || status.tone === 'error' || space.state === 'unknown' && !space.paused) && <p className="sp-inline-issue" role="status">{space.issue || (status.tone === 'error' ? '引擎报告空间异常，未返回详细原因。' : '尚未取得此空间的引擎状态。')}</p>}
    </Card>
    <SpaceSharing space={space} ws={ws} openActivity={openActivity} />
    <Card title="附属重点关注" action={<DisabledAction>离开前一键核验</DisabledAction>}>
      <Placeholder>重点关注暂未接入</Placeholder>
    </Card>
    <Card title="基础设置">
      <div className="sp-settings">
        <div><div><strong>空间名称</strong><small>{space.label || space.id}</small></div>
          <button className="btn" disabled={disabled} onClick={() => change({ kind: 'rename', space })}>重命名</button></div>
        <SyncModeSettings key={space.id} space={space} ws={ws} />
        <div><div><strong>解除同步</strong><small>移除本机空间配置并保留本地文件。</small></div>
          <button className="btn danger" disabled={disabled} onClick={() => change({ kind: 'remove', space })}>解除同步</button></div>
      </div>
    </Card>
  </section>;
}

export function SpacesView({ ws, selectedId, onSelect, focusInvitations, startCreating, openBrowser, openActivity, onJoinLink }: Props & { onJoinLink: () => void }) {
  const selectedEntry = useRef<HTMLButtonElement>(null);
  const [query, setQuery] = useState('');
  const [change, setChange] = useState<Change | null>(null);
  const [creating, setCreating] = useState(Boolean(startCreating));
  const [directory, setDirectory] = useState('');
  const [creationError, setCreationError] = useState('');
  const ready = ws.snapshot?.engineState === 'ready';
  const spaces = ready ? ws.snapshot!.spaces : [];
  const term = query.trim().toLowerCase();
  const visible = spaces.filter(space => !term || [space.label, space.path, space.id].some(value => value.toLowerCase().includes(term)));
  const selected = visible.find(item => item.id === selectedId) ?? visible[0];
  const fallbackId = spaces.find(item => item.id === selectedId)?.id ?? spaces[0]?.id ?? null;
  useEffect(() => {
    if (ready && selectedId !== fallbackId) onSelect(fallbackId);
  }, [selectedId, fallbackId, onSelect, ready]);
  useEffect(() => {
    selectedEntry.current?.scrollIntoView({ block: 'nearest' });
  }, [selected?.id, query]);
  const knownTotal = spaces.length > 0 && spaces.every(space => space.localBytes != null);
  const sum = knownTotal ? formatBytes(spaces.reduce((bytes, space) => bytes + (space.localBytes ?? 0), 0)) : '';
  const inactive = !ws.connected || !!ws.pending;

  async function addSpace() {
    setCreationError('');
    const result = await ws.add(ws.web ? directory : undefined);
    if (!result.ok) { setCreationError(result.error); return; }
    setCreating(false);
    setDirectory('');
    setQuery('');
    const { spaceId } = result.snapshot;
    if (selected?.id === spaceId) selectedEntry.current?.scrollIntoView({ block: 'nearest' });
    onSelect(spaceId);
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
  } else if (spaces.length && !visible.length) {
    emptyTitle = '没有匹配的空间';
    emptyDetail = '可按空间名称、路径或 Folder ID 搜索。';
  }

  return <div className="spaces-view">
    <aside className="sp-master" aria-label="空间目录">
      <div className="sp-master-top">
        <div className="sp-head"><div className="sp-title"><h2>同步文件夹</h2><Tip text="按名称、路径或 Folder ID 搜索。点击加号添加本地目录。" /></div><div className="sp-tools">
          <button className="btn sp-square" title="刷新空间列表" aria-label="刷新空间列表" disabled={inactive} onClick={() => void ws.refresh()}><Icon name="refresh" /></button>
          <button className="btn primary sp-square" title="新建同步空间" aria-label="新建同步空间" disabled={inactive || !ready} onClick={() => setCreating(true)}><Icon name="plus" /></button>
        </div></div>
        <label className="sp-search"><Icon name="search" /><input type="search" aria-label="搜索空间名称或路径" placeholder="搜索空间名称或路径…" value={query} onChange={e => setQuery(e.currentTarget.value)} /></label>
        <button type="button" className="btn" disabled={inactive || !ready} onClick={onJoinLink}>通过链接加入</button>
      </div>
      <div className="sp-list">
        {visible.map(item => <button key={item.id} type="button" className="sp-entry" ref={selected?.id === item.id ? selectedEntry : undefined} aria-current={selected?.id === item.id ? 'true' : undefined} onClick={() => onSelect(item.id)}>
          <span className="sp-entry-head"><span className="sp-name"><Icon name="folder" /><strong>{item.label || item.id}</strong></span><Badge status={spaceStatus(item)} /></span>
          <span className="sp-meta"><span className="mono" title={item.path}>{item.path}</span>{indexedSize(item) && <small>{indexedSize(item)}</small>}</span>
        </button>)}
        {!visible.length && <div className="sp-list-empty">{ready ? spaces.length ? '未找到匹配项' : '尚未添加文件夹' : '暂无可显示的目录'}</div>}
      </div>
      <SpaceInvitations ws={ws} focusOnOpen={focusInvitations} onAccepted={id => { setQuery(''); onSelect(id); }} />
      <footer className="sp-count mono"><span>{ready ? term ? visible.length + ' / ' + spaces.length + ' 个空间' : spaces.length + ' 个空间' : '空间数待获取'}</span><span>{sum}</span></footer>
    </aside>
    {selected ? <Details key={selected.id} space={selected} ws={ws} change={setChange} openBrowser={openBrowser} openActivity={openActivity} /> :
      <section className="sp-empty"><Blank title={emptyTitle} detail={emptyDetail} />{ready && !!term && <button className="text-btn" onClick={() => setQuery('')}>清除搜索</button>}</section>}
    {creating && <Modal title="新建同步空间" size="medium" busy={Boolean(ws.pending)} onCancel={() => setCreating(false)}
      onSubmit={event => {
        event.preventDefault();
        if (ready && !inactive) void addSpace();
      }} actions={<>
        <button type="button" className="btn" disabled={Boolean(ws.pending)} onClick={() => setCreating(false)}>取消</button>
        <button type="submit" autoFocus={!ws.web} className="btn primary" disabled={!ready || inactive || ws.web && !directory}> {ws.web ? '创建空间' : '选择目录并创建'}</button>
      </>}>
      {ws.web ? <label className="app-modal-field">服务器目录名<input autoFocus required maxLength={120} value={directory} onChange={event => setDirectory(event.target.value)} /></label> : <>
        <label className="app-modal-field">空间名称<input placeholder="使用所选目录的名称" disabled /></label>
        <label className="app-modal-field">本机目录<input placeholder="通过目录选择器指定" disabled /></label>
      </>}
      <label className="app-modal-field">同步模式<select disabled><option>双向同步</option></select></label>
      <small>创建后可在基础设置中重命名或修改同步模式。</small>
      {creationError && <p role="alert" className="app-modal-problem">{creationError}</p>}
    </Modal>}
    {change && <ChangeDialog change={change} ws={ws} dismiss={() => setChange(null)} />}
  </div>;
}
