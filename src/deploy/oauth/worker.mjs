// Deploy as a module Worker. Only exact origins supplied at deployment time
// are trusted. The browser never receives the list of other management hosts.
export function trusted(origin, rules) {
  try {
    const u = new URL(origin);
    if (u.protocol !== 'https:' || u.origin !== origin) return false;
    return (rules || '').split(',').some(entry => {
      const rule = entry.trim();
      if (rule === origin) return true;
      const suffix = rule.match(/^https:\/\/\*\.([a-z0-9-]+(?:\.[a-z0-9-]+){2,})(:\d+)?$/);
      if (!suffix || u.port !== (suffix[2]?.slice(1) || '')) return false;
      const [label, ...rest] = u.hostname.split('.');
      return /^[a-z0-9-]+$/.test(label) && rest.join('.') === suffix[1];
    });
  } catch { return false; }
}

const headers = {
  'Cache-Control': 'no-store',
  'Referrer-Policy': 'no-referrer',
  'X-Content-Type-Options': 'nosniff',
  'Content-Security-Policy': "default-src 'none'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'",
};

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    const reply = (body, status = 200, type = 'text/plain') =>
      new Response(body, {status, headers: {...headers, 'Content-Type': type + '; charset=utf-8'}});
    if (url.protocol !== 'https:' || url.origin !== env.BRIDGE_ORIGIN || !/^[a-zA-Z0-9_.-]{5,160}$/.test(env.CLIENT_ID || '')) return reply('Not found', 404);
    if (url.pathname === '/cloudflare/check' && request.method === 'POST') {
      if (request.headers.get('Origin') !== url.origin || request.headers.get('Content-Type') !== 'text/plain' ||
          Number(request.headers.get('Content-Length') || 0) > 512) return reply('Denied', 403);
      const [origin, clientID] = (await request.text()).split('\n');
      if (clientID !== env.CLIENT_ID) return reply('Denied', 403);
      return origin !== url.origin && trusted(origin, env.TRUSTED_ORIGINS) ? reply('OK') : reply('Denied', 403);
    }
    if (request.method !== 'GET') return reply('Not found', 404);
    if (url.pathname === '/bridge.js') return reply('(' + bridge.toString() + ')()', 200, 'application/javascript');
    if (!['/cloudflare/start', '/cloudflare/callback'].includes(url.pathname)) return reply('Not found', 404);
    return reply('<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>SyncCat · Cloudflare 授权</title><body><h2>SyncCat</h2><p>正在验证授权来源…</p><script src="/bridge.js"></script></body></html>', 200, 'text/html');
  }
};

async function bridge() {
  const key = 'synccat.oauth.v1';
  const message = text => { document.querySelector('p').textContent = text; };
  const fail = () => message('授权未完成。请检查管理地址是否受信，并从原设备管理页重新登录。');
  const allowed = async (origin, clientID) => (await fetch('/cloudflare/check', {
    method: 'POST', headers: {'Content-Type': 'text/plain'}, body: origin + '\n' + clientID,
  })).ok;
  const valid = value => typeof value === 'string' && /^[a-zA-Z0-9_-]{43}$/.test(value);
  try {
    if (window.top !== window) return fail();
    if (location.pathname === '/cloudflare/start') {
      sessionStorage.removeItem(key);
      const parentWindow = window.opener;
      if (!parentWindow || location.search || location.hash) return fail();
      const transfer = await new Promise((resolve, reject) => {
        const timer = setTimeout(reject, 15000);
        function receive(e) {
          if (e.source !== parentWindow || e.data?.type !== 'synccat:begin') return;
          window.removeEventListener('message', receive);
          clearTimeout(timer);
          resolve(e);
        }
        window.addEventListener('message', receive);
      });
      window.opener = null;
      const {origin, data: {state, challenge, clientId: clientID}} = transfer;
      if (!/^[a-zA-Z0-9_.-]{5,160}$/.test(clientID || '') || !valid(state) || !valid(challenge) || !await allowed(origin, clientID)) {
        parentWindow.postMessage({type:'synccat:denied'}, origin);
        return fail();
      }
      sessionStorage.setItem(key, JSON.stringify({origin, clientID, state, expires: Date.now() + 600000}));
      parentWindow.postMessage({type:'synccat:accepted'}, origin);
      const params = new URLSearchParams({
        client_id: clientID, response_type: 'code', state,
        redirect_uri: location.origin + '/cloudflare/callback',
        code_challenge_method: 'S256', code_challenge: challenge,
        scope: 'zone.read dns.read dns.write argotunnel.read argotunnel.write',
      });
      location.replace('https://dash.cloudflare.com/oauth2/auth?' + params);
      return;
    }
    const params = new URLSearchParams(location.search);
    history.replaceState(null, '', location.pathname);
    const stored = sessionStorage.getItem(key);
    sessionStorage.removeItem(key);
    if (!stored) return fail();
    const {origin, clientID, state, expires} = JSON.parse(stored);
    if (!valid(state) || params.getAll('state').length !== 1 || params.get('state') !== state ||
        !Number.isFinite(expires) || expires <= Date.now() || !await allowed(origin, clientID)) return fail();
    const code = params.has('error') ? '' : params.get('code') || '';
    if (code.length > 4096 || params.getAll('code').length > 1) return fail();
    location.replace(origin + '/#synccat-oauth=' + new URLSearchParams({state, code}));
  } catch { fail(); }
}
