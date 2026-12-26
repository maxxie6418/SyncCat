import type { SpaceStorage } from './model';

export const inviteChannels = {
  lan: '本地网络',
  syncthing: 'Syncthing',
  tailscale: 'Tailscale',
  https: '已配置的 HTTPS 入口',
} as const;
export type InviteChannel = keyof typeof inviteChannels;

export interface LinkInviteInfo {
  folderId: string;
  label: string;
  mode: 'sendreceive' | 'receiveonly';
  channel: InviteChannel;
  sourceName?: string;
  sourceDeviceId?: string;
  sourceOnline?: boolean;
  expiresAt: string;
}

export interface CreatedLinkInvite extends LinkInviteInfo {
  link: string;
  code: string;
}

export type ProbePath = 'tailnet' | 'lan-tcp';
export type ProbeDirection = 'both' | 'upload' | 'download';

interface ProbeLimits {
  direction: ProbeDirection;
  maxMiB: number;
  seconds: number;
}

interface ProbeSample {
  bytes: number;
  elapsedMs: number;
  bytesPerSecond: number;
}

export interface PeerSession extends Partial<ProbeLimits> {
  sessionId: string;
  kind: 'invite' | 'probe';
  incoming: boolean;
  state: 'waiting' | 'running' | 'complete' | 'cancelled' | 'failed' | 'expired';
  expiresAt: string;
  deviceId: string;
  name: string;
  message?: string;
  folderId?: string;
  label?: string;
  mode?: LinkInviteInfo['mode'];
  path?: ProbePath;
  report?: {
    path: ProbePath;
    direction: ProbeDirection;
    latencyMs: number;
    upload?: ProbeSample;
    download?: ProbeSample;
  };
}

export interface PeerStatus {
  available: boolean;
  targets: { node: string; name: string }[];
  sessions: PeerSession[];
}

export type PeerAction =
  | { action: 'peer_invite'; node: string; folderId: string; mode: LinkInviteInfo['mode'] }
  | ({ action: 'peer_probe'; deviceId: string; path: ProbePath; consent: true } & ProbeLimits)
  | { action: 'peer_join'; sessionId: string; pair: true; share: true; directory?: string; storage?: SpaceStorage }
  | ({ action: 'peer_allow'; sessionId: string; consent: true } & ProbeLimits)
  | { action: 'peer_cancel' | 'peer_dismiss'; sessionId: string };

export type LinkInviteRequest =
  | { action: 'peer_status' }
  | PeerAction
  | { action: 'create'; folderId: string; mode: LinkInviteInfo['mode']; channel: InviteChannel; password: string }
  | { action: 'revoke'; folderId: string }
  | { action: 'inspect'; link: string; password: string }
  | { action: 'poll' | 'cancel_inspect'; pendingId: string }
  | ({ action: 'join'; link: string; password: string } & (
      { directory: string; storage: SpaceStorage } | { selectionId: number }
    ));

export type InviteFolder = { selectionId: number; path: string };
export const inspectionLimitSeconds = 90;
export type InspectionProgress = {
  phase: 'format' | 'connecting' | 'verifying';
  deadline: number;
  session?: 'waiting' | 'connected' | 'interrupted';
};
export type InviteEvent = {
  at: number;
  kind: 'submitted' | 'joining' | NonNullable<InspectionProgress['session']>;
};
export class InspectionTimeout extends Error {
  constructor() { super('核验超时，请确认发送方在线后重试。'); }
}
type Pending = { pendingId: string; phase?: 'connecting' | 'verifying' };
type Send = <T>(request: LinkInviteRequest, signal?: AbortSignal) => Promise<T>;

// Check only the envelope. The local service authenticates the link and PIN.
function validInviteFormat(link: string) {
  if (/^synccat:\/\/join\/[A-Za-z0-9_-]{1,8192}$/.test(link)) return true;
  try {
    const url = new URL(link);
    return url.protocol === 'https:' && !!inviteFromFragment(url.hash);
  } catch { return false; }
}

