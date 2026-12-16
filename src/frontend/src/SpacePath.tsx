import { useState } from 'react';
import type { Space } from './model';
import { desktop } from './runtime';

export function SpacePath({ space, web, openBrowser }: {
  space: Space; web: boolean; openBrowser: (id: string) => void;
}) {
  const [failed, setFailed] = useState(false);
  return <>
    <button type="button" className="space-path mono" title={web ? '浏览空间内容' : '在资源管理器中打开'} onClick={() => {
      if (web) return openBrowser(space.id);
      setFailed(false);
      void desktop.openLocation(space.id, '', true).catch(() => setFailed(true));
    }}>{space.path}</button>
    {failed && <small role="alert">无法打开本地目录。</small>}
  </>;
}
