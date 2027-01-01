import { useCallback, useState } from 'react';
import { Badge, Card, Icon } from '../ui';
import { Modal } from '../Modal';
import { send } from './transport';
import { formatBytes } from '../model';
import { consoleURL, errorMessage, useResourceQuery } from '../web/consoleState';
import { badge, dateText, publicURL, sizeText } from './model';
import type { Panel } from './model';
import { CopyLine, DirectoryPicker } from './Fields';

function Problem({ value }: { value: string }) {
  return value ? <p className="app-modal-problem" role="alert">{value}</p> : null;
}

export function Ordinary(panel: Panel) {
  const { view, busy, verify, confirm, copy, tab } = panel;
  const [edit, setEdit] = useState(false);
  const link = view.linkId && publicURL(view, '/s/' + view.linkId);
  const hasLink = view.linkState !== 'off';
  const active = view.linkState === 'active' || view.linkState === 'waiting';
  return <>
    <Card title="普通分享" tip="每个空间可指定一个对外目录。子目录及后续同步到服务节点的文件也会开放。访客只能浏览、预览和下载。" action={<Badge status={badge(view)} />}>
      {hasLink ? <div className="access-group">
        <div className="access-row">
          <span className="folder-tag"><Icon name="folder" /></span>
          <div className="access-grow"><strong>{view.directory || '验证管理员后查看对外目录'}</strong>
            <small>{view.admin && (view.expires ? '到期时间 ' + dateText(view.expires) + ' · ' : '长期有效 · ')}密码访问 · 只读</small>
          </div>
        </div>
        {view.linkState === 'changed' && <p className="access-warning">原目录已移除或变更，旧链接已停用。请重新选择目录。</p>}
        {view.linkState === 'waiting' && <p className="access-warning">等待文件同步。目录核实后，原链接将自动生效。</p>}
        {link && active && !view.pending && <CopyLine label="分享链接" value={link} copy={copy} />}
      </div> : <div className="access-row"><span className="folder-tag"><Icon name="folder" /></span>
        <div className="access-grow"><strong>{view.offline ? '等待确认分享状态' : '尚未指定对外目录'}</strong><small>仅分享普通区的指定目录，默认有效期 7 天。</small></div></div>}
      <div className="access-actions">
        {!view.admin ? <button className="btn primary" disabled={view.offline} onClick={verify}>验证管理员</button> : <>
          {hasLink && <button className="btn danger" disabled={busy || !!view.pending}
            onClick={() => confirm('撤销普通分享', '服务节点确认后，所有访客将无法继续使用这个链接。已下载的文件不受影响。', { op: 'revoke' })}>撤销分享</button>}
          <button className="btn primary" disabled={busy || !!view.pending || !!view.webFilesHidden} onClick={() => setEdit(true)}>{hasLink ? '重新创建' : '创建分享'}</button>
        </>}
      </div>
    </Card>
    <Card title="公网入口" action={<button className="text-btn" onClick={() => tab('tunnel')}>管理域名</button>}>
      <div className="access-row">
        <div className="access-grow"><strong>{view.tunnel.host ?? '尚未配置固定域名'}</strong>
          <small>{view.offline ? '等待托管节点确认' : !view.tunnel.configured ? '配置后即可取得完整的对外链接。' :
            view.tunnel.reachable && view.tunnel.isolated ? 'HTTPS 可达，入口隔离检查通过' : view.tunnel.notice || '暂未确认外部可达'}</small></div>
      </div>
    </Card>
    {edit && <ShareDialog panel={panel} close={() => setEdit(false)} />}
  </>;
}

