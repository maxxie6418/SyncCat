import { lazy, Suspense, useEffect, useLayoutEffect, useMemo, useReducer, useState } from 'react';
import { listen } from '@tauri-apps/api/event';
import type { ReactNode } from 'react';
import { WindowChrome } from './WindowChrome';
import type { Page } from './layout';
import { isCurrentExitObservation, type ExitCheck } from './model';
import { useTrafficHistory } from './EngineActivity';
import { Overview } from './Overview';
import './devices.css';
import { DeveloperTools } from './DeveloperTools';
import { GlobalSearch } from './GlobalSearch';
import { FirstRunGuide } from './FirstRunGuide';
import { Sidebar } from './Sidebar';
import './spaces.css';
import { NetworkView } from './NetworkView';
import { leaveNote } from './PrivateNote';
import './browser.css';
import { FileDrafts } from './FileDrafts';
import { SettingsView } from './SettingsView';
import type { Theme } from './SettingsView';
import { useConflicts } from './useConflicts';
import { useWorkspace } from './useWorkspace';
import { desktop } from './runtime';
import { JoinLinkInvite } from './LinkInvites';
import { PeerActions, PeerSessions, type PeerView } from './PeerSessions';
import { ActivityPage } from './web/ActivityPage';
import { BackupPage, ExtensionsPage } from './web/BackupPage';

// Load the shared styles up front so a page visit cannot change the cascade
// on another page. Only the selected page requests its local JS bundle.
function usePageComponents(web: boolean) {
  const [attempt, retry] = useReducer(n => n + 1, 0);
  return useMemo(() => {
    // React.lazy caches a rejection. Recreate loaders on explicit retry,
    // retaining the workspace and open drafts even if a file is unavailable.
    const failed = () => ({ default: () => <section className="card" role="alert">
      <h2>无法加载此页面</h2>
      <p>{web ? '请检查与节点的连接。若节点刚更新，请先保存其他页面的草稿，再刷新网页。'
        : '请检查本机安装文件是否完整。若仍无法打开，请先保存其他页面的草稿，再重启 SyncCat。'}</p>
      <button type="button" className="btn" onClick={retry}>重试加载</button>
    </section> });
    return {
      DevicesView: lazy(() => import('./DevicesView').then(m => ({ default: m.DevicesView })).catch(failed)),
      SpacesView: lazy(() => import('./SpacesView').then(m => ({ default: m.SpacesView })).catch(failed)),
      BrowserView: lazy(() => import('./BrowserView').then(m => ({ default: m.BrowserView })).catch(failed)),
      RecoveryPage: lazy(() => import('./web/RecoveryPage').then(m => ({ default: m.RecoveryPage })).catch(failed)),
      CloudView: import.meta.env.MODE === 'web' ? null : lazy(() => import('./cloud/CloudView').catch(failed)),
    };
  }, [web, attempt]);
}

