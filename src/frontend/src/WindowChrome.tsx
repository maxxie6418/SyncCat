import { useNodeRole } from './NodeRole';
import { useEffect, useState } from 'react';
import { getCurrentWindow } from '@tauri-apps/api/window';
import { StatusLogo } from './StatusLogo';
import type { NodeStatus } from './model';
import './window-chrome.css';

interface ChromeProps {
  health: NodeStatus;
  desktop: boolean;
  web?: boolean;
  toolbar?: React.ReactNode;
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
    <button type="button" className="caption-button" title="最小化到托盘" aria-label="最小化到托盘" onClick={toTray}><svg viewBox="0 0 12 12" aria-hidden="true"><path d="M1 6.5h10" /></svg></button>
    <button type="button" className="caption-button" title={sizeLabel} aria-label={sizeLabel} onClick={toggleSize}><svg viewBox="0 0 12 12" aria-hidden="true">
      {maximized ? <path d="M4 3V1.5h6.5V8H9M1.5 4h7v6.5h-7z" /> : <rect x="1.5" y="1.5" width="9" height="9" />}
    </svg></button>
    <button type="button" className="caption-button caption-close" title="关闭至托盘" aria-label="关闭至托盘" onClick={toTray}><svg viewBox="0 0 12 12" aria-hidden="true"><path d="m1.5 1.5 9 9m0-9-9 9" /></svg></button>
  </div>;
}

export function WindowChrome({ health, desktop, web, toolbar, appVersion, engineVersion, reportError }: ChromeProps) {
  const { label: roleLabel } = useNodeRole(!!web, !!web || desktop);
  // Tauri matches the exact element under the pointer when handling native title-bar gestures.
  const dragRegion = { 'data-tauri-drag-region': desktop ? '' : undefined };
  return <header className="window-chrome" {...dragRegion}>
    <div className="chrome-left" {...dragRegion}>
      <StatusLogo health={health} {...dragRegion} />
      <div className="app-brand" {...dragRegion}>
        <strong className="app-name" {...dragRegion}>SyncCat</strong>
        {appVersion ? <span className="chrome-version mono" title={`SyncCat ${appVersion}`} {...dragRegion}>{/^\d/.test(appVersion) ? `v${appVersion}` : appVersion}</span> : null}
        {engineVersion ? <span className="chrome-version chrome-engine mono" title={`锁定的 Syncthing 版本 ${engineVersion}`} {...dragRegion}>ST {engineVersion}</span> : null}
        <span className="chrome-mode">{desktop || web ? roleLabel : '网页预览'}</span>
      </div>
    </div>
    {desktop ? <WindowControls reportError={reportError} /> : toolbar && <div className="chrome-toolbar">{toolbar}</div>}
  </header>;
}
