/* SyncCat 内容浏览页面（顶部空间标签切换 + 左路径目录树 + 中文件夹内容 + 右详情与常规格式预览/轻编辑） */
(function (global) {
  const ui = global.SyncCatUI;

  const BROWSER_SPACES = [
    {
      id: 'syncCat',
      name: 'syncCat',
      color: 'var(--brand)',
      pcRoot: 'E:\\SyncCat',
      webRoot: '/data/synccat/syncCat',
      folders: [
        { id: 'root', name: 'syncCat (根目录)', path: '/', depth: 0, count: 4 },
        { id: 'ob', name: 'ob/', path: '/ob', depth: 1, count: 5 },
        { id: 'ob-project', name: '项目/', path: '/ob/项目', depth: 2, count: 1 },
        { id: 'ob-daily', name: '每日复盘/', path: '/ob/每日复盘', depth: 2, count: 2 },
        { id: 'ob-att', name: 'attachments/', path: '/ob/attachments', depth: 2, count: 2 }
      ],
      entries: {
        root: [
          { kind: 'dir', target: 'ob', name: 'ob/', meta: '4 项' },
          { kind: 'file', id: 'sc-readme', name: 'SyncCat-设计备忘.md', ext: 'md', size: '18 KB', createdAt: '2026-11-24 09:12:30', modifiedAt: '2026-12-02 11:15:04', lastSyncedAt: '2026-12-02 11:15:09', synced: '已同步',
            content: '# SyncCat 核心设计备忘\n\n- 官方 Syncthing v2.0+ 引擎零改动静默托管。\n- Go 服务通过 REST / Events API 接入，本地仅管理已配置空间。\n- Web 端严格限定目录树边界，不暴露全局磁盘。\n\n```json\n{\n  "mode": "independent",\n  "engine": "st-v2.1.7"\n}\n```' },
          { kind: 'file', id: 'sc-art', name: '科学与工程的艺术.pdf', ext: 'pdf', size: '2.31 MB', createdAt: '2026-12-04 15:07:14', modifiedAt: '2026-12-04 15:07:14', synced: '本机已索引' },
          { kind: 'file', id: 'sc-meta', name: 'space.config.json', ext: 'json', size: '1.4 KB', createdAt: '2026-11-23 15:30:00', modifiedAt: '2026-12-01 20:10:32', lastSyncedAt: '2026-12-01 20:10:36', synced: '已同步',
            content: '{\n  "folderId": "synccat-main-9a2f",\n  "label": "syncCat",\n  "versioning": "staggered-30d",\n  "watchedSubdirs": [\n    "ob/"\n  ],\n  "rescanIntervalS": 60\n}' }
        ],
        ob: [
          { kind: 'dir', target: 'ob-daily', name: '每日复盘/', meta: '2 项' },
          { kind: 'dir', target: 'ob-att', name: 'attachments/', meta: '2 项' },
          { kind: 'file', id: 'ob-arch', name: '2026-12-02-架构日志.md', ext: 'md', size: '42 KB', createdAt: '2026-12-02 09:02:10', modifiedAt: '2026-12-02 14:28:03', lastSyncedAt: '2026-12-02 14:28:12', synced: '已同步',
            content: '# 2026-12-02 架构日志\n\n- 确定总概览三排布局，第二排拓扑与任务队列随窗口高度延伸。\n- 同步空间采用贴边贯通式左列表 + 右详情/同步历史/基础设置。\n- 内容浏览支持常规格式预览与文本轻量编辑（md / txt / json）。' },
          { kind: 'file', id: 'ob-todo', name: '工作流清单.txt', ext: 'txt', size: '6.2 KB', createdAt: '2026-11-26 10:05:14', modifiedAt: '2026-12-02 14:22:01', lastSyncedAt: '2026-12-02 14:22:05', synced: '已同步',
            content: '1. 检查 HomeLab-Hub 节点心跳状态\n2. 核验 syncCat/ob 目录同步完成度\n3. 归档本周 UI 原子规范\n4. 准备网络状态观测页原型' },
          { kind: 'dir', target: 'ob-project', name: '项目/', meta: '1 项' }
        ],
        'ob-project': [{ kind: 'file', id: 'ob-handoff', name: '交付清单.md', ext: 'md', size: '93 B',
          createdAt: '2026-12-02 14:13:40', modifiedAt: '2026-12-04 15:20:09', lastSyncedAt: '2026-12-04 15:20:42',
          synced: '1 冲突', content: '# 交付清单\n\n- 交付时间：周五 17:00\n- 导出格式：PNG\n- 核对文件名与目录\n' }],
        'ob-daily': [
          { kind: 'file', id: 'daily-1', name: '2026-12-01.md', ext: 'md', size: '9.1 KB', createdAt: '2026-12-01 17:30:00', modifiedAt: '2026-12-01 21:40:02', lastSyncedAt: '2026-12-01 21:40:11', synced: '已同步',
            content: '# 2026-12-01 复盘\n\n完成双端端口隔离设计，明确先完成独立模式再评估兼容模式。' },
          { kind: 'file', id: 'daily-2', name: '2026-11-30.txt', ext: 'txt', size: '4.5 KB', createdAt: '2026-11-30 18:22:00', modifiedAt: '2026-11-30 22:00:06', lastSyncedAt: '2026-11-30 22:00:10', synced: '已同步',
            content: '11月收尾记录：同步延迟稳定在 11ms~18ms（物理直连 / TS Direct）。' }
        ],
        'ob-att': [
          { kind: 'file', id: 'att-1', name: '拓扑结构草图.png', ext: 'png', size: '640 KB', createdAt: '2026-11-27 15:46:08', modifiedAt: '2026-12-02 13:50:24', lastSyncedAt: '2026-12-02 13:50:40', synced: '已同步', dims: '1920 × 1080 · PNG (RGBA)' },
          { kind: 'file', id: 'att-2', name: '设备实拍参考.jpg', ext: 'jpg', size: '1.2 MB', createdAt: '2026-11-30 10:48:08', modifiedAt: '2026-12-01 16:05:08', lastSyncedAt: '2026-12-01 16:05:29', synced: '已同步', dims: '2560 × 1440 · JPEG (sRGB)' }
        ]
      }
    },
    {
      id: 'eagle',
      name: 'Eagle 资源库',
      color: 'var(--amber)',
      pcRoot: 'D:\\EagleLibrary',
      webRoot: '/data/synccat/eagle',
      folders: [
        { id: 'root', name: 'EagleLibrary (根目录)', path: '/', depth: 0, count: 3 },
        { id: 'images', name: 'images/', path: '/images', depth: 1, count: 3 },
        { id: 'thumb', name: 'thumbnails/', path: '/thumbnails', depth: 1, count: 1 }
      ],
      entries: {
        root: [
          { kind: 'dir', target: 'images', name: 'images/', meta: '3 项' },
          { kind: 'dir', target: 'thumb', name: 'thumbnails/', meta: '1 项' },
          { kind: 'file', id: 'eg-meta', name: 'metadata.json', ext: 'json', size: '4.2 MB', createdAt: '2026-11-21 09:04:01', modifiedAt: '2026-12-02 14:15:05', lastSyncedAt: '2026-12-02 14:15:18', synced: '已同步',
            content: '{\n  "library": "Eagle 资源库",\n  "totalItems": 24610,\n  "folders": ["UI参考", "图标动效", "海报灵感"],\n  "syncPrioritySubdir": "images/"\n}' }
        ],
        images: [
          { kind: 'file', id: 'eg-ui', name: 'UI主视觉概念图.png', ext: 'png', size: '1.8 MB', createdAt: '2026-12-02 14:28:32', modifiedAt: '2026-12-02 14:29:40', lastSyncedAt: null, synced: '同步中', dims: '1920 × 1080 · PNG' },
          { kind: 'file', id: 'eg-photo', name: '桌面工作台配色.jpg', ext: 'jpg', size: '2.6 MB', createdAt: '2026-11-29 15:10:49', modifiedAt: '2026-12-02 12:40:07', lastSyncedAt: '2026-12-02 12:40:16', synced: '已同步', dims: '2048 × 1365 · JPEG' },
          { kind: 'file', id: 'eg-note', name: '素材整理规范.txt', ext: 'txt', size: '3.1 KB', createdAt: '2026-11-24 09:00:00', modifiedAt: '2026-12-01 19:12:02', lastSyncedAt: '2026-12-01 19:12:10', synced: '已同步',
            content: '命名规则：<模块>-<主题>-<日期>.png\n禁止直接覆盖他人正在修改的 PSD 原文件。' }
        ],
        thumb: [
          { kind: 'file', id: 'eg-th1', name: 'UI参考图_084.png', ext: 'png', size: '210 KB', createdAt: '2026-12-02 13:39:22', modifiedAt: '2026-12-02 13:40:00', lastSyncedAt: '2026-12-02 13:40:02', synced: '已同步', dims: '800 × 450 · PNG' }
        ]
      }
    },
    {
      id: 'work',
      name: '工作资料',
      color: 'var(--green)',
      pcRoot: 'D:\\Work\\Docs',
      webRoot: '/data/synccat/work-docs',
      folders: [
        { id: 'root', name: 'Docs (根目录)', path: '/', depth: 0, count: 3 },
        { id: 'q4', name: '季度报表/', path: '/季度报表', depth: 1, count: 2 },
        { id: 'meeting', name: '会议纪要/', path: '/会议纪要', depth: 1, count: 1 }
      ],
      entries: {
        root: [
          { kind: 'dir', target: 'q4', name: '季度报表/', meta: '2 项' },
          { kind: 'dir', target: 'meeting', name: '会议纪要/', meta: '1 项' },
          { kind: 'file', id: 'wk-idx', name: '索引说明.md', ext: 'md', size: '2.8 KB', createdAt: '2026-11-19 16:41:42', modifiedAt: '2026-12-02 10:38:12', lastSyncedAt: '2026-12-02 10:38:21', synced: '已同步',
            content: '# 工作资料目录\n\n- 季度报表/：预算表与核算数据\n- 会议纪要/：产品与技术评审记录' }
        ],
        q4: [
          { kind: 'file', id: 'wk-xlsx', name: '2026Q4-预算表.xlsx', ext: 'other', size: '2.4 MB', createdAt: '2026-11-23 14:07:32', modifiedAt: '2026-12-02 14:10:24', lastSyncedAt: '2026-12-02 14:10:33', synced: '已同步' },
          { kind: 'file', id: 'wk-cfg', name: 'budget-rules.json', ext: 'json', size: '1.8 KB', createdAt: '2026-11-23 14:41:08', modifiedAt: '2026-12-02 11:20:12', lastSyncedAt: '2026-12-02 11:20:17', synced: '已同步',
            content: '{\n  "quarter": "2026Q4",\n  "currency": "CNY",\n  "reviewRequired": true\n}' }
        ],
        meeting: [
          { kind: 'file', id: 'wk-m1', name: 'M0原型评审纪要.md', ext: 'md', size: '14 KB', createdAt: '2026-11-30 11:23:54', modifiedAt: '2026-12-02 12:04:08', lastSyncedAt: '2026-12-02 12:04:19', synced: '已同步',
            content: '# M0 原型评审纪要\n\n1. 确认总概览三排结构与无箭头拓扑。\n2. 确认同步空间贯通左列表 + 右详情/同步历史/基础设置。' }
        ]
      }
    },
    {
      id: 'design',
      name: '设计素材',
      color: 'var(--purple)',
      pcRoot: 'E:\\SyncCat\\设计',
      webRoot: '/data/synccat/design',
      folders: [
        { id: 'root', name: '设计 (根目录)', path: '/', depth: 0, count: 3 },
        { id: 'logo', name: '标志/', path: '/标志', depth: 1, count: 1 },
        { id: 'final', name: '终稿输出/', path: '/终稿输出', depth: 1, count: 2 }
      ],
      entries: {
        root: [
          { kind: 'dir', target: 'final', name: '终稿输出/', meta: '2 项' },
          { kind: 'dir', target: 'logo', name: '标志/', meta: '1 项' },
          { kind: 'file', id: 'ds-spec', name: '配色参数.json', ext: 'json', size: '2.1 KB', createdAt: '2026-11-25 16:21:03', modifiedAt: '2026-12-02 09:42:05', lastSyncedAt: '2026-12-02 09:42:11', synced: '已同步',
            content: '{\n  "brand": "#2563eb",\n  "green": "#059669",\n  "amber": "#d97706",\n  "purple": "#7c3aed"\n}' }
        ],
        logo: [{ kind: 'file', id: 'ds-logo', name: '猫头线条对照.png', ext: 'png', size: '29.3 KB',
          createdAt: '2026-12-02 10:21:12', modifiedAt: '2026-12-04 10:18:07', lastSyncedAt: '2026-12-03 18:17:40',
          synced: '1 冲突', image: global.SyncCatRecoveryImages.current }],
        final: [
          { kind: 'file', id: 'ds-psd', name: '海报-终稿.psd', ext: 'other', size: '184 MB', createdAt: '2026-11-26 10:21:12', modifiedAt: '2026-12-02 10:21:08', lastSyncedAt: '2026-12-01 18:17:40', synced: '已同步' },
          { kind: 'file', id: 'ds-jpg', name: '海报预览.jpg', ext: 'jpg', size: '3.4 MB', createdAt: '2026-11-28 14:56:03', modifiedAt: '2026-12-02 10:18:35', lastSyncedAt: '2026-12-02 10:18:42', synced: '已同步', dims: '2400 × 1350 · JPEG' }
        ]
      }
    }
  ];

  const TEXT_EXTS = new Set(['md', 'txt', 'json']);
  const IMG_EXTS = new Set(['png', 'jpg', 'jpeg']);
  const timestamp = new Intl.DateTimeFormat('sv-SE', {
    timeZone: 'Asia/Shanghai', year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23'
  });

  function fileSize(text) {
    const bytes = new Blob([text]).size;
    if (bytes < 1000) return bytes + ' B';
    if (bytes < 1000000) return Number((bytes / 1000).toFixed(1)) + ' KB';
    return Number((bytes / 1000000).toFixed(1)) + ' MB';
  }

  const formats = new Map();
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
    const html = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="' + path + '"/></svg>';
    for (const ext of extensions.split(' ')) formats.set(ext, { html, color: 'var(--' + color + ')' });
  }

  function getEntryIcon(entry) {
    if (entry.kind === 'dir') return { html: ui.icons.folderOpen, color: 'var(--brand)' };
    return formats.get(entry.ext?.toLowerCase()) || { html: ui.icons.file, color: 'var(--brand)' };
  }

  function renderSimpleMarkdown(mdText) {
    const lines = String(mdText || '').split('\n');
    let out = [];
    let inCode = false;
    let inList = false;
    let codeBuf = [];

    for (const raw of lines) {
      if (raw.trim().startsWith('```')) {
        if (!inCode) {
          if (inList) { out.push('</ul>'); inList = false; }
          inCode = true;
          codeBuf = [];
        } else {
          out.push(`<pre>${ui.esc(codeBuf.join('\n'))}</pre>`);
          inCode = false;
        }
        continue;
      }
      if (inCode) { codeBuf.push(raw); continue; }
      const t = raw.trim();
      if (t.startsWith('# ')) {
        if (inList) { out.push('</ul>'); inList = false; }
        out.push(`<h2>${ui.esc(t.slice(2))}</h2>`);
      } else if (t.startsWith('- ')) {
        if (!inList) { out.push('<ul>'); inList = true; }
        out.push(`<li>${ui.esc(t.slice(2))}</li>`);
      } else if (t === '') {
        if (inList) { out.push('</ul>'); inList = false; }
      } else {
        if (inList) { out.push('</ul>'); inList = false; }
        out.push(`<p>${ui.esc(t)}</p>`);
      }
    }
    if (inList) out.push('</ul>');
    if (inCode) out.push(`<pre>${ui.esc(codeBuf.join('\n'))}</pre>`);
    return out.join('') || '<p style="color:var(--text-muted);">（空文档）</p>';
  }

  function renderSampleImageSvg(file) {
    const isJpg = file.ext === 'jpg' || file.ext === 'jpeg';
    const c1 = isJpg ? '#059669' : '#2563eb';
    const c2 = isJpg ? '#0ea5e9' : '#7c3aed';
    return `
      <svg viewBox="0 0 480 270" width="460" height="258">
        <defs>
          <linearGradient id="imgMockGrad" x1="0" y1="0" x2="1" y2="1">
            <stop offset="0%" stop-color="${c1}" stop-opacity="0.22" />
            <stop offset="100%" stop-color="${c2}" stop-opacity="0.28" />
          </linearGradient>
        </defs>
        <rect width="480" height="270" rx="10" fill="var(--bg-card)" stroke="var(--border)" />
        <rect x="18" y="18" width="444" height="196" rx="8" fill="url(#imgMockGrad)" />
        <circle cx="115" cy="90" r="28" fill="${c1}" fill-opacity="0.32" />
        <path d="M18,214 L145,120 L245,184 L335,102 L462,214 Z" fill="${c2}" fill-opacity="0.22" />
        <text x="240" y="246" text-anchor="middle" font-size="12" font-family="var(--font-mono)" fill="var(--text-secondary)">${ui.esc(file.name)} · ${ui.esc(file.dims || '只读原图预览')}</text>
      </svg>`;
  }

  function renderBrowserPage(containerId, { getRecoveryInfo, openHistory, openConflict, onFileChange } = {}) {
    const host = document.getElementById(containerId);
    if (!host) return { setPlatform() {} };

    const folded = new Set();
    let activeSpaceId = BROWSER_SPACES[0].id;
    let activeFolderId = BROWSER_SPACES[0].folders[1].id;
    let activeFileId = BROWSER_SPACES[0].entries.ob[2].id;
    let searchQuery = '';
    let viewMode = 'preview'; // 'preview' | 'edit'
    let platform = 'pc';
    let webRole = '';
    let uploadId = 0;
    // 两端保留各自的本地文件与草稿，尚未同步的保存只改变当前节点。
    const library = { pc: structuredClone(BROWSER_SPACES), web: structuredClone(BROWSER_SPACES) };
    const drafts = { pc: new Map(), web: new Map() };
    const canRead = space => platform === 'pc' || Boolean(webRole && space.id !== 'design');
    const canWrite = () => platform === 'pc' || webRole === 'editor';
    const currentPath = (folder, file) => [...folder.path.split('/').filter(Boolean), file.name].join('/');

    function locate(name, path) {
      const space = library[platform].find(item => item.name === name);
      if (!space) return null;
      if (!path) return { space };
      const pieces = path.split('/');
      const fileName = pieces.pop();
      if (!fileName || [...pieces, fileName].some(part => !part || part === '.' || part === '..')) return null;
      const folder = space.folders.find(item => item.path === '/' + pieces.join('/'));
      if (!folder) return null;
      const file = space.entries[folder.id]?.find(item => item.kind === 'file' && item.name === fileName);
      return { space, folder, file, fileName };
    }

    function getSpace() {
      return library[platform].find(s => s.id === activeSpaceId) || library[platform][0];
    }

    function getEntries() {
      const sp = getSpace();
      const raw = sp.entries[activeFolderId] || [];
      const q = searchQuery.trim().toLowerCase();
      if (!q) return raw;
      return raw.filter(item => item.name.toLowerCase().includes(q));
    }

    function getActiveFile() {
      const sp = getSpace();
      const list = sp.entries[activeFolderId] || [];
      const found = list.find(e => e.kind === 'file' && e.id === activeFileId);
      if (found) return found;
      return list.find(e => e.kind === 'file') || null;
    }

    function selectSpace(spaceId) {
      folded.clear();
      activeSpaceId = spaceId;
      const sp = getSpace();
      activeFolderId = sp.folders[0].id;
      const firstFile = (sp.entries[activeFolderId] || []).find(e => e.kind === 'file');
      activeFileId = firstFile ? firstFile.id : '';
      searchQuery = '';
      viewMode = 'preview';
      renderAll();
    }

    function selectFolder(folderId) {
      global.notePreview.detach();
      activeFolderId = folderId;
      const sp = getSpace();
      const folder = sp.folders.find(entry => entry.id === folderId);
      for (const parent of sp.folders) {
        if (parent.path === '/' || folder?.path.startsWith(parent.path + '/')) folded.delete(parent.id);
      }
      searchQuery = '';
      const search = host.querySelector('#browserSearchInput');
      if (search) search.value = '';
      const firstFile = (sp.entries[activeFolderId] || []).find(e => e.kind === 'file');
      activeFileId = firstFile ? firstFile.id : '';
      viewMode = 'preview';
      renderTreeAndListAndDetail();
    }

    function buildTopbarHtml() {
      const sp = getSpace();
      const tabsHtml = BROWSER_SPACES.map(s => `
        <button type="button" class="space-tab ${s.id === activeSpaceId ? 'active' : ''}" data-br-space="${ui.esc(s.id)}">
          <span class="legend-dot" style="background:${s.color};margin:0;"></span>
          <span>${ui.esc(s.name)}</span>
        </button>`).join('');

      const rightControls = platform === 'web'
        ? `${ui.statusBadge(webRole === 'read' ? '只读权限' : '可上传', 'green')}
           ${webRole !== 'read' && canRead(sp) ? '<button type="button" class="btn btn-sm" data-web-upload>上传文件</button>' : ''}
           <button type="button" class="btn btn-sm" data-web-signout>退出 Web 会话</button>
           ${ui.iconBtn({ icon: 'sync', label: '刷新目录', tip: '刷新当前空间目录索引', onClick: "SyncCatUI.pushToast('已刷新当前目录内容')" })}`
        : `${ui.iconBtn({ icon: 'folderOpen', label: '系统打开目录', tip: '在系统文件管理器中打开当前目录', id: 'btnBrowserOpenFolder' })}
           ${ui.iconBtn({ icon: 'sync', label: '刷新目录', tip: '刷新当前空间目录索引', onClick: "SyncCatUI.pushToast('已刷新当前目录内容')" })}`;

      return `
        <div class="browser-topbar">
          <div style="display:flex;align-items:center;gap:12px;flex-wrap:wrap;min-width:0;">
            <div class="page-title-wrap">
              <h1 class="page-title" style="font-size:15.5px;">内容浏览</h1>
              <span class="tip-icon" data-tip="顶部切换同步空间，左栏浏览路径文件夹，中栏查看内容，右栏预览或轻量编辑基础文本（jpg/png/txt/md/json）。">?</span>
            </div>
            <div class="browser-space-tabs">${tabsHtml}</div>
          </div>
          <div class="header-actions">${canRead(sp) ? `<button class="btn btn-sm" data-global-index>全局索引</button>
            ${activeFolderId !== 'root' && canWrite() ? '<button class="btn btn-sm" data-scan-folder>扫描此目录</button>' : ''}` : ''}${rightControls}</div>
        </div>`;
    }

    function buildTreeHtml() {
      const sp = getSpace();
      let hiddenBelow = Infinity;
      return sp.folders.map((f, index) => {
        if (f.depth > hiddenBelow) return '';
        const parent = sp.folders[index + 1]?.depth > f.depth;
        hiddenBelow = folded.has(f.id) ? f.depth : Infinity;
        const isActive = f.id === activeFolderId;
        const padLeft = 8 + f.depth * 14;
        return `
          <div class="tree-node-row" style="padding-left:${padLeft}px">
          ${parent ? `<button type="button" data-br-toggle="${ui.esc(f.id)}" aria-label="切换 ${ui.esc(f.name)}" aria-expanded="${!folded.has(f.id)}">${folded.has(f.id) ? '▸' : '▾'}</button>` : '<span></span>'}
          <button type="button" class="tree-node-btn ${isActive ? 'active' : ''}" data-br-folder="${ui.esc(f.id)}">
            <span class="tree-node-left">
              <span class="tree-node-ico" style="color:${isActive ? 'var(--brand)' : sp.color};display:inline-flex;">${ui.icons.folderOpen}</span>
              <span class="tree-node-label mono">${ui.esc(f.name)}</span>
            </span>
            <span class="kpi-sub mono">${f.count}</span>
          </button></div>`;
      }).join('');
    }

    function buildListRowsHtml() {
      const entries = getEntries();
      if (!entries.length) {
        return `<div class="kpi-sub" style="padding:20px 14px;text-align:center;">当前目录暂无匹配项</div>`;
      }
      return entries.map(entry => {
        const ico = getEntryIcon(entry);
        const isActive = entry.kind === 'file' && entry.id === activeFileId;
        const rightMeta = entry.kind === 'dir'
          ? `${entry.meta}`
          : `${entry.size} · ${entry.modifiedAt.slice(5, 16)}`;
        return `
          <button type="button" class="browser-entry ${isActive ? 'active' : ''}" data-entry-kind="${entry.kind}" data-entry-id="${ui.esc(entry.kind === 'dir' ? entry.target : entry.id)}">
            <span class="browser-entry-ico" style="color:${ico.color};">${ico.html}</span>
            <span class="browser-entry-name ${entry.kind === 'file' ? 'mono' : ''}">${ui.esc(entry.name)}</span>
            <span class="browser-entry-meta">${ui.esc(rightMeta)}</span>
          </button>`;
      }).join('');
    }

    function buildDetailHtml() {
      const file = getActiveFile();
      if (!file) {
        return `
          <div class="browser-detail-body" style="justify-content:center;align-items:center;text-align:center;">
            <div class="kpi-sub">从中间列表选择一个文件以查看详情、预览或编辑</div>
          </div>`;
      }

      const isText = TEXT_EXTS.has(file.ext);
      const isImg = IMG_EXTS.has(file.ext);
      const currentText = drafts[platform].get(file.id) ?? file.content ?? '';
      const syncBadge = file.synced.includes('冲突')
        ? ui.statusBadge(file.synced, 'red')
        : ui.statusBadge(file.synced, { 已同步: 'green', 同步中: 'blue', 待同步: 'amber' }[file.synced] || 'gray');

      let bodySection = '';
      if (isText) {
        const isDirty = currentText !== file.content;
        const toolbarHtml = `
          <div class="browser-foot-bar">
            <div style="display:flex;align-items:center;gap:8px;">
              <div class="segmented segmented-xs" id="browserModeSwitch">
                <button type="button" class="${viewMode === 'preview' ? 'active' : ''}" data-br-mode="preview">预览</button>
                ${canWrite() ? `<button type="button" class="${viewMode === 'edit' ? 'active' : ''}" data-br-mode="edit">编辑</button>` : ''}
              </div>
              <span class="kpi-sub mono" id="browserEditStatus">UTF-8${isDirty ? ' · 未保存' : ''}</span>
            </div>
            <div style="display:flex;align-items:center;gap:6px;">
              ${file.ext === 'json' && viewMode === 'edit' ? '<button type="button" class="btn btn-sm" id="btnFormatJson">格式化</button>' : ''}
              ${viewMode === 'edit' ? `<button type="button" class="btn btn-primary btn-sm" id="btnSaveFile" ${isDirty ? '' : 'disabled'}>保存改动</button>` : ''}
            </div>
          </div>`;

        let viewerHtml = '';
        if (viewMode === 'edit') {
          viewerHtml = `<textarea class="browser-editor" id="browserTextEditor">${ui.esc(currentText)}</textarea>`;
        } else if (file.ext === 'md') {
          viewerHtml = `<div class="browser-md-render">${renderSimpleMarkdown(currentText)}</div>`;
        } else {
          viewerHtml = `<pre class="browser-code-pre">${ui.esc(currentText)}</pre>`;
        }

        bodySection = `<div class="browser-preview-box">${toolbarHtml}${viewerHtml}</div>`;
      } else if (isImg) {
        bodySection = `
          <div class="browser-preview-box">
            <div class="browser-img-stage">${file.image ? `<img src="${ui.esc(file.image)}" alt="${ui.esc(file.name)}" style="max-width:100%;max-height:260px;object-fit:contain;">` : renderSampleImageSvg(file)}</div>
            <div class="browser-foot-bar">
              <span class="kpi-sub mono">${ui.esc(file.dims || '只读图片预览')} · 保护原图哈希</span>
              <div style="display:flex;gap:6px;">
                <button type="button" class="btn btn-sm" data-br-download>下载原图</button>
                ${platform === 'pc' ? '<button type="button" class="btn btn-primary btn-sm" data-br-system-open>本机软件打开</button>' : ''}
              </div>
            </div>
          </div>`;
      } else {
        bodySection = `
          <div class="browser-preview-box" style="justify-content:center;align-items:center;border:1px dashed var(--border-strong);border-radius:var(--radius-sm);padding:20px;text-align:center;">
            <div class="browser-entry-ico" style="width:28px;height:28px;color:var(--purple);">${ui.icons.file}</div>
            <strong style="font-size:13px;">${ui.esc(file.name)}</strong>
            <div class="kpi-sub">${ui.esc(file.size)} · 当前格式不支持在线预览或编辑</div>
            <div style="display:flex;gap:8px;margin-top:4px;">
              <button type="button" class="btn btn-primary btn-sm" data-br-download>下载文件</button>
              ${platform === 'pc' ? '<button type="button" class="btn btn-sm" data-br-system-open>系统打开</button>' : ''}
            </div>
          </div>`;
      }

      const sp = getSpace();
      const folder = sp.folders.find(f => f.id === activeFolderId) || sp.folders[0];
      const root = platform === 'web' ? sp.webRoot : sp.pcRoot;
      const separator = platform === 'web' ? '/' : '\\';
      const fullPath = [root, ...folder.path.split('/').filter(Boolean), file.name].join(separator);
      const recovery = getRecoveryInfo?.(sp.name, currentPath(folder, file));

      return `
        <div class="browser-pane-head">
          <span class="card-title mono" style="font-size:12.5px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;">${ui.esc(file.name)}</span>
          <div class="header-actions">
            ${canWrite() ? '<button class="btn btn-sm" data-scan-file>扫描此文件</button>' : ''}
            ${recovery?.pending ? '<button type="button" class="btn btn-sm" data-br-conflict>处理冲突</button>' : ''}
            ${recovery?.versionId ? '<button type="button" class="btn btn-sm" data-br-history>历史版本</button>' : ''}
            ${ui.iconBtn({ icon: 'download', label: '下载文件', tip: '下载当前文件', id: 'btnBrowserDownload' })}
          </div>
        </div>
        <div class="browser-detail-body">
          <section class="browser-properties" aria-labelledby="browserPropertiesHeading">
            <h2 class="subsec-title" id="browserPropertiesHeading">文件属性</h2>
            <dl class="browser-property-grid">
              <div class="browser-path-field"><dt>完整路径</dt><dd>
                <button type="button" class="browser-property-path mono" id="browserCopyPath" data-copy-path="${ui.esc(fullPath)}" aria-label="复制完整路径 ${ui.esc(fullPath)}" title="点击复制完整路径">
                  <span>${ui.esc(fullPath)}</span><svg aria-hidden="true" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5"><rect x="7" y="7" width="10" height="10" rx="2"/><path d="M12 4H5a1 1 0 0 0-1 1v7"/></svg>
                </button>
              </dd></div>
              <div><dt>文件大小</dt><dd class="mono">${ui.esc(file.size)}</dd></div>
              <div><dt>同步状态</dt><dd>${syncBadge}</dd></div>
              <div><dt>创建时间</dt><dd class="mono">${ui.esc(file.createdAt)}</dd></div>
              <div><dt>修改时间</dt><dd class="mono">${ui.esc(file.modifiedAt)}</dd></div>
              <div><dt>本机最近应用</dt><dd class="mono">${ui.esc(file.lastSyncedAt || '未知')}</dd></div>
              <div><dt>设备同步</dt><dd><button class="btn btn-sm" type="button" data-check-current="${ui.esc(currentPath(folder,file))}">查看同步情况</button></dd></div>
            </dl>
          </section>
          ${bodySection}
        </div>`;
    }

    function bindAllEvents() {
      host.querySelectorAll('[data-br-space]').forEach(btn => {
        btn.addEventListener('click', () => selectSpace(btn.dataset.brSpace));
      });
      const filterEl = host.querySelector('#browserSearchInput');
      if (filterEl) {
        filterEl.addEventListener('input', (e) => {
          searchQuery = e.target.value;
          const listBox = host.querySelector('#browserListScroll');
          if (listBox) {
            listBox.innerHTML = buildListRowsHtml();
            bindListEvents();
          }
        });
      }
      bindTreeEvents();
      bindListEvents();
      bindDetailEvents();
    }

    function bindTreeEvents() {
      host.querySelectorAll('[data-br-toggle]').forEach(btn => {
        btn.addEventListener('click', () => {
          const id = btn.dataset.brToggle;
          if (folded.has(id)) folded.delete(id);
          else folded.add(id);
          const tree = host.querySelector('#browserTreeScroll');
          tree.innerHTML = buildTreeHtml();
          bindTreeEvents();
          tree.querySelector(`[data-br-toggle="${CSS.escape(id)}"]`)?.focus();
        });
      });
      host.querySelectorAll('[data-br-folder]').forEach(btn => {
        btn.addEventListener('click', () => selectFolder(btn.dataset.brFolder));
      });
    }

    function bindListEvents() {
      host.querySelectorAll('[data-entry-id]').forEach(btn => {
        btn.addEventListener('click', () => {
          if (btn.dataset.entryKind === 'dir') {
            selectFolder(btn.dataset.entryId);
          } else {
            activeFileId = btn.dataset.entryId;
            viewMode = 'preview';
            renderListAndDetail();
          }
        });
      });
    }

    function bindDetailEvents() {
      const download = () => {
        const file = getActiveFile();
        if (file.payload || file.content !== undefined) ui.downloadPreview(file.name, file.payload ?? file.content, file.payload?.type || 'text/plain;charset=utf-8');
        else if (file.image) {
          const link = Object.assign(document.createElement('a'), { href: file.image, download: file.name });
          link.click();
        } else ui.pushToast('已发起下载样例');
      };
      host.querySelectorAll('#btnBrowserDownload, [data-br-download]').forEach(button => button.addEventListener('click', download));
      host.querySelector('[data-br-system-open]')?.addEventListener('click', () => ui.pushToast('系统打开样例 · ' + getActiveFile().name));
      const openRecovery = (callback) => {
        const space = getSpace();
        const folder = space.folders.find(item => item.id === activeFolderId);
        callback?.(space.name, currentPath(folder, getActiveFile()));
      };
      host.querySelector('[data-br-history]')?.addEventListener('click', () => openRecovery(openHistory));
      host.querySelector('[data-br-conflict]')?.addEventListener('click', () => openRecovery(openConflict));
      const pathEl = host.querySelector('#browserCopyPath');
      if (pathEl) {
        pathEl.addEventListener('click', () => {
          ui.copyRawText(pathEl.dataset.copyPath, `已复制文件路径：${pathEl.dataset.copyPath}`);
        });
      }

      host.querySelectorAll('[data-br-mode]').forEach(btn => {
        btn.addEventListener('click', () => {
          viewMode = btn.dataset.brMode;
          renderDetailOnly();
        });
      });

      const editor = host.querySelector('#browserTextEditor');
      if (editor) {
        editor.addEventListener('input', (e) => {
          const file = getActiveFile();
          const changed = e.target.value !== file.content;
          if (changed) drafts[platform].set(file.id, e.target.value);
          else drafts[platform].delete(file.id);
          host.querySelector('#browserEditStatus').textContent = changed ? 'UTF-8 · 未保存' : 'UTF-8';
          host.querySelector('#btnSaveFile').disabled = !changed;
        });
      }

      const formatBtn = host.querySelector('#btnFormatJson');
      if (formatBtn) {
        formatBtn.addEventListener('click', () => {
          try {
            const parsed = JSON.parse(editor.value);
            editor.value = JSON.stringify(parsed, null, 2);
            editor.dispatchEvent(new Event('input'));
            ui.pushToast('JSON 已格式化');
          } catch {
            ui.pushToast('JSON 语法有误，无法格式化');
          }
        });
      }

      const saveBtn = host.querySelector('#btnSaveFile');
      if (saveBtn) {
        saveBtn.addEventListener('click', () => {
          const file = getActiveFile();
          if (!file || !drafts[platform].has(file.id)) return;
          file.content = drafts[platform].get(file.id);
          file.size = fileSize(file.content);
          file.modifiedAt = timestamp.format(new Date());
          file.synced = '待同步';
          onFileChange?.(getSpace().name, currentPath(getSpace().folders.find(folder => folder.id === activeFolderId), file), file);
          drafts[platform].delete(file.id);
          viewMode = 'preview';
          renderListAndDetail();
          ui.pushToast(`「${file.name}」已保存在当前设备，等待同步`);
        });
      }
    }

    function renderDetailOnly() {
      const col = host.querySelector('#browserDetailCol');
      if (col) {
        col.innerHTML = buildDetailHtml();
        bindDetailEvents();
      }
    }

    function renderListAndDetail() {
      const listCol = host.querySelector('#browserListScroll');
      if (listCol) {
        listCol.innerHTML = buildListRowsHtml();
        bindListEvents();
      }
      renderDetailOnly();
    }

    function renderTreeAndListAndDetail() {
      const sp = getSpace();
      const folder = sp.folders.find(f => f.id === activeFolderId) || sp.folders[0];
      const treeBox = host.querySelector('#browserTreeScroll');
      const crumb = host.querySelector('#browserCrumb');
      if (treeBox) {
        treeBox.innerHTML = buildTreeHtml();
        bindTreeEvents();
      }
      if (crumb) {
        crumb.textContent = `${sp.name}${folder.path === '/' ? '' : folder.path}`;
      }
      renderListAndDetail();
    }

    function renderAll() {
      global.notePreview.detach();
      const sp = getSpace();
      const folder = sp.folders.find(f => f.id === activeFolderId) || sp.folders[0];
      if (platform === 'web' && !webRole) {
        host.innerHTML = '<div class="browser-shell"><div class="browser-topbar"><h1 class="page-title">内容浏览</h1></div><div class="card records-empty"><p>登录 HomeLab Web 后可按空间授权查阅文件。</p><button type="button" class="btn btn-primary" data-web-login>登录样例</button></div></div>';
        host.querySelector('[data-web-login]').addEventListener('click', openWebLogin);
        return;
      }
      if (!canRead(sp)) {
        host.innerHTML = `<div class="browser-shell">${buildTopbarHtml()}<div class="card records-empty" role="status">当前账号没有「${ui.esc(sp.name)}」的查阅权限</div></div>`;
        bindAllEvents();
        return;
      }
      host.innerHTML = `
        <div class="browser-shell">
          ${buildTopbarHtml()}
          <div class="browser-split">
            <aside class="browser-tree-col">
              ${platform === 'pc' ? global.notePreview.button : ''}
              <div class="browser-pane-head">
                <span class="card-title" style="font-size:12.5px;">路径文件夹</span>
                <span class="kpi-sub mono">${sp.folders.length} 级</span>
              </div>
              <div class="browser-tree-scroll" id="browserTreeScroll">${buildTreeHtml()}</div>
            </aside>

            <section class="browser-list-col">
              <div class="browser-pane-head" style="gap:10px;">
                <span class="browser-crumb" id="browserCrumb">${ui.esc(sp.name)}${folder.path === '/' ? '' : ui.esc(folder.path)}</span>
                <div class="search-box" style="width:146px;flex-shrink:0;">
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/></svg>
                  <input type="text" class="search-input" id="browserSearchInput" style="height:25px;font-size:11.5px;" placeholder="过滤..." value="${ui.esc(searchQuery)}" />
                </div>
              </div>
              <div class="browser-list-scroll" id="browserListScroll">${buildListRowsHtml()}</div>
            </section>

            <section class="browser-detail-col" id="browserDetailCol">
              ${buildDetailHtml()}
            </section>
          </div>
        </div>`;

      bindAllEvents();
    }

    function openWebLogin() {
      ui.previewAction({
        title: 'HomeLab Web 登录样例', size: 's', actionLabel: '进入内容浏览',
        bodyHtml: '<label class="preview-field"><span>选择样例身份</span><select name="role"><option value="read">只读访问者</option><option value="upload">有权上传</option><option value="editor">有权上传及编辑</option></select></label>'
      }, (form, dialog) => {
        webRole = form.elements.role.value;
        dialog.addEventListener('close', renderAll, { once: true });
      });
    }

    function upload() {
      const space = getSpace();
      if (platform !== 'web' || !webRole || webRole === 'read' || !canRead(space)) return;
      const folder = space.folders.find(item => item.id === activeFolderId);
      ui.previewAction({ title: '上传单个文件', size: 'm', actionLabel: '保存到此目录',
        bodyHtml: `<p>${ui.esc(space.name + folder.path)}</p><label class="preview-field"><span>选择文件</span><input type="file" name="file"></label>
          <p class="kpi-sub">留空可试用「外出交接.txt」样例。</p><p data-upload-warning class="backup-warning" role="status"></p>`
      }, (form, dialog) => {
        const source = form.elements.file.files[0];
        const name = source?.name ?? '外出交接.txt';
        const entries = space.entries[folder.id];
        if (entries.some(entry => entry.name === name)) {
          dialog.querySelector('[data-upload-warning]').textContent = '目录中已有同名文件，请先核对已有内容。';
          return false;
        }
        const text = 'HomeLab 已保存这份单文件上传样例。';
        const now = timestamp.format(new Date());
        const file = { kind: 'file', id: 'uploaded-' + ++uploadId, name, ext: source ? 'other' : 'txt',
          size: source ? source.size + ' B' : fileSize(text), payload: source, content: source ? undefined : text,
          createdAt: now, modifiedAt: now, synced: '待同步' };
        entries.push(file);
        folder.count++;
        searchQuery = '';
        activeFileId = file.id;
        viewMode = 'preview';
        dialog.addEventListener('close', () => { renderAll(); ui.pushToast('文件已保存到当前节点 · 模拟上传'); }, { once: true });
      });
    }

    function showIndex() {
      const space = getSpace();
      const dialog = ui.previewDialog({ title:'全局索引', bodyHtml:'<div data-index-content></div>' });
      const body = dialog.querySelector('[data-index-content]');
      function browse(id) {
        const folder = space.folders.find(f => f.id === id);
        const parent = space.folders.find(f => f.path === (folder.path.slice(0,folder.path.lastIndexOf('/')) || '/'));
        const entries = space.entries[id] || [];
        body.innerHTML = `<p class="preview-note">引擎索引可能包含尚未下载的文件。此处只读，每页最多 50 项。</p>
          <div class="records-filter-row">${id !== 'root' ? `<button type="button" class="btn btn-sm" data-branch="${parent?.id || 'root'}">上一级</button>` : ''}
            <strong>${ui.esc(space.name + folder.path)}</strong></div>
          <dl class="records-facts">${entries.map(row => `<div><dt>${row.kind === 'dir' ?
            `<button type="button" class="text-btn" data-branch="${row.target}">${ui.esc(row.name)}</button>` : ui.esc(row.name)}</dt>
            <dd>${ui.esc(row.size || row.meta || '目录')}</dd></div>`).join('')}
            ${id === 'root' ? '<div><dt>同步清单.txt</dt><dd>1.8 KB</dd></div>' : ''}</dl>`;
      }
      body.addEventListener('click', event => {
        const button = event.target.closest('[data-branch]');
        if (button) browse(button.dataset.branch);
      });
      browse(activeFolderId);
    }

    host.addEventListener('click', event => {
      if (event.target.closest('[data-global-index]')) showIndex();
      if (event.target.closest('[data-scan-folder]')) ui.pushToast('已请求扫描当前目录 · 原型演示');
      if (event.target.closest('[data-scan-file]')) ui.pushToast('已请求扫描当前文件 · 原型演示');
      const check = event.target.closest('[data-check-current]');
      if (check) global.checkCurrentVersion(check.dataset.checkCurrent, getSpace().name);
      if (platform === 'pc' && event.target.closest('[data-br-note]')) global.notePreview.open(getSpace(), host.querySelector('.browser-split'));
      if (event.target.closest('#btnBrowserOpenFolder')) ui.pushToast('本机目录样例 · ' + getSpace().pcRoot);
      if (event.target.closest('[data-web-upload]')) upload();
      if (event.target.closest('[data-web-signout]')) { webRole = ''; viewMode = 'preview'; renderAll(); }
    });

    renderAll();

    return {
      openSpace(name, path) {
        const target = locate(name, path) ?? locate(name);
        if (!target) return false;
        if (!target.file) { selectSpace(target.space.id); return true; }
        folded.clear();
        activeSpaceId = target.space.id;
        activeFolderId = target.folder.id;
        activeFileId = target.file.id;
        searchQuery = '';
        viewMode = 'preview';
        renderAll();
        return true;
      },
      getFile(name, path) { return locate(name, path)?.file; },
      canRestore(name, path) {
        const target = locate(name, path);
        return Boolean(target?.folder && canRead(target.space) && canWrite());
      },
      applyVersion(name, path, version) {
        const found = locate(name, path);
        if (!found?.folder) return false;
        const now = timestamp.format(new Date());
        const file = found.file || {
          kind: 'file', id: 'restored-' + ++uploadId, name: found.fileName,
          ext: found.fileName.split('.').at(-1).toLowerCase(), createdAt: now
        };
        if (!found.file) {
          found.space.entries[found.folder.id].push(file);
          found.folder.count++;
        }
        Object.assign(file, { content: version.content, image: version.image, size: version.size, modifiedAt: now, synced: '待同步' });
        drafts[platform].delete(file.id);
        renderAll();
        return true;
      },
      setPlatform(nextPlatform) {
        const next = nextPlatform === 'web' ? 'web' : 'pc';
        if (next === platform) return;
        platform = next;
        viewMode = canWrite() && drafts[platform].has(activeFileId) ? 'edit' : 'preview';
        renderAll();
      }
    };
  }

  global.renderBrowserPage = renderBrowserPage;
  ui.renderSimpleMarkdown = renderSimpleMarkdown;
})(window);