// The original action can count a wrong code or grant access. Only poll its
// handle while the remote exchange runs, even after a transient failure.
export async function resolveInvite<T extends LinkInviteInfo | string>(
  send: Send, request: Extract<LinkInviteRequest, { action: 'inspect' | 'join' }>, signal: AbortSignal,
  onProgress?: (progress: InspectionProgress) => void,
  events?: InviteEvent[],
): Promise<T> {
  signal.throwIfAborted();
  const inspect = request.action === 'inspect';
  const limit = inspect ? inspectionLimitSeconds * 1000 : 100_000;
  const deadline = Date.now() + limit;
  const timeout = inspect ? new InspectionTimeout() : new Error('暂时无法确认加入结果，请先检查空间列表。');
  let session: InspectionProgress['session'];
  // One entry per observed transition, never the request, response or handle.
  const record = (kind: InviteEvent['kind']) => {
    if (events && events.at(-1)?.kind !== kind) events.push({ at: Date.now(), kind });
  };
  const report = (phase: InspectionProgress['phase']) => {
    if (inspect) onProgress?.({ phase, deadline, session });
  };
  if (inspect) {
    report('format');
    if (!validInviteFormat(request.link)) throw new Error('请输入有效的 SyncCat 空间邀请链接。');
  }
  const polling = new AbortController();
  let first: Promise<T | Pending> | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let delay: ReturnType<typeof setTimeout> | undefined;
  let abort: (() => void) | undefined;
  const stopped = new Promise<never>((_, reject) => {
    abort = () => reject(new Error('已关闭邀请窗口。'));
    signal.addEventListener('abort', abort, { once: true });
    timer = setTimeout(() => reject(timeout), limit);
  });
  async function wait<R>(work: Promise<R>) {
    const result = await Promise.race([work, stopped]);
    signal.throwIfAborted();
    // A suspended WebView can deliver the response before its overdue timer.
    if (Date.now() >= deadline) throw timeout;
    return result;
  }
  try {
    report('connecting');
    if (inspect) record('submitted');
    first = send<T | Pending>(request);
    let result = await wait(first);
    while (result && typeof result === 'object' && 'pendingId' in result) {
      const { pendingId, phase } = result;
      if (typeof pendingId !== 'string' || !pendingId) throw new Error('无法读取邀请进度。');
      // Only Syncthing uses a pending handle. Keep the last observed state
      // when the UI reaches its deadline before the next poll returns.
      if (phase === 'verifying') session = 'connected';
      else if (phase === 'connecting' && session === 'connected') session = 'interrupted';
      else session ??= 'waiting';
      record(inspect ? session : 'joining');
      report(phase === 'verifying' ? 'verifying' : 'connecting');
      await wait(new Promise(resolve => { delay = setTimeout(resolve, 750); }));
      result = await wait(send<T | Pending>({ action: 'poll', pendingId }, polling.signal));
    }
    report('verifying');
    if (!result || (request.action === 'join' ? typeof result !== 'string' : typeof result !== 'object' || !result.folderId)) {
      throw new Error('邀请响应不完整，请检查双方版本。');
    }
    return result;
  } catch (reason) {
    if (inspect && (signal.aborted || reason === timeout)) {
      // An IPC response can supply the handle after the window has closed.
      // Never cancel a submitted join or resubmit a PIN.
      void first?.then(result => {
        if (result && typeof result === 'object' && 'pendingId' in result && typeof result.pendingId === 'string' && result.pendingId) {
          return send({ action: 'cancel_inspect', pendingId: result.pendingId });
        }
      }).catch(() => {});
    }
    throw reason;
  } finally {
    clearTimeout(timer);
    clearTimeout(delay);
    polling.abort();
    if (abort) signal.removeEventListener('abort', abort);
  }
}

export function appInviteLink(code: string) {
  return 'synccat://join/' + code;
}

export function inviteFromFragment(fragment: string) {
  const params = new URLSearchParams(fragment.replace(/^#/, ''));
  const mode = params.has('invite') ? 'invite' : 'join';
  const code = params.get(mode);
  return code && /^[A-Za-z0-9_-]{1,8192}$/.test(code) ? { code, mode } : null;
}

export function dockerInviteLink(address: string, code: string) {
  const target = new URL(address.trim());
  const loopback = target.hostname === 'localhost' || target.hostname === '127.0.0.1' || target.hostname === '[::1]';
  if (!(target.protocol === 'https:' || target.protocol === 'http:' && loopback) ||
      target.pathname !== '/' || target.username || target.password || target.search || target.hash) {
    throw new Error('请输入接收方 Docker 管理端的源地址，如 https://sync.example.com。');
  }
  return target.origin + '/#join=' + code;
}
