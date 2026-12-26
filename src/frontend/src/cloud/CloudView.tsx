import { useEffect, useState } from 'react';
import { desktop, desktopConnected } from '../runtime';
import { Badge, Blank, Icon, Tip } from '../ui';
import { errorMessage } from '../web/consoleState';
import { AccountDialog, CommandDialog, OverwriteOption, type AccountAction } from './Dialogs';
import { CloudFiles } from './CloudFiles';
import { active, capacity, connections, providers, taskStates, time, type Account, type CloudStatus, type Task } from './model';
import './cloud.css';

function useCloudStatus() {
  const [data, setData] = useState<CloudStatus>();
  const [error, setError] = useState('');
  const [version, setVersion] = useState(0);
  function refresh() { setVersion(n => n + 1); }
  useEffect(() => {
    if (!desktopConnected) return;
    let stopped = false;
    let timer: number;
    async function poll() {
      let delay = 5000;
      try {
        const result = await desktop.cloud<CloudStatus>({ action: 'status' });
        if (stopped) return;
        setData(result);
        setError('');
        if (result.tasks.some(active)) delay = 1000;
      } catch (reason) {
        if (!stopped) setError(errorMessage(reason));
      }
      if (!stopped && !document.hidden) timer = window.setTimeout(poll, delay);
    }
    function resume() { if (!document.hidden) refresh(); }
    void poll();
    document.addEventListener('visibilitychange', resume);
    return () => {
      stopped = true;
      clearTimeout(timer);
      document.removeEventListener('visibilitychange', resume);
    };
  }, [version]);
  return { data, error, refresh };
}

function Profile({ account, checking, check, configure }: {
  account: Account; checking: boolean; check: () => void; configure: (action: AccountAction) => void;
}) {
  const { used, total, free } = account;
  return <section className="cloud-profile">
    <div className="cloud-identity">
      <span className="folder-tag"><Icon name="folderOpen" /></span>
      <div>
        <h2><span title={account.name}>{account.name}</span><Badge status={connections[account.state]} /></h2>
        <small>{providers[account.kind]} · 最近检查 {time(account.checked)}</small>
      </div>
    </div>
    <div className="cloud-quota">
      <small>已用 {capacity(used)} · 剩余 {capacity(free)}</small>
      {total != null && total > 0 && used != null && used >= 0 &&
        <progress value={used} max={total} aria-label="网盘容量" title={'总容量 ' + capacity(total)} />}
    </div>
    <div className="cloud-controls">
      <button className="btn" disabled={checking} onClick={check}>{checking ? '检查中…' : '检查连接'}</button>
      <button className="btn" onClick={() => configure('edit')}>编辑账号</button>
      {account.kind !== 'webdav' && <button className="btn" onClick={() => configure('reauth')}>重新授权</button>}
      <button className="btn danger" onClick={() => configure('remove')}>移除</button>
    </div>
    {account.error && <p role="alert" className="app-modal-problem">{account.error}</p>}
  </section>;
}

const actions: Record<string, string> = {
  check: '检查连接', save: '验证并保存', reauth: '重新授权', upload: '上传', download: '下载',
};

function TaskList({ data, refresh }: { data: CloudStatus; refresh: () => void }) {
  const [filter, setFilter] = useState('');
  const [action, setAction] = useState<{ task: Task; retry: boolean }>();
  const accounts = new Map(data.accounts.map(account => [account.id, account.name]));
  const list = data.tasks.filter(task => !filter || filter === task.account);
  return <section className="cloud-tasks">
    <header className="cloud-toolbar">
      <select className="setting-select" aria-label="按账号筛选任务" value={filter} onChange={event => setFilter(event.target.value)}>
        <option value="">全部账号</option>
        {data.accounts.map(account => <option key={account.id} value={account.id}>{account.name}</option>)}
      </select>
      <small>{list.length} 条记录</small>
      <button className="btn" aria-label="刷新任务" onClick={refresh}><Icon name="refresh" /></button>
    </header>
    {!list.length && <Blank title="暂无云端任务" />}
    <div className="cloud-rows">
      {list.map(task => {
        const transfer = task.action === 'download' || task.action === 'upload';
        const download = task.action === 'download';
        return <article key={task.id} className="cloud-task">
          <div>
            <h2><Badge status={taskStates[task.state]} />{actions[task.action] || task.action} · {task.name}</h2>
            <small>{time(task.at)}{transfer && ' · ' + (accounts.get(task.account) || '原账号')}</small>
            {transfer && <>
              <p>云端{download ? '来源' : '目标'} · /{task.path}</p>
              {task.target && <p>本机{download ? '目标' : '来源'} · {task.target}</p>}
              <div className="cloud-progress">
                <small>{capacity(task.bytes)} / {task.total > 0 ? capacity(task.total) : '总量未知'}</small>
                {(task.total > 0 || active(task)) && <progress aria-label={task.name + ' 传输进度'}
                  max={task.total > 0 ? task.total : undefined} value={task.total > 0 ? task.bytes : undefined} />}
              </div>
            </>}
            {task.error && <p className="cloud-failure">{task.error}</p>}
          </div>
          {active(task) ? <button className="btn" onClick={() => setAction({ task, retry: false })}>取消任务</button>
            : task.retryable && <button className="btn" onClick={() => setAction({ task, retry: true })}>重试</button>}
        </article>;
      })}
    </div>
    {action && <CommandDialog title={action.retry ? '重试传输' : '取消任务'} close={() => setAction(undefined)}
      request={form => ({ action: action.retry ? 'retry' : 'cancel', task: action.task.id, overwrite: form.has('overwrite') })}
      confirm={action.retry ? '确认重试' : '确认取消'} complete={refresh}>
      <strong>{actions[action.task.action]} · {action.task.name}</strong>
      {action.task.target && <><p>{accounts.get(action.task.account)} · /{action.task.path}</p><p>本机 · {action.task.target}</p></>}
      <p>{action.retry ? '重试会沿用上次选择的目录。请先核对已完成的项目。' : '已完成的操作会保留。'}</p>
      {action.retry && (action.task.folder ? <small>已有的同名文件夹会跳过。</small> : <OverwriteOption />)}
    </CommandDialog>}
  </section>;
}