export function App({ web = false, toolbar, sessionAction, initialInvite }: { web?: boolean; toolbar?: ReactNode; sessionAction?: ReactNode; initialInvite?: string }) {
  const { DevicesView, SpacesView, BrowserView, RecoveryPage, CloudView } = usePageComponents(web);
  const [page, switchPage] = useState<Page>(initialInvite ? 'spaces' : 'overview');
  function setPage(next: Page) { leaveNote(() => switchPage(next)); }
  useEffect(() => {
    const settings = () => setPage('settings');
    const spaces = () => setPage('spaces');
    const devices = () => showDevices({});
    window.addEventListener('synccat:node-devices', devices);
    window.addEventListener('synccat:role-settings', settings);
    window.addEventListener('synccat:role-spaces', spaces);
    return () => {
      window.removeEventListener('synccat:role-settings', settings);
      window.removeEventListener('synccat:role-spaces', spaces);
      window.removeEventListener('synccat:node-devices', devices);
    };
  });
  const [invite, setInvite] = useState<string | null>(initialInvite ?? null);
  const [inviteRevision, setInviteRevision] = useState(0);
  const [peerView, setPeerView] = useState<PeerView>();
  const [selected, setSelected] = useState<string | null>(null);
  const [searching, setSearching] = useState(false);
  const [guideOpen, setGuideOpen] = useState<boolean | undefined>(() => {
    try { return localStorage.getItem('synccat.firstRunDismissed') ? false : undefined; }
    catch { return undefined; }
  });
  const [exitRecords, setExitRecords] = useState<Record<string, ExitCheck | undefined>>({});
  const [spaceNavigation, setSpaceNavigation] = useState(0);
  const [deviceNavigation, setDeviceNavigation] = useState(0);
  const [destination, setDestination] = useState<{
    invites?: boolean; create?: boolean; pairing?: boolean; exitDevice?: string; queue?: boolean; activitySpace?: string; file?: string;
    recoveryView?: 'conflicts' | 'versions';
    recoveryPath?: string;
    deviceDetails?: string;
    joinedSpace?: string;
    activityPath?: string;
    activityAction?: string;
    topology?: boolean;
  }>({});
  const [theme, setTheme] = useState<Theme>(() => {
    try {
      const stored = localStorage.getItem('synccat.theme');
      if (stored === 'light' || stored === 'dark') return stored;
    } catch { /* System colors still work when browser storage is unavailable. */ }
    return 'system';
  });
  const data = useWorkspace(web);
  const conflictNotices = useConflicts(data, '', web || page === 'overview');
  const { snapshot, pending, desktopConnected } = data;
  const samples = useTrafficHistory(snapshot);

  useEffect(() => {
    // A disconnected device, a changed route or a sampling gap must not revive a previous verdict.
    setExitRecords(previous => {
      let next = previous;
      for (const [id, record] of Object.entries(previous)) {
        const device = snapshot?.devices?.find(item => item.id === id);
        if (snapshot?.engineState === 'ready' && device && isCurrentExitObservation(record, device, snapshot.observation)) continue;
        if (next === previous) next = { ...previous };
        delete next[id];
      }
      return next;
    });
  }, [snapshot]);
  const unavailable = snapshot?.engineState === 'unavailable';
  const showGuide = !web && desktopConnected && (guideOpen ?? (snapshot?.engineState === 'ready' && !snapshot.spaces.length && snapshot.devices?.length === 0));

  useEffect(() => {
    if (showGuide && guideOpen === undefined) setGuideOpen(true);
  }, [showGuide, guideOpen]);

  useEffect(() => {
    function openSearch(event: KeyboardEvent) {
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k' && !event.shiftKey && !event.altKey) {
        event.preventDefault();
        if (!document.querySelector('dialog[open], [aria-modal="true"]')) setSearching(true);
      }
    }
    window.addEventListener('keydown', openSearch);
    return () => window.removeEventListener('keydown', openSearch);
  }, []);

  useEffect(() => {
    if (web || !desktopConnected) return;
    let active = true;
    async function takeLink() {
      try {
        const link = await desktop.takeInviteLink();
        if (!active || !link) return;
        setInvite(link);
        setInviteRevision(current => current + 1);
        setPage('spaces');
      } catch { /* The clipboard import still works without event delivery. */ }
    }
    const listening = listen('invite-open', () => void takeLink());
    void listening.then(takeLink, takeLink);
    return () => {
      active = false;
      void listening.then(unlisten => unlisten(), () => {});
    };
  }, [desktopConnected, web]);

  useEffect(() => {
    if (web || !desktopConnected) return;
    let active = true;
    async function takeSpace() {
      const id = await desktop.takeTrayDestination();
      if (!active || !id) return;
      setSelected(id);
      setSpaceNavigation(current => current + 1);
      setDestination({});
      setPage('spaces');
    }
    const read = () => void takeSpace().catch(() => {});
    const listening = listen('tray-open-space', read);
    void listening.then(read, read);
    return () => {
      active = false;
      void listening.then(unlisten => unlisten(), () => {});
    };
  }, [desktopConnected, web]);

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
    setSpaceNavigation(current => current + 1);
    setSelected(id ?? null);
    setDestination({ invites });
    setPage('spaces');
  }

  function showDevices(target: typeof destination) {
    setDeviceNavigation(current => current + 1);
    setDestination(target);
    setPage('devices');
  }

  function startSpace() { setDestination({ create: true }); setPage('spaces'); }
  function showRecovery(id: string, recoveryView: 'conflicts' | 'versions', recoveryPath?: string) {
    setSelected(id);
    setDestination({ recoveryView, recoveryPath });
    setPage('recovery');
  }
  function showConflict(notice: { space: string; path: string }) {
    showRecovery(notice.space, 'conflicts', notice.path);
  }
  function dismissGuide() {
    setGuideOpen(false);
    try { localStorage.setItem('synccat.firstRunDismissed', '1'); } catch { /* Keep the current window preference. */ }
  }

  const views = {
    overview: <Overview openBrowser={id => { setSelected(id); navigate('browser'); }} conflictNotices={conflictNotices} search={() => setSearching(true)} ws={data} open={showSpaces} createSpace={startSpace}
      showNetwork={() => { setDestination({ topology: true }); setPage('network'); }}
      showPairing={() => showDevices({ pairing: true })} samples={samples}
      guide={showGuide ? <FirstRunGuide ws={data} create={startSpace} pair={() => showDevices({ pairing: true })}
        network={() => showDevices({})} share={showSpaces} dismiss={dismissGuide} /> : undefined}
      showActivity={() => navigate('activity')}
      showConflict={showConflict}
      showQueue={activitySpace => { setDestination({ queue: true, activitySpace }); setPage('activity'); }} />,
    spaces: <SpacesView showConflict={showConflict} key={spaceNavigation} ws={data} selectedId={selected} onSelect={setSelected} focusInvitations={destination.invites} startCreating={destination.create}
      joinedSpace={destination.joinedSpace} openDevice={id => showDevices(id ? { deviceDetails: id } : { pairing: true })}
      openQueue={activitySpace => { setDestination({ queue: true, activitySpace }); setPage('activity'); }}
      onJoinLink={() => { setInvite(''); setInviteRevision(current => current + 1); }}
      openBrowser={id => { setSelected(id); navigate('browser'); }}
      openActivity={(activitySpace, activityAction, activityPath) => { setDestination({ activitySpace, activityAction, activityPath }); setPage('activity'); }} />,
    network: <NetworkView ws={data} samples={samples} initialTopology={destination.topology} exitRecords={exitRecords} openExit={id => showDevices({ exitDevice: id })} />,
    browser: <BrowserView ws={data} selectedId={selected} onSelect={setSelected} initialPath={destination.file} showRecovery={showRecovery} />,
    cloud: web || !CloudView ? null : <CloudView />,
    devices: <DevicesView key={deviceNavigation} ws={data} samples={samples} showPairing={destination.pairing} openSpace={showSpaces}
      exitDevice={destination.exitDevice} initialDevice={destination.deviceDetails}
      exitRecords={exitRecords} saveExitRecord={(id, record) => setExitRecords(current => ({ ...current, [id]: record }))} />,
    diagnostics: <DeveloperTools ws={data} />,
    activity: <ActivityPage key={JSON.stringify([destination.activitySpace, destination.activityPath, destination.activityAction, destination.queue])}
      ws={data} queue={destination.queue} initialSpace={destination.activitySpace} initialPath={destination.activityPath} initialAction={destination.activityAction} openSpace={showSpaces}
      recover={showRecovery}
      openFile={(id, file) => { setSelected(id); setDestination({ file }); setPage('browser'); }} />,
    recovery: <RecoveryPage refreshConflicts={conflictNotices.refresh} ws={data} target={selected} initialView={destination.recoveryView} initialPath={destination.recoveryPath} />,
    backup: <BackupPage ws={data} />,
    extensions: <ExtensionsPage ws={data} navigate={navigate} />,
    settings: <SettingsView sessionAction={sessionAction} ws={data} theme={theme} setTheme={setTheme} openDiagnostics={() => navigate('diagnostics')}
      showGuide={() => { setGuideOpen(true); navigate('overview'); }} />,
  };

  return <div className={web ? 'app-shell home-lab' : 'app-shell'}>
    {searching ? <GlobalSearch ws={data} close={() => setSearching(false)} openPage={navigate} openSpace={showSpaces}
      openDevice={deviceDetails => showDevices({ deviceDetails })}
      openActivity={(activitySpace, activityPath) => { setDestination({ activitySpace, activityPath }); setPage('activity'); }} /> : null}
    <WindowChrome health={data.health} desktop={desktopConnected} web={web} appVersion={snapshot?.appVersion} engineVersion={snapshot?.expectedEngineVersion} reportError={data.reportError} toolbar={toolbar} />
    <div className="app-body">
      <Sidebar conflicts={conflictNotices.value} ws={data} page={page} navigate={navigate} />
      <FileDrafts web={web} snapshot={snapshot} reportError={data.reportError}>
        <main key={page} className={page === 'spaces' || page === 'browser' ? 'main-content is-flush' : 'main-content'}>
          <PeerActions.Provider value={snapshot?.peerSessions ? setPeerView : null}>
            <Suspense fallback={<p role="status" className="muted">正在加载页面…</p>}>{views[page]}</Suspense>
          </PeerActions.Provider>
        </main>
      </FileDrafts>
    </div>
    {peerView && <PeerSessions ws={data} initial={peerView} close={() => setPeerView(undefined)} />}
    {invite !== null ? <JoinLinkInvite key={inviteRevision} initial={invite} ws={data} onClose={() => setInvite(null)}
      onJoined={id => {
        setInvite(null);
        setSelected(id);
        setDestination({ joinedSpace: id });
        setSpaceNavigation(current => current + 1);
        setPage('spaces');
        void data.refresh();
      }} /> : null}
    <div className="notification-stack">
      {data.problem ? <div className="feedback error" role="alert"><span>{data.problem}</span>
        <button className="btn" disabled={Boolean(pending)} onClick={() => void (unavailable ? data.restart() : data.refresh())}>
          {unavailable ? '重启引擎' : '重试连接'}
        </button>
      </div> : null}
      {pending ? <div className="live-feedback" role="status"><span>{pending}</span></div> : null}
      {data.notices.map(item => <div key={item.id} className={item.error ? 'feedback error' : 'live-feedback'} role={item.error ? 'alert' : 'status'}><span>{item.text}</span></div>)}
    </div>
  </div>;
}
