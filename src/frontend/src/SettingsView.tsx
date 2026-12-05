import { invoke } from '@tauri-apps/api/core';
import { useEffect, useState } from 'react';
import { Modal } from './Modal';
import { UpdateControls } from './UpdateControls';
import { Card, DisabledAction, Tabs, Tip } from './ui';
import type { Workspace } from './useWorkspace';
import { AdministratorSettings, TransferSettings } from './web/ServerSettings';
import './settings.css';

export type Theme = 'system' | 'light' | 'dark';

function Setting({ name, description, children }: { name: string; description?: string; children?: React.ReactNode }) {
  return <div className="setting-row">
    <div><strong>{name}</strong>{description ? <small>{description}</small> : null}</div>{children}
  </div>;
}

function PendingSelect({ name }: { name: string }) {
  return <select className="setting-select" aria-label={name} disabled><option>暂未接入</option></select>;
}

function PendingSwitch({ name }: { name: string }) {
  return <input type="checkbox" role="switch" className="setting-switch" aria-label={name + '（暂未接入）'} title="暂未接入" disabled />;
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

export function SettingsView({ ws, theme, setTheme, openDeveloperTools }: {
  ws: Workspace; theme: Theme; setTheme: (theme: Theme) => void; openDeveloperTools: () => void;
}) {
  const [restarting, setRestarting] = useState(false);
  const desktop = ws.desktopConnected;
  const busy = Boolean(ws.pending);
  const { snapshot } = ws;
  const engineFacts = [
    { label: 'SyncCat', value: snapshot?.appVersion },
    { label: 'Syncthing', value: snapshot?.engineVersion },
    { label: '锁定引擎版本', value: snapshot?.expectedEngineVersion },
    { label: 'Tailscale（tsnet）' },
    { label: '运行环境', value: ws.web ? 'Docker 服务节点' : desktop ? '桌面客户端' : '网页预览' },
    ...(!ws.web ? [{ label: '配置目录' }, { label: '数据目录' }] : []),
  ];

  return <div className="settings-view">
    <header className="page-header"><div className="page-title-wrap"><h1>系统设置</h1><Tip text="管理本机应用外观、同步偏好和引擎。" /></div></header>
    <Tabs className="settings-tabs" label="系统设置分类" items={[
      { id: 'general', label: '常规与资源', content: <>
        <Card title="外观">
          <Setting name="主题"><select className="setting-select" aria-label="主题" value={theme} onChange={event => setTheme(event.currentTarget.value as Theme)}>
            <option value="system">跟随系统</option><option value="light">浅色</option><option value="dark">深色</option>
          </select></Setting>
        </Card>
        {desktop && <Card title="启动与托盘">
          <AutostartSetting />
          <Setting name="关窗后继续同步" description="关闭窗口后后台继续同步，从托盘打开时重建窗口。" />
        </Card>}
      </> },
      { id: 'sync', label: '同步与体验', content: <>
        {ws.web ? <TransferSettings /> : <Card title="传输策略">{['本机默认路线', '全局上传上限', '全局下载上限'].map(name =>
          <Setting key={name} name={name}><PendingSelect name={name} /></Setting>)}</Card>}
        {desktop && <Card title="自动暂停">
          <Setting name="计费网络暂停" description="暂未接入"><PendingSwitch name="计费网络暂停" /></Setting>
          <Setting name="低电量暂停" description="暂未接入"><PendingSwitch name="低电量暂停" /></Setting>
        </Card>}
      </> },
      { id: 'security', label: '安全与日志', content: <>
        {ws.web ? <AdministratorSettings /> : <Card title="安全口令"><Setting name="冻结与解冻验证"><DisabledAction>修改口令</DisabledAction></Setting></Card>}
        <Card title="日志保留上限">
          <Setting name="文件活动记录"><span className="muted">{ws.web ? '30 天 · SQLite 有界存储' : '暂未接入'}</span></Setting>
          {ws.connected ? <Setting name="网络诊断（JSONL）">
            <button className="text-btn" type="button" onClick={openDeveloperTools}>{ws.web ? '打开 AI 诊断中心' : '打开开发者工具'}</button>
          </Setting> : null}
        </Card>
      </> },
      { id: 'engine', label: desktop ? '引擎与卸载' : '引擎与运行', content: <>
        <Card title={desktop ? '关于' : '运行信息'} action={desktop || ws.web ? <UpdateControls web={ws.web} /> : undefined}><dl className="settings-facts">{engineFacts.map(({ label, value }) => <div className="setting-row" key={label}>
          <dt>{label}</dt><dd className="mono">{value ? <button className="setting-copy" type="button" onClick={() => void ws.copyValue(value, label)} title={`复制${label}`}>{value}</button> : '—'}</dd>
        </div>)}</dl></Card>
        <div className="settings-stack">
          <Card title="引擎维护">
            <Setting name="重启同步引擎" description="同步会在重启期间短暂停止。">
              <button type="button" className="btn" disabled={!ws.connected || busy} onClick={() => setRestarting(true)}>重启引擎</button>
            </Setting>
          </Card>
          {desktop && <Card title="卸载"><Setting name="卸载 SyncCat"><DisabledAction>卸载选项</DisabledAction></Setting></Card>}
        </div>
      </> },
    ]} />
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
