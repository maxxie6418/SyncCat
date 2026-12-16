import test from 'node:test';
import assert from 'node:assert/strict';
import { archiveIndex, compareLines, extensionOf } from '../src/web/archive.ts';

test('archive grouping keeps full paths, file versions and local calendar boundaries', () => {
  const day = '2026-12-16';
  const filter = { query: '', reason: '', extension: '', from: day, to: day };
  const items = ['a/one.MD', 'b/one.MD', 'a/one.MD', 'x.txt', 'old.txt'].map((path, i) => ({
    id: String(i), path, reason: i ? 'sync' : 'edit', archivedAt: new Date(2026, 11, 16, i * 6).getTime(),
  }));
  const index = archiveIndex(items, filter);
  assert.equal(index.rows.length, 4);
  assert.equal(index.files.size, 3);
  assert.deepEqual(index.files.get('a/one.MD').map(item => item.id), ['2', '0']);
  assert.equal(index.directories.get('a/').length, 1);
  assert.equal(index.directories.get('')[0].path, 'x.txt');
  assert.equal(extensionOf('dir.with.dots/file'), '无扩展名');
  assert.equal(archiveIndex(items, { ...filter, query: 'ONE', extension: '.md', reason: 'sync' }).rows.length, 2);
  assert.equal(archiveIndex(items, { ...filter, query: 'one.MD', exact: true }).rows.length, 0);
});

test('line comparison reconstructs both inputs and bounds work for large files', () => {
  for (const [a, b] of [['a\nb\nc', 'a\nx\nb\nc'], ['', 'text'], ['a\r\nb\n', 'a\nb'], ['x\nx\ny','x\ny\nx']]) {
    const lines = compareLines(a, b);
    assert.equal(lines.filter(item => item.left).map(item => item.text).join('\n'), a);
    assert.equal(lines.filter(item => item.right).map(item => item.text).join('\n'), b);
  }
  assert.equal(compareLines('\n'.repeat(2000), ''), null);
  assert.equal(compareLines('x'.repeat(256001), ''), null);
});
