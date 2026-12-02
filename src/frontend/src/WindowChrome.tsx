import { useEffect, useState } from 'react';
import { getCurrentWindow } from '@tauri-apps/api/window';
import logo from './assets/synccat-logo.svg';
import './window-chrome.css';

interface ChromeProps {
  desktop: boolean;
  appVersion?: string;
  engineVersion?: string;
  reportError: (message: string) => void;
}

function WindowControls({ reportError }: Pick<ChromeProps, 'reportError'>) {
  const [maximized, setMaximized] = useState(false);

  useEffect(() => {
    const nativeWindow = getCurrentWindow();
    let disposed = false;
    let revision = 0;
    let resizeTimer: number | undefined;
    let unlisten: (() => void) | undefined;

    async function readMaximized() {
      const current = ++revision;
      try {
        const value = await nativeWindow.isMaximized();
        if (!disposed && current === revision) setMaximized(value);
      } catch {
        if (!disposed) reportError('无法读取窗口状态。');
      }
    }

    async function subscribe() {
      try {
        const stop = await nativeWindow.onResized(() => {
          window.clearTimeout(resizeTimer);
          resizeTimer = window.setTimeout(readMaximized, 50);
        });
        if (disposed) { stop(); return; }
        unlisten = stop;
        await readMaximized();
      } catch {
        if (!disposed) reportError('无法监听窗口大小变化。');
      }
    }

    void subscribe();
    return () => {
      disposed = true;
      window.clearTimeout(resizeTimer);
      unlisten?.();
    };
  }, [reportError]);

  function toTray() {
    void getCurrentWindow().close().catch(() => reportError('无法将窗口收起到托盘。'));
  }
  function toggleSize() {
    void getCurrentWindow().toggleMaximize().catch(() => reportError('无法切换窗口大小。'));
  }
  const sizeLabel = maximized ? '还原' : '最大化';
  return <div className="win-controls" role="group" aria-label="窗口控制">
    <button type="button" className="win-btn" title="最小化到托盘" aria-label="最小化到托盘" onClick={toTray}>—</button>
    <button type="button" className="win-btn" title={sizeLabel} aria-label={sizeLabel} onClick={toggleSize}>{maximized ? '❐' : '□'}</button>
    <button type="button" className="win-btn" title="关闭至托盘" aria-label="关闭至托盘" onClick={toTray}>✕</button>
  </div>;
}

export function WindowChrome({ desktop, appVersion, engineVersion, reportError }: ChromeProps) {
  // Tauri matches the exact element under the pointer when handling native title-bar gestures.
  const dragRegion = { 'data-tauri-drag-region': desktop ? '' : undefined };
  return <header className="window-chrome" {...dragRegion}>
    <div className="chrome-left" {...dragRegion}>
      <img className="app-logo" src={logo} alt="" draggable={false} {...dragRegion} />
      <div className="app-brand" {...dragRegion}>
        <strong className="app-name" {...dragRegion}>SyncCat</strong>
        {appVersion ? <span className="ver-chip" title={`SyncCat ${appVersion}`} {...dragRegion}>{/^\d/.test(appVersion) ? `v${appVersion}` : appVersion}</span> : null}
        {engineVersion ? <span className="st-ver-chip" title={`锁定的 Syncthing 版本 ${engineVersion}`} {...dragRegion}>ST {engineVersion}</span> : null}
        <span className="mode-pill" {...dragRegion}>{desktop ? '桌面端' : '网页预览'}</span>
      </div>
    </div>
    {desktop ? <WindowControls reportError={reportError} /> : null}
  </header>;
}