function ShareDialog({ panel, close }: { panel: Panel; close: () => void }) {
  const { view, run, busy } = panel;
  const [revision] = useState(view.revision);
  const [path, setPath] = useState('');
  const [selected, setSelected] = useState('');
  const [local, setLocal] = useState(false);
  const [picking, setPicking] = useState(false);
  const [password, setPassword] = useState('');
  const [days, setDays] = useState('7');
  const [permanent, setPermanent] = useState(false);
  const [error, setError] = useState('');
  const changed = revision !== view.revision;
  const valid = view.admin && !changed && !!path && !!selected && password.trim().length > 0 && new TextEncoder().encode(password).length <= 72;
  if (picking) return <DirectoryPicker panel={panel} local close={() => setPicking(false)}
    choose={(name, fromLocal, proof) => { setPath(name); setLocal(fromLocal); setSelected(proof); }} />;
  return <Modal title={view.directory ? '重新创建普通分享' : '创建普通分享'} busy={busy} size="medium" onCancel={close}
    onSubmit={e => {
      e.preventDefault();
      if (!valid) return;
      void run({ op: 'share', path, pins: { [path]: selected }, password, days: permanent ? 0 : Number(days), permanent, expected: local ? 'local' : undefined })
        .then(close, reason => setError(errorMessage(reason)));
    }}
    actions={<><button type="button" disabled={busy} className="btn" onClick={close}>取消</button>
      <button disabled={busy || !valid} className="btn primary">{busy ? '正在提交…' : '生成链接'}</button></>}>
    <label className="app-modal-field">对外目录
      <button className="btn access-select" type="button" onClick={() => setPicking(true)}>
        <Icon name="folder" /><span>{path || '选择普通区目录'}</span><Icon name="next" /></button>
    </label>
    <label className="app-modal-field">分享密码
      <input required autoComplete="new-password" type="password" value={password} onChange={e => setPassword(e.target.value)}
        placeholder="必填，建议与链接分开发送" maxLength={72} />
    </label>
    <div className="access-cluster">
      <label className="app-modal-field access-grow">有效期（天）
        <input type="number" required={!permanent} min="1" max="36500" step="1" disabled={permanent} value={days} onChange={e => setDays(e.target.value)} />
      </label>
      <label className="access-check"><input type="checkbox" checked={permanent} onChange={e => setPermanent(e.target.checked)} />长期有效</label>
    </div>
    {view.directory && <p className="access-warning">确定后旧链接失效，请重新发送新链接。</p>}
    {new TextEncoder().encode(password).length > 72 && <Problem value="密码不能超过 72 字节。" />}
    <Problem value={changed ? '共享配置已变化，请关闭后重新确认。' : error} />
  </Modal>;
}

export function Collaboration(panel: Panel) {
  const { view, busy, copy, confirm, tab, verify } = panel;
  const [edit, setEdit] = useState(false);
  const [invite, setInvite] = useState(false);
  const disabled = busy || !!view.offline;
  return <>
    <Card title="AI 访问" tip="同一空间的所有 AI 客户端共用一套目录权限。关闭外部访问会停止所有 AI 读写，文件和设备副本继续保留。"
      action={<Badge status={view.ai ? { label: '已开启', tone: 'good' } : { label: '已关闭', tone: 'neutral' }} />}>
      <div className="access-group">
        <div className="access-row"><span className="folder-tag"><Icon name="folder" /></span>
          <div className="access-grow"><strong>普通区 · 只读</strong>
            <small>{!view.admin ? '验证管理员后查看目录权限' : view.read.length ? '包含后续新增和修改的文件' : '没有向 AI 开放普通区目录'}</small></div>
        </div>
        {view.read.length > 0 && <ul className="access-list">
          {view.read.map(name => <li key={name}><span>{name}</span>
            {view.invalid?.includes(name) && <Badge status={{ label: '目录已变化', tone: 'warning' }} />}</li>)}
        </ul>}
        <div className="access-row"><span className="folder-tag access-ai"><Icon name="aiFolder" /></span>
          <div className="access-grow"><strong>AI 区 · {view.ai && view.area ? '允许读写' : '未开放'}</strong>
            <small>{!view.ai ? '外部访问已关闭' : view.area ? '允许从已授权目录复制文件' : '普通区的只读授权仍然有效'}</small></div>
          <button className="text-btn" onClick={() => tab('files')}>文件与回收</button>
        </div>
        <Quota view={view} />
      </div>
      <div className="access-actions"><button className="btn primary" disabled={disabled} onClick={view.admin ? () => setEdit(true) : verify}>
        {view.admin ? '设置权限与容量' : '验证管理员'}</button></div>
    </Card>
    <Card title="已绑定的客户端" tip="一次性邀请分别绑定 Codex、DSH 或其他支持 MCP 的客户端。撤销单个客户端不会影响其他绑定。"
      action={view.admin && <button className="btn" disabled={disabled || !view.ai || !view.tunnel.host}
        onClick={() => setInvite(true)}><Icon name="plus" />绑定客户端</button>}>
      {!view.admin ? <span className="muted">验证管理员后查看和管理绑定。</span> : <>
        {view.clients?.length ? <ul className="access-list">{view.clients.map(client =>
          <li key={client.id}><div className="access-grow"><strong>{client.name}</strong>
            <small>{client.bound ? '绑定于 ' + dateText(client.bound) : '待绑定 · ' + dateText(client.deadline) + ' 到期'}</small></div>
            <button className="btn danger" disabled={disabled}
              onClick={() => confirm('撤销客户端', '撤销「' + client.name + '」的访问和邀请，保留已生成的文件。', { op: 'unbind', id: client.id })}>撤销</button>
          </li>)}</ul> : <small className="muted">暂无客户端</small>}
        {!view.ai ? <p className="muted">开启 AI 访问后可创建邀请。</p> : !view.tunnel.host
          ? <button className="text-btn" onClick={() => tab('tunnel')}>先配置固定域名</button>
          : <CopyLine label="MCP 服务地址" value={publicURL(view, '/mcp')} copy={copy} />}
      </>}
    </Card>
    {edit && <EditAI panel={panel} close={() => setEdit(false)} />}
    {invite && <Invite panel={panel} close={() => setInvite(false)} />}
  </>;
}

