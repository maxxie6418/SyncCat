import { invoke } from '@tauri-apps/api/core';
import { useEffect, useState } from 'react';
import { ResourceSettingsDialog } from './ResourceSettingsDialog';
import { Modal } from './Modal';
import { UpdateControls } from './UpdateControls';
import { useDrafts } from './FileDrafts';
import { DesktopRateLimits } from './RateLimits';
import { Card, DisabledAction, Tabs, Tip } from './ui';
import type { Workspace } from './useWorkspace';
import type { RetentionLimit } from './model';
import { AdministratorSettings, TransferSettings } from './web/ServerSettings';
import './settings.css';

export type Theme = 'system' | 'light' | 'dark';

function Setting({ name, description, children }: { name: string; description?: string; children?: React.ReactNode }) {
  return <div className="setting-row">
    <div><strong>{name}</strong>{description ? <small>{description}</small> : null}</div>{children}
  </div>;
}

function PendingSwitch({ name }: { name: string }) {
  return <input type="checkbox" role="switch" className="setting-switch" aria-label={name + '（暂未接入）'} title="暂未接入" disabled />;
}

function retentionText(limit?: RetentionLimit) {
  if (!limit) return '等待读取';
  return `${limit.days} 天${limit.bytes > 0 ? ` · ${limit.bytes / (1024 * 1024)} MiB` : ''}`;
}

function AutostartSetting() {
  const [enabled, setEnabled] = useState<boolean | null>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    let current = true;
    void invoke<boolean | null>('autostart_status').then(value => {
      if (current) setEnabled(value);
    }, () => {
      if (current) setError('无法读取自启动设置');
    });
    return () => { current = false; };
  }, []);

  async function toggle(value: boolean) {
    setPending(true);
    setError('');
    try {
      setEnabled(await invoke<boolean | null>('set_autostart', { enabled: value }));
    } catch {
      setError('无法修改自启动设置，请重试');
    } finally {
      setPending(false);
    }
  }

  if (enabled === null) return null;
  return <Setting name="登录后静默自启" description={error || '登录 Windows 后从托盘启动。'}>
    <input type="checkbox" role="switch" className="setting-switch" aria-label="登录后静默自启"
      checked={enabled ?? false} disabled={enabled === undefined || pending}
      onChange={event => void toggle(event.currentTarget.checked)} />
  </Setting>;
}

function UninstallSetting({ copyValue }: { copyValue: Workspace['copyValue'] }) {
  const dirty = useDrafts().files.some(file => file.dirty);
  const [directories, setDirectories] = useState<[string, string] | null>();
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  useEffect(() => { void invoke<[string, string] | null>('uninstall_directories').then(setDirectories, () => setDirectories(null)); }, []);
  return <Card title="卸载"><Setting name="卸载 SyncCat" description={dirty ? '卸载前，请先保存或取消编辑文件草稿。' : directories === null ? '当前安装没有支持保留数据的卸载向导。' : undefined}>
    <button className="btn" type="button" disabled={dirty || !directories} onClick={() => setConfirming(true)}>卸载选项</button>
  </Setting>
    {confirming && directories ? <Modal title="卸载 SyncCat" busy={busy} onCancel={() => setConfirming(false)} onSubmit={event => {
      event.preventDefault();
      if (busy) return;
      setBusy(true);
      setError('');
      void invoke('open_uninstaller').catch(reason => { setError(String(reason)); setBusy(false); });
    }} actions={<>
      <button type="button" className="btn" data-dialog-focus disabled={busy} onClick={() => setConfirming(false)}>取消</button>
      <button type="submit" className="btn primary" disabled={busy}>打开卸载向导</button>
    </>}>
      <p>打开向导后，SyncCat 会退出后台同步。卸载会移除程序，同步文件和以下目录里的数据会保留。手动清理前请先查看目录内容。</p>
      <dl className="facts settings-facts">
        {['应用数据目录', '本机缓存目录'].map((label, index) => <div key={label}>
          <dt>{label}</dt>
          <dd><button className="setting-copy mono" type="button" title={`复制${label}`}
            onClick={() => void copyValue(directories[index], label)}>{directories[index]}</button></dd>
        </div>)}
      </dl>
      {error && <p role="alert" className="app-modal-problem">{error}</p>}
    </Modal> : null}
  </Card>;
}

