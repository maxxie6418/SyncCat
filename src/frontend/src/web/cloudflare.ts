import { api } from './requests';

const prefix = '#synccat-oauth=';

// Only a state and a PKCE challenge cross origins. Keep the opener until
// the bridge validates the actual sender. It detaches before visiting Cloudflare.
export function openCloudflare(popup: Window, url: URL, domain?: string) {
  if (url.origin !== 'https://dash.cloudflare.com' || url.pathname !== '/oauth2/auth' || url.username || url.password) {
    throw new Error('官方授权地址无效，请重新发起。');
  }
  const redirect = url.searchParams.get('redirect_uri');
  if (redirect === location.origin + '/api/sharing/cloudflare/callback') {
    popup.opener = null;
    popup.location.replace(url.href);
    return;
  }
  const bridge = 'https://' + domain;
  if (!domain || new URL(bridge).origin !== bridge || bridge === location.origin ||
      redirect !== bridge + '/cloudflare/callback') throw new Error('请核对授权域名，然后重试。');
  if (location.protocol !== 'https:') throw new Error('请使用 HTTPS 管理地址。');
  return new Promise<void>((resolve, reject) => {
    const end = (error?: string) => {
      clearInterval(timer);
      window.removeEventListener('message', receive);
      if (error) reject(new Error(error));
      else resolve();
    };
    const receive = (event: MessageEvent) => {
      if (event.origin !== bridge || event.source !== popup) return;
      if (event.data?.type === 'synccat:accepted') end();
      if (event.data?.type === 'synccat:denied') end('当前管理地址未获统一授权站点信任，请联系部署管理员。');
    };
    const deadline = Date.now() + 15000;
    const timer = window.setInterval(() => {
      if (popup.closed || Date.now() > deadline) return end('无法连接统一授权页，请检查浏览器弹窗和网络后重试。');
      popup.postMessage({type: 'synccat:begin', clientId: url.searchParams.get('client_id'), state: url.searchParams.get('state'),
        challenge: url.searchParams.get('code_challenge')}, bridge);
    }, 250);
    window.addEventListener('message', receive);
    popup.location.replace(bridge + '/cloudflare/start');
  });
}

export function returningFromCloudflare() {
  return location.hash.startsWith(prefix);
}

export async function finishCloudflare() {
  const params = new URLSearchParams(location.hash.slice(prefix.length));
  history.replaceState(null, '', '/');
  const state = params.get('state');
  const code = params.get('code');
  try {
    if (location.protocol !== 'https:' || !state || !/^[a-zA-Z0-9_-]{43}$/.test(state) || code === null || code.length > 4096) {
      throw new Error();
    }
    await api('/api/console/node-tunnel', {op: 'bridge-callback', state, code});
    return '已将授权结果交给本机，请返回原设备管理页查看连接状态。';
  } catch {
    return '授权已取消或会话已失效，请返回设备管理页重新登录。';
  }
}
