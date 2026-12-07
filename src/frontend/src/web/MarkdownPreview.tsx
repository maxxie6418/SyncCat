import type { ReactNode } from 'react';

function inline(text: string) {
  return text.split(/(`[^`\n]+`|\*\*[^*\n]+\*\*|\*[^*\n]+\*)/g).map((part, index) => {
    if (part.startsWith('`') && part.endsWith('`') && part.length > 2) return <code key={index}>{part.slice(1, -1)}</code>;
    if (part.startsWith('**') && part.endsWith('**') && part.length > 4) return <strong key={index}>{part.slice(2, -2)}</strong>;
    if (part.startsWith('*') && part.endsWith('*') && part.length > 2) return <em key={index}>{part.slice(1, -1)}</em>;
    return part;
  });
}

type Block = { kind: 'paragraph' | 'code' | 'quote' | 'ordered' | 'unordered'; lines: string[] };

// Render the common preview blocks as React text and elements. A synchronized
// file cannot inject HTML or trigger requests for embedded remote content.
export function MarkdownPreview({ source }: { source: string }) {
  const nodes: ReactNode[] = [];
  let block: Block | undefined;
  let fence: string | undefined;

  function flush() {
    if (!block) return;
    const { kind, lines } = block;
    const key = nodes.length;
    if (kind === 'code') nodes.push(<pre key={key}><code>{lines.join('\n')}</code></pre>);
    if (kind === 'paragraph') nodes.push(<p key={key}>{inline(lines.join(' '))}</p>);
    if (kind === 'quote') nodes.push(<blockquote key={key}>{inline(lines.join(' '))}</blockquote>);
    if (kind === 'ordered' || kind === 'unordered') {
      const items = lines.map((line, index) => <li key={index}>{inline(line)}</li>);
      nodes.push(kind === 'ordered' ? <ol key={key}>{items}</ol> : <ul key={key}>{items}</ul>);
    }
    block = undefined;
  }

  function add(kind: Block['kind'], line: string) {
    if (block?.kind !== kind) {
      flush();
      block = { kind, lines: [] };
    }
    block.lines.push(line);
  }

  for (const line of source.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (fence) {
      if (trimmed.startsWith(fence) && trimmed.split('').every(char => char === fence?.[0])) { flush(); fence = undefined; }
      else add('code', line);
      continue;
    }
    const marker = /^(\x60{3,}|~{3,})/.exec(trimmed);
    if (marker) {
      flush();
      block = { kind: 'code', lines: [] };
      fence = marker[0];
      continue;
    }
    const heading = /^(#{1,6})\s+(.+)$/.exec(trimmed);
    const ordered = /^\d+[.)]\s+(.+)$/.exec(trimmed);
    const unordered = /^[-*+]\s+(.+)$/.exec(trimmed);
    if (!trimmed) flush();
    else if (heading) {
      flush();
      const Heading = (['h2', 'h3', 'h4', 'h5', 'h6', 'h6'] as const)[heading[1].length - 1];
      nodes.push(<Heading key={nodes.length}>{inline(heading[2])}</Heading>);
    } else if (ordered) add('ordered', ordered[1]);
    else if (unordered) add('unordered', unordered[1]);
    else if (trimmed.startsWith('>')) add('quote', trimmed.slice(1).trimStart());
    else add('paragraph', trimmed);
  }
  flush();
  return <article className="file-preview-text file-markdown-preview" aria-label="Markdown 预览">{nodes}</article>;
}
