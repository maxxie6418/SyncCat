import { useCallback, useState } from 'react';
import { Blank, Card } from './ui';
import type { Workspace } from './useWorkspace';
import { Directory, ServerFiles } from './web/FilesPage';
import './browser.css';

export function BrowserView({ ws, selectedId }: { ws: Workspace; selectedId: string | null }) {
  const [picked, setPicked] = useState(selectedId);
  const { snapshot } = ws;
  const ready = snapshot?.engineState === 'ready';
  const spaces = ready ? snapshot.spaces : [];
  const space = spaces.find(item => item.id === picked) ?? spaces[0];
  const open = ws.open;
  const spaceId = space?.id;
  const openLocal = useCallback(() => { if (spaceId) void open(spaceId); }, [open, spaceId]);

  return <section className="browser-view">
    <header className="page-header">
      <h1>内容浏览</h1>
      {space && <select className="setting-select" aria-label="同步空间" value={space.id} onChange={event => setPicked(event.target.value)}>
        {spaces.map(item => <option key={item.id} value={item.id}>{item.label || item.id}</option>)}
      </select>}
    </header>
    {space && ws.web ? <ServerFiles key={space.id} spaceId={space.id} />
      : space && ws.desktopConnected ? <Directory key={space.id} space={space.id} writable openLocal={openLocal} />
        : <Card title="同步空间"><Blank title={space ? '等待桌面客户端接入' : ready ? '暂无可浏览空间' : '等待读取同步空间'} /></Card>}
  </section>;
}
