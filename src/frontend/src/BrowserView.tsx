import { useState } from 'react';
import { Blank, Card } from './ui';
import type { Workspace } from './useWorkspace';
import { Directory, ServerFiles } from './web/FilesPage';
import { useDrafts } from './FileDrafts';
import './browser.css';

export function BrowserView({ ws, selectedId, onSelect, initialPath, showRecovery }: {
  ws: Workspace; selectedId: string | null; onSelect: (id: string) => void; initialPath?: string;
  showRecovery: (space: string, view: 'conflicts' | 'versions', path: string) => void;
}) {
  const { files } = useDrafts();
  const latest = files.find(file => file.dirty);
  const [picked, setPicked] = useState({ id: selectedId ?? latest?.space, path: initialPath });
  const { snapshot } = ws;
  const ready = snapshot?.engineState === 'ready';
  const spaces = ready ? snapshot.spaces : [];
  const space = spaces.find(item => item.id === picked.id) ?? spaces[0];
  const target = space?.id === picked.id ? picked.path : undefined;

  function selectSpace(id: string) {
    if (id === space?.id) return;
    setPicked({ id, path: undefined });
    onSelect(id);
  }

  return <section className="browser-view">
    <header className="page-header">
      <h1>内容浏览</h1>
      {space && spaces.length > 1 && <nav aria-label="切换同步空间" className="browser-tabs">
        {spaces.map(item => <button key={item.id} type="button" aria-pressed={item.id === space.id}
          title={item.label || item.id} onClick={() => selectSpace(item.id)}>{item.label || item.id}</button>)}
      </nav>}
      {space && <select className="setting-select" aria-label="同步空间" value={space.id} onChange={event => selectSpace(event.target.value)}>
        {spaces.map(item => <option key={item.id} value={item.id}>{item.label || item.id}</option>)}
      </select>}
    </header>
    {space && ws.web ? <ServerFiles key={space.id} spaceId={space.id} initialPath={target} copyPath={ws.copyValue} showRecovery={showRecovery} />
      : space && ws.desktopConnected ? <Directory key={space.id} space={space.id} writable local localRoot={space.path} initialPath={target} copyPath={ws.copyValue} />
        : <Card title="同步空间"><Blank title={space ? '等待桌面客户端接入' : ready ? '暂无可浏览空间' : '等待读取同步空间'} />
          {latest && <p role="status">草稿已暂存于当前会话。连接恢复后将重新核对权限和文件版本。</p>}
        </Card>}
  </section>;
}
