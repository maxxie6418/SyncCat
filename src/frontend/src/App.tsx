import { useLayoutEffect, useState } from 'react';
import type { ReactNode } from 'react';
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
import { FilesPage } from './web/FilesPage';
import { ActivityPage } from './web/ActivityPage';
import { RecoveryPage } from './web/RecoveryPage';
import { BackupPage, ExtensionsPage } from './web/BackupPage';

export function App({ web = false, toolbar }: { web?: boolean; toolbar?: ReactNode }) {
  const [page, setPage] = useState<Page>('overview');
  const [selected, setSelected] = useState<string | null>(null);
  const [destination, setDestination] = useState<{ invites?: boolean; create?: boolean; pairing?: boolean; exitDevice?: string; queue?: boolean }>({});
  const [theme, setTheme] = useState<Theme>(() => {
    try {
      const stored = localStorage.getItem('synccat.theme');
      if (stored === 'light' || stored === 'dark') return stored;
    } catch { /* System colors still work when browser storage is unavailable. */ }
    return 'system';
  });
  const data = useWorkspace(web);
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
      showPairing={() => showDevices({ pairing: true })} samples={samples}
      showQueue={web ? () => { setDestination({ queue: true }); setPage('activity'); } : undefined} />,
    spaces: <SpacesView ws={data} selectedId={selected} onSelect={setSelected} focusInvitations={destination.invites} startCreating={destination.create}
      openBrowser={id => { setSelected(id); navigate('browser'); }} />,
    network: <NetworkView ws={data} samples={samples} openExit={id => showDevices({ exitDevice: id })} />,
    browser: web ? <FilesPage ws={data} selectedId={selected} /> : <BrowserView ws={data} selectedId={selected} />,
    devices: <DevicesView ws={data} showPairing={destination.pairing} exitDevice={destination.exitDevice} />,
    developer: <DeveloperTools ws={data} />,
    diagnostics: <DeveloperTools ws={data} />,
    activity: <ActivityPage ws={data} queue={destination.queue} recover={id => { setSelected(id); navigate('recovery'); }} />,
    recovery: <RecoveryPage ws={data} target={selected} />,
    backup: <BackupPage ws={data} />,
    extensions: <ExtensionsPage ws={data} navigate={navigate} />,
    settings: <SettingsView ws={data} theme={theme} setTheme={setTheme} openDeveloperTools={() => navigate(web ? 'diagnostics' : 'developer')} />,
  };

  return <div className={web ? 'app-shell home-lab' : 'app-shell'}>
    <WindowChrome desktop={desktopConnected} web={web} appVersion={snapshot?.appVersion} engineVersion={snapshot?.expectedEngineVersion} reportError={data.reportError} toolbar={toolbar} />
    <div className="app-body">
      <Sidebar ws={data} page={page} navigate={navigate} />
      <main key={page} className={page === 'spaces' || page === 'browser' && !web ? 'main-content is-flush' : 'main-content'}>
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
