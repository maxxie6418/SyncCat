import { useEffect, useState } from 'react';
import { Icon } from '../ui';
import { Modal } from '../Modal';
import { errorMessage } from '../web/consoleState';
import { displayName } from './model';
import { send } from './transport';
import type { Panel } from './model';

export function CopyLine({ label, value, copy }: { label: string; value: string; copy: Panel['copy'] }) {
  return <div className="access-copy"><label className="app-modal-field">{label}
    <input readOnly value={value} onFocus={e => e.currentTarget.select()} spellCheck={false} />
  </label><button type="button" className="btn" onClick={() => void copy(value, label)}><Icon name="copy" />复制</button></div>;
}

export function DirectoryPicker({ panel, close, choose, local }: {
  panel: Panel;
  close: () => void;
  choose: (path: string, local: boolean, selected: string) => void;
  local: boolean;
}) {
  const [directory, setDirectory] = useState('');
  const [source, setSource] = useState(local && !panel.web && panel.view.offline ? 'local' : 'host');
  const [selected, setSelected] = useState('');
  const [items, setItems] = useState<string[]>();
  const [error, setError] = useState('');
  const { web, view: { space, device, revision } } = panel;
  useEffect(() => {
    const controller = new AbortController();
    setSelected('');
    setItems(undefined);
    setError('');
    void send(web, space, device ?? '', revision, {
      op: source === 'local' ? 'local-directories' : 'directories', path: directory,
    }, controller.signal).then(result => {
      if (!controller.signal.aborted) {
        setItems((result.entries ?? []).map(item => item.path));
        setSelected(result.selected ?? '');
        if (directory && !result.selected) setError('当前目录身份无法确认，请重新选择。');
      }
    }, e => { if (!controller.signal.aborted) setError(errorMessage(e)); });
    return () => controller.abort();
  }, [web, space, revision, device, directory, source]);
  return <Modal title="选择普通区目录" size="medium" busy={false} onCancel={close}
    onSubmit={e => {
      e.preventDefault();
      if (directory && items && selected) { choose(directory, source === 'local', selected); close(); }
    }}
    actions={<><button type="button" className="btn" onClick={close}>取消</button>
      <button className="btn primary" disabled={!directory || !items || !selected}>选择当前目录</button></>}>
    {!web && device && local && <div className="access-cluster">
      <div className="segmented">
        {(['host', 'local'] as const).map(key => <button key={key} type="button" aria-pressed={source === key}
          onClick={() => { setDirectory(''); setSource(key); }}>{key === 'host' ? '托管节点' : '本机目录'}</button>)}
      </div>
      <small>可提前分享本机已索引的目录</small>
    </div>}
    <div className="access-trail"><button type="button" className="text-btn" disabled={!directory}
      onClick={() => setDirectory(directory.split('/').slice(0, -1).join('/'))}>上一级</button>
      <span>普通区{directory && ' / ' + directory}</span></div>
    {error ? <p role="alert" className="app-modal-problem">{error}</p> : !items ? <p className="muted">正在读取目录…</p>
      : !items.length ? <p className="muted">当前没有子目录</p> : <div className="access-tree">
        {items.map(name => <button type="button" key={name} onClick={() => { setSelected(''); setDirectory(name); }}>
          <Icon name="folder" /><span>{displayName(name)}</span><Icon name="next" /></button>)}
      </div>}
  </Modal>;
}
