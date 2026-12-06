import { useCallback, useEffect, useState } from 'react';
import { Badge, Blank, Card, Icon } from '../ui';
import { displayTime, formatBytes } from '../model';
import { api, request, RequestError } from './requests';
import { consoleURL, errorMessage, ResultNotice, useConsoleQuery, useResourceQuery, VerifyDialog } from './consoleState';
import { desktop } from '../runtime';

type Entry = { name: string; path: string; size: number; modifiedAt: number; directory: boolean; preview?: 'text' | 'image' };
type Listing = { items: Entry[]; next?: number };
type Preview = { text: string; tag?: string; image?: string; mime?: string };

export function useTextPreview(url: string | null) {
  const [value, setValue] = useState<{ url: string; text?: string; tag?: string; error?: string }>();
  useEffect(() => {
    if (!url) return;
    const abort = new AbortController();
    void request(url, { signal: abort.signal }).then(async response => {
      const text = await response.text();
      if (!abort.signal.aborted) setValue({ url, text, tag: response.headers.get('ETag') ?? undefined });
    }).catch(reason => {
      if (!abort.signal.aborted) setValue({ url, error: errorMessage(reason) });
    });
    return () => abort.abort();
  }, [url]);
  return value?.url === url ? value : undefined;
}

function FilePreview({ item, space, refresh, writable, openLocal }: { item: Entry; space: string; refresh: () => void; writable: boolean; openLocal?: () => void }) {
  const [draft, setDraft] = useState<string>();
  const [draftTag, setDraftTag] = useState<string>();
  const [confirm, setConfirm] = useState(false);
  const [version, setVersion] = useState(0);
  const view = consoleURL('file', { space, path: item.path, view: 'preview', version });
  const local = !!openLocal;
  const read = useCallback(async (signal: AbortSignal): Promise<Preview> => {
    if (local) return desktop.localFile<Preview>({ action: 'preview', space, path: item.path });
    const response = await request(view, { signal });
    return { text: await response.text(), tag: response.headers.get('ETag') ?? undefined };
  }, [item.path, local, space, view]);
  const preview = useResourceQuery(item.preview === 'text' || item.preview === 'image' && openLocal ? read : null);
  const text = preview.value;
  const image = openLocal ? text?.image && `data:${text.mime};base64,${text.image}` : view;
  const link = consoleURL('file', { space, path: item.path });
  async function save() {
    if (draft === undefined || !draftTag) return;
    try {
      if (openLocal) {
        const result = await desktop.localFile<{ changed: boolean }>({ action: 'save', space, path: item.path, text: draft, tag: draftTag });
        if (result.changed) throw new RequestError('文件已发生变化，请刷新后重新操作。', 409);
      } else {
        await request(link, { method: 'PUT', headers: { 'Content-Type': 'text/plain', 'If-Match': draftTag }, body: draft });
      }
    } catch (reason) {
      if (reason instanceof RequestError && reason.status === 409) {
        setDraftTag(undefined);
        setConfirm(false);
        setVersion(value => value + 1);
      }
      throw reason;
    }
    setDraft(undefined);
    setVersion(value => value + 1);
    refresh();
  }
  return <Card title={item.name} action={openLocal ? undefined : <a className="btn" href={link} download>下载</a>}>
    <p className="muted">{formatBytes(item.size)} · {displayTime(new Date(item.modifiedAt).toISOString())}</p>
    {item.preview === 'image' && (image ? <img className="file-preview-image" src={image} alt={item.name} />
      : <ResultNotice error={preview.error} pending={!text} />)}
    {item.preview === 'text' && <>
      <ResultNotice error={preview.error} pending={!text} />
      {draft === undefined && text?.text !== undefined && <pre className="file-preview-text">{text.text}</pre>}
      {draft !== undefined && <textarea aria-label="文件内容" className="file-editor" value={draft} onChange={event => setDraft(event.target.value)} />}
      {draft !== undefined && !draftTag && <p role="alert" className="app-modal-problem">文件已变化。请先复制草稿，取消编辑后核对最新版本。</p>}
      {writable && text?.tag && <div className="console-actions">
        {draft === undefined ? <button className="btn" onClick={() => { setDraft(text.text ?? ''); setDraftTag(text.tag); }}>编辑文本</button> : <>
          <button className="btn" onClick={() => setDraft(undefined)}>取消编辑</button>
          <button className="btn primary" disabled={!draftTag || draft === text.text} onClick={() => setConfirm(true)}>保存修改</button>
        </>}
      </div>}
    </>}
    {!item.preview && <p className="muted">{openLocal ? '可从本机目录打开。' : '下载后可用本地应用打开。'}</p>}
    {confirm && <VerifyDialog title="保存文件" verify={!openLocal} close={() => setConfirm(false)} run={save}>
      <p>保存后进入空间同步，修改前的内容保留在历史版本。</p>
    </VerifyDialog>}
  </Card>;
}

