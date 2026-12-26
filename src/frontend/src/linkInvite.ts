import type { SpaceStorage } from './model';

export interface LinkInviteInfo {
  folderId: string;
  label: string;
  mode: 'sendreceive' | 'receiveonly';
  requiresPassword: boolean;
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
  | { action: 'create'; folderId: string; mode: LinkInviteInfo['mode']; password: string }
  | { action: 'revoke'; folderId: string }
  | { action: 'inspect'; link: string; password?: string }
  | { action: 'join'; link: string; password: string; directory?: string; storage?: SpaceStorage };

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