export function SettingsView({ ws, theme, setTheme, openDiagnostics, showGuide, sessionAction }: {
  sessionAction?: React.ReactNode;
  ws: Workspace; theme: Theme; setTheme: (theme: Theme) => void; openDiagnostics: () => void; showGuide: () => void;
}) {
  const [resources, setResources] = useState(false);
  const [restarting, setRestarting] = useState(false);
  const desktop = ws.desktopConnected;
  const busy = Boolean(ws.pending);
  const { snapshot } = ws;
  const engineFacts = [
    { label: 'SyncCat', value: snapshot?.appVersion },
    { label: 'Syncthing', value: snapshot?.engineVersion },
    { label: '锁定引擎版本', value: snapshot?.expectedEngineVersion },
    { label: 'Tailscale（tsnet）', value: snapshot?.tailnetVersion },
    { label: '运行环境', value: ws.web ? 'Docker 服务节点' : desktop ? '桌面客户端' : '网页预览' },
    ...(desktop ? [{ label: '引擎配置目录', value: snapshot?.configDirectory }, { label: '应用数据目录', value: snapshot?.dataDirectory }] : []),
  ];

  return <div className="settings-view">
    <header className="page-header"><div className="page-title-wrap"><h1>系统设置</h1><Tip text="管理本机应用外观、同步偏好和引擎。" /></div>{ws.web && sessionAction}</header>
    <Tabs className="settings-tabs" label="系统设置分类" items={[
      { id: 'general', label: desktop ? '常规与资源' : '外观', content: <>
        <Card title="外观">
          <Setting name="主题"><select className="setting-select" aria-label="主题" value={theme} onChange={event => setTheme(event.currentTarget.value as Theme)}>
            <option value="system">跟随系统</option><option value="light">浅色</option><option value="dark">深色</option>
          </select></Setting>
        </Card>
        {desktop && <Card title="启动与托盘">
          <AutostartSetting />
          <Setting name="关窗后继续同步" description="关闭窗口后后台继续同步，从托盘打开时重建窗口。" />
          <Setting name="首次使用"><button className="btn" type="button" onClick={showGuide}>打开引导</button></Setting>
        </Card>}
      </> },
      { id: 'sync', label: '同步与体验', content: <>
        {ws.web ? <TransferSettings /> : <Card title="全局传输限速" tip="适用于全部连接，包括局域网与 Tailnet。输入 0 表示不限速。">
          <DesktopRateLimits enabled={desktop && snapshot?.engineState === 'ready'} disabled={busy} />
        </Card>}
        {desktop && <Card title="自动暂停">
          <Setting name="计费网络暂停" description="暂未接入"><PendingSwitch name="计费网络暂停" /></Setting>
          <Setting name="低电量暂停" description="暂未接入"><PendingSwitch name="低电量暂停" /></Setting>
        </Card>}
      </> },
      { id: 'security', label: '安全与日志', content: <>
        {ws.web ? <AdministratorSettings /> : <Card title="安全口令"><Setting name="冻结与解冻验证"><DisabledAction>修改口令</DisabledAction></Setting></Card>}
        <Card title="日志保留上限" tip="按天数和存储容量双重限制，先达到的上限生效。文件活动记录还受条数限制。">
          <Setting name="文件活动记录"><span className="muted">{snapshot?.activityAvailable ? retentionText(snapshot.activityRetention) : '暂不可用'}</span></Setting>
          <Setting name="常规网络记录"><span className="muted">{snapshot?.observation?.disabled ? '已关闭' : retentionText(snapshot?.observation?.retention?.regular)}</span></Setting>
          <Setting name="诊断会话记录"><span className="muted">{snapshot?.observation?.disabled ? '已关闭' : retentionText(snapshot?.observation?.retention?.diagnostic)}</span></Setting>
          {ws.connected ? <Setting name="网络诊断（JSONL）">
            <button className="text-btn" type="button" onClick={openDiagnostics}>打开网络诊断</button>
          </Setting> : null}
        </Card>
      </> },
      { id: 'engine', label: '引擎与运行', content: <>
        <Card title="运行信息"><dl className="settings-facts">{engineFacts.map(({ label, value }) => <div className="setting-row" key={label}>
          <dt>{label}</dt><dd className="mono">{value ? <button className="setting-copy" type="button" onClick={() => void ws.copyValue(value, label)} title={`复制${label}`}>{value}</button> : '—'}</dd>
        </div>)}</dl></Card>
        <div className="settings-stack">
          {(desktop || ws.web) && <Card title="应用更新"><UpdateControls web={ws.web} /></Card>}
          <Card title="引擎维护">
            <Setting name="本机空间并发" description="限制同时处理的同步空间数量。">
              <button type="button" className="btn" disabled={!ws.connected || busy} onClick={() => setResources(true)}>设置并发</button>
            </Setting>
            <Setting name="重启同步引擎" description="同步会在重启期间短暂停止。">
              <button type="button" className="btn" disabled={!ws.connected || busy} onClick={() => setRestarting(true)}>重启引擎</button>
            </Setting>
          </Card>
          {desktop && <UninstallSetting copyValue={ws.copyValue} />}
        </div>
      </> },
    ]} />
    {resources && <ResourceSettingsDialog web={ws.web} close={() => setResources(false)} />}
    {restarting && <Modal title="重启同步引擎" busy={busy} onCancel={() => setRestarting(false)} onSubmit={async event => {
      event.preventDefault();
      if (!ws.connected || busy) return;
      await ws.restart();
      setRestarting(false);
    }} actions={<>
      <button type="button" className="btn" autoFocus disabled={busy} onClick={() => setRestarting(false)}>取消</button>
      <button type="submit" className="btn primary" disabled={busy}>确认重启</button>
    </>}><p>当前同步传输将短暂停止，引擎启动后会重新连接设备。</p></Modal>}
  </div>;
}