function Quota({ view }: Pick<Panel, 'view'>) {
  return <div className="access-quota">
    <div><span>已使用</span><span className="mono">{sizeText(view.used)} / {sizeText(view.limit)}</span></div>
    <progress aria-label="AI 区已用容量" max={view.limit} value={Math.min(view.used, view.limit)} />
    {view.used > view.limit && <small role="status">已超过上限，暂停写入。可删除文件或调高上限。</small>}
  </div>;
}

function EditAI({ panel, close }: { panel: Panel; close: () => void }) {
  const { view, busy, run } = panel;
  const [revision] = useState(view.revision);
  const [ai, setAI] = useState(view.ai);
  const [area, setArea] = useState(view.area);
  const [read, setRead] = useState(view.read);
  const [pins, setPins] = useState<Record<string, string>>({});
  const [limit, setLimit] = useState(String(view.limit / 1_000_000));
  const [error, setError] = useState('');
  const [picking, setPicking] = useState(false);
  const changed = revision !== view.revision;
  if (picking) return <DirectoryPicker panel={panel} local={false} close={() => setPicking(false)}
    choose={(name, _local, proof) => {
      if (!read.includes(name)) setRead([...read, name]);
      setPins({ ...pins, [name]: proof });
    }} />;
  return <Modal title="AI 权限与容量" busy={busy} onCancel={close} size="medium" onSubmit={e => {
    e.preventDefault();
    if (!changed) void run({ op: 'ai', ai, area, read, pins, limitMB: Number(limit) }).then(close, reason => setError(errorMessage(reason)));
  }} actions={<><button type="button" className="btn" onClick={close} disabled={busy}>取消</button>
    <button className="btn primary" disabled={busy || changed || !view.admin}>保存</button></>}>
    <label className="access-check"><input type="checkbox" checked={ai} onChange={e => setAI(e.target.checked)} />允许外部 AI 访问本空间</label>
    <div className="access-row"><strong className="access-grow">普通区只读目录</strong>
      <button type="button" className="btn" disabled={view.webFilesHidden} onClick={() => setPicking(true)}><Icon name="plus" />添加目录</button></div>
    <ul className="access-list">{read.map(name => <li key={name}><span>{name}</span>
      <button type="button" className="text-btn" onClick={() => setRead(read.filter(n => n !== name))}>移除</button></li>)}</ul>
    <label className="access-check"><input type="checkbox" checked={area} onChange={e => setArea(e.target.checked)} />允许 AI 读写本空间的 AI 区</label>
    <label className="app-modal-field">AI 区容量上限（MB）
      <input type="number" required value={limit} min="1" max="1000000" step="1" onChange={e => setLimit(e.target.value)} />
    </label>
    {Number(limit) * 1_000_000 < view.used && <p className="access-warning">调低后将停止写入，已有内容不会删除。</p>}
    {!ai && <small>外部访问关闭时，所有 AI 均无法访问以上两区。</small>}
    <Problem value={changed ? '共享配置已变化，请关闭后重新确认。' : error} />
  </Modal>;
}

function Invite({ panel, close }: { panel: Panel; close: () => void }) {
  const [name, setName] = useState('Codex');
  const [error, setError] = useState('');
  return <Modal title="绑定 AI 客户端" busy={panel.busy} onCancel={close} onSubmit={e => {
    e.preventDefault();
    void panel.run({ op: 'invite', name: name.trim() }).then(close, reason => setError(errorMessage(reason)));
  }} actions={<><button className="btn" type="button" disabled={panel.busy} onClick={close}>取消</button>
    <button className="btn primary" disabled={!name.trim() || panel.busy}>生成邀请码</button></>}>
    <label className="app-modal-field">客户端备注<input value={name} maxLength={32} placeholder="例如 Codex、DSH" required onChange={e => setName(e.target.value)} /></label>
    <small>每个客户端单独绑定，共用本空间的 AI 权限。</small>
    <Problem value={error} />
  </Modal>;
}

