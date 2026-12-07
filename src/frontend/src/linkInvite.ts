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

export type LinkInviteRequest =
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