export function Directory({ space, writable, openLocal }: { space: string; writable: boolean; openLocal?: () => void }) {
  const [directory, setDirectory] = useState('');
  const [offset, setOffset] = useState(0);
  const [selected, setSelected] = useState<Entry>();
  const [upload, setUpload] = useState<File>();
  const local = !!openLocal;
  const read = useCallback((signal: AbortSignal) => local
    ? desktop.localFile<Listing>({ action: 'list', space, path: directory, offset })
    : api<Listing>(consoleURL('files', { space, path: directory, offset }), undefined, signal), [directory, local, offset, space]);
  const listing = useResourceQuery(read);
  function move(next: string) {
    setDirectory(next);
    setOffset(0);
    setSelected(undefined);
  }
  async function sendFile() {
    if (!upload) return;
    const target = directory ? `${directory}/${upload.name}` : upload.name;
    await request(consoleURL('file', { space, path: target }), { method: 'PUT', headers: { 'If-None-Match': '*' }, body: upload });
    listing.refresh();
  }
  return <div className="console-two-columns">
    <Card title="空间目录" action={openLocal ? <button type="button" className="btn" onClick={openLocal}><Icon name="folder" />打开本机目录</button> : writable ? <label className="btn file-upload-button">
      上传文件<input aria-label="上传文件" type="file" onChange={event => { setUpload(event.target.files?.[0]); event.target.value = ''; }} />
    </label> : undefined}>
      <nav aria-label="当前路径" className="console-actions">
        <button className="text-btn" onClick={() => move('')}>根目录</button>
        {directory ? directory.split('/').map((part, index, all) => <button className="text-btn" key={index} onClick={() => move(all.slice(0, index + 1).join('/'))}>{part}</button>) : null}
      </nav>
      <ResultNotice error={listing.error} pending={!listing.value} />
      {listing.value && !listing.value.items.length && <Blank title="此目录没有可浏览的文件" />}
      {listing.value?.items.length ? <ul className="console-list">
        {listing.value.items.map(item => <li key={item.path}><button className="console-list-button" aria-current={item.path === selected?.path ? 'true' : undefined}
          onClick={() => item.directory ? move(item.path) : setSelected(item)}>
          <Icon name={item.directory ? 'folder' : 'file'} /><span>{item.name}</span>
          <small>{item.directory ? '目录' : formatBytes(item.size)}</small>
        </button></li>)}
      </ul> : null}
      {offset || listing.value?.next ? <div className="console-actions">
        <button className="btn" disabled={!offset} onClick={() => setOffset(value => Math.max(0, value - 200))}>上一页</button>
        <button className="btn" disabled={!listing.value?.next} onClick={() => setOffset(listing.value?.next ?? 0)}>下一页</button>
      </div> : null}
    </Card>
    {selected ? <FilePreview key={selected.path} item={selected} space={space} writable={writable} refresh={listing.refresh} openLocal={openLocal} /> : <Card title="文件预览"><Blank title="选择文件查看详情" /></Card>}
    {upload && <VerifyDialog title="上传文件" close={() => setUpload(undefined)} run={sendFile}>
      <p>{upload.name} · {formatBytes(upload.size)}</p><p>单文件上限 32 MiB。同名文件须选其他目录或改名。</p>
    </VerifyDialog>}
  </div>;
}

export function ServerFiles({ spaceId }: { spaceId: string }) {
  const [permission, setPermission] = useState<string>();
  const accessURL = consoleURL('files/access', { space: spaceId });
  const access = useConsoleQuery<{ mode: 'read' | 'write' | 'hidden' }>(accessURL);
  return <>
    <div className="console-row">
      {access.value && <Badge status={{ tone: 'neutral', label: { read: '只读', write: '允许写入', hidden: '网页访问关闭' }[access.value.mode] }} />}
      <button className="btn" type="button" disabled={!access.value} onClick={() => setPermission(access.value?.mode)}>网页访问权限</button>
    </div>
    <ResultNotice error={access.error} pending={!access.value} />
    {access.value && access.value.mode !== 'hidden' && <Directory space={spaceId} writable={access.value.mode === 'write'} />}
    {access.value?.mode === 'hidden' && <Card title="同步空间"><Blank title="此空间已关闭网页文件访问" /></Card>}
    {permission && <VerifyDialog title="设置网页访问权限" close={() => setPermission(undefined)} run={async () => {
      await request(accessURL, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ mode: permission }) });
      access.refresh();
    }}><label className="app-modal-field">空间访问方式<select value={permission} onChange={event => setPermission(event.target.value)}>
      <option value="hidden">关闭文件访问</option><option value="read">浏览与下载</option><option value="write">允许编辑、上传与恢复</option>
    </select></label></VerifyDialog>}
  </>;
}
