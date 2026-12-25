import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { getCurrentWindow } from '@tauri-apps/api/window';
import { Modal } from './Modal';
import type { Snapshot } from './model';
import { api } from './web/requests';
import { consoleURL, useResourceQuery } from './web/consoleState';

// One editor per file. Its original tag never changes, even when a fresh preview arrives.
export type Draft = {
  space: string; path: string; tag: string; text: string; dirty: boolean; conflict?: boolean;
};

type DraftStore = {
  setNoteGuard: (guard?: () => Promise<boolean>) => void;
  files: Draft[];
  protected: boolean;
  put: (draft: Draft) => void;
  drop: (draft: Draft) => void;
  revoke: (space: string) => void;
  setActiveSpace: (space?: string) => void;
};

const DraftContext = createContext<DraftStore | null>(null);
export function useDrafts() {
  const store = useContext(DraftContext);
  if (!store) throw new Error('文件编辑器未连接当前会话。');
  return store;
}

const leaving = 'synccat:leaving-session';
export function confirmLeavingSession() {
  return window.dispatchEvent(new Event(leaving, { cancelable: true }));
}

export function useFileAccess(space: string, watch: boolean) {
  const { revoke } = useDrafts();
  const url = consoleURL('files/access', { space });
  const read = useCallback(async (signal: AbortSignal) => {
    // Missing storage (including 404 on a temporarily unmounted root) is not
    // evidence of revocation. Query errors hide the editor without removing it.
    const result = await api<{ mode: 'read' | 'write' | 'hidden' }>(url, undefined, signal);
    if (result.mode === 'read' || result.mode === 'hidden') {
      if (!signal.aborted) revoke(space);
    } else if (result.mode !== 'write') {
      throw new Error('暂时无法确认空间访问权限。');
    }
    return result;
  }, [url, revoke, space]);
  const access = useResourceQuery(read, watch ? 5000 : undefined);
  return { ...access, url };
}

// A background space can lose permission while its editor is unmounted.
function WatchAccess({ space }: { space: string }) {
  useFileAccess(space, true);
  return null;
}

// Owned by the signed-in App, above page and workspace remounts. Never persist file contents.
export function FileDrafts({ children, web, snapshot, reportError }: {
  children: ReactNode; web: boolean; snapshot: Snapshot | null; reportError: (message: string) => void;
}) {
  const [files, setFiles] = useState<Draft[]>([]);
  const [activeSpace, setActiveSpace] = useState<string>();
  const dirty = files.some(file => file.dirty);
  const [noteGuard, setGuard] = useState<() => Promise<boolean>>();
  const setNoteGuard = useCallback((guard?: () => Promise<boolean>) => setGuard(() => guard), []);
  const editing = files.length > 0 || !!noteGuard;
  const [guarded, setGuarded] = useState(false);
  const [closing, setClosing] = useState(false);
  const releasing = useRef(Promise.resolve());
  const put = useCallback((draft: Draft) => {
    setFiles(current => [draft, ...current.filter(file => file.space !== draft.space || file.path !== draft.path)]);
  }, []);
  // A late save must not remove a newer edit made after navigating away and back.
  const drop = useCallback((draft: Draft) => setFiles(current => current.filter(file => file !== draft)), []);
  const revoke = useCallback((space: string) => {
    setFiles(current => current.some(file => file.space === space) ? current.filter(file => file.space !== space) : current);
  }, []);

  useEffect(() => {
    if (!web || typeof BroadcastChannel !== 'function') return;
    const channel = new BroadcastChannel('synccat-revoked');
    channel.onmessage = event => revoke(event.data);
    return () => channel.close();
  }, [revoke, web]);

  useLayoutEffect(() => {
    if (!editing || snapshot?.engineState !== 'ready' || snapshot.error || !Array.isArray(snapshot.spaces)) return;
    const spaces = new Set(snapshot.spaces.map(space => space.id));
    setFiles(current => current.some(file => !spaces.has(file.space)) ? current.filter(file => spaces.has(file.space)) : current);
  }, [editing, snapshot]);

  useLayoutEffect(() => {
    if (!dirty || !web) return;
    function unload(event: BeforeUnloadEvent) {
      event.preventDefault();
      event.returnValue = true;
    }
    function confirm(event: Event) {
      if (!window.confirm('当前会话有未保存的文件草稿。离开将丢弃这些修改，仍要离开吗？')) event.preventDefault();
    }
    window.addEventListener('beforeunload', unload);
    window.addEventListener(leaving, confirm);
    return () => {
      window.removeEventListener('beforeunload', unload);
      window.removeEventListener(leaving, confirm);
    };
  }, [dirty, web]);

  // Tauri vetoes native close while this listener exists. Remove it before requesting
  // a real close so the normal tray flow still destroys the window and its WebView.
  useLayoutEffect(() => {
    if (web || !editing) return;
    let active = true;
    const listening = getCurrentWindow().onCloseRequested(event => {
      event.preventDefault();
      if (!active) return;
      if (noteGuard) {
        void noteGuard().then(ok => { if (ok) setClosing(true); });
      } else setClosing(true);
    });
    void listening.then(() => { if (active) setGuarded(true); }, () => {
      if (active) {
        setFiles([]);
        reportError('无法保护关窗前的草稿，暂时不能编辑。');
      }
    });
    return () => {
      active = false;
      setGuarded(false);
      releasing.current = listening.then(stop => stop(), () => {});
    };
  }, [editing, noteGuard, reportError, web]);

  useEffect(() => {
    if (!closing || dirty) return;
    if (editing) { setFiles([]); return; }
    setClosing(false);
    void releasing.current.then(() => getCurrentWindow().close()).catch(() => reportError('无法将窗口收起到托盘。'));
  }, [closing, dirty, editing, reportError]);

  return <DraftContext.Provider value={{ setNoteGuard, files, put, drop, revoke, setActiveSpace, protected: web || guarded }}>
    {children}
    {web && snapshot?.engineState === 'ready' && [...new Set(files.map(file => file.space))].map(space =>
      space !== activeSpace && <WatchAccess key={space} space={space} />)}
    {closing && dirty && <Modal title="关闭至托盘" busy={false} onCancel={() => setClosing(false)}
      onSubmit={event => { event.preventDefault(); setFiles([]); }} actions={<>
        <button type="button" className="btn" data-dialog-focus onClick={() => setClosing(false)}>继续编辑</button>
        <button type="submit" className="btn">丢弃草稿并关闭</button>
      </>}>
      <p>还有未保存的文件草稿。关闭至托盘会丢弃本窗口中的所有草稿。</p>
    </Modal>}
  </DraftContext.Provider>;
}
