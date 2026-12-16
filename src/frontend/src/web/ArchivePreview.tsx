import { useEffect, useMemo, useState } from 'react';
import { request } from './requests';
import { ResultNotice, useResourceQuery } from './consoleState';

// Render text nodes only. Preserve the raw preview for malformed or large CSV.
function csvRows(source: string) {
  if (source.length > 256000) return null;
  const rows: string[][] = [];
  let row: string[] = [], cell = '', quoted = false, closed = false;
  for (let i = 0; i <= source.length; i++) {
    const ch = source[i];
    if (quoted) {
      if (ch === undefined) return null;
      if (ch !== '"') cell += ch;
      else if (source[i + 1] === '"') { cell += '"'; i++; }
      else { quoted = false; closed = true; }
    } else if (ch === ',' || ch === '\n' || ch === '\r' || ch === undefined) {
      if (!ch && !row.length && !cell && !closed) break;
      if (row.length >= 40 || rows.length >= 200) return null;
      row.push(cell);
      cell = '';
      closed = false;
      if (ch !== ',') {
        rows.push(row);
        row = [];
        if (ch === '\r' && source[i + 1] === '\n') i++;
      }
    } else if (closed) return null;
    else if (ch !== '"') cell += ch;
    else if (cell) return null;
    else quoted = true;
  }
  return rows.length ? rows : null;
}

export function CsvPreview({ source }: { source: string }) {
  const rows = useMemo(() => csvRows(source), [source]);
  if (!rows) return <><p role="status">超出预览限制或格式不支持，显示原文。</p><pre className="file-preview-text">{source}</pre></>;
  return <div className="file-preview-text" tabIndex={0}><table aria-label="CSV 表格"><tbody>
    {rows.map((row, i) => <tr key={i}>{row.map((value, j) => <td key={j}>{value}</td>)}</tr>)}
  </tbody></table></div>;
}

const maxPDF = 20 * 1024 * 1024;

export function PdfPreview({ link, size }: { link: string; size: number }) {
  const [active, setActive] = useState(false);
  const read = useMemo(() => async (signal: AbortSignal) => {
    const response = await request(link, { signal });
    const length = response.headers.get('content-length');
    if (!length || Number(length) !== size || size > maxPDF) {
      await response.body?.cancel();
      throw new Error('无法核对 PDF 大小，请导出查看。');
    }
    const data = await response.blob();
    if (data.size !== size || await data.slice(0, 5).text() !== '%PDF-') throw new Error('无法预览此 PDF。');
    return data.slice(0, size, 'application/pdf');
  }, [link, size]);
  const result = useResourceQuery(active ? read : null);
  const [url, setURL] = useState('');
  useEffect(() => {
    if (!result.value) return;
    const objectURL = URL.createObjectURL(result.value);
    setURL(objectURL);
    return () => URL.revokeObjectURL(objectURL);
  }, [result.value]);
  if (size > maxPDF) return <p>PDF 超过 20 MiB，请导出查看。</p>;
  if (!active) return <button className="btn" onClick={() => setActive(true)}>准备 PDF 预览</button>;
  return url && result.value ? <a href={url} className="btn" target="_blank" rel="noopener noreferrer">在新标签页查看 PDF</a>
    : <ResultNotice error={result.error} pending={!result.value} />;
}