export default function CloudView() {
  const { data, error, refresh } = useCloudStatus();
  const [selected, setSelected] = useState('');
  const [location, setLocation] = useState({ key: '', path: '' });
  const [tasks, setTasks] = useState(false);
  const [config, setConfig] = useState<{ action: AccountAction; account?: Account }>();
  const [pending, setPending] = useState('');
  const [problem, setProblem] = useState('');
  const account = data?.accounts.find(item => item.id === selected) ?? data?.accounts[0];
  const running = data?.tasks.filter(active) ?? [];
  const changing = running.some(task => task.account === account?.id && ['save', 'reauth'].includes(task.action));
  const lastChange = data?.tasks.find(task => task.account === account?.id && task.state === 'done' && ['save', 'reauth'].includes(task.action));
  const key = JSON.stringify([account?.id, account?.revision, lastChange?.id]);
  const lastUpload = data?.tasks.find(task => task.account === account?.id && !active(task) && task.action === 'upload');
  function choose(id: string) {
    setSelected(id);
    setProblem('');
  }
  async function check(id: string) {
    setPending(id);
    setProblem('');
    try {
      await desktop.cloud({ action: 'check', id });
      refresh();
    } catch (reason) {
      setProblem(errorMessage(reason));
    } finally {
      setPending('');
    }
  }
  function openTasks() {
    refresh();
    setTasks(true);
  }

  return <section className="cloud-view">
    <header className="page-header">
      <div className="page-title-wrap">
        <h1>云端存储</h1>
        <Tip text="账号只保存在本机。手动上传或下载文件，各设备之间不会自动同步网盘内容。Google Drive 仅列出普通文件和文件夹，跳过原生文档和快捷方式。" />
      </div>
      <div className="segmented">
        <button aria-pressed={!tasks} onClick={() => setTasks(false)}>网盘文件</button>
        <button aria-pressed={tasks} onClick={openTasks}>云端任务{running.length ? ' · ' + running.length : ''}</button>
      </div>
      <button className="btn primary" disabled={!data?.available || !!error} onClick={() => setConfig({ action: 'add' })}>
        <Icon name="plus" />添加账号
      </button>
    </header>
    {error && <div className="cloud-toolbar">
      <p className="app-modal-problem" role="alert">{error}</p><button className="btn" onClick={refresh}>重试</button>
    </div>}
    {!desktopConnected ? <Blank title="请在 Windows 桌面端打开云端存储" />
      : !data ? !error && <p className="muted" role="status">正在读取本机账号…</p>
      : tasks ? <TaskList data={data} refresh={refresh} />
      : !data.available ? <div className="cloud-empty">
        <Blank title="云端组件不可用" detail="请检查安装包中的 rclone。设备间的同步仍可使用。" />
        <button className="btn" onClick={refresh}>重新检查</button>
      </div>
      : !account ? <div className="cloud-empty">
        <Blank title="连接你的第一个网盘" detail="添加账号后即可浏览、上传和下载文件，无需创建同步空间。" />
        <p>WebDAV · Google Drive{data.dropbox && ' · Dropbox'}</p>
      </div>
      : <>
        <nav aria-label="切换网盘账号" className="cloud-accounts">
          {data.accounts.map(item => <button key={item.id} aria-pressed={item.id === account.id} onClick={() => choose(item.id)}
            title={item.name + ' · ' + providers[item.kind] + ' · ' + connections[item.state].label}>
            <i className={'indicator tone-' + connections[item.state].tone} /><span>{item.name}</span>
          </button>)}
        </nav>
        <div className="cloud-workspace">
          <Profile account={account} checking={!!pending || running.some(task => task.account === account.id && task.action === 'check')}
            check={() => void check(account.id)} configure={action => setConfig({ action, account })} />
          {problem && <p className="app-modal-problem" role="alert">{problem}</p>}
          {changing ? <p role="status" className="muted">正在验证账号，请在云端任务中查看进度。</p>
            : <CloudFiles key={key} account={account} revision={lastUpload?.id} path={location.key === key ? location.path : ''}
              setPath={path => setLocation({ key, path })} transferred={openTasks} />}
        </div>
      </>}
    {config && <AccountDialog {...config} dropbox={data?.dropbox} close={() => setConfig(undefined)}
      complete={() => {
        if (config.action === 'remove') { choose(''); refresh(); }
        else openTasks();
      }} />}
  </section>;
}
