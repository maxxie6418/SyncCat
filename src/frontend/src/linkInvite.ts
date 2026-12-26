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
type Pending = { pendingId: string };
type Send = <T>(request: LinkInviteRequest) => Promise<T>;

// The original action can count a wrong code or grant access. Only poll its
// handle while the remote exchange runs, even after a transient failure.
export async function resolveInvite<T extends LinkInviteInfo | string>(
  send: Send, request: Extract<LinkInviteRequest, { action: 'inspect' | 'join' }>, signal: AbortSignal,
): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  let delay: ReturnType<typeof setTimeout> | undefined;
  let pendingId: string | undefined;
  let abort: (() => void) | undefined;
  const deadline = new Promise<never>((_, reject) => {
    abort = () => reject(new Error('已关闭邀请窗口。'));
    signal.addEventListener('abort', abort, { once: true });
    timer = setTimeout(() => reject(new Error(request.action === 'join'
      ? '暂时无法确认加入结果，请先检查空间列表。' : '核验超时，请确认发送方在线。')), 100_000);
  });
  try {
    signal.throwIfAborted();
    let result = await Promise.race([send<T | Pending>(request), deadline]);
    while (result && typeof result === 'object' && 'pendingId' in result) {
      pendingId = result.pendingId;
      if (typeof pendingId !== 'string' || !pendingId) throw new Error('无法读取邀请进度。');
      await Promise.race([new Promise(resolve => { delay = setTimeout(resolve, 750); }), deadline]);
      signal.throwIfAborted();
      result = await Promise.race([send<T | Pending>({ action: 'poll', pendingId }), deadline]);
    }
    if (!result || (request.action === 'join' ? typeof result !== 'string' : typeof result !== 'object' || !result.folderId)) {
      throw new Error('邀请响应不完整，请检查双方版本。');
    }
    return result;
  } finally {
    clearTimeout(timer);
    clearTimeout(delay);
    if (abort) signal.removeEventListener('abort', abort);
    if (signal.aborted && request.action === 'inspect' && pendingId) {
      // Once a join has been submitted, only the backend knows the outcome.
      void send({ action: 'cancel_inspect', pendingId }).catch(() => {});
    }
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
