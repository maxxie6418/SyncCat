import { useCallback, useDeferredValue, useState } from 'react';
import { navigation } from './layout';
import type { Page } from './layout';
import { Modal } from './Modal';
import { desktop } from './runtime';
import type { Workspace } from './useWorkspace';
import { consoleURL, ResultNotice, useResourceQuery } from './web/consoleState';
import { api } from './web/requests';

type ActivityMatch = { id: number; path: string; space: string };

export function GlobalSearch({ ws, close, openPage, openSpace, openDevice, openActivity }: {
  ws: Workspace; close: () => void; openPage: (page: Page) => void; openSpace: (id: string) => void;
  openDevice: (id: string) => void; openActivity: (space: string, path: string) => void;
}) {
  const [text, setText] = useState('');
  const query = useDeferredValue(text.trim().toLowerCase());
  const web = ws.web;
  const workspace = ws.snapshot;
  const read = useCallback((signal: AbortSignal) => {
    const parameters = { q: query, space: '', action: '' };
    return web ? api<{ items: ActivityMatch[] }>(consoleURL('activity', parameters), undefined, signal)
      : desktop.activity<{ items: ActivityMatch[] }>(parameters);
  }, [query, web]);
  const activity = useResourceQuery(query && ws.connected ? read : null);
  const contains = (value: string) => value.toLowerCase().includes(query);
  const spaces = new Map(workspace?.spaces.map(space => [space.id, space.label || space.id]));
  const local = workspace?.deviceId;
  const localName = workspace?.deviceName || local;
  const results = [
    ...navigation.filter(item => (web || !('webOnly' in item)) && contains(item.title)).map(item => ({
      key: item.id, label: item.title, section: '页面', select: () => openPage(item.id),
    })),
    ...Array.from(spaces, ([id, label]) => ({ id, label })).filter(item => query && contains(item.label)).slice(0, 6).map(item => ({
      key: `space/${item.id}`, label: item.label, section: '同步空间', select: () => openSpace(item.id),
    })),
    ...(local && localName && query && (contains(localName) || contains(local)) ? [{
      key: 'local', label: localName, section: '本机设备', select: () => openDevice(local),
    }] : []),
    ...(workspace?.devices ?? []).filter(device => query && [device.name, device.alias, device.reportedName, device.id]
      .some(value => value && contains(value))).slice(0, 6).map(device => ({
      key: `device/${device.id}`, label: device.name || device.id,
      section: ['设备', device.reportedName !== device.name && device.reportedName, device.id.split('-')[0]].filter(Boolean).join(' · '),
      select: () => openDevice(device.id),
    })),
    ...Array.from(new Map((activity.value?.items ?? []).filter(item => spaces.has(item.space))
      .map(item => [`${item.space}/${item.path}`, item])).values()).slice(0, 8).map(item => ({
        key: `activity/${item.id}`, label: item.path, section: spaces.get(item.space) ?? item.space,
        select: () => openActivity(item.space, item.path),
      })),
  ];
  function choose(run: () => void) {
    close();
    run();
  }
  return <Modal title="搜索 SyncCat" size="medium" busy={false} onCancel={close}
    onSubmit={event => { event.preventDefault(); if (results[0]) choose(results[0].select); }}
    actions={<button type="button" className="btn" onClick={close}>关闭</button>}>
    <input data-dialog-focus type="search" className="setting-select" aria-label="搜索页面、空间、设备和文件活动"
      placeholder="页面、空间、设备和文件活动" value={text} onChange={event => setText(event.target.value)} />
    <ul className="console-list search-results" aria-label="搜索结果">
      {results.map(result => <li key={result.key}><button type="button" className="console-list-button"
        onClick={() => choose(result.select)}><span>{result.label}</span><small>{result.section}</small></button></li>)}
    </ul>
    <ResultNotice error={activity.error} pending={!!query && ws.connected && !activity.value} />
    {query && !results.length && (!ws.connected || activity.value) ? <p className="muted">没有匹配结果</p> : null}
  </Modal>;
}
