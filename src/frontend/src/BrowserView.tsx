import { useState } from 'react';
import { DisabledAction, Icon, Placeholder, Tip } from './ui';
import type { Workspace } from './useWorkspace';
import './browser.css';

export function BrowserView({ ws, selectedId }: { ws: Workspace; selectedId: string | null }) {
  const [id, setId] = useState(selectedId);
  const snapshot = ws.snapshot;
  const ready = snapshot?.engineState === 'ready';
  const spaces = ready ? snapshot.spaces : [];
  const space = spaces.find(item => item.id === id) ?? spaces[0];
  const name = space?.label || space?.id;

  return <div className="browser-view">
    <header className="browser-topbar">
      <div className="page-title-wrap"><h1>内容浏览</h1><Tip text="浏览范围限于已配置的同步空间。" /></div>
      <div className="browser-space-tabs" role="group" aria-label="选择同步空间">
        {spaces.map(item => <button className="btn" key={item.id} type="button" aria-pressed={item.id === space?.id} onClick={() => setId(item.id)}>
          <Icon name="folder" />{item.label || item.id}
        </button>)}
        {!spaces.length && <small>{ready ? '暂无同步空间' : '空间待读取'}</small>}
      </div>
      <div className="browser-actions page-actions">
        <button type="button" className="icon-btn" aria-label="打开本机空间目录" title="打开本机空间目录" disabled={!space || !ws.desktopConnected || !!ws.pending}
          onClick={() => { if (space) void ws.open(space.id); }}><Icon name="folder" /></button>
        <DisabledAction label="刷新文件列表"><Icon name="refresh" /></DisabledAction>
      </div>
    </header>
    <div className="browser-split">
      <section className="browser-tree">
        <header className="browser-pane-head"><h2>路径文件夹</h2></header>
        <div className="browser-tree-body">
          {space ? <div className="browser-root"><Icon name="folder" /><strong>{name}</strong></div> : null}
          <Placeholder>{space ? '子目录暂未接入' : '暂无可显示的目录'}</Placeholder>
        </div>
      </section>
      <section className="browser-list">
        <header className="browser-pane-head"><h2 className={name ? 'mono' : ''}>{name || '文件列表'}</h2>
          <label className="browser-filter"><Icon name="search" /><input aria-label="筛选文件（暂未接入）" placeholder="过滤…" disabled /></label>
        </header>
        <Placeholder>文件列表暂未接入</Placeholder>
      </section>
      <section className="browser-detail">
        <header className="browser-pane-head"><h2>文件详情</h2><DisabledAction label="下载文件"><Icon name="download" /></DisabledAction></header>
        <div className="browser-detail-body">
          <section className="browser-properties">
            <h2>文件属性</h2>
            <dl>
              {['完整路径', '文件大小', '同步状态', '创建时间', '修改时间', '最近同步'].map(label => <div key={label}><dt>{label}</dt><dd className="mono">—</dd></div>)}
            </dl>
          </section>
          <div className="page-actions"><DisabledAction>预览</DisabledAction><DisabledAction>编辑</DisabledAction></div>
          <div className="browser-preview"><Icon name="file" /><Placeholder>文件预览暂未接入</Placeholder></div>
        </div>
        <footer className="browser-foot"><DisabledAction>版本历史</DisabledAction></footer>
      </section>
    </div>
  </div>;
}