export function WorkFiles(panel: Panel) {
  const { view, web, busy, run, confirm, verify, tab } = panel;
  const { space, device, revision, created, local } = view;
  const [problem, setProblem] = useState('');
  const [trash, setTrash] = useState(false);
  const read = useCallback((signal: AbortSignal) => send(web, space, device ?? '', revision, { op: 'files' }, signal),
    [web, space, device, revision]);
  const files = useResourceQuery(created && !trash && view.admin && !view.webFilesHidden ? read : null, 15000);
  const items = trash ? view.trash : files.value?.entries;
  const localState: Record<string, string> = {
    synced: '已回传', pending: '待回传', blocked: '已暂停', conflict: '有冲突', quota: '超出上限', syncing: '正在核对',
  };
  if (!created) return <Card title="AI 区"><div className="access-row">
    <span className="folder-tag access-ai"><Icon name="aiFolder" /></span>
    <div className="access-grow"><strong>尚未启用 AI 区</strong><small>每个空间有一个独立的协作目录。</small></div>
    <button className="btn" onClick={() => tab('ai')}>设置 AI 权限</button></div></Card>;
  return <>
    <Card title="AI 区" tip="本空间的设备共享同一个 AI 区，普通区的同步方向不会影响这里。将成果放回普通区需要人工操作。">
      <div className="access-group">
        <Quota view={view} />
        {!web && device && <>
          <div className="access-row">
            <span className="folder-tag access-ai"><Icon name="aiFolder" /></span>
            <div className="access-grow"><strong>{local ? localState[local.state] ?? '等待确认' : '等待首轮分发'}</strong>
              <small>{local?.at ? '上次确认 ' + dateText(local.at) : local?.root}</small></div>
            <button disabled={busy} className="text-btn" onClick={() => void run({ op: 'retry' }).catch(e => setProblem(errorMessage(e)))}>立即核对</button>
            <button disabled={busy} className="btn primary" onClick={() => void run({ op: 'open' }).catch(e => setProblem(errorMessage(e)))}>打开 AI 区</button>
          </div>
          {local?.message && <p role="status" className="access-warning">{local.path && local.path + ' · '}{local.message}</p>}
          <Problem value={problem} />
        </>}
      </div>
    </Card>
    {!view.webFilesHidden && <Card title="托管节点文件" tip="删除后保留 30 天，回收站不计入 AI 区容量。仅管理员可以恢复或彻底清除。"
      action={<div className="segmented"><button aria-pressed={!trash} onClick={() => setTrash(false)}>文件</button>
        <button aria-pressed={trash} onClick={() => setTrash(true)}>回收站</button></div>}>
      {!view.admin ? <button className="btn" disabled={view.offline} onClick={verify}>验证后查看</button> : <>
        {trash && !!items?.length && <div className="access-row"><span className="access-grow muted">保留 30 天</span>
          <button className="btn danger" disabled={busy || !view.trashVersion} onClick={() => confirm('清空回收站', '永久删除本空间 AI 回收站中的 ' + items.length + ' 个文件，此操作无法撤销。', { op: 'empty', version: view.trashVersion })}>清空回收站</button></div>}
        {!trash && files.error ? <Problem value={files.error} /> : !trash && !files.value ? <span className="muted">正在读取…</span> :
          !items?.length ? <span className="muted">{trash ? '回收站为空' : '暂无文件'}</span> :
            <ul className="access-list">{items.map(file => <li key={file.version}>
              <Icon name="file" /><div className="access-grow"><strong>{file.path}</strong><small className="mono">
                {formatBytes(file.size)} · {file.deleted ? '删除于 ' + dateText(file.deleted) : dateText(file.modified)}
              </small></div>
              {trash ? <>
                <button className="btn" disabled={busy} onClick={() => confirm('恢复文件', file.path, { op: 'restore', version: file.version })}>恢复</button>
                <button className="btn danger" disabled={busy} onClick={() => confirm('彻底删除', '永久删除「' + file.path + '」，此操作无法撤销。', { op: 'purge', version: file.version })}>删除</button>
              </> : web && !device && <a className="btn" download href={consoleURL('sharing/file', { space, path: file.path, version: file.version })}>
                <Icon name="download" />下载</a>}
            </li>)}</ul>}
      </>}
    </Card>}
  </>;
}
