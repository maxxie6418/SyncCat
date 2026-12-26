/* 按节点管理拓展，分类卡片共用固定 M 档设置弹窗。 */
(function (global) {
  const ui = global.SyncCatUI;
  const statuses = { all: '全部', enabled: '已启用', disabled: '未启用' };
  const modules = [
    { id: 'index', name: '空间全文检索', group: '检索与查询', icon: 'fileText', description: '为选定的已授权空间建立文本索引。',
      fields: [{ key: 'space', label: '索引范围', options: ['syncCat', '工作资料', '全部已授权空间'] },
        { key: 'interval', label: '索引刷新', options: ['发生变更时', '每 15 分钟', '手动更新'] }] },
    { id: 'mcp', name: 'MCP 只读查询', group: '检索与查询', icon: 'fileCode', description: '让获准客户端查询同步和诊断状态。',
      fields: [{ key: 'scope', label: '查询范围', options: ['同步状态', '同步状态与诊断摘要'] },
        { key: 'label', label: '客户端标识', initial: '本机助手' },
        { key: 'authorization', label: '客户端授权', options: ['未授权', '允许只读查询', '撤销授权'] }] },
    { id: 'mirror', name: '对象存储镜像', group: '存储与连通', icon: 'folderOpen', web: true, description: '将选定空间定时单向复制到对象存储。',
      fields: [{ key: 'provider', label: '存储服务', options: ['S3', 'OSS', 'R2'] },
        { key: 'space', label: '来源空间', options: ['设计素材', '工作资料', 'syncCat'] },
        { key: 'destination', label: '目标桶及前缀', initial: 'synccat-mirror/design' },
        { key: 'credential', label: '凭据引用', initial: '对象存储凭据（样例）' },
        { key: 'schedule', label: '运行计划', options: ['每日 03:00', '每周日 04:00', '手动执行'] },
        { key: 'deletions', label: '处理源端删除', options: ['目标保留原文件', '同步删除到目标'] }] },
    { id: 'relay', name: '私有 DERP', group: '存储与连通', icon: 'monitor', web: true, description: '通过自定义节点中继 Tailnet 流量。',
      fields: [{ key: 'address', label: '节点地址', type: 'url', initial: 'https://relay.example.net' },
        { key: 'policy', label: '中继策略', options: ['与默认节点并用', '优先使用私有节点'] }] }
  ];
  const byId = new Map(modules.map(item => [item.id, item]));

  function makeModuleState() {
    return Object.fromEntries(modules.map(item => [item.id, {
      enabled: item.id === 'index',
      values: Object.fromEntries(item.fields.map(field => [field.key, field.initial ?? field.options[0]]))
    }]));
  }

  // Keep the original interactive candidates available separately from shipped features.
  function renderExtensionsPage(hostId) {
    const host = document.getElementById(hostId);
    host.innerHTML = '<div data-current></div><details><summary>查看候选拓展原型</summary><div id="extensionCandidates"></div></details>';
    const candidates = renderCandidates('extensionCandidates');
    const current = host.querySelector('[data-current]');
    const entries = [
      ['备份与存储', 'Restic 加密冷备', '独立快照、定时计划和隔离恢复。', 'backup'],
      ['备份与存储', 'WebDAV 仓库', '通过 Rclone 将加密快照保存到 WebDAV。', 'backup'],
      ['日志与诊断', 'SQLite 文件活动', '保存节点实际观测到的文件变化和同步应用记录。', 'activity'],
      ['日志与诊断', '网络诊断记录', '采集链路、进程及传输证据，提供脱敏 JSONL 导出。', 'developer']
    ];
    current.innerHTML = ui.pageHeader({ title: '功能拓展' }) + `
      <div class="records-filter-row">
        <input type="search" class="records-search" aria-label="搜索功能拓展" placeholder="搜索拓展" style="flex:1">
        <button class="btn" aria-expanded="false" data-filter>筛选</button>
        <button class="btn" data-reset hidden>清空筛选</button>
      </div>
      <div class="records-filter-row" data-options hidden>
        <select aria-label="拓展分类"><option value="">全部分类</option><option>备份与存储</option><option>日志与诊断</option></select>
        <select aria-label="拓展状态"><option value="">全部状态</option><option>可用</option><option>当前不可用</option><option>状态未知</option></select>
      </div><div class="extension-categories"></div>`;
    const [input, category, status] = current.querySelectorAll('input,select');
    const toggle = current.querySelector('[data-filter]');
    const reset = current.querySelector('[data-reset]');
    const options = current.querySelector('[data-options]');
    function render() {
      reset.hidden = !input.value && !category.value && !status.value;
      toggle.textContent = !options.hidden ? '收起筛选' : category.value || status.value ? '已筛选' : '筛选';
      const shown = entries.filter(([group, title, text]) => (!category.value || category.value === group) &&
        (!status.value || status.value === '可用') && (title + text).toLowerCase().includes(input.value.trim().toLowerCase()));
      current.querySelector('.extension-categories').innerHTML = [...Map.groupBy(shown, item => item[0])].map(([group, items]) =>
        `<section><h2>${group}</h2><div class="extension-cards">${items.map(([, title, detail, page]) =>
          `<section class="card extension-card"><div class="archive-detail-head"><h3>${title}</h3>${ui.statusBadge('可用','green')}</div>
          <p>${detail}</p><button class="btn" data-page="${page}">查看管理</button></section>`).join('')}</div></section>`).join('') || '没有符合筛选条件的拓展';
    }
    toggle.onclick = () => { options.hidden = !options.hidden; toggle.setAttribute('aria-expanded', String(!options.hidden)); render(); };
    reset.onclick = () => { input.value = category.value = status.value = ''; render(); };
    current.oninput = render;
    current.onclick = event => { if (event.target.dataset.page) global.switchMainView(event.target.dataset.page); };
    render();
    return candidates;
  }

  function renderCandidates(hostId) {
    const host = document.getElementById(hostId);
    const state = { pc: makeModuleState(), web: makeModuleState() };
    let platform = 'pc';
    let status = 'all';
    host.innerHTML = ui.pageHeader({
      title: '功能拓展',
      tip: '拓展开关及设置按节点保存。',
      rightHtml: '<span class="records-scope" data-extension-node></span>'
    }) + `<div class="records-filter-row">
      ${ui.previewChoices('拓展状态', statuses, status)}
      <input type="search" class="records-search" placeholder="搜索功能拓展" aria-label="搜索功能拓展">
    </div><div data-extension-results></div>`;
    const result = host.querySelector('[data-extension-results]');
    const input = host.querySelector('input[type="search"]');
    const isAvailable = item => !item.web || platform === 'web';
    const moduleState = item => state[platform][item.id];

    function stateBadge(item) {
      if (!isAvailable(item)) return ui.statusBadge('仅 HomeLab', 'purple');
      const active = moduleState(item).enabled;
      return ui.statusBadge(active ? '已启用' : '未启用', active ? 'green' : 'gray');
    }

    function summary(item) {
      if (!isAvailable(item)) return '在 HomeLab 运行';
      const { enabled, values } = moduleState(item);
      if (item.id === 'index') return enabled ? `${values.space} · 索引已就绪` : `${values.space} · 索引已暂停`;
      if (item.id === 'mcp') return `${values.label} · ${values.authorization === '撤销授权' ? '已撤销' : values.authorization}`;
      if (item.id === 'mirror') return `${values.provider} · ${values.destination} · ${values.schedule}`;
      return values.address;
    }

    function controls(item) {
      const available = isAvailable(item);
      return `<div class="extension-controls">
        <button type="button" class="btn btn-sm" data-extension-settings="${item.id}" aria-label="${item.name}设置"${available ? '' : ' disabled'}>设置</button>
        <button type="button" class="extension-switch" data-extension-toggle="${item.id}" role="switch" aria-label="启用${item.name}"
          aria-checked="${available && moduleState(item).enabled}"${available ? '' : ' disabled'}><span></span></button>
      </div>`;
    }

    function render() {
      const keyword = input.value.trim().toLowerCase();
      const filtered = modules.filter(item => (status === 'all' ||
          (isAvailable(item) && (status === 'enabled') === moduleState(item).enabled)) &&
        (item.name + item.description + item.group).toLowerCase().includes(keyword));
      host.querySelector('[data-extension-node]').textContent = platform === 'web' ? 'HomeLab-Hub' : 'Office-PC-A';
      result.innerHTML = filtered.length ? `<div class="extension-categories">${[...Map.groupBy(filtered, item => item.group)].map(([group, items]) => `
        <section><h2>${group}</h2><div class="extension-cards">${items.map(item => `<section class="card extension-card">
          <div class="archive-detail-head"><div class="extension-name"><span class="extension-icon" aria-hidden="true">${ui.icons[item.icon]}</span><h3>${item.name}</h3></div>${stateBadge(item)}</div>
          <p>${item.description}</p><span class="kpi-sub">${ui.esc(summary(item))}</span>${controls(item)}
        </section>`).join('')}</div></section>`).join('')}</div>` : '<div class="card records-empty">没有符合条件的拓展</div>';
    }

    function openSettings(item) {
      const { values } = moduleState(item);
      ui.previewAction({
        title: item.name + '设置', size: 'm', actionLabel: '保存设置',
        bodyHtml: item.fields.map(field => `<label class="preview-field">
          <span>${field.label}</span>
          ${field.options ? `<select name="${field.key}">${field.options.map(value => `<option${values[field.key] === value ? ' selected' : ''}>${ui.esc(value)}</option>`).join('')}</select>`
            : `<input type="${field.type || 'text'}" name="${field.key}" required value="${ui.esc(values[field.key])}">`}
        </label>`).join('')
      }, (form, dialog) => {
        Object.assign(values, Object.fromEntries(new FormData(form)));
        dialog.addEventListener('close', () => {
          render();
          result.querySelector(`[data-extension-settings="${item.id}"]`)?.focus({ preventScroll: true });
          ui.pushToast('已保存拓展设置样例');
        }, { once: true });
      });
    }

    ui.bindPreviewChoices(host.querySelector('[aria-label="拓展状态"]'), value => { status = value; render(); });
    input.addEventListener('input', render);
    result.addEventListener('click', event => {
      const button = event.target.closest('button');
      if (!button) return;
      const { extensionToggle, extensionSettings } = button.dataset;
      const item = byId.get(extensionToggle || extensionSettings);
      if (!item || !isAvailable(item)) return;
      if (extensionSettings) { openSettings(item); return; }
      const current = moduleState(item);
      current.enabled = !current.enabled;
      render();
      (result.querySelector(`[data-extension-toggle="${item.id}"]`) || host.querySelector('[aria-label="拓展状态"] [aria-pressed="true"]')).focus({ preventScroll: true });
    });
    render();
    return { setPlatform(value) { platform = value; render(); } };
  }

  global.renderExtensionsPage = renderExtensionsPage;
})(window);

