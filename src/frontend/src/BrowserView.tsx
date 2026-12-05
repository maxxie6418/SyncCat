import { useState } from 'react';
import { Blank, Card, Icon } from './ui';
import type { Workspace } from './useWorkspace';
import { ServerFiles } from './web/FilesPage';
import './browser.css';

export function BrowserView({ ws, selectedId }: { ws: Workspace; selectedId: string | null }) {
  const [picked, setPicked] = useState(selectedId);
  const { snapshot } = ws;
  const ready = snapshot?.engineState === 'ready';
  const spaces = ready ? snapshot.spaces : [];
  const space = spaces.find(item => item.id === picked) ?? spaces[0];

  return <section className="browser-view">
    <header className="page-header">
      <h1>内容浏览</h1>
      {space && <select className="setting-select" aria-label="同步空间" value={space.id} onChange={event => setPicked(event.target.value)}>
        {spaces.map(item => <option key={item.id} value={item.id}>{item.label || item.id}</option>)}
      </select>}
    </header>
    {space ? ws.web ? <ServerFiles key={space.id} spaceId={space.id} /> : <Card title="空间目录"
      action={<button type="button" className="btn" disabled={!ws.desktopConnected || !!ws.pending} onClick={() => void ws.open(space.id)}>
        <Icon name="folder" />打开本机目录
      </button>}>
      <p className="mono browser-local-path">{space.path}</p>
    </Card> : <Card title="同步空间"><Blank title={ready ? '暂无可浏览空间' : '等待读取同步空间'} /></Card>}
  </section>;
}
