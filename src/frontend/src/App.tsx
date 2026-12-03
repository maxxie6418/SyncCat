import { useState } from 'react';
import { WindowChrome } from './WindowChrome';
import type { Page } from './layout';
import { useTrafficHistory } from './EngineActivity';
import { Overview } from './Overview';
import { DevicesView } from './DevicesView';
import { Sidebar } from './Sidebar';
import { SpacesView } from './SpacesView';
import { useWorkspace } from './useWorkspace';

export function App() {
  const [page, setPage] = useState<Page>('overview');
  const [selected, setSelected] = useState<string | null>(null);
  const data = useWorkspace();
  const { snapshot, pending, desktopConnected } = data;
  const samples = useTrafficHistory(snapshot);
  const unavailable = snapshot?.engineState === 'unavailable';

  function showSpaces(id?: string) {
    setSelected(id ?? null);
    setPage('spaces');
  }

  return <div className="app-shell">
    <WindowChrome desktop={desktopConnected} appVersion={snapshot?.appVersion} engineVersion={snapshot?.expectedEngineVersion} reportError={data.reportError} />
    <div className="app-body">
      <Sidebar ws={data} page={page} navigate={setPage} />
      <main key={page} className={page === 'spaces' ? 'main-content is-flush' : 'main-content'}>
        {page === 'overview' ? <Overview ws={data} open={showSpaces} samples={samples} /> :
          page === 'devices' ? <DevicesView ws={data} /> : <SpacesView ws={data} selectedId={selected} onSelect={setSelected} />}
      </main>
    </div>
    <div className="notification-stack">
      {data.problem ? <div className="feedback error" role="alert"><span>{data.problem}</span>
        <button className="btn" disabled={Boolean(pending)} onClick={() => void (unavailable ? data.restart() : data.refresh())}>
          {unavailable ? '重启引擎' : '重试连接'}
        </button>
      </div> : null}
      {pending ? <div className="live-feedback" role="status">{pending}</div> : null}
      {data.notices.map(item => <div key={item.id} className={item.error ? 'feedback error' : 'live-feedback'} role={item.error ? 'alert' : 'status'}>{item.text}</div>)}
    </div>
  </div>;
}
