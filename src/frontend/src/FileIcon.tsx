import { Icon } from './ui';

const formats = new Map<string, { color: string; path: string }>();
for (const [extensions, color, path] of [
  ['exe msi msix apk dmg appimage', 'purple', 'M3 4h18v16H3zM3 9h18M7 6.5h.2M11 6.5h.2M8 13h8M8 16h4'],
  ['ini cfg conf toml yaml yml env', 'text-secondary', 'M3 7h5m4 0h9M3 17h10m4 0h4M8 4h4v6H8zM13 14h4v6h-4z'],
  ['html htm', 'brand', 'M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0M2 12h20M12 2c-6 5-6 15 0 20 6-5 6-15 0-20z'],
  ['xml json js jsx ts tsx css py go rs cpp c cs java sh ps1 bat', 'amber', 'M7 6l-5 6 5 6M17 6l5 6-5 6M14 3l-4 18'],
  ['jpg jpeg png gif svg webp avif heic tiff bmp ico psd', 'green', 'M3 4h18v16H3zM3 17l5-5 3 3 5-6 5 6M8 8h1'],
  ['md markdown txt log doc docx rtf odt', 'brand', 'M5 2h10l4 4v16H5zM9 9h6M9 13h6M9 17h4'],
  ['pdf', 'red', 'M5 2h10l4 4v16H5zM9 17V8h4a2.5 2.5 0 0 1 0 5H9'],
  ['xls xlsx csv tsv ods', 'green', 'M3 4h18v16H3zM3 9h18M3 14h18M10 9v11'],
  ['ppt pptx odp', 'amber', 'M2 4h20M4 4v13h16V4M12 17v4M9 21h6M8 13V9m4 4V7m4 6v-2'],
  ['zip rar 7z tar gz bz2 xz tgz zst', 'amber', 'M3 3h18v5H3zM5 8v13h14V8M10 12h4'],
  ['mp4 mkv mov avi webm m4v', 'purple', 'M2 5h13v14H2zM15 10l7-4v12l-7-4'],
  ['mp3 wav flac m4a aac ogg opus', 'purple', 'M9 17V5l11-2v12M9 9l11-2M9 17a3 3 0 1 1-6 0 3 3 0 0 1 6 0M20 15a3 3 0 1 1-6 0 3 3 0 0 1 6 0'],
]) {
  for (const ext of extensions.split(' ')) formats.set(ext, { color, path });
}

export function FileIcon({ name }: { name: string }) {
  const ext = /\.([^.\/\\]+)$/.exec(name)?.[1].toLowerCase();
  const format = ext && formats.get(ext);
  if (!format) return <Icon name="file" />;
  return <svg className="icon" aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor"
    style={{ color: 'var(--' + format.color + ')' }} strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
    <path d={format.path} />
  </svg>;
}
