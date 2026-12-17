import { useCallback, useState } from 'react';
import { observedPathLabel, type ObservationQuery } from './model';
import { recordLabels } from './ObservationHistory';
import { desktop } from './runtime';
import { webCommands } from './web/requests';
import { ResultNotice, useResourceQuery } from './web/consoleState';

export function ConnectionHistory({ id, web, revision }: { id: string; web: boolean; revision: number }) {
  const [open, setOpen] = useState(false);
  const read = useCallback(async (signal: AbortSignal) => {
    const to = Date.now();
    const query: ObservationQuery = { mode: 'regular', deviceId: id, connectionsOnly: true, from: to - 86400000, to };
    const rows = [];
    let partial = false;
    // The store bounds each page by both record and segment count.
    for (let i = 0; i < 6 && !signal.aborted; i++) {
      const page = await (web ? webCommands : desktop).observationQuery(query);
      partial ||= page.gap || !!page.writeGap;
      for (const row of page.records ?? []) {
        if (row.kind === 'gap') partial = true;
        else if (row.kind !== 'traffic' && row.kind !== 'resumed' && recordLabels[row.kind]) rows.push(row);
      }
      if (!page.next || rows.length >= 12) break;
      if (i === 5) partial = true;
      query.cursor = page.next;
    }
    return { rows: rows.sort((a, b) => b.at - a.at).slice(0, 12), partial };
  }, [id, web, revision]);
  const data = useResourceQuery(open ? read : null, 15000);
  return <details className="device-rate-limits" onToggle={e => setOpen(e.currentTarget.open)}>
    <summary>连接历史 · 近 24 小时</summary>
    <ResultNotice pending={!data.value} error={data.error} />
    {data.value && <>
      <div className="device-tailnet-actions"><small>最近 12 条 · 本机记录</small>
        <button type="button" className="text-btn" onClick={data.refresh}>刷新记录</button></div>
      {!data.value.rows.length && <small>暂无可见连接记录</small>}
      {data.value.partial && <small role="status">记录可能不完整</small>}
      <ol className="connection-history">{data.value.rows.map((row, i) =>
        <li key={i}><time className="mono">{new Date(row.at).toLocaleString('zh-CN', { month: '2-digit', day: '2-digit',
          hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })}</time>
          <span>{row.kind === 'disconnected' ? '检测到链路断开' : recordLabels[row.kind]}
            {row.path ? ' · ' + observedPathLabel(row.channel, row.path)
              : row.channel === 'native' ? ' · 原生' : row.channel === 'tailnet' ? ' · Tailnet' : ''}</span></li>)}</ol>
    </>}
  </details>;
}
