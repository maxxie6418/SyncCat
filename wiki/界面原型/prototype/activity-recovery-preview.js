/* 活动和恢复页共用的节点样例。刷新原型后重新载入。 */
(function (global) {
  const sampleDate = '2026-12-04';
  const spaces = ['syncCat', 'Eagle 资源库', '工作资料', '设计素材'];

  function createActivityRecoveryPreview(node, queue) {
    const remote = 'Office-PC-B';
    const otherNode = node === 'HomeLab-Hub' ? 'Office-PC-A' : 'HomeLab-Hub';
    const today = time => `${sampleDate}T${time}`;
    const textVersion = (device, modifiedAt, content) => ({
      device, modifiedAt, content, size: `${new TextEncoder().encode(content).length} B`
    });
    const notes = {
      id: 'handoff', space: 'syncCat', path: 'ob/项目/交付清单.md', detectedAt: today('15:24:19'),
      current: textVersion(node, today('15:20:09'), '# 交付清单\n\n- 交付时间：周五 17:00\n- 导出格式：PNG\n- 核对文件名与目录\n'),
      incoming: textVersion(remote, today('15:22:35'), '# 交付清单\n\n- 交付时间：周五 16:30\n- 导出格式：PNG + PDF\n- 核对文件名与目录\n')
    };
    const artwork = {
      id: 'artwork', space: '设计素材', path: '标志/猫头线条对照.png', detectedAt: today('10:21:06'),
      current: { device: node, modifiedAt: today('10:18:07'), size: '29.3 KB', image: global.SyncCatRecoveryImages.current },
      incoming: { device: remote, modifiedAt: today('10:16:23'), size: '30.8 KB', image: global.SyncCatRecoveryImages.incoming }
    };
    const meeting = { id: 'meeting', space: '工作资料', path: '会议纪要/评审记录.txt' };
    const report = { id: 'report', space: '设计素材', path: '交付/设计交付评审.pdf' };
    const files = [notes, artwork, meeting, report];
    const conflicts = [notes, artwork];
    const archives = {
      handoff: [{ ...textVersion(remote, '2026-12-02T09:05:30', '# 交付清单\n\n- 交付时间：待定\n- 核对文件名与目录\n'),
        id: 'handoff-before-update', archivedAt: '2026-12-02T14:13:40', reason: '远端更新前留存' }],
      meeting: [{ ...textVersion(node, '2026-11-21T13:35:12', '评审记录\n通过交付清单，下一轮核对导出格式。\n'),
        id: 'meeting-before-delete', archivedAt: '2026-11-24T11:32:21', reason: '远端删除前留存' }],
      artwork: [artwork.incoming, artwork.current].map((version, i) => ({
        ...version, id: 'artwork-archive-' + i, modifiedAt: `2026-11-${28 - i}T10:00:00`,
        archivedAt: `2026-11-${29 - i}T11:00:00`, reason: '远端更新前留存'
      })),
      report: global.SyncCatRecoveryDocuments.map((version, i) => ({
        ...version, id: 'report-archive-' + i, device: remote,
        modifiedAt: `2026-12-0${3 - i}T11:20:00`, archivedAt: `2026-12-0${3 - i}T14:50:00`, reason: '远端更新前留存'
      }))
    };
    const collections = [
      ['syncCat', 'ob/项目', '里程碑记录', 'md', (title, version) => `# ${title}\n\n- 第 ${version} 次修订\n- 核对设备与同步空间\n- 更新交付清单\n`],
      ['syncCat', '配置', '空间配置', 'json', (title, version) => JSON.stringify({ name: title, revision: version, scanInterval: version * 30 }, null, 2)],
      ['工作资料', '季度报表', '费用明细', 'csv', (_title, version) => `项目,金额,单位\n资料费,${version * 180},元\n设备费,${version * 540},元\n服务费,${version * 300},元\n`],
      ['工作资料', '会议纪要', '会议记录', 'txt', (title, version) => `${title}\n版本 ${version}\n核对本轮评审结论。\n下次会议确认执行情况。\n`],
      ['设计素材', '交付', '输出说明', 'md', (title, version) => `# ${title}\n\n- 修订 ${version}\n- 检查图像尺寸和输出命名\n- 交付给评审人员\n`],
      ['设计素材', '规范/标志', '资源规范', 'txt', (title, version) => `${title}\n版本 ${version}\n保留原图和可编辑源文件。\n`]
    ];
    for (const [collection, [space, folder, label, ext, body]] of collections.entries()) {
      for (let i = 1; i <= 6; i++) {
        const id = `archive-${collection}-${i}`;
        const title = `${label}-${String(i).padStart(2, '0')}`;
        files.push({ id, space, path: `${folder}/${title}.${ext}` });
        archives[id] = Array.from({ length: 3 + i % 3 }, (_, index) => {
          const day = 30 - i - index - collection;
          const date = `2026-11-${day}`;
          return {
            ...textVersion(index % 2 ? node : remote, `${date}T09:20:00`, body(title, 5 - index)),
            id: `${id}-${index}`, archivedAt: `${date}T13:${String(i * 3).padStart(2, '0')}:00`, reason: '远端更新前留存'
          };
        });
      }
    }
    const events = [
      ...conflicts.map(file => ({
        at: file.detectedAt, type: 'conflict', space: file.space, path: file.path,
        device: file.incoming.device, fileId: file.id
      })),
      { at: today('15:07:24'), type: 'add', space: 'syncCat', path: '科学与工程的艺术.pdf', device: node,
        basis: '本机记录到文件创建', size: '2.31 MB', batch: 'pdf', current: true },
      { at: today('15:06:18'), type: 'change', space: 'syncCat', path: 'ob/参考目录.txt', device: node,
        basis: '缺少此前的文件记录，无法区分新增和修改' },
      { at: today('15:10:07'), type: 'add', space: 'Eagle 资源库', path: 'images/参考/', device: node,
        summary: '同目录新增 24 项', items: Array.from({ length: 24 }, (_, i) => `素材-${String(i + 1).padStart(2, '0')}.png`) },
      { at: today('14:28:12'), type: 'modify', space: 'syncCat', path: 'ob/2026-12-02-架构日志.md', device: node, basis: '已记录同一路径的旧版本', current: false },
      { at: today('14:22:05'), type: 'transfer', space: 'syncCat', path: 'ob/工作流清单.txt', device: node,
        summary: '本机已应用' },
      ...queue.filter(task => task.status === 'done').map(task => ({
        at: today(`${task.meta}:00`), type: 'transfer', space: task.lib, path: task.folder, device: node, summary: '本节点同步完成'
      })),
      { at: archives.handoff[0].archivedAt, type: 'archive', space: notes.space, path: notes.path, device: node,
        summary: archives.handoff[0].reason, fileId: notes.id, versionId: archives.handoff[0].id },
      { at: archives.meeting[0].archivedAt, type: 'archive', space: meeting.space, path: meeting.path, device: node,
        summary: archives.meeting[0].reason, fileId: meeting.id, versionId: archives.meeting[0].id },
      { at: archives.meeting[0].archivedAt, type: 'delete', space: meeting.space, path: meeting.path, device: otherNode,
        summary: '旧版已归档' }
    ];
    const processed = new Map();
    let restoreCount = 0;

    return {
      node, spaces, files, events,
      cutoffDate(days) {
        if (!days) return '';
        const cutoff = new Date(sampleDate);
        cutoff.setUTCDate(cutoff.getUTCDate() - (Number(days) - 1));
        return cutoff.toISOString().slice(0, 10);
      },
      getVersions: fileId => archives[fileId] ?? [],
      findFile: (space, path) => files.find(file => file.space === space && file.path === path),
      getPendingConflicts: () => conflicts.filter(file => !processed.has(file.id)),
      getResolution: fileId => processed.get(fileId),
      resolve(file, keep, current = file.current) {
        if (processed.has(file.id)) return processed.get(file.id);
        const at = today(`15:30:${String(processed.size).padStart(2, '0')}`);
        const label = keep === 'current' ? '已保留当前主版本' : '已采用冲突副本';
        const displaced = keep === 'current' ? file.incoming : current;
        const version = { ...displaced, id: `${file.id}-conflict-archive`, archivedAt: at, reason: '冲突处理留存' };
        const result = { file, label, version, current: keep === 'current' ? current : file.incoming };
        archives[file.id] = [version, ...(archives[file.id] ?? [])];
        processed.set(file.id, result);
        const entry = { at, space: file.space, path: file.path, device: node, fileId: file.id, versionId: version.id };
        events.unshift({ ...entry, type: 'resolved', summary: label }, { ...entry, type: 'archive', summary: version.reason });
        return result;
      },
      restore(file, version, current, apply) {
        const index = restoreCount++;
        const at = today(`15:35:${String(index % 60).padStart(2, '0')}`);
        const entry = { at, space: file.space, path: file.path, device: node, fileId: file.id };
        if (current) {
          const saved = { ...current, id: `${file.id}-restore-backup-${index}`, archivedAt: at, reason: '原位恢复前留存' };
          archives[file.id] = [saved, ...(archives[file.id] ?? [])];
          events.unshift({ ...entry, type: 'archive', summary: saved.reason, versionId: saved.id });
        }
        if (!apply(file, version)) return false;
        events.unshift({ ...entry, type: 'restore', summary: '原位恢复完成 · 等待同步', versionId: version.id });
        return true;
      }
    };
  }

  global.createActivityRecoveryPreview = createActivityRecoveryPreview;
})(window);
