/* 同一份归档数据的文件、时间和目录索引。 */
(function (global) {
  const ui = global.SyncCatUI;
  const origin = version => version.reason.startsWith('远端') ? '同步归档' : '应用归档';
  const layouts = { files: '文件清单', timeline: '归档时间线', folders: '目录索引' };
  const formats = { md: 'Markdown', txt: '纯文本', png: '图片', pdf: 'PDF', csv: 'CSV', json: 'JSON' };
  const pageSize = 8;
  const fileName = file => file.path.split('/').at(-1);
  const extension = file => fileName(file).split('.').at(-1).toLowerCase();
  const parentPath = file => file.path.split('/').slice(0, -1).join('/') || '根目录';
  const directoryId = file => file.space + '/' + parentPath(file);
  const formatTime = value => value.replace('T', ' ');

  function renderFilePreview(file, version) {
    if (version.pageImage) return `<figure class="archive-page">
      <img src="${ui.esc(version.pageImage)}" alt="${ui.esc(fileName(file))} 第 1 页"><figcaption class="kpi-sub mono">1 / 1 页</figcaption>
    </figure>`;
    if (version.image) return `<figure class="archive-image"><img src="${ui.esc(version.image)}" alt="${ui.esc(fileName(file))} 的归档版本"></figure>`;
    if (extension(file) === 'md') return `<div class="browser-md-render archive-markdown">${ui.renderSimpleMarkdown(version.content)}</div>`;
    if (extension(file) === 'csv') {
      const [header, ...rows] = version.content.trim().split(/\r?\n/).map(row => row.split(','));
      return `<div class="records-table-scroll"><table class="archive-csv">
        <thead><tr>${header.map(cell => `<th scope="col">${ui.esc(cell)}</th>`).join('')}</tr></thead>
        <tbody>${rows.map(row => `<tr>${row.map(cell => `<td>${ui.esc(cell)}</td>`).join('')}</tr>`).join('')}</tbody>
      </table></div>`;
    }
    return `<pre class="archive-text">${ui.esc(version.content)}</pre>`;
  }

  function createRecoveryArchive(host, initialPreview, { getVersioning, openVersioning, exportVersion, restoreVersion, canRestore }) {
    const selectOptions = Object.entries(formats).map(([ext, label]) => `<option value="${ext}">${label}</option>`).join('');
    host.innerHTML = `<form class="records-filters archive-toolbar" aria-label="筛选历史版本">
      ${ui.previewChoices('历史版本布局', layouts, 'files')}
      <input type="search" name="query" class="records-search" placeholder="搜索文件名或路径" aria-label="搜索历史版本">
      <select class="select-sm" name="space" aria-label="按来源空间筛选">
        <option value="">全部空间</option>
        ${initialPreview.spaces.map(space => `<option>${ui.esc(space)}</option>`).join('')}
      </select>
      <select class="select-sm" name="origin" aria-label="按归档来源筛选"><option value="">全部来源</option><option>同步归档</option><option>应用归档</option></select>
      <select class="select-sm" name="format" aria-label="按文件格式筛选"><option value="">全部格式</option>${selectOptions}</select>
      <select class="select-sm" name="days" aria-label="按归档时间筛选">
        <option value="">全部归档时间</option><option value="7">近 7 天</option><option value="30">近 30 天</option>
      </select>
      <span class="kpi-sub records-filter-count" data-archive-count role="status"></span>
    </form><div data-recovery-versions></div>`;
    const filters = host.querySelector('form');
    const result = host.querySelector('[data-recovery-versions]');
    const count = host.querySelector('[data-archive-count]');
    let preview = initialPreview;
    let layout = 'files';
    let page = 0;
    let activeDirectory = null;
    let fileId = 'handoff';
    let versionId;
    let activeFile;
    let activeVersion;
    let listed;

    function getFiles() {
      const { query, space, format, days } = filters.elements;
      const text = query.value.trim().toLowerCase();
      const cutoff = preview.cutoffDate(days.value);
      return preview.files
        .filter(file => (!space.value || file.space === space.value) &&
          (!format.value || extension(file) === format.value) && file.path.toLowerCase().includes(text))
        .map(file => ({ file, saved: preview.getVersions(file.id).filter(version => version.archivedAt >= cutoff && (!filters.elements.origin.value || filters.elements.origin.value === origin(version))) }))
        .filter(item => item.saved.length)
        .sort((a, b) => b.saved[0].archivedAt.localeCompare(a.saved[0].archivedAt));
    }

    function showDirectories(directories) {
      const spaces = Map.groupBy(directories, item => item.space);
      return `<section class="card archive-folders">
        <h2 class="card-title">来源目录</h2>
        <div class="archive-directories">${[...spaces].map(([space, folders]) => `<section>
          <h3>${ui.esc(space)}</h3>
          ${folders.map(item => `<button type="button" data-archive-folder="${ui.esc(item.id)}" aria-pressed="${item.id === activeDirectory}" title="${ui.esc(item.path)}"><span>${ui.esc(item.path)}</span><span class="mono">${item.count}</span></button>`).join('')}
        </section>`).join('')}</div>
      </section>`;
    }

    function showResults(pageItems, pageCount) {
      const items = layout === 'timeline'
        ? [...Map.groupBy(pageItems, item => item.version.archivedAt.slice(0, 10))].map(([date, versions]) => `
          <li class="archive-date"><time class="mono" datetime="${date}">${date}</time></li>
          ${versions.map(({ file, version }) => `<li><button type="button" data-archive-version="${version.id}" data-archive-file="${file.id}"
            aria-pressed="${file.id === fileId && version.id === versionId}">
            <span class="mono archive-tick">${version.archivedAt.slice(11, 16)}</span>
            <span class="archive-row-text"><strong>${ui.esc(fileName(file))}</strong><small>${ui.esc(file.space)} · ${origin(version)} · ${ui.esc(version.reason)}</small></span>
          </button></li>`).join('')}`).join('')
        : pageItems.map(({ file, saved }) => `<li><button type="button" data-archive-file="${file.id}" aria-pressed="${file.id === fileId}">
            <span class="archive-row-text"><strong>${ui.esc(fileName(file))}</strong><small>${ui.esc(file.space)} / ${ui.esc(parentPath(file))}</small></span>
            <span class="archive-row-stats mono"><time datetime="${saved[0].archivedAt}">${saved[0].archivedAt.slice(5, 10)}</time><small>${saved.length} 版</small></span>
          </button></li>`).join('');
      return `<section class="card archive-index">
        <div class="card-header"><h2 class="card-title">${layout === 'timeline' ? '归档记录' : '留存文件'}</h2>
          <span class="kpi-sub mono">${listed.length} ${layout === 'timeline' ? '版' : '项'}</span></div>
        <ul>${items}</ul>
        ${pageCount > 1 ? `<div class="archive-pagination">
          <button type="button" class="btn btn-sm" data-archive-page="-1"${page === 0 ? ' disabled' : ''}>上一页</button>
          <span class="mono kpi-sub">${page + 1} / ${pageCount}</span>
          <button type="button" class="btn btn-sm" data-archive-page="1"${page + 1 === pageCount ? ' disabled' : ''}>下一页</button>
        </div>` : ''}
      </section>`;
    }

    function showPreview(item) {
      const { file, saved } = item;
      const position = saved.indexOf(activeVersion);
      const exportLabel = preview.node === 'HomeLab-Hub' ? '下载版本' : '导出版本';
      return `<section class="card archive-detail">
        <div class="archive-detail-head">
          <div class="recovery-detail-head">
            <h2>${ui.esc(fileName(file))}</h2>
            <span class="records-path mono">${ui.esc(file.space)} / ${ui.esc(file.path)}</span>
          </div>
          <div class="header-actions">
            ${canRestore?.(file, activeVersion) ? '<button type="button" class="btn btn-sm" data-archive-restore>恢复到原位置</button><button type="button" class="btn btn-sm" data-archive-copy>恢复到其他位置</button>' : ''}
            <button type="button" class="btn btn-primary btn-sm" data-export-file="${file.id}" data-export-version="${activeVersion.id}">${exportLabel}</button>
          </div>
        </div>
        <div class="archive-version-switch">
          <button type="button" class="btn btn-sm" data-archive-step="-1"${position === 0 ? ' disabled' : ''}>较新</button>
          <select class="select-sm mono" aria-label="选择归档版本" data-archive-revision>
            ${saved.map(version => `<option value="${version.id}"${version.id === versionId ? ' selected' : ''}>${formatTime(version.archivedAt)} · ${origin(version)} · ${ui.esc(version.reason)}</option>`).join('')}
          </select>
          <button type="button" class="btn btn-sm" data-archive-step="1"${position + 1 === saved.length ? ' disabled' : ''}>较旧</button>
        </div>
        <div class="archive-metadata kpi-sub">
          <span>原修改 <time class="mono" datetime="${activeVersion.modifiedAt}">${formatTime(activeVersion.modifiedAt)}</time></span>
          <strong>${origin(activeVersion)}</strong><span>来源 ${ui.esc(activeVersion.device)}</span><span class="mono">${activeVersion.size}</span>
        </div>
        <div class="records-filter-row native-history-actions">
          <button type="button" class="btn btn-sm" data-file-backup>查询此文件的冷备快照</button>
          <button type="button" class="btn btn-sm" data-open-policy>版本保留设置</button>
        </div>
        <section class="archive-preview">
          <div class="archive-preview-head"><h3>归档预览</h3><span class="kpi-sub">${formats[extension(file)]} · 只读</span></div>
          <div class="archive-preview-body">${renderFilePreview(file, activeVersion)}</div>
        </section>
      </section>`;
    }

    function render({ locate = false } = {}) {
      const all = getFiles();
      count.textContent = `${all.length} 个文件 · ${all.reduce((sum, item) => sum + item.saved.length, 0)} 个版本`;
      if (!all.length) {
        const { query, space, days, format } = filters.elements;
        const disabled = space.value && getVersioning(space.value) === 'none';
        const message = query.value || format.value || days.value || filters.elements.origin.value ? '没有符合筛选条件的历史版本' : disabled ? '此空间未启用历史版本保留' : '暂无留存版本';
        result.innerHTML = `<div class="card records-empty">${message}
          ${disabled ? '<button type="button" class="btn btn-sm" data-open-versioning>查看空间设置</button>' : ''}
        </div>`;
        return;
      }
      const directories = [...Map.groupBy(all, item => directoryId(item.file))].map(([id, files]) => ({
        id, path: parentPath(files[0].file), space: files[0].file.space, count: files.length
      }));
      const selected = all.find(item => item.file.id === fileId);
      if (layout === 'folders') {
        if (locate && selected) activeDirectory = directoryId(selected.file);
        if (!directories.some(item => item.id === activeDirectory)) activeDirectory = directories[0].id;
      }
      const files = layout === 'folders' ? all.filter(item => directoryId(item.file) === activeDirectory) : all;
      listed = layout === 'timeline'
        ? files.flatMap(({ file, saved }) => saved.map(version => ({ file, version })))
          .sort((a, b) => b.version.archivedAt.localeCompare(a.version.archivedAt))
        : files;
      const pageCount = Math.ceil(listed.length / pageSize);
      if (locate) {
        const index = listed.findIndex(item => item.file.id === fileId && (!item.version || !versionId || item.version.id === versionId));
        page = index < 0 ? 0 : Math.floor(index / pageSize);
      }
      page = Math.min(page, pageCount - 1);
      const pageItems = listed.slice(page * pageSize, (page + 1) * pageSize);
      const visible = pageItems.find(item => item.file.id === fileId && (!item.version || !versionId || item.version.id === versionId)) || pageItems[0];
      const item = files.find(candidate => candidate.file.id === visible.file.id);
      activeFile = item;
      activeVersion = visible.version || item.saved.find(version => version.id === versionId) || item.saved[0];
      fileId = item.file.id;
      versionId = activeVersion.id;
      result.innerHTML = `<div class="archive-workbench archive-${layout}">
        ${layout === 'folders' ? showDirectories(directories) : ''}
        ${showResults(pageItems, pageCount)}
        ${showPreview(item)}
      </div>`;
    }

    ui.bindPreviewChoices(filters.querySelector('.preview-choices'), value => {
      layout = value;
      render({ locate: true });
    });
    filters.addEventListener('submit', event => event.preventDefault());
    filters.elements.query.addEventListener('input', () => render({ locate: true }));
    filters.addEventListener('change', event => {
      if (event.target.matches('select')) render({ locate: true });
    });
    result.addEventListener('change', event => {
      if (!event.target.matches('[data-archive-revision]')) return;
      versionId = event.target.value;
      render({ locate: true });
      result.querySelector('[data-archive-revision]').focus({ preventScroll: true });
    });
    result.addEventListener('click', event => {
      const button = event.target.closest('button');
      if (!button) return;
      const data = button.dataset;
      if (data.archiveFolder) {
        activeDirectory = data.archiveFolder;
        page = 0;
        render();
        result.querySelector('[data-archive-folder][aria-pressed="true"]').focus({ preventScroll: true });
      }
      if (data.archiveFile) {
        fileId = data.archiveFile;
        versionId = data.archiveVersion;
        render();
        result.querySelector('[data-archive-file][aria-pressed="true"]').focus({ preventScroll: true });
      }
      if (data.archiveStep) {
        const index = activeFile.saved.indexOf(activeVersion) + Number(data.archiveStep);
        versionId = activeFile.saved[index].id;
        render({ locate: true });
        (result.querySelector(`[data-archive-step="${data.archiveStep}"]:enabled`) || result.querySelector('[data-archive-revision]')).focus({ preventScroll: true });
      }
      if (data.archivePage) {
        page += Number(data.archivePage);
        render();
        (result.querySelector(`[data-archive-page="${data.archivePage}"]:enabled`) || result.querySelector('[data-archive-file][aria-pressed="true"]')).focus({ preventScroll: true });
      }
      if (button.hasAttribute('data-open-versioning')) openVersioning(filters.elements.space.value);
      if (data.exportVersion) exportVersion(activeFile.file, activeVersion);
      if (button.hasAttribute('data-file-backup')) global.nativeBackup.query(activeFile.file.space, activeFile.file.path);
      if (button.hasAttribute('data-open-policy')) global.nativeArchive(activeFile.file.space);
      if (button.hasAttribute('data-archive-copy')) restoreVersion?.(activeFile.file, activeVersion, true);
      if (button.hasAttribute('data-archive-restore')) restoreVersion?.(activeFile.file, activeVersion);
    });
    return {
      refresh: render,
      setPreview(value) {
        preview = value;
        filters.reset();
        fileId = 'handoff';
        versionId = null;
        render({ locate: true });
      },
      open(file, version) {
        filters.reset();
        fileId = file;
        versionId = version;
        render({ locate: true });
        result.querySelector('[data-export-version]')?.focus({ preventScroll: true });
      }
    };
  }

  global.createRecoveryArchive = createRecoveryArchive;
})(window);

