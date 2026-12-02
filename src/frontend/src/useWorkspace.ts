import { useCallback, useEffect, useRef, useState } from 'react';
import type { Snapshot, Space } from './model';
import { desktop, desktopConnected } from './runtime';

function messageOf(error: unknown) {
  return error instanceof Error ? error.message : String(error);
}

interface Notice {
  id: number;
  text: string;
  error: boolean;
  expiresAt: number;
}

const noticeDuration = 3600;
const maxNotices = 3;
type OperationResult = { ok: true; snapshot: Snapshot | null } | { ok: false; error: string };

export function useWorkspace() {
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
  const [readError, setReadError] = useState('');
  const [notices, setNotices] = useState<Notice[]>([]);
  const nextNotice = useRef(0);
  const [pending, setPending] = useState('');
  const busy = useRef(false);
  const polling = useRef(false);
  const revision = useRef(0);
  const unavailable = snapshot?.engineState === 'unavailable';
  const problem = readError || snapshot?.error || (unavailable ? '无法连接本机受管引擎。' : '');
  const capacity = maxNotices - Number(Boolean(problem)) - Number(Boolean(pending));

  const notify = useCallback((text: string, error = false) => {
    const notice = { id: ++nextNotice.current, text, error, expiresAt: Date.now() + noticeDuration };
    setNotices(items => [...items, notice].slice(-maxNotices));
  }, []);
  const reportError = useCallback((text: string) => notify(text, true), [notify]);

  useEffect(() => {
    if (notices.length > capacity) {
      setNotices(items => items.slice(-capacity));
      return;
    }
    const oldest = notices[0];
    if (!oldest) return;
    const timer = window.setTimeout(() => {
      setNotices(items => items.filter(item => item.id !== oldest.id));
    }, Math.max(0, oldest.expiresAt - Date.now()));
    return () => window.clearTimeout(timer);
  }, [capacity, notices]);

  const read = useCallback(async (generation: number) => {
    try {
      const current = await desktop.snapshot();
      if (generation !== revision.current) return;
      setSnapshot(current);
      setReadError('');
    } catch (error) {
      if (generation !== revision.current) return;
      setReadError(messageOf(error));
      setSnapshot(null);
    }
  }, []);

  const refresh = useCallback(async () => {
    if (!desktopConnected || busy.current) return;
    busy.current = true;
    setPending('刷新中');
    try {
      await read(++revision.current);
    } finally {
      busy.current = false;
      setPending('');
    }
  }, [read]);

  useEffect(() => { void refresh(); }, [refresh]);
  const engineState = snapshot?.engineState;
  useEffect(() => {
    if (!desktopConnected || (engineState !== 'ready' && engineState !== 'starting')) return;
    let timer: number | undefined;
    async function poll() {
      if (document.hidden || busy.current || polling.current) return;
      polling.current = true;
      try { await read(revision.current); }
      finally { polling.current = false; }
    }
    function schedule() {
      window.clearInterval(timer);
      if (!document.hidden) timer = window.setInterval(poll, engineState === 'starting' ? 1500 : 5000);
    }
    function visibilityChanged() {
      schedule();
      if (!document.hidden) void poll();
    }
    schedule();
    document.addEventListener('visibilitychange', visibilityChanged);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', visibilityChanged);
    };
  }, [engineState, read]);

  async function run(label: string, execute: () => Promise<Snapshot | 'cancelled' | null>, success: string, inlineErrors = false): Promise<OperationResult> {
    if (!desktopConnected) return { ok: false, error: '请先连接桌面服务。' };
    if (busy.current) return { ok: false, error: '另一项操作正在进行，请稍后再试。' };
    busy.current = true;
    const generation = ++revision.current;
    setPending(label);
    try {
      const updated = await execute();
      if (updated === 'cancelled') return { ok: false, error: '' };
      if (updated) {
        setSnapshot(updated);
        setReadError('');
      }
      notify(success);
      return { ok: true, snapshot: updated };
    } catch (error) {
      const message = messageOf(error);
      if (!inlineErrors) reportError(message);
      await read(generation);
      return { ok: false, error: message };
    } finally {
      busy.current = false;
      setPending('');
    }
  }

  async function copyValue(value: string, label: string) {
    if (!value) return;
    try {
      await navigator.clipboard.writeText(value);
      notify('已复制' + label + '。');
    } catch {
      reportError('复制失败，请检查系统剪贴板访问权限。');
    }
  }

  return {
    snapshot, readError, problem, notices: notices.slice(-capacity), pending, refresh, desktopConnected, copyValue,
    copyDeviceId: () => copyValue(snapshot?.deviceId ?? '', '本机 Device ID'), reportError,
    add: () => run('选择本地目录', desktop.add, '已读取所选目录的空间配置。'),
    restart: () => run('正在启动引擎', desktop.restart, '已重新读取引擎状态。'),
    open: (id: string) => run('正在打开目录', () => desktop.open(id), '已打开本地目录。'),
    scan: (id: string) => run('正在请求扫描', () => desktop.scan(id), '已提交扫描请求。'),
    rename: (id: string, label: string) => run('正在修改空间名称', () => desktop.rename(id, label), '空间名称已更新。', true),
    remove: (id: string) => run('正在解除同步', () => desktop.remove(id), '已解除同步，本地文件已保留。', true),
    togglePause: (space: Space) => run(space.paused ? '正在恢复' : '正在暂停',
      () => desktop.setPaused(space.id, !space.paused), space.paused ? '已恢复此空间。' : '已暂停此空间。'),
  };
}

export type Workspace = ReturnType<typeof useWorkspace>;
