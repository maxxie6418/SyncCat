import { preference } from './nativePreferences';
import { useCallback, useEffect, useRef, useState } from 'react';
import { nodeStatus } from './model';
import type { Snapshot, Space, SpaceStorage, SyncMode } from './model';
import { desktop, desktopConnected } from './runtime';
import type { PeerRequest } from './runtime';
import { webCommands } from './web/requests';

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
type OperationResult<T extends Snapshot | null> = { ok: true; snapshot: T } | { ok: false; error: string };

// Expire the observation where it was received, even if the user changes pages.
export function useCurrentObservation<T>(value: T | null | undefined) {
  const [expired, setExpired] = useState<T | null | undefined>();
  useEffect(() => {
    if (!value) return;
    const expire = () => setExpired(value);
    const timer = window.setTimeout(expire, 15000);
    document.addEventListener('visibilitychange', expire);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', expire);
    };
  }, [value]);
  return !!value && expired !== value && !document.hidden;
}

export function useWorkspace(web = false) {
  const commands = web ? webCommands : desktop;
  const connected = web || desktopConnected;
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
  const currentObservation = useCurrentObservation(snapshot);
  const [readError, setReadError] = useState('');
  const [notices, setNotices] = useState<Notice[]>([]);
  const nextNotice = useRef(0);
  const [pending, setPending] = useState('');
  const busy = useRef(false);
  const polling = useRef(false);
  const revision = useRef(0);
  const fastPollUntil = useRef(0);
  const probeRequested = useRef(false);
  const unavailable = snapshot?.engineState === 'unavailable';
  const problem = readError || snapshot?.error || (unavailable ? '无法连接本机受管引擎。' : '');
  const capacity = maxNotices - Number(Boolean(problem)) - Number(Boolean(pending));

  const notify = useCallback((text: string, error = false) => {
    const notice = { id: ++nextNotice.current, text, error, expiresAt: Date.now() + noticeDuration };
    setNotices(items => [...items, notice].slice(-maxNotices));
  }, []);
  const watchFailures = useRef(new Set<string>());
  useEffect(() => {
    if (snapshot?.engineState !== 'ready') return;
    for (const space of snapshot.spaces) {
      if (space.paused || space.localFiles == null) continue;
      if (space.watchFailed && !watchFailures.current.has(space.id)) {
        if (preference('watchNotices')) notify((space.label || space.id) + ' 文件监听异常，请检查同步空间。', true);
        if (preference('watchSystem') && 'Notification' in window && Notification.permission === 'granted') {
          try { new Notification('SyncCat 文件监听异常', { body: '请检查同步空间的监听状态。', tag: 'synccat-watch' }); }
          catch { /* The space status remains available on unsupported clients. */ }
        }
      }
      if (space.watchFailed) watchFailures.current.add(space.id);
      else watchFailures.current.delete(space.id);
    }
  }, [snapshot, notify]);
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

  const read = useCallback(async (generation: number, probePeers = false) => {
    if (!web && probePeers) probeRequested.current = true;
    try {
      const current = await commands.snapshot(probeRequested.current);
      if (generation !== revision.current) return;
      if (current.engineState === 'ready') probeRequested.current = false;
      setSnapshot(current);
      setReadError('');
    } catch (error) {
      if (generation !== revision.current) return;
      setReadError(messageOf(error));
      setSnapshot(null);
    }
  }, [commands, web]);

  const refresh = useCallback(async (probePeers = false, fast = probePeers) => {
    if (!connected || busy.current) return;
    busy.current = true;
    if (fast) fastPollUntil.current = performance.now() + 20_000;
    setPending('刷新中');
    try {
      await read(++revision.current, probePeers);
    } finally {
      busy.current = false;
      setPending('');
    }
  }, [connected, read]);

  useEffect(() => { void refresh(true); }, [refresh]);
  const engineState = snapshot?.engineState;
  const probing = Boolean(snapshot?.devices?.some(device => device.tailnetProbe === 'checking'));
  useEffect(() => {
    if (!connected) return;
    let timer: number | undefined;
    let active = true;
    async function poll() {
      if (!active) return;
      if (!document.hidden && !busy.current && !polling.current) {
        polling.current = true;
        try { await read(revision.current); }
        finally { polling.current = false; }
      }
      schedule();
    }
    function schedule() {
      window.clearTimeout(timer);
      if (active && !document.hidden) {
        const fast = probing || performance.now() < fastPollUntil.current || engineState === 'starting';
        const interval = fast ? 1500 : 5000;
        timer = window.setTimeout(() => void poll(), interval);
      }
    }
    function visibilityChanged() {
      if (!active) return;
      window.clearTimeout(timer);
      if (!document.hidden) void poll();
    }
    schedule();
    document.addEventListener('visibilitychange', visibilityChanged);
    return () => {
      active = false;
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', visibilityChanged);
    };
  }, [connected, engineState, probing, read]);

  async function run<T extends Snapshot | null>(
    label: string,
    execute: () => Promise<T | 'cancelled'>,
    success: string | ((snapshot: T) => string),
    inlineErrors = false,
  ): Promise<OperationResult<T>> {
    if (!connected) return { ok: false, error: '请先连接管理服务。' };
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
      notify(typeof success === 'function' ? success(updated) : success);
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
    if (!value) return false;
    try {
      await navigator.clipboard.writeText(value);
      notify('已复制' + label + '。');
      return true;
    } catch {
      reportError('复制失败，请检查系统剪贴板访问权限。');
      return false;
    }
  }

  return {
    health: nodeStatus(snapshot, readError, connected, currentObservation),
    snapshot, currentObservation, readError, problem, notices: notices.slice(-capacity), pending, refresh, desktopConnected, connected, web, commands, copyValue,
    copyDeviceId: () => copyValue(snapshot?.deviceId ?? '', '本机 Device ID'), reportError,
    add: (directory?: string, storage?: SpaceStorage, label?: string) => run(web ? '正在新建空间' : '选择本地目录',
      () => web ? webCommands.add(directory, storage, label) : desktop.add(label),
      result => result.created ? '已新建同步空间。' : '已定位到此目录的现有同步空间。', web),
    addDevice: (deviceId: string, label: string) => run('正在登记设备', () => commands.peer({ action: 'add_device', deviceId, label }), '已登记设备，连接状态以实际观测为准。', true),
    confirmDevice: (deviceId: string, label: string) => run('正在确认配对', () => commands.peer({ action: 'confirm_device', deviceId, label }), '已确认设备。', true),
    renameDevice: (deviceId: string, label: string) => {
      const field = deviceId === snapshot?.deviceId ? '本机名称' : '本机备注';
      return run('正在修改' + field, () => commands.peer({ action: 'rename_device', deviceId, label }), field + '已更新。', true);
    },
    setPairingOpen: (open: boolean) => run(
      open ? '正在开放配对' : '正在关闭配对',
      () => commands.peer({ action: open ? 'open_pairing' : 'close_pairing' }),
      open ? '已允许新设备配对 10 分钟。' : '已关闭配对。',
    ),
    removeDevice: (deviceId: string) => run('正在移除设备', () => commands.peer({ action: 'remove_device', deviceId }), '已移除此设备。', true),
    setDevicePaused: (deviceId: string, paused: boolean) => run('正在更新设备状态', () => commands.peer({ action: 'set_device_paused', deviceId, paused }), paused ? '已暂停设备。' : '已恢复设备。'),
    share: (action: Extract<PeerRequest, { id: string }>['action'], id: string, deviceId: string) => {
      const label = { share_space: '已登记分享邀请。', stop_sharing: '已在本机停止向此设备分享。', reject_space: '已拒绝此邀请。' }[action];
      return run('正在更新分享', () => commands.peer({ action, id, deviceId }), label, action === 'stop_sharing');
    },
    accept: (id: string, deviceId: string, mode: SyncMode | 'receiveencrypted', directory?: string, storage?: SpaceStorage) => run(web ? '正在接收空间' : '选择接收目录',
      () => web ? webCommands.accept(id, deviceId, mode, directory, storage) : desktop.accept(id, deviceId, mode), '已接受空间分享。', true),
    setSpaceMode: (id: string, mode: SyncMode) => run('正在更新同步模式', () => commands.setSpaceMode(id, mode), '同步模式已更新。', true),
    restart: () => run('正在启动引擎', commands.restart, '已重新读取引擎状态。'),
    pauseSpaces: (paused: boolean) => run('正在更新空间状态', () => commands.pauseSpaces(paused), paused ? '已暂停传输。' : '已恢复本次统一暂停的空间。'),
    open: (id: string) => run('正在打开目录', () => desktop.open(id), '已打开本地目录。'),
    scan: (id: string, sub?: string) => run('正在请求扫描', () => commands.scan(id, sub), '已提交扫描请求。'),
    setScanOptions: (id: string, watcher: boolean, interval: number) => run('正在保存扫描设置', () => commands.setScanOptions(id, watcher, interval), '扫描设置已更新。', true),
    rename: (id: string, label: string) => run('正在修改空间名称', () => commands.rename(id, label), '空间名称已更新。', true),
    remove: (id: string) => run('正在解除同步', () => commands.remove(id), '已解除同步，本地文件已保留。', true),
    togglePause: (space: Space) => run(space.paused ? '正在恢复' : '正在暂停',
      () => commands.setPaused(space.id, !space.paused), space.paused ? '已恢复此空间。' : '已暂停此空间。'),
  };
}

export type Workspace = ReturnType<typeof useWorkspace>;

export function useScanAll(ws: Workspace) {
  const [scanning, setScanning] = useState(false);
  const [scanFailures, setScanFailures] = useState<Space[]>([]);
  const scannable = ws.snapshot?.engineState === 'ready' ? ws.snapshot.spaces.filter(space => !space.paused) : [];
  const disabled = !scannable.length || scanning || Boolean(ws.pending);
  async function scanAll() {
    if (disabled) return;
    setScanning(true);
    setScanFailures([]);
    const failed: Space[] = [];
    try {
      for (const space of scannable) {
        const result = await ws.scan(space.id);
        if (!result.ok) failed.push(space);
      }
    } finally {
      setScanFailures(failed);
      setScanning(false);
    }
  }
  return { scanAll, scanning, scanFailures, disabled };
}
