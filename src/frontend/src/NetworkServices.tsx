import { useCallback, useState } from 'react';
import { desktop } from './runtime';
import { api } from './web/requests';
import { consoleURL, ResultNotice, useResourceQuery, VerifyDialog } from './web/consoleState';

type Service = 'discovery' | 'relay';
type Mode = 'public' | 'mixed' | 'private' | 'off' | 'unknown' | 'undo';
type Setting = { mode: Mode; servers: string[]; revision: string; canUndo?: boolean; readOnly?: boolean; healthy: number; failed: number };
type Services = Record<Service, Setting> & { local: boolean; checked: number };
const titles = { discovery: '全局发现', relay: '同步中继' };
const modes: Record<Service, Record<Mode,string>> = {
  discovery: { public: '官方默认', mixed: '官方与自建混用', private: '仅自建', off: '关闭全局发现', unknown: '自定义（只读）', undo: '恢复上一次配置' },
  relay: { public: '官方公共中继', mixed: '公共与私有混用', private: '仅私有中继（本机监听）', off: '禁用中继', unknown: '自定义（只读）', undo: '恢复上一次配置' },
};

function EditService({ service, current, close, web }: { service: Service; current: Setting; close: () => void; web: boolean }) {
  const discovery = service === 'discovery';
  const [mode, setMode] = useState(current.mode);
  const [addresses, setAddresses] = useState(current.servers.join('\n'));
  const custom = mode === 'mixed' || mode === 'private';
  const servers = custom ? addresses.split(/\r?\n/).map(s => s.trim()).filter(Boolean) : [];
  const disabled = mode === current.mode && (!custom || current.servers.join('\n') === servers.join('\n')) || custom && (!servers.length || servers.length > 8);
  return <VerifyDialog title={'配置' + titles[service]} size="medium" verify={web} close={close} disabled={disabled} run={async () => {
    const body = { kind: 'network', network: { service, revision: current.revision, mode, servers } };
    if (web) await api(consoleURL('native/apply'), body);
    else await desktop.native(body);
  }}>
    <label className="app-modal-field">{titles[service]}模式
      <select value={mode} onChange={event => setMode(event.target.value as Mode)}>
        {(['public', 'mixed', 'private', 'off'] as const).map(id => <option key={id} value={id}>{modes[service][id]}</option>)}
        {current.canUndo && <option value="undo">{modes[service].undo}</option>}
      </select>
    </label>
    {custom && <label className="app-modal-field">{discovery ? '发现服务器' : '私有中继'}地址（每行一个，最多 8 个）
      <textarea value={addresses} spellCheck={false} autoComplete="off" required rows={3} maxLength={2800}
        style={{ width: '100%', resize: 'vertical', border: '1px solid var(--border)', borderRadius: 'var(--radius-sm)', background: 'var(--bg-sidebar)', color: 'var(--text-primary)', padding: 8 }}
        onChange={event => setAddresses(event.target.value)}
        placeholder={discovery ? 'https://disco.example.org:8443/' : 'relay://relay.example.org:22067/?id=完整设备ID'} />
      <small>仅添加可信地址，不支持账号、密码或令牌。{discovery ? 'HTTPS 地址可附加 ?id=完整设备ID。' : '请填写中继服务的设备 ID。'}</small>
    </label>}
    <small>{mode === 'undo' ? '恢复本服务上次修改前的值。撤销记录仅在本次管理服务运行期间保留。'
      : discovery ? '仅调整全局发现，保留局域网发现和 Tailscale 设置。关闭或选用仅自建时，部分设备可能无法自动找到彼此。'
      : mode === 'private' ? '本机不再注册公共中继，失败不追加公共池。对端发现仍可能提供公共中继地址，请同时配置对端。'
      : '保留现有直连端口和 Tailscale 设置。禁用中继可能导致无法直连的设备离线。'}</small>
    <small>保存后请检查引擎连接状态。选择{discovery ? '“官方默认”' : '“官方公共中继”'}可恢复默认服务。</small>
  </VerifyDialog>;
}

export function NetworkSummary({ web }: { web: boolean }) {
  const [editing, setEditing] = useState<Service>();
  const read = useCallback((signal: AbortSignal) => web ? api<Services>(consoleURL('native/query'), {kind:'network'}, signal)
    : desktop.native<Services>({kind:'network'}), [web]);
  const { value, error, refresh } = useResourceQuery(read);
  if (!value?.discovery?.mode || !value?.relay?.mode) return <ResultNotice error={error} pending={!error && !value} />;
  return <>
    {(['discovery', 'relay'] as const).map(service => {
      const cfg = value[service];
      return <div className="setting-row" key={service}>
        <div><strong>{titles[service]}</strong>
          <small>{modes[service][cfg.mode]}{cfg.readOnly ? ' · 保留现有特殊配置' : cfg.mode === 'off' ? '' :
            cfg.healthy || cfg.failed ? ' · 已就绪 ' + cfg.healthy + ' · 异常 ' + cfg.failed : ' · 尚无连接证据'}</small>
        </div>
        <button type="button" className="btn" disabled={cfg.readOnly} onClick={() => setEditing(service)}>配置{titles[service]}</button>
      </div>;
    })}
    <div className="setting-row">
      <div><strong>局域网发现{value.local ? '已开启' : '已关闭'}</strong>
        <small>{value.checked ? new Date(value.checked).toLocaleTimeString() + ' 读取引擎注册和监听状态' : '暂未读取到引擎状态'}，实际路径见网络状态。</small>
      </div>
      <button className="text-btn" type="button" onClick={refresh}>检查连接</button>
    </div>
    {editing && <EditService service={editing} current={value[editing]} web={web} close={() => { setEditing(undefined); refresh(); }} />}
  </>;
}
