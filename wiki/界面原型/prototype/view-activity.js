/* 面向用户的活动历史与当前队列。 */
(function (global) {
  const ui = global.SyncCatUI;
  const types = {
    add: ['新增', 'blue'], modify: ['修改', 'blue'], delete: ['删除', 'gray'],
    transfer: ['完成', 'green'], conflict: ['冲突', 'red'], archive: ['归档', 'purple'], restore: ['恢复', 'purple']
  };
  const directions = { upload: '发送', download: '接收' };
  const queueStates = {
    running: ['传输中', 'blue', ''],
    pending: ['排队中', 'gray', '等待传输槽位'],
    paused: ['已暂停', 'amber', '当前节点暂停传输'],
    restarting: ['等待服务', 'amber', '同步服务正在重启']
  };
  const labels = states => Object.fromEntries(Object.entries(states).map(([key, [label]]) => [key, label]));
  const activityType = entry => entry.type === 'resolved' ? 'conflict' : entry.type;

  function filterSelect(name, label, options) {
    return `<select class="select-sm" name="${name}" aria-label="${label}">
      ${options.map(([value, text]) => `<option value="${ui.esc(value)}">${ui.esc(text)}</option>`).join('')}
    </select>`;
  }

  const target = node => node === 'HomeLab-Hub' ? 'Office-PC-A' : 'HomeLab-Hub';
  global.checkCurrentVersion = (path,node) => {
    const dialog = ui.previewDialog({ title: '当前版本核验', bodyHtml: `
      <strong class="mono">${ui.esc(path)}</strong>
      <dl class="records-facts"><div><dt>${target(node)}</dt><dd>${ui.statusBadge('持有当前版本','green')}</dd></div>
      <div><dt>Old-NAS</dt><dd>离线，无法核验</dd></div></dl>
      <p class="preview-note">按当前引擎索引核验，无法由此确定发送方或历史接收时间。</p>
      <button type="button" class="btn btn-sm" data-recheck>重新核验</button> <small class="kpi-sub" role="status"></small>` });
    const stamp = () => dialog.querySelector('[role=status]').textContent = '样例观测 · ' + new Date().toLocaleTimeString();
    dialog.querySelector('[data-recheck]').onclick = stamp;
    stamp();
  };

  function renderActivityPage(hostId, initialPreview, { openConflict, openVersion }) {
    const host = document.getElementById(hostId);
    let preview = initialPreview;
    let queue = [];
    let service;
    let queueHtml;
    let historyType = '';
    let queueStatus = '';
    const priority = new Set();
    host.innerHTML = ui.pageHeader({
      title: '活动日志',
      tip: '查阅当前节点所有同步空间的活动。对端信息以观测证据为准，记录按天数与体积滚动保留。',
      rightHtml: '<div class="header-actions"><span class="records-scope" data-activity-scope></span><button type="button" class="btn btn-sm" data-activity-export>导出 CSV</button></div>'
    }) + ui.previewTabs('activity', '活动日志分类', { history: '历史活动', batches:'同步记录', queue: '当前队列' }) + `
      <section class="records-pane" id="activity-pane-history" role="tabpanel" aria-labelledby="activity-tab-history">
        <div class="card">
          <form class="records-filters" aria-label="筛选历史活动">
            ${ui.previewChoices('活动类型', { '': '全部', ...labels(types) }, '')}
            <input type="search" name="query" class="records-search" placeholder="搜索文件名或路径" aria-label="搜索历史活动">
            ${filterSelect('space', '按空间筛选', [['', '全部空间'], ...preview.spaces.map(space => [space, space])])}
            ${filterSelect('device', '按设备筛选', [['', '全部设备']])}
            ${filterSelect('days', '按时间筛选', [['', '全部时间'], ['1', '当天'], ['7', '近 7 天'], ['30', '近 30 天']])}
          </form>
          <div data-activity-results></div>
          <div class="records-foot activity-history-footer kpi-sub">
            <span>留存上限 30 天 / 50 MB · 已用 14.2 MB · <span data-tip="样例记录在 15:05–15:08 存在采集缺口。">有采集缺口</span></span>
            <span data-activity-count role="status"></span>
          </div>
        </div>
      </section>
      <section class="records-pane" id="activity-pane-batches" role="tabpanel" aria-labelledby="activity-tab-batches" hidden>
        <div class="card">
          <div class="records-filter-row"><strong>同步批次</strong><span class="kpi-sub">按目标设备核对，追平时间取自本机观测</span>
            <button class="btn btn-sm" data-refresh-batches>刷新</button></div>
          <div class="records-filter-row" data-batch-filter>
            ${filterSelect('space','批次空间',[['','全部空间'],...preview.spaces.map(s => [s,s])])}
            ${filterSelect('peer','批次目标设备',[['','全部目标设备'],['HomeLab-Hub','HomeLab-Hub'],['Old-NAS','Old-NAS']])}
            <input class="select-sm" type="date" aria-label="最近观测起始日期" name="from">
            <input class="select-sm" type="date" aria-label="最近观测截止日期" name="to">
          </div><div data-batch-list></div>
        </div>
      </section>
      <section class="records-pane" id="activity-pane-queue" role="tabpanel" aria-labelledby="activity-tab-queue" hidden>
        <div class="card">
          <div class="records-filter-row">
            ${ui.previewChoices('任务状态', { '': '全部', ...labels(queueStates) }, '')}
            <span class="kpi-sub" data-queue-count role="status"></span>
          </div>
          <div data-queue-results></div>
        </div>
      </section>`;
    const historyControls = host.querySelector('form');
    const results = host.querySelector('[data-activity-results]');
    const queueResults = host.querySelector('[data-queue-results]');
    const exportButton = host.querySelector('[data-activity-export]');
    const showTab = ui.bindPreviewTabs(host.querySelector('[role="tablist"]'), key => { exportButton.hidden = key !== 'history'; });
    const setHistoryChoice = ui.bindPreviewChoices(host.querySelector('#activity-pane-history .preview-choices'), value => {
      historyType = value;
      renderHistory();
    });
    const setQueueChoice = ui.bindPreviewChoices(host.querySelector('#activity-pane-queue .preview-choices'), value => {
      queueStatus = value;
      refreshQueue(service);
    });

    const batchFilter = host.querySelector('[data-batch-filter]');
    function batches() {
      const {space,peer,from,to} = Object.fromEntries([...batchFilter.querySelectorAll('[name]')].map(el => [el.name,el.value]));
      const day = preview.events[0].at.slice(0,10);
      const other = target(preview.node);
      const data = [
        ['Eagle 资源库',other,86,12,'14:21','14:28','待同步','blue'],
        ['syncCat','Old-NAS',18,18,'09:50','10:11','待核验','amber'],
        ['syncCat',other,18,0,'09:50','09:52','已追平','green']
      ].filter(([s,p]) => (!space || space === s) && (!peer || peer === p) && (!from || day >= from) && (!to || day <= to));
      host.querySelector('[data-batch-list]').innerHTML = data.length ? `<div class="records-table-scroll"><table class="records-table">
        <thead><tr><th>同步空间</th><th>目标设备</th><th>待同步项</th><th>最近观测</th><th>状态</th></tr></thead>
        <tbody>${data.map(([s,p,n,left,start,last,label,tone]) => `<tr><td>${s}</td><td>${p}</td>
          <td>初始 ${n} 项 · 剩余 ${left} 项<br><small class="kpi-sub">待删除 0 项</small></td>
          <td class="mono">${day} ${last}<br><small class="kpi-sub">开始于 ${start}</small></td>
          <td>${ui.statusBadge(label,tone)}${tone==='amber' ? ' · 观测曾中断' : ''}</td></tr>`).join('')}</tbody></table></div>`
        : `<p class="records-empty">${from && to && from > to ? '起始日期不能晚于截止日期' : '暂无符合条件的同步批次'}</p>`;
    }
    batchFilter.onchange = batches;
    host.querySelector('[data-refresh-batches]').onclick = () => { batches(); ui.pushToast('同步批次已刷新 · 示例数据'); };
    function filteredHistory() {
      const filters = Object.fromEntries(new FormData(historyControls));
      const query = filters.query.trim().toLowerCase();
      const cutoff = preview.cutoffDate(filters.days);
      return preview.events.filter(entry =>
        (!filters.space || filters.space === entry.space) &&
        (!filters.device || filters.device === entry.device) &&
        (!historyType || historyType === activityType(entry)) &&
        entry.at >= cutoff &&
        (!query || [entry.path, ...(entry.items ?? []).map(item => entry.path + item)].some(path => path.toLowerCase().includes(query)))
      ).sort((a, b) => b.at.localeCompare(a.at));
    }

    function renderHistory() {
      const events = filteredHistory();
      host.querySelector('[data-activity-count]').textContent = `${events.length} 条`;
      results.innerHTML = events.length ? `<div class="records-table-scroll"><table class="records-table" aria-label="历史活动">
        <thead><tr><th scope="col">时间</th><th scope="col">事件</th><th scope="col">同步空间 / 路径</th><th scope="col">来源设备</th><th scope="col">状态 / 操作</th></tr></thead>
        <tbody>${events.map(historyRow).join('')}</tbody>
      </table></div>` : '<p class="records-empty">没有符合筛选条件的活动</p>';
    }

    function historyRow(entry) {
      const [label, tone] = types[activityType(entry)];
      const resolved = entry.type === 'conflict' && preview.getResolution(entry.fileId);
      const action = entry.type === 'conflict' && !resolved
        ? `<button type="button" class="btn btn-sm" data-activity-conflict="${entry.fileId}" aria-label="处理冲突 ${ui.esc(entry.path)}">处理冲突</button>`
        : entry.versionId
          ? `<button type="button" class="btn btn-sm" data-activity-file="${entry.fileId}" data-activity-version="${entry.versionId}">查看版本</button>`
          : '';
      const itemPath = entry.items
        ? `<details class="records-batch">
            <summary class="mono" title="${ui.esc(entry.path)}">${ui.esc(entry.path)}</summary>
            <ul aria-label="批量活动文件">${entry.items.map(item => `<li>${ui.esc(item)}</li>`).join('')}</ul>
          </details>`
        : `<span class="records-path mono" title="${ui.esc(entry.path)}">${ui.esc(entry.path)}</span>`;
      return `<tr>
        <td><time class="records-time mono" datetime="${entry.at}">${entry.at.slice(0, 10)}<small>${entry.at.slice(11)}</small></time></td>
        <td>${ui.statusBadge(label, entry.type === 'resolved' ? 'green' : tone)}</td>
        <td><span class="records-space">${ui.esc(entry.space)}</span>${itemPath}</td>
        <td class="records-device">${ui.esc(entry.device)}</td>
        <td><div class="records-row-action">${entry.summary || resolved ? `<span class="kpi-sub">${ui.esc(entry.summary || '已处理')}</span>` : ''}
          ${!entry.items && ['add','modify','transfer'].includes(entry.type) ? `<button type="button" class="btn btn-sm" data-check="${ui.esc(entry.path)}">核验当前版本</button>` : ''}${action}</div></td>
      </tr>`;
    }

    function taskStatus(task) {
      if (service.restarting) return 'restarting';
      if (task.status === 'pending') return 'pending';
      return service.paused ? 'paused' : 'running';
    }

    function refreshQueue(state) {
      service = state;
      queue = state.queue.filter(task => task.status !== 'done');
      const filtered = queue.map((task, index) => ({ task, index, status: taskStatus(task) }))
        .filter(({ status }) => !queueStatus || status === queueStatus);
      const hasProgress = task => Number.isFinite(task.progress);
      host.querySelector('#activity-tab-queue').textContent = `当前队列（${queue.length}）`;
      host.querySelector('[data-queue-count]').textContent = `${filtered.length} / ${queue.length} 项`;
      const html = filtered.length ? `<div class="records-table-scroll"><table class="records-table" aria-label="当前队列">
        <thead><tr><th scope="col">同步空间 / 路径</th><th scope="col">方向</th><th scope="col">状态</th><th scope="col">进度</th><th scope="col">等待原因 / 操作</th></tr></thead>
        <tbody>${filtered.map(({ task, index, status }) => {
          const [label, tone, reason] = queueStates[status];
          const blocks = task.direction === 'upload' && status === 'running' && global.syncCatPreviewPreference?.('remoteProgress') !== false;
          const canPrioritize = task.direction === 'download' && status === 'pending' && !service.paused;
          return `<tr>
            <td><span class="records-space">${ui.esc(task.lib)}</span><span class="records-path mono">${ui.esc(task.folder)}</span></td>
            <td>${directions[task.direction] || '未知'}</td><td>${ui.statusBadge(blocks ? '对端下载中' : label, tone)}
            ${blocks ? '<small title="数据也可能来自其他设备"> · 17 块</small>' : ''}</td>
            <td>${hasProgress(task) ? `<div class="records-task-progress"><span class="mono">${task.progress}%</span>${ui.progressBar(task.progress)}</div>` : '—'}</td>
            <td><div class="records-row-action">${reason ? `<span class="kpi-sub">${reason}</span>` : ''}${canPrioritize ? priority.has(task.lib + '/' + task.folder) ? '<small>已请求优先</small>' : `<button type="button" class="btn btn-sm" data-priority="${index}">优先下载</button>` : ''}<button type="button" class="btn btn-sm" data-queue-task="${index}" aria-label="查看任务 ${ui.esc(task.folder)}">详情</button></div></td>
          </tr>`;
        }).join('')}</tbody>
      </table></div>` : '<p class="records-empty">当前没有符合所选状态的任务</p>';
      if (queueHtml !== html) {
        queueResults.innerHTML = html;
        queueHtml = html;
      }
    }

    function setPreview(nextPreview) {
      preview = nextPreview;
      const other = target(preview.node);
      batchFilter.querySelector('[name=peer]').replaceChildren(new Option('全部目标设备',''), new Option(other,other),new Option('Old-NAS','Old-NAS'));
      priority.clear(); queueHtml = undefined;
      batches();
      host.querySelector('[data-activity-scope]').textContent = `观测节点 · ${preview.node}`;
      historyControls.reset();
      const devices = [...new Set(preview.events.map(entry => entry.device))];
      historyControls.elements.device.replaceChildren(new Option('全部设备', ''), ...devices.map(name => new Option(name)));
      renderHistory();
    }

    historyControls.addEventListener('submit', event => event.preventDefault());
    historyControls.elements.query.addEventListener('input', renderHistory);
    historyControls.addEventListener('change', event => {
      if (event.target.matches('select')) renderHistory();
    });
    exportButton.addEventListener('click', () => {
      const header = ['时间', '类型', '空间', '相对路径', '来源', '结果'];
      const records = filteredHistory().map(item => [item.at, types[activityType(item)][0], item.space, item.path, item.device,
        item.summary ?? '']);
      const csv = [header, ...records].map(row => row.map(value => '"' + String(value).replace(/^[=+\-@\t\r]/, "'$&").replaceAll('"', '""') + '"').join(',')).join('\r\n');
      ui.downloadPreview('synccat-activity.csv', '\ufeff' + csv, 'text/csv;charset=utf-8');
    });
    results.addEventListener('click', event => {
      const conflict = event.target.closest('[data-activity-conflict]');
      const version = event.target.closest('[data-activity-version]');
      if (conflict) openConflict(conflict.dataset.activityConflict);
      if (version) openVersion(version.dataset.activityFile, version.dataset.activityVersion);
      const check = event.target.closest('[data-check]');
      if (check) global.checkCurrentVersion(check.dataset.check,preview.node);
    });
    queueResults.addEventListener('click', event => {
      const choice = event.target.closest('[data-priority]');
      if (choice) {
        const task = queue[choice.dataset.priority];
        return ui.previewAction({title:'优先下载', actionLabel:'确认优先', bodyHtml:`<p>${ui.esc(task.folder)}</p><p class="preview-note">优先处理本机排队文件，已开始的传输继续。</p>`}, () => {
          if (!queue.some(q => q.lib === task.lib && q.folder === task.folder && taskStatus(q) === 'pending') || service.paused) return ui.pushToast('任务状态已变化，请刷新。');
          priority.add(task.lib + '/' + task.folder);
          refreshQueue(service);
        });
      }
      const button = event.target.closest('[data-queue-task]');
      if (!button) return;
      const task = queue[button.dataset.queueTask];
      const [label, tone, reason] = queueStates[taskStatus(task)];
      ui.previewDialog({ title: '队列任务详情', size: 's', bodyHtml: `
        <dl class="records-facts">
          <div><dt>同步空间</dt><dd>${ui.esc(task.lib)}</dd></div>
          <div><dt>相对路径</dt><dd class="mono">${ui.esc(task.folder)}</dd></div>
          <div><dt>方向</dt><dd>${directions[task.direction] || '未知'}</dd></div>
          <div><dt>状态</dt><dd>${ui.statusBadge(label, tone)} ${reason}</dd></div>
          <div><dt>进度</dt><dd class="mono">${Number.isFinite(task.progress) ? task.progress + '%' : '—'}</dd></div>
        </dl>` });
    });

    global.addEventListener('sync-cat-preview-preference', () => { if (service) refreshQueue(service); });
    setPreview(initialPreview);
    return {
      setPreview, refreshQueue, renderHistory,
      openHistory(space = '', path = '', type = '') {
        historyControls.reset();
        historyControls.elements.space.value = space;
        historyControls.elements.query.value = path;
        historyType = type;
        setHistoryChoice(type);
        showTab('history', true);
        renderHistory();
      },
      openQueue() {
        queueStatus = '';
        setQueueChoice(queueStatus);
        refreshQueue(service);
        showTab('queue', true);
      }
    };
  }

  global.renderActivityPage = renderActivityPage;
})(window);
