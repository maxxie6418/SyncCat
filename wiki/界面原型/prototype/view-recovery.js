/* 冲突比较、归档结果与历史版本导出。 */
(function (global) {
  const ui = global.SyncCatUI;
  const formatTime = time => time.replace('T', ' ');
  const fileName = file => file.path.split('/').at(-1);
  const labelForSide = { current: '当前主版本', incoming: '冲突副本' };

  function downloadSample(file, version, suffix) {
    const dot = fileName(file).lastIndexOf('.');
    const name = fileName(file);
    const link = document.createElement('a');
    const embedded = version.download || version.image;
    const url = embedded || URL.createObjectURL(new Blob([version.content], { type: 'text/plain;charset=utf-8' }));
    link.href = url;
    link.download = `${name.slice(0, dot)}-${suffix}${name.slice(dot)}`;
    document.body.append(link);
    link.click();
    link.remove();
    if (!embedded) setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  // 储存模式 ZIP。条目仅来自本页的样例文件。
  function zipCopies(files) {
    const encoder = new TextEncoder();
    const local = [], directory = [];
    let offset = 0, directorySize = 0;
    function header(size, fields) {
      const bytes = new Uint8Array(size);
      const data = new DataView(bytes.buffer);
      for (const [at, width, value] of fields) data['setUint' + width](at, value, true);
      return bytes;
    }
    for (const file of files) {
      for (const [side, label] of Object.entries(labelForSide)) {
        const version = file[side];
        const name = encoder.encode(`${file.id}/${label}/${fileName(file)}`);
        const content = version.image
          ? Uint8Array.from(atob(version.image.split(',')[1]), char => char.charCodeAt(0))
          : encoder.encode(version.content);
        let crc = -1;
        for (const byte of content) {
          crc ^= byte;
          for (let bit = 0; bit < 8; bit++) crc = crc >>> 1 ^ (crc & 1 ? 0xedb88320 : 0);
        }
        crc ^= -1;
        local.push(header(30, [[0,32,0x04034b50],[4,16,20],[6,16,0x800],[14,32,crc],[18,32,content.length],[22,32,content.length],[26,16,name.length]]), name, content);
        directory.push(header(46, [[0,32,0x02014b50],[4,16,20],[6,16,20],[8,16,0x800],[16,32,crc],[20,32,content.length],[24,32,content.length],[28,16,name.length],[42,32,offset]]), name);
        offset += 30 + name.length + content.length;
        directorySize += 46 + name.length;
      }
    }
    const count = files.length * 2;
    return new Blob([...local, ...directory, header(22, [[0,32,0x06054b50],[8,16,count],[10,16,count],[12,32,directorySize],[16,32,offset]])], { type: 'application/zip' });
  }

  function comparison(file) {
    const textLines = file.current.content?.split('\n');
    const otherLines = file.incoming.content?.split('\n');
    return Object.entries(labelForSide).map(([side, label]) => {
      const version = file[side];
      const lines = side === 'current' ? textLines : otherLines;
      const other = side === 'current' ? otherLines : textLines;
      return `<section class="recovery-side">

        <div class="recovery-side-head">
          <h3>${label}</h3>
          <div><span>${ui.esc(version.device)}</span><time class="mono" datetime="${version.modifiedAt}">${formatTime(version.modifiedAt)}</time><span class="mono">${version.size}</span></div>
        </div>
        ${version.image
          ? `<div class="recovery-image"><img src="${ui.esc(version.image)}" alt="${label} · ${ui.esc(fileName(file))}"></div>`
          : `<div class="recovery-code" aria-label="${label}文件内容">${lines.map((line, i) => {
            const changed = line !== other[i];
            return `<div class="${changed ? 'diff-' + side : ''}"><span aria-hidden="true">${changed ? (side === 'current' ? '−' : '+') : i + 1}</span><code>${ui.esc(line)}</code></div>`;
          }).join('')}</div>`}
      </section>`;
    }).join('');
  }

  function renderRecoveryPage(hostId, initialPreview, { getVersioning, openVersioning, onResolved, onRestored, readCurrent, canRestore, writeCurrent }) {
    const host = document.getElementById(hostId);
    let preview;
    let conflictId;
    let resolution;
    const selected = new Set();
    let comparedRevision;
    host.innerHTML = ui.pageHeader({
      title: '恢复管理',
      tip: '在当前节点处理冲突，或导出已留存的旧版本。导出会保存一份独立副本。',
      rightHtml: '<span class="records-scope" data-recovery-scope></span>'
    }) + ui.previewTabs('recovery', '恢复管理分类', { conflicts: '冲突处理', versions: '历史版本', backups: '冷备快照' }) + `
      <section class="records-pane" id="recovery-pane-conflicts" role="tabpanel" aria-labelledby="recovery-tab-conflicts"></section>
      <section class="records-pane" id="recovery-pane-versions" role="tabpanel" aria-labelledby="recovery-tab-versions" hidden></section>
      <section class="records-pane" id="recovery-pane-backups" role="tabpanel" aria-labelledby="recovery-tab-backups" hidden>
        <div class="card"><div class="card-header"><h2 class="card-title">此空间的冷备</h2>
        <select class="select-sm" aria-label="冷备来源空间" data-backup-space>${initialPreview.spaces.map(name => `<option>${ui.esc(name)}</option>`).join('')}</select></div>
        <div data-backup-results></div></div>
      </section>`;
    const source = host.querySelector('[data-backup-space]');
    const refreshBackups = () => global.nativeBackup?.snapshots(host.querySelector('[data-backup-results]'), source.value);
    source.onchange = refreshBackups;
    document.addEventListener('native-backup-update', () => {
      if (!source.closest('[role=tabpanel]').hidden) refreshBackups();
    });
    const conflictsPane = host.querySelector('#recovery-pane-conflicts');
    const archive = createRecoveryArchive(host.querySelector('#recovery-pane-versions'), initialPreview, {
      getVersioning,
      openVersioning,
      canRestore,
      restoreVersion,
      exportVersion(file, version) {
        downloadSample(file, version, version.archivedAt.replaceAll(':', '-').replace('T', '_'));
        ui.pushToast('已发起样例版本下载');
      }
    });
    const showTab = ui.bindPreviewTabs(host.querySelector('[role="tablist"]'), key => {
      if (key === 'backups') refreshBackups();
      if (key === 'versions') archive.refresh({ locate: true });
    });

    function renderConflicts() {
      const pending = preview.getPendingConflicts();
      const file = pending.find(item => item.id === conflictId);
      const live = file && readCurrent?.(file);
      comparedRevision = live?.modifiedAt;
      const list = `<section class="card recovery-list">
        <div class="card-header"><h2 class="card-title">待处理</h2><span class="mono kpi-sub">${pending.length} 项</span></div>
        ${pending.length ? `<ul>${pending.map(item => `<li>
          <div class="recovery-conflict-row"><input type="checkbox" data-select-conflict="${item.id}" aria-label="选中 ${ui.esc(fileName(item))}"${selected.has(item.id) ? ' checked' : ''}>
          <button type="button" class="recovery-item" data-recovery-conflict="${item.id}" aria-pressed="${item.id === conflictId}">
            <strong>${ui.esc(fileName(item))}</strong>
            <small>${ui.esc(item.space)} · ${ui.esc(item.incoming.device)}</small>
            <time class="mono" datetime="${item.detectedAt}">${formatTime(item.detectedAt)}</time>
          </button></div>
        </li>`).join('')}</ul><button type="button" class="btn btn-sm" data-export-batch${selected.size ? '' : ' disabled'}>批量导出两份</button>` : '<p class="kpi-sub">暂无待处理冲突</p>'}
      </section>`;
      const detail = file ? `<section class="card recovery-details">
        <div class="recovery-detail-head">
          <h2 tabindex="-1" data-conflict-heading>${ui.esc(fileName(file))}</h2>
          <span class="records-path mono">${ui.esc(file.space)} / ${ui.esc(file.path)}</span>
        </div>
        <div class="recovery-comparison">${comparison({ ...file, current: live ?? file.current })}</div>
        <div class="recovery-actions">
          <button type="button" class="btn" data-export-both>导出两份</button>
          <button type="button" class="btn" data-keep-version="current">保留当前版本</button>
          <button type="button" class="btn" data-keep-version="incoming">采用冲突副本</button>
        </div>
      </section>`
        : resolution ? `<section class="card recovery-details">
          <div class="recovery-detail-head">
            <h2 tabindex="-1" data-conflict-heading>${ui.esc(fileName(resolution.file))} · 已处理</h2>
            <p>${resolution.label}，另一份已归档。</p>
          </div>
          <div class="recovery-actions"><button type="button" class="btn btn-primary" data-view-archive>查看已归档版本</button></div>
        </section>`
        : '<section class="card"><p class="records-empty">当前节点没有待处理的冲突</p></section>';
      conflictsPane.innerHTML = `<div class="records-workbench">${list}${detail}</div>`;
      host.querySelector('#recovery-tab-conflicts').textContent = `冲突处理（${pending.length}）`;
    }

    function openConflict(id) {
      conflictId = id;
      resolution = null;
      renderConflicts();
      showTab('conflicts');
      conflictsPane.querySelector('[data-conflict-heading]')?.focus({ preventScroll: true });
    }

    function openVersion(fileId, versionId) {
      showTab('versions');
      archive.open(fileId, versionId);
    }

    function confirmResolution(file, keep) {
      const keepLabel = keep === 'current' ? '保留当前版本' : '采用冲突副本';
      const archivedLabel = labelForSide[keep === 'current' ? 'incoming' : 'current'];
      ui.previewAction({
        title: keepLabel, size: 'm', actionLabel: '确认处理',
        bodyHtml: `<p><strong>${ui.esc(fileName(file))}</strong></p>
          <p>先归档${archivedLabel}，再${keepLabel}。文件变更可能传播到其他设备。</p>
          <label class="preview-field"><span>处置样例</span><select name="scenario"><option value="normal">正常处置</option><option value="changed">文件已变化</option><option value="archive">归档失败</option></select></label>
          <p class="backup-warning" data-recovery-error role="status"></p>`
      }, (form, dialog) => {
        const current = readCurrent?.(file);
        const outcome = form.elements.scenario.value;
        const message = outcome === 'changed' || current?.modifiedAt !== comparedRevision ? '当前文件已变化，请重新比较后处理。'
          : outcome === 'archive' ? '归档失败，冲突仍待处理。请检查归档目标后重试。' : '';
        form.querySelector('[data-recovery-error]').textContent = message;
        if (message) return false;
        resolution = preview.resolve(file, keep, current ?? file.current);
        selected.delete(file.id);
        conflictId = null;
        dialog.addEventListener('close', () => {
          renderConflicts();
          onResolved(resolution);
          conflictsPane.querySelector('[data-conflict-heading]').focus({ preventScroll: true });
          ui.pushToast('模拟处理完成 · 另一份已归档');
        }, { once: true });
      });
    }

    function restoreVersion(file, version, alternate = false) {
      const verify = preview.node === 'HomeLab-Hub' ? '<label><input type="checkbox" required> 模拟管理员验证</label>' : '';
      if (alternate) {
        const target = file.path.replace(/(\.[^./]+)?$/, '-恢复副本$1');
        return ui.previewAction({
          title: '恢复到其他位置', size: 'm', actionLabel: '新建恢复副本',
          bodyHtml: `<p class="mono">${ui.esc(file.space)} / ${ui.esc(file.path)} · ${formatTime(version.archivedAt)}</p>
            <p>恢复会进入同步。只能在当前空间的已有目录中新建文件，不覆盖同名文件。</p>
            <label class="preview-field"><span>目标相对路径</span><input name="target" required maxlength="4096" value="${ui.esc(target)}"></label>
            ${verify}<p class="backup-warning" data-restore-error role="status"></p>`
        }, form => {
          const path = form.elements.target.value.trim();
          const copy = { ...file, path };
          if (path.split('/').some(part => !part || part.startsWith('.') || part.length > 255 || /[\\:*?"<>|]/.test(part)) ||
              !canRestore(copy, version) || readCurrent(copy) || !writeCurrent(copy, version)) {
            form.querySelector('[data-restore-error]').textContent = '目标文件已存在或目录不可写。请选择已有目录并使用新文件名。';
            return false;
          }
          preview.events.unshift({ at: '2026-12-04T15:38:00', type: 'restore', space: file.space, path, device: preview.node,
            summary: '恢复副本已创建 · 等待同步', fileId: file.id, versionId: version.id });
          onRestored?.();
          ui.pushToast('已创建恢复副本 · 演示');
        });
      }
      const opened = readCurrent(file);
      if (!canRestore(file, version)) return;
      ui.previewAction({
        title: '原位恢复', size: 'm', actionLabel: opened ? '归档当前版并恢复' : '恢复到原路径',
        bodyHtml: `<p class="mono">${ui.esc(file.space)} / ${ui.esc(file.path)}</p>
          <p>恢复 ${formatTime(version.archivedAt)} 的版本。${opened ? '当前文件会先存入历史版本。' : '将在原路径重新创建文件。'}恢复后的文件可能同步到其他设备。</p>
          ${verify}<p class="backup-warning" data-restore-error role="status"></p>`
      }, (form, dialog) => {
        const current = readCurrent(file);
        if (current?.modifiedAt !== opened?.modifiedAt || !canRestore(file, version)) {
          form.querySelector('[data-restore-error]').textContent = '当前文件或访问权限已变化，请重新检查。';
          return false;
        }
        if (!preview.restore(file, version, current, writeCurrent)) {
          form.querySelector('[data-restore-error]').textContent = opened ? '写入未完成，当前版本已保留在历史版本。' : '写入未完成，请检查目标目录。';
          return false;
        }
        dialog.addEventListener('close', () => {
          archive.refresh({ locate: true });
          onRestored?.();
          ui.pushToast('原位恢复样例完成');
        }, { once: true });
      });
    }

    function exportBoth(file) {
      const dialog = ui.previewDialog({
        title: '导出两份', size: 's',
        bodyHtml: `<p><strong>${ui.esc(fileName(file))}</strong></p>
          <p>分别下载两份样例，冲突仍待处理。</p>
          <div class="recovery-actions">${Object.entries(labelForSide).map(([side, label]) =>
            `<button type="button" class="btn" data-export-side="${side}">${label}</button>`).join('')}</div>`
      });
      dialog.addEventListener('click', event => {
        const button = event.target.closest('[data-export-side]');
        if (!button) return;
        const side = button.dataset.exportSide;
        downloadSample(file, file[side], labelForSide[side]);
      });
    }

    conflictsPane.addEventListener('change', event => {
      const input = event.target;
      if (!input.matches('[data-select-conflict]')) return;
      if (input.checked) selected.add(input.dataset.selectConflict);
      else selected.delete(input.dataset.selectConflict);
      conflictsPane.querySelector('[data-export-batch]').disabled = !selected.size;
    });
    conflictsPane.addEventListener('click', event => {
      if (event.target.closest('[data-export-batch]')) {
        const files = preview.getPendingConflicts().filter(item => selected.has(item.id)).map(item => ({ ...item, current: readCurrent?.(item) ?? item.current }));
        if (files.length) ui.downloadPreview('synccat-conflict-copies.zip', zipCopies(files), 'application/zip');
        return;
      }
      const item = event.target.closest('[data-recovery-conflict]');
      if (item) {
        conflictId = item.dataset.recoveryConflict;
        resolution = null;
        renderConflicts();
        conflictsPane.querySelector('[aria-pressed="true"]').focus({ preventScroll: true });
        return;
      }
      if (event.target.closest('[data-view-archive]')) {
        openVersion(resolution.file.id, resolution.version.id);
        return;
      }
      const file = preview.getPendingConflicts().find(item => item.id === conflictId);
      const keep = event.target.closest('[data-keep-version]');
      if (file && keep) confirmResolution(file, keep.dataset.keepVersion);
      if (file && event.target.closest('[data-export-both]')) exportBoth({ ...file, current: readCurrent?.(file) ?? file.current });
    });

    function setPreview(nextPreview) {
      preview = nextPreview;
      selected.clear();
      conflictId = preview.getPendingConflicts()[0]?.id;
      resolution = null;
      // One older sample edit makes application history available before the first restore.
      const handoff = preview.getVersions('handoff');
      if (!handoff.some(item => item.id === 'handoff-before-edit')) {
        const content = '# 交付清单\n\n- 确认导出格式\n';
        handoff.push({ id: 'handoff-before-edit', device: preview.node, modifiedAt: '2026-12-01T10:20:00',
          archivedAt: '2026-12-01T11:00:00', reason: '编辑前留存', content, size: new TextEncoder().encode(content).length + ' B' });
      }
      archive.setPreview(nextPreview);
      host.querySelector('[data-recovery-scope]').textContent = `归档节点 · ${preview.node}`;
      renderConflicts();
    }

    setPreview(initialPreview);
    return { setPreview, openConflict, openVersion, refreshVersions: () => archive.refresh({ locate: true }) };
  }

  global.renderRecoveryPage = renderRecoveryPage;
})(window);
