import { useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from 'react';
import { FileIcon } from '../FileIcon';
import { Modal } from '../Modal';
import { desktop } from '../runtime';
import { Blank, Icon } from '../ui';
import { ResultNotice, useResourceQuery } from '../web/consoleState';
import { DirectoryTree } from '../web/DirectoryTree';
import { CommandDialog, OverwriteOption } from './Dialogs';
import { capacity, objectRef, time, type Account, type CloudEntry } from './model';

type FileAction =
  | { action: 'mkdir' }
  | { action: 'upload'; folder: boolean }
  | { action: 'preview' | 'download' | 'delete' | 'rename'; entry: CloudEntry };

function Preview({ account, entry, download, close }: {
  account: Account; entry: CloudEntry; download: () => void; close: () => void;
}) {
  const { id, revision: accountRevision } = account;
  const read = useCallback(() => desktop.cloud<{ image?: string; text?: string }>({
    action: 'preview', id, accountRevision, ...objectRef(entry),
  }), [entry, id, accountRevision]);
  const { value, error } = useResourceQuery(read);
  const image = value?.image;
  return <Modal title="只读预览" size="medium" className="cloud-dialog" busy={false} onCancel={close}
    onSubmit={event => { event.preventDefault(); download(); }}
    actions={<><button type="button" className="btn" onClick={close}>关闭</button>
      <button className="btn primary"><Icon name="download" />下载</button></>}>
    <div><small>{account.name} · {capacity(entry.size)}</small><p>/{entry.path}</p></div>
    <ResultNotice pending={!value} error={error} />
    {image && /^data:image\/(png|jpeg|gif|webp);base64,/i.test(image) ?
      <img className="file-preview-image" src={image} alt={entry.name} /> :
      value?.text !== undefined ? <pre className="file-preview-text">{value.text}</pre> :
      value && <p className="muted">此文件无法预览，可下载到本机查看。</p>}
  </Modal>;
}

function FileDialog({ choice, account, path, close, complete }: {
  choice: FileAction; account: Account; path: string; close: () => void; complete: () => void;
}) {
  const scope = { id: account.id, accountRevision: account.revision };
  const { action } = choice;
  const destination = <p className="cloud-path">{account.name} · /{'entry' in choice ? choice.entry.path : path}</p>;
  if (action === 'upload' || action === 'download') {
    const upload = action === 'upload';
    const folder = upload ? choice.folder : choice.entry.folder;
    const title = (upload ? '上传' : '下载') + (folder ? '文件夹' : '文件');
    return <CommandDialog close={close} complete={complete} title={title}
      confirm={upload ? folder ? '选择文件夹' : '选择文件' : '选择保存目录'}
      request={form => {
        const overwrite = form.has('overwrite');
        return upload ? { action, ...scope, path, folder, overwrite } : { action, ...scope, ...objectRef(choice.entry), overwrite };
      }}>
      <div><small>{upload ? '云端目标目录' : '云端来源'}</small>{destination}</div>
      <p>{upload ? '选择本地' + (folder ? '文件夹' : '文件') + '后开始上传。'
        : '选择本地保存目录后开始下载。若保存到同步空间，文件会按该空间的规则同步到其他设备。'}</p>
      {folder && account.kind === 'drive' && <p>仅传输普通文件和目录，跳过 Google 原生文档与快捷方式。</p>}
      {folder ? <small>遇到同名目录时跳过。不会合并文件夹或覆盖已有文件。</small> : <OverwriteOption />}
    </CommandDialog>;
  }
  if (action === 'delete') {
    return <CommandDialog title="删除云端项目" confirm="删除" danger close={close} complete={complete}
      request={() => ({ action, ...scope, ...objectRef(choice.entry) })}>
      {destination}
      <p>将从网盘删除{choice.entry.folder ? '此文件夹及其中的全部内容' : '此文件'}，其他访问该网盘的设备也会看到变更。</p>
      {choice.entry.folder && account.kind === 'drive' && <p className="app-modal-problem">其中可能包括列表中未显示的 Google 原生文档和快捷方式。</p>}
      <p>SyncCat 无法撤销此操作。已手动下载的本地副本会保留。</p>
    </CommandDialog>;
  }
  const original = action === 'rename' ? choice.entry.name : '';
  return <CommandDialog title={original ? '重命名' : '新建文件夹'} confirm={original ? '确认改名' : '创建'}
    close={close} complete={complete} request={form => {
      const name = String(form.get('name'));
      if (!name.trim() || name === '.' || name === '..' || /[\\/]/.test(name)) throw new Error('请填写有效的名称，不能包含路径分隔符。');
      if (name === original) throw new Error('请输入不同的名称。');
      return action === 'mkdir' ? { action, ...scope, path, name } : { action, ...scope, ...objectRef(choice.entry), name };
    }}>
    {destination}
    <label className="app-modal-field">{original ? '新名称' : '文件夹名称'}
      <input data-dialog-focus name="name" defaultValue={original} required maxLength={255} autoComplete="off" /></label>
    <small>此操作仅更改云端目录，同名时不会替换现有项目。</small>
  </CommandDialog>;
}

const pageSize = 100;
const compare = new Intl.Collator('zh-CN', { numeric: true });
async function list(id: string, path: string, accountRevision?: string) {
  const entries = await desktop.cloud<CloudEntry[] | null>({ action: 'list', id, accountRevision, path });
  return (entries ?? []).sort((a, b) => Number(b.folder) - Number(a.folder) || compare.compare(a.name, b.name));
}

function treePage(items: CloudEntry[], offset: number) {
  const folders = items.filter(item => item.folder && !item.duplicate && !item.unsupported);
  const next = offset + pageSize;
  return {
    items: folders.slice(offset, next).map(item => ({
      ...item, directory: true, hasDirectories: true, modifiedAt: Date.parse(item.modified),
    })),
    next: folders.length > next ? next : undefined,
  };
}

function Breadcrumbs({ path, move }: { path: string; move: (path: string) => void }) {
  const nav = useRef<HTMLElement>(null);
  useEffect(() => {
    const element = nav.current;
    if (element) element.scrollLeft = element.scrollWidth;
  }, [path]);
  return <nav className="cloud-breadcrumbs" aria-label="云端路径" ref={nav}>
    <button className="text-btn" onClick={() => move('')}>根目录</button>
    {path && path.split('/').map((part, i, all) => <span key={i}><Icon name="next" />
      <button className="text-btn" title={part} onClick={() => move(all.slice(0, i + 1).join('/'))}>{part}</button></span>)}
  </nav>;
}

export function CloudFiles({ account, path, setPath, revision, transferred }: {
  account: Account; path: string; setPath: (path: string) => void; revision?: string; transferred: () => void;
}) {
  const { id, revision: accountRevision } = account;
  const [tree, setTree] = useState(false);
  const [query, setQuery] = useState('');
  const [limit, setLimit] = useState(pageSize);
  const [refresh, setRefresh] = useState(0);
  const [dialog, setDialog] = useState<FileAction>();
  const search = useDeferredValue(query.trim().toLocaleLowerCase());
  const load = useCallback(() => list(id, path, accountRevision), [id, accountRevision, path, revision, refresh]);
  const result = useResourceQuery(load);
  const items = result.value;
  const filtered = useMemo(() => search ? items?.filter(item => item.name.toLocaleLowerCase().includes(search)) : items, [items, search]);
  const branches = useMemo(() => items && treePage(items, 0), [items]);
  const loadBranches = useCallback(async (folder: string, offset: number) =>
    treePage(await list(id, folder, accountRevision), offset), [id, accountRevision]);
  const reload = () => setRefresh(value => value + 1);
  function move(next: string) {
    setPath(next);
    setQuery('');
    setLimit(pageSize);
    if (window.matchMedia('(max-width: 1059px)').matches) setTree(false);
  }

  return <>
    <div className="cloud-toolbar">
      <button className="btn" aria-expanded={tree} onClick={() => setTree(!tree)}>目录树</button>
      <Breadcrumbs path={path} move={move} />
      <button className="btn" aria-label="刷新目录" title="刷新目录" onClick={reload}><Icon name="refresh" /></button>
    </div>
    <div className="cloud-panes" data-tree={tree}>
      {tree && <DirectoryTree key={revision} rootLabel={account.name} local space={id} current={path}
        move={move} revision={refresh} load={loadBranches} firstPage={{ value: branches, error: result.error, refresh: reload }} />}
      <section className="cloud-list">
        <div className="cloud-actions">
          <button className="btn primary" disabled={!items} onClick={() => setDialog({ action: 'upload', folder: false })}>上传文件</button>
          <button className="btn" disabled={!items} onClick={() => setDialog({ action: 'upload', folder: true })}>上传文件夹</button>
          <button className="btn" disabled={!items} onClick={() => setDialog({ action: 'mkdir' })}>新建文件夹</button>
          <input className="setting-select" type="search" aria-label="筛选当前目录" placeholder="筛选当前目录" value={query}
            onChange={event => { setQuery(event.target.value); setLimit(pageSize); }} />
        </div>
        <ResultNotice error={result.error} pending={!items} />
        {filtered && (filtered.length === 0 ? <Blank title={search ? '没有匹配项' : '此目录为空'} /> :
          <div className="cloud-rows" key={JSON.stringify([path, search])}>
            <div className="cloud-row cloud-labels"><span>名称 · {filtered.length} 项</span><span>大小</span><span>修改时间</span><span>操作</span></div>
            {filtered.slice(0, limit).map((entry, index) => {
              const problem = entry.duplicate ? '存在同名项目，请在网盘中区分名称' : entry.unsupported;
              return <div className="cloud-row" key={entry.objectId || index}>
                <button className="cloud-item" title={problem || entry.name} disabled={!!problem}
                  onClick={() => entry.folder ? move(entry.path) : setDialog({ action: 'preview', entry })}>
                  {entry.folder ? <Icon name="folder" /> : <FileIcon name={entry.name} />}
                  <span><bdi>{entry.name}</bdi>{problem && <small>{problem}</small>}</span>
                </button>
                <small>{entry.folder ? '—' : capacity(entry.size)}</small>
                <small>{time(entry.modified)}</small>
                <div>
                  <button className="text-btn" disabled={!!problem} onClick={() => setDialog({ action: 'download', entry })}>下载</button>
                  <button className="text-btn" disabled={!!problem} onClick={() => setDialog({ action: 'rename', entry })}>改名</button>
                  <button className="text-btn" disabled={!!problem} onClick={() => setDialog({ action: 'delete', entry })}>删除</button>
                </div>
              </div>;
            })}
            {limit < filtered.length && <button className="btn cloud-more" onClick={() => setLimit(limit + pageSize)}>
              加载更多（{limit} / {filtered.length}）</button>}
          </div>)}
      </section>
    </div>
    {dialog?.action === 'preview' ? <Preview account={account} entry={dialog.entry} close={() => setDialog(undefined)}
      download={() => setDialog({ action: 'download', entry: dialog.entry })} /> : dialog &&
      <FileDialog account={account} path={path} choice={dialog} close={() => setDialog(undefined)}
        complete={dialog.action === 'download' || dialog.action === 'upload' ? transferred : reload} />}
  </>;
}
