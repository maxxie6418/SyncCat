import { useLayoutEffect, useState } from 'react';
import { WindowChrome } from './WindowChrome';
import type { Page } from './layout';
import { useTrafficHistory } from './EngineActivity';
import { Overview } from './Overview';
import { DevicesView } from './DevicesView';
import { DeveloperTools } from './DeveloperTools';
import { Sidebar } from './Sidebar';
import { SpacesView } from './SpacesView';
import { NetworkView } from './NetworkView';
import { BrowserView } from './BrowserView';
import { SettingsView } from './SettingsView';
import type { Theme } from './SettingsView';
import { useWorkspace } from './useWorkspace';

export function App() {
  const [page, setPage] = useState<Page>('overview');
  const [selected, setSelected] = useState<string | null>(null);
  const [destination, setDestination] = useState<{ invites?: boolean; create?: boolean; pairing?: boolean; exitDevice?: string }>({});
  const [theme, setTheme] = useState<Theme>(() => {
    try {
      const stored = localStorage.getItem('synccat.theme');
      if (stored === 'light' || stored === 'dark') return stored;
    } catch { /* System colors still work when browser storage is unavailable. */ }
    return 'system';
  });
  const data = useWorkspace();
  const { snapshot, pending, desktopConnected } = data;
  const samples = useTrafficHistory(snapshot);
  const unavailable = snapshot?.engineState === 'unavailable';

  useLayoutEffect(() => {
    const dark = window.matchMedia('(prefers-color-scheme: dark)');
    function applyTheme() {
      document.documentElement.dataset.theme = theme === 'system' ? dark.matches ? 'dark' : 'light' : theme;
    }
    applyTheme();
    if (theme === 'system') dark.addEventListener('change', applyTheme);
    try { localStorage.setItem('synccat.theme', theme); } catch { /* Keep the current window preference. */ }
    return () => dark.removeEventListener('change', applyTheme);
  }, [theme]);

  function navigate(next: Page) {
    if (next !== page) {
      setDestination({});
      setPage(next);
    }
  }

  function showSpaces(id?: string, invites = false) {
    setSelected(id ?? null);
    setDestination({ invites });
    setPage('spaces');
  }

  function showDevices(target: typeof destination) {
    setDestination(target);
    setPage('devices');
  }

  const views = {
    overview: <Overview ws={data} open={showSpaces} createSpace={() => { setDestination({ create: true }); setPage('spaces'); }}
      showPairing={() => showDevices({ pairing: true })} samples={samples} />,
    spaces: <SpacesView ws={data} selectedId={selected} onSelect={setSelected} focusInvitations={destination.invites} startCreating={destination.create} />,
    network: <NetworkView ws={data} samples={samples} openExit={id => showDevices({ exitDevice: id })} />,
    browser: <BrowserView ws={data} selectedId={selected} />,
    devices: <DevicesView ws={data} showPairing={destination.pairing} exitDevice={destination.exitDevice} />,
    developer: <DeveloperTools ws={data} />,
    settings: <SettingsView ws={data} theme={theme} setTheme={setTheme} openDeveloperTools={() => navigate('developer')} />,
  };

  return <div className="app-shell">
    <WindowChrome desktop={desktopConnected} appVersion={snapshot?.appVersion} engineVersion={snapshot?.expectedEngineVersion} reportError={data.reportError} />
    <div className="app-body">
      <Sidebar ws={data} page={page} navigate={navigate} />
      <main key={page} className={page === 'spaces' || page === 'browser' ? 'main-content is-flush' : 'main-content'}>
        {views[page]}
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
