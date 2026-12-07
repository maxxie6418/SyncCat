import { useState } from 'react';
import { Blank, Card } from './ui';
import type { Workspace } from './useWorkspace';
import { Directory, ServerFiles } from './web/FilesPage';
import './browser.css';

export function BrowserView({ ws, selectedId, initialPath, showRecovery }: {
  ws: Workspace; selectedId: string | null; initialPath?: string;
  showRecovery: (space: string, view: 'conflicts' | 'versions', path: string) => void;
}) {
  const [picked, setPicked] = useState(selectedId);
  const { snapshot } = ws;
  const ready = snapshot?.engineState === 'ready';
  const spaces = ready ? snapshot.spaces : [];
  const space = spaces.find(item => item.id === picked) ?? spaces[0];
  const target = space?.id === selectedId ? initialPath : undefined;

  return <section className="browser-view">
    <header className="page-header">
      <h1>内容浏览</h1>
      {space && <select className="setting-select" aria-label="同步空间" value={space.id} onChange={event => setPicked(event.target.value)}>
        {spaces.map(item => <option key={item.id} value={item.id}>{item.label || item.id}</option>)}
      </select>}
    </header>
    {space && ws.web ? <ServerFiles key={space.id} spaceId={space.id} initialPath={target} copyPath={ws.copyValue} showRecovery={showRecovery} />
      : space && ws.desktopConnected ? <Directory key={space.id} space={space.id} writable local initialPath={target} copyPath={ws.copyValue} />
        : <Card title="同步空间"><Blank title={space ? '等待桌面客户端接入' : ready ? '暂无可浏览空间' : '等待读取同步空间'} /></Card>}
  </section>;
}
