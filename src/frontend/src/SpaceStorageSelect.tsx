import { useEffect, useState } from 'react';
import type { Ref } from 'react';
import type { Snapshot, SpaceStorage } from './model';
import { Icon } from './ui';
import { api } from './web/requests';

type Listing = { names: string[]; selectable: boolean };
type Props = {
  value: SpaceStorage; onChange: (value: SpaceStorage) => void;
  directory: string; select: (path: string) => void;
  snapshot: Snapshot | null; disabled?: boolean; preview?: Ref<HTMLElement>;
};

const endpoint = '/api/console/nas/directories';
const join = (parent: string, name: string) => [parent, name].filter(Boolean).join('/');

function NASPicker({ directory, select, snapshot, disabled, preview }: Props) {
  const [current, setCurrent] = useState(directory);
  const [listing, setListing] = useState<Listing>();
  const [error, setError] = useState('');
  const [name, setName] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [revision, setRevision] = useState(0);
  const root = snapshot?.nasHostRoot || '/nas-spaces';
  const locked = saving || disabled;

  useEffect(() => {
    const request = new AbortController();
    setError('');
    api<Listing>(endpoint, { directory: current }, request.signal).then(result => {
      if (!request.signal.aborted) setListing(result);
    }).catch(reason => { if (!request.signal.aborted) setError(reason.message); });
    return () => request.abort();
  }, [current, revision]);

  function visit(path: string) {
    select('');
    setListing(undefined);
    setName(null);
    setCurrent(path);
    setRevision(n => n + 1);
  }

  async function create() {
    if (locked || !name?.trim()) return;
    setSaving(true);
    setError('');
    try {
      await api<Listing>(endpoint, { directory: current, create: name });
      visit(join(current, name));
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '新建文件夹失败。');
    } finally { setSaving(false); }
  }

  return <fieldset className="nas-picker" disabled={locked}>
    <legend>{directory ? '已选目录' : '当前目录'} · {snapshot?.nasHostRoot ? 'NAS' : '容器路径'}</legend>
    <code ref={preview}>{join(root, current)}</code>
    {directory ? <button className="text-btn" type="button" onClick={() => select('')}>更改目录</button> : <>
      <div className="nas-tools">
        <button type="button" className="text-btn" disabled={!current} onClick={() => visit(current.split('/').slice(0, -1).join('/'))}>上一级</button>
        <button type="button" className="text-btn" disabled={!listing} onClick={() => setName('')}>＋ 新建文件夹</button>
      </div>
      {name !== null && <div className="nas-tools">
        <input aria-label="新文件夹名称" autoFocus maxLength={120} placeholder="新文件夹名称" value={name}
          onChange={e => setName(e.target.value)} onKeyDown={e => {
            if (e.key === 'Enter' && !e.nativeEvent.isComposing) { e.preventDefault(); void create(); }
          }} />
        <button type="button" className="btn" disabled={!name.trim()} onClick={() => void create()}>创建</button>
        <button type="button" className="text-btn" onClick={() => setName(null)}>取消新建</button>
      </div>}
      <div className="nas-list">
        {listing?.names.map(child => <button type="button" key={child} onClick={() => visit(join(current, child))}>
          <Icon name="folder" /><span>{child}</span><Icon name="next" /></button>)}
        {listing && !listing.names.length && <small>没有可浏览的子文件夹</small>}
        {!listing && !error && <small role="status">正在读取目录…</small>}
      </div>
      {error && <div role="alert">{error} <button type="button" className="text-btn" onClick={() => visit(current)}>刷新</button></div>}
      <div className="nas-tools">
        <small>{!current ? '请选择根目录下的文件夹' : listing && !listing.selectable ? '此目录包含已有空间' : ''}</small>
        <button type="button" className="btn" disabled={!listing?.selectable || name !== null} onClick={() => select(current)}>选择此目录</button>
      </div>
    </>}
  </fieldset>;
}

export function SpaceStorageSelect(props: Props) {
  const { value, onChange, snapshot, disabled, directory, select } = props;
  const available = snapshot?.nasStorage;
  return <>
    {(available || value === 'nas') && <label className="app-modal-field">存储位置
      <select value={value} onChange={event => { select(''); onChange(event.target.value === 'nas' ? 'nas' : 'default'); }} disabled={disabled}>
        <option value="default">默认存储</option>
        <option value="nas" disabled={!available}>{available ? 'NAS 目录' : 'NAS 目录（不可用）'}</option>
      </select>
    </label>}
    {value === 'nas' ? <NASPicker {...props} /> : <>
      <label className="app-modal-field">服务器目录名<input required autoFocus disabled={disabled} maxLength={120} value={directory} onChange={e => select(e.target.value)} /></label>
      <small ref={props.preview} className="storage-preview">Docker 卷 {snapshot?.volumeName || 'space-data'} · {snapshot?.volumeHostRoot ? '宿主机路径' : '容器路径'}<br />
        {join(snapshot?.volumeHostRoot || '/spaces', directory)}</small>
    </>}
  </>;
}
