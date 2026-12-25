/* In-memory settings only. Each node has its own archive policy per space. */
(function (global) {
  const ui = global.SyncCatUI;
  const settings = new Map();
  const names = { off: '关闭', simple: '简单保留', staggered: '阶梯保留', trashcan: '回收站' };
  const keys = { off: 'none', simple: 'simple5', staggered: 'staggered30', trashcan: 'trashcan' };
  const locations = { '': '原位置', default: '默认存储 · 独立目录', nas: 'NAS 存储 · 独立目录' };
  const keyFor = name => JSON.stringify([document.querySelector('#platformSwitch .active')?.dataset.platform || global.nativeBackup?.platform, name]);
  const policy = name => settings.get(keyFor(name)) || (['Eagle 资源库', '工作资料'].includes(name)
    ? { strategy: 'simple', count: 5, days: 0, archive: '' }
    : { strategy: 'staggered', count: 0, days: 30, archive: '' });
  const options = (values, current) => Object.entries(values).map(([key, title]) =>
    `<option value="${key}"${key === current ? ' selected' : ''}>${title}</option>`).join('');

  function nativeArchive(name, action) {
    if (action === 'backup') return global.nativeBackup.plans(name);
    const web = global.nativeBackup?.platform === 'web';
    const current = policy(name);
    const key = keyFor(name);
    const dialog = ui.previewAction({
      title: '同步版本保留', size: 'm', actionLabel: '保存设置',
      bodyHtml: `<div class="native-archive-form">
        <strong>${ui.esc(name)} · 版本与备份</strong>
        <label class="preview-field"><span>版本策略</span><select name="strategy">${options(names, current.strategy)}</select></label>
        <label class="preview-field"><span>每个文件最多保留的版本数</span><input name="count" type="number" required min="1" max="1000" value="${current.count || 5}"></label>
        <label class="preview-field"><span>版本保留天数</span><input name="days" type="number" required max="36500" value="${current.days}"></label>
        <div data-policy-summary class="kpi-sub"></div>
        <label class="preview-field"><span>归档位置</span>${web
          ? '<select name="archive">' + options(locations, current.archive) + '</select>'
          : '<input name="archive" placeholder="已有目录的绝对路径，留空使用原位置" value="' + ui.esc(current.archive) + '">'}</label>
        <div class="kpi-sub">独立目录按空间创建，可选其他磁盘。原位置的同步版本和操作归档不自动搬迁，切回后可查看。磁盘离线或空间不足可能中断归档。</div>
        <div class="kpi-sub">保留期限仅适用于同步版本。缩短期限或切换策略可能清理旧版。冷备计划独立运行。</div>
        ${web ? '<label><input type="checkbox" required> 模拟管理员验证</label>' : ''}
        <div class="backup-warning" role="status"></div>
      </div>`
    }, form => {
      const { strategy, count, days, archive } = form.elements;
      const value = archive.value.trim();
      if (!web && value && (!/^[a-z]:[\\/][^\\/]/i.test(value) || /[<>|?*"]|(^|[\\/])\.\.?([\\/]|$)/.test(value))) {
        form.querySelector('[role=status]').textContent = '请填写已有目录的完整盘符及路径，例如 F:\\Archives。';
        return false;
      }
      const issue = !web && value && global.nativeBackup.archiveIssue(value);
      if (issue) {
        form.querySelector('[role=status]').textContent = issue;
        return false;
      }
      settings.set(key, { strategy: strategy.value, count: count.disabled ? 0 : Number(count.value),
        days: days.disabled ? 0 : Number(days.value), archive: value });
      document.dispatchEvent(new CustomEvent('native-archive-change', { detail: { space: name, key: keys[strategy.value] } }));
      ui.pushToast('已更新此空间的归档设置 · 原型演示');
    });
    const { strategy, count, days } = dialog.querySelector('form').elements;
    function render() {
      const mode = strategy.value;
      count.closest('label').hidden = count.disabled = mode !== 'simple';
      days.closest('label').hidden = days.disabled = mode === 'off';
      days.min = mode === 'staggered' ? 1 : 0;
      dialog.querySelector('[data-policy-summary]').textContent = {
        simple: '保留最近若干版。0 天表示仅按数量保留。',
        staggered: '近期版本密集保留，旧版本按时间间隔逐步清理。',
        trashcan: '同一路径只留最近一份，0 天表示不按时间清理。',
        off: '停止保存远端更新前的旧版。操作归档仍保留。'
      }[mode];
    }
    strategy.onchange = () => { days.value = strategy.value === 'staggered' ? 365 : 0; count.value = 5; render(); };
    render();
  }
  nativeArchive.strategy = (name, fallback) => settings.has(keyFor(name)) ? keys[policy(name).strategy] : fallback;
  nativeArchive.label = name => {
    const p = policy(name);
    return [names[p.strategy], p.count && p.count + ' 版', p.days && p.days + ' 天', locations[p.archive] ?? '独立目录'].filter(Boolean).join(' · ');
  };
  global.nativeArchive = nativeArchive;
})(window);
