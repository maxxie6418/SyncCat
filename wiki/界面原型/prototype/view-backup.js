/* 当前节点的独立备份任务和脱敏配置快照原型。 */
(function (global) {
  const ui = global.SyncCatUI;
  const credential = { key: 'credential', label: '凭据引用', placeholder: '选择已有的备份凭据名称' };
  const targets = {
    s3: { label: 'S3', fields: [
      { key: 'endpoint', label: 'S3 服务地址', type: 'url', placeholder: 'https://object-storage.example.net' },
      { key: 'bucket', label: '存储桶', placeholder: 'synccat-cold' },
      { key: 'prefix', label: '仓库前缀', placeholder: 'home/archives', optional: true },
      credential
    ] },
    webdav: { label: 'WebDAV', fields: [
      { key: 'endpoint', label: 'WebDAV 地址', type: 'url', placeholder: 'https://webdav.example.net/dav/' },
      { key: 'directory', label: '远端目录', placeholder: '/synccat/archives' },
      credential
    ] },
    local: { label: '本地目录', fields: [{ key: 'directory', label: '备份节点上的独立路径' }] }
  };
  const schedules = { daily: '每日 02:00', weekly: '每周日 03:00', manual: '手动运行' };
  const spaces = ['syncCat', 'Eagle 资源库', '工作资料', '设计素材'];
  const nodes = {
    pc: { name: 'Office-PC-A', placeholder: 'F:\\SyncCatBackup\\设计素材', roots: ['E:/SyncCat', 'D:/EagleLibrary', 'D:/Work/Docs'] },
    web: { name: 'HomeLab-Hub', placeholder: '/mnt/backup/design', roots: ['/data', '/sync'] }
  };
  const repositoryKey = ({ space, target, destination }) => JSON.stringify([space, target, destination]);

  function renderBackupPage(hostId) {
    const host = document.getElementById(hostId);
    const jobsByNode = {
      pc: [{ id: 'desktop-backup', name: '桌面独立盘备份', space: '设计素材', target: 'local',
        destination: { directory: 'F:\\SyncCatBackup\\设计素材' }, schedule: 'manual', retain: 12, enabled: true,
        snapshots: [{ at: '2026-12-03 21:10', size: '41.7 GB' }] }],
      web: [
        { id: 'cloud', name: '项目与笔记异地备份', space: 'syncCat', target: 's3',
          destination: { endpoint: 'https://object-storage.example.net', bucket: 'synccat-cold', prefix: 'home/archives', credential: '异地仓库（样例）' },
          schedule: 'daily', retain: 30, enabled: true, snapshots: [{ at: '2026-12-04 02:00', size: '18.4 GB', checked: true }] },
        { id: 'documents', name: '工作资料远端备份', space: '工作资料', target: 'webdav',
          destination: { endpoint: 'https://webdav.example.net/dav/', directory: '/synccat/archives', credential: 'WebDAV 仓库（样例）' },
          schedule: 'weekly', retain: 8, enabled: true, failed: true, snapshots: [{ at: '2026-11-22 03:00', size: '3.2 GB' }] },
        { id: 'design', name: '设计素材本地冷备', space: '设计素材', target: 'local',
          destination: { directory: '/mnt/backup/design' }, schedule: 'manual', retain: 12, enabled: true, snapshots: [] }
      ]
    };
    const selections = { pc: 'desktop-backup', web: 'cloud' };
    const configSnapshots = {};
    const observations = ['Office-PC-A', 'HomeLab-Hub', 'Office-PC-B', 'Mac-mini'];
    let platform = 'pc';
    let tab = 'jobs';
    let nextId = 1;
    let nextTime = Date.UTC(2026, 11, 4, 15, 38);
    const previousLocations = new WeakMap();
    const currentJob = () => jobsByNode[platform].find(job => job.id === selections[platform]);
    function sampleTime() {
      const at = new Date(nextTime).toISOString().slice(0, 16).replace('T', ' ');
      nextTime += 60000;
      return at;
    }

    host.innerHTML = ui.pageHeader({
      title: '备份管理',
      tip: '各节点分别配置备份。目标仓库与普通同步目录保持独立。',
      rightHtml: '<div class="header-actions" data-backup-actions></div>'
    }) + ui.previewTabs('backup', '备份管理分类', { jobs: '备份任务', config: '配置快照' }) +
      '<section id="backup-pane-jobs" role="tabpanel" aria-labelledby="backup-tab-jobs" class="records-pane backup-workbench"></section>' +
      '<section id="backup-pane-config" role="tabpanel" aria-labelledby="backup-tab-config" class="records-pane" hidden></section>';
    const actions = host.querySelector('[data-backup-actions]');
    const body = host.querySelector('#backup-pane-jobs');
    const configPane = host.querySelector('#backup-pane-config');
    ui.bindPreviewTabs(host.querySelector('[role="tablist"]'), key => { tab = key; render(); });

    function badge(job) {
      if (job.running) return ui.statusBadge('备份中', 'blue');
      if (job.failed) return ui.statusBadge('上次失败', 'red');
      if (!job.enabled && job.schedule !== 'manual') return ui.statusBadge('计划已暂停');
      return ui.statusBadge(job.snapshots.length ? '最近成功' : '待运行', job.snapshots.length ? 'green' : 'gray');
    }

    function render() {
      actions.innerHTML = `<span class="records-scope">当前节点 · ${nodes[platform].name}</span>` +
        (tab === 'jobs' ? '<button type="button" class="btn btn-primary" data-backup-edit="new">新建任务</button>'
          : '<button type="button" class="btn btn-primary" data-capture-config>采集配置快照</button>');
      if (tab === 'config') { renderConfig(); return; }
      const active = currentJob();
      const jobs = jobsByNode[platform];
      const { bucket, prefix, directory, endpoint, credential: reference } = active.destination;
      body.innerHTML = `<section class="card backup-list">
        <div class="card-header"><h2 class="card-title">备份任务</h2><span class="kpi-sub mono">${jobs.length} 项</span></div>
        <ul>${jobs.map(job => `<li><button type="button" data-backup-job="${job.id}" aria-pressed="${job === active}">
          <span class="archive-row-text"><strong>${ui.esc(job.name)}</strong><small>${ui.esc(job.space)} · ${targets[job.target].label}</small></span>
          ${badge(job)}</button></li>`).join('')}</ul>
      </section>
      <section class="card backup-detail">
        <div class="archive-detail-head"><div class="recovery-detail-head"><h2>${ui.esc(active.name)}</h2>
          <span class="kpi-sub">${ui.esc(active.space)} → ${targets[active.target].label}</span></div>${badge(active)}</div>
        <dl class="records-facts backup-facts">
          ${endpoint ? `<div><dt>服务地址</dt><dd class="mono">${ui.esc(endpoint)}</dd></div>` : ''}
          <div><dt>目标仓库</dt><dd class="mono">${ui.esc(bucket ? [bucket, prefix].filter(Boolean).join('/') : directory)}</dd></div>
          ${reference ? `<div><dt>备份凭据</dt><dd>${ui.esc(reference)}</dd></div>` : ''}
          <div><dt>运行计划</dt><dd>${active.enabled ? schedules[active.schedule] : '已暂停 · 可手动运行'}</dd></div>
          <div><dt>保留策略</dt><dd>最近 <span class="mono">${active.retain}</span> 个快照</dd></div>
        </dl>
        ${active.failed ? '<p class="backup-warning" role="status">最近一次运行失败 · WebDAV 仓库连接超时。请检查目标地址、节点连通性和凭据引用后重试。</p>' : ''}
        <div class="backup-actions">
          ${active.schedule === 'manual' ? '' : `<button type="button" class="btn" data-backup-schedule>${active.enabled ? '暂停计划' : '恢复计划'}</button>`}
          <button type="button" class="btn" data-backup-edit="${active.id}"${active.running ? ' disabled' : ''}>编辑任务</button>
          <button type="button" class="btn btn-primary" data-backup-run${active.running ? ' disabled' : ''}>${active.running ? '备份中' : active.failed ? '重试备份' : '立即备份'}</button>
        </div>
        <section class="backup-snapshots">
          <h3 class="card-title">最近快照</h3>
          ${active.snapshots.length ? `<div class="records-table-scroll"><table><thead><tr><th scope="col">创建时间</th><th scope="col">快照大小</th><th scope="col">完整性</th><th scope="col">操作</th></tr></thead>
            <tbody>${active.snapshots.map((item, index) => `<tr><td class="mono">${item.at}</td><td class="mono">${item.size}</td>
              <td>${item.checked ? ui.statusBadge('校验通过', 'green') : ui.statusBadge('待校验')}</td>
              <td><button type="button" class="btn btn-sm" data-check-snapshot="${index}">校验快照</button></td></tr>`).join('')}</tbody></table></div>`
            : '<p class="records-empty">开始备份后可在此查看快照</p>'}
        </section>
      </section>`;
    }

    function renderConfig() {
      const snapshot = configSnapshots[platform];
      configPane.innerHTML = snapshot ? `<div class="card"><div class="card-header"><h2 class="card-title">配置采集结果</h2>
        <button type="button" class="btn btn-sm" data-export-config>导出脱敏配置</button></div>
        <div class="records-table-scroll"><table><thead><tr><th scope="col">节点</th><th scope="col">采集时间</th><th scope="col">结果</th></tr></thead>
        <tbody>${snapshot.map(row => `<tr><td>${row.node}</td><td class="mono">${row.at ?? '—'}</td><td>${ui.statusBadge(row.status, row.at ? 'green' : 'gray')}</td></tr>`).join('')}</tbody>
        </table></div></div>` : '<div class="card records-empty">采集后可查看各授权节点的配置摘要与离线缺项</div>';
    }

    function locationIssue(target, fields) {
      if (target !== 'local') return '';
      const normalized = fields.directory.trim().replaceAll('\\', '/').replace(/\/+$/, '').toLowerCase();
      const absolute = platform === 'pc' ? /^(?:[a-z]:\/[^/]|\/\/[^/]+\/[^/]+)/.test(normalized) : /^\/[^/]/.test(normalized);
      if (!absolute || normalized.split('/').some(part => part === '..' || part === '.')) return '请填写当前节点上的独立绝对路径';
      if (nodes[platform].roots.some(path => {
        const root = path.toLowerCase();
        return normalized === root || normalized.startsWith(root + '/') || root.startsWith(normalized + '/');
      })) return '备份路径与已配置的同步空间重叠';
      return '';
    }

    function editJob(job, scope) {
      const initial = job || { name: '', space: scope || spaces[0], target: 's3', schedule: 'daily', retain: 12, destination: {} };
      const options = (values, selected) => Object.entries(values).map(([value, label]) =>
        `<option value="${ui.esc(value)}"${value === selected ? ' selected' : ''}>${ui.esc(label)}</option>`).join('');
      const dialog = ui.previewDialog({
        title: job ? '编辑备份任务' : '新建备份任务', size: 'm', actionLabel: job ? '保存任务' : '创建任务',
        bodyHtml: `<div class="backup-form">
          <label class="preview-field"><span>任务名称</span><input name="name" required maxlength="48" value="${ui.esc(initial.name)}"></label>
          <label class="preview-field"><span>来源空间</span><select name="space">${options(Object.fromEntries((scope ? [scope] : spaces).map(x => [x, x])), initial.space)}</select></label>
          <label class="preview-field"><span>备份目标</span><select name="target">${options(Object.fromEntries(Object.entries(targets).map(([key, value]) => [key, value.label])), initial.target)}</select></label>
          <div class="backup-destination" data-backup-destination></div>
          <div class="backup-destination"><div class="records-filter-row"><button type="button" class="btn btn-sm" data-test-destination>校验目标</button><span class="kpi-sub" data-destination-result role="status"></span></div></div>
          <label class="preview-field"><span>运行计划</span><select name="schedule">${options(schedules, initial.schedule)}</select></label>
          <label class="preview-field"><span>保留快照数</span><input name="retain" type="number" required min="1" max="100" value="${initial.retain}"></label>
        </div>`
      });
      const form = dialog.querySelector('form');
      const destination = dialog.querySelector('[data-backup-destination]');
      const feedback = dialog.querySelector('[data-destination-result]');
      const targetDrafts = { [initial.target]: initial.destination };
      let draftTarget = initial.target;
      const readTarget = () => Object.fromEntries(targets[draftTarget].fields.map(({ key }) => [key, form.elements[key].value.trim()]));
      function showTarget() {
        const current = targetDrafts[draftTarget] || {};
        destination.innerHTML = targets[draftTarget].fields.map(field => `<label class="preview-field">
          <span>${field.label}</span><input name="${field.key}" type="${field.type || 'text'}" placeholder="${ui.esc(field.placeholder || nodes[platform].placeholder)}"
            value="${ui.esc(current[field.key] || '')}"${field.optional ? '' : ' required'}>
        </label>`).join('');
        feedback.textContent = '';
      }
      showTarget();
      form.elements.target.addEventListener('change', () => {
        targetDrafts[draftTarget] = readTarget();
        draftTarget = form.elements.target.value;
        showTarget();
      });
      function validateTarget() {
        const fields = readTarget();
        const issue = locationIssue(draftTarget, fields);
        feedback.textContent = issue;
        return [...destination.querySelectorAll('input')].every(input => input.reportValidity()) && !issue;
      }
      destination.addEventListener('input', () => { feedback.textContent = ''; });
      form.querySelector('[data-test-destination]').addEventListener('click', () => {
        if (validateTarget()) feedback.textContent = '样例校验通过 · 目标仓库可用';
      });
      const submit = dialog.querySelector('.btn-primary');
      submit.disabled = false;
      submit.addEventListener('click', () => {
        const { name, space, target, schedule, retain } = Object.fromEntries(new FormData(form));
        form.elements.name.setCustomValidity(name.trim() ? '' : '请输入任务名称');
        if (!form.reportValidity() || !validateTarget()) return;
        const data = { name: name.trim(), space, target, schedule, retain: Number(retain), destination: readTarget() };
        if (job) {
          if (repositoryKey(job) !== repositoryKey(data)) {
            const history = previousLocations.get(job) || new Map();
            history.set(repositoryKey(job), { snapshots: job.snapshots, failed: job.failed });
            previousLocations.set(job, history);
            Object.assign(job, history.get(repositoryKey(data)) || { snapshots: [], failed: false });
          }
          Object.assign(job, data);
        } else {
          selections[platform] = 'backup-' + nextId++;
          jobsByNode[platform].push({ ...data, id: selections[platform], enabled: true, snapshots: [] });
        }
        dialog.addEventListener('close', () => {
          render();
          focusJob();
          ui.pushToast('已保存备份任务样例');
        }, { once: true });
        dialog.close();
      });
    }

    function focusJob() { body.querySelector('[data-backup-job][aria-pressed="true"]')?.focus({ preventScroll: true }); }

    host.addEventListener('click', event => {
      const button = event.target.closest('button');
      if (!button) return;
      const data = button.dataset;
      if (data.backupJob) {
        selections[platform] = data.backupJob;
        render();
        focusJob();
      }
      if (data.backupEdit) editJob(jobsByNode[platform].find(job => job.id === data.backupEdit));
      if (button.hasAttribute('data-capture-config')) {
        const at = sampleTime();
        configSnapshots[platform] = observations.map(node => node === 'Mac-mini'
          ? { node, at: null, status: '离线 · 缺项' }
          : { node, at, status: '已采集', summary: { spaces: 4, backupConfigured: Object.values(nodes).some(item => item.name === node) } });
        renderConfig();
      }
      if (button.hasAttribute('data-export-config')) ui.downloadPreview('synccat-config-summary.json', JSON.stringify(configSnapshots[platform], null, 2), 'application/json');
      const active = currentJob();
      if (button.hasAttribute('data-backup-schedule')) {
        active.enabled = !active.enabled;
        render();
        body.querySelector('[data-backup-schedule]').focus({ preventScroll: true });
      }
      if (button.hasAttribute('data-check-snapshot')) {
        active.snapshots[Number(data.checkSnapshot)].checked = true;
        render();
        ui.pushToast('样例快照完整性校验通过');
      }
      if (button.hasAttribute('data-backup-run') && !active.running) {
        active.running = true;
        render();
        setTimeout(() => {
          active.running = false;
          active.failed = false;
          active.snapshots = [{ at: sampleTime(), size: '4.8 MB' }, ...active.snapshots].slice(0, active.retain);
          render();
          ui.pushToast('模拟备份完成 · 已生成快照');
        }, 650);
      }
    });
    render();
    function plans(name) {
      const jobs = jobsByNode[platform].filter(job => job.space === name);
      const dialog = ui.previewDialog({
        title: '空间冷备计划', size: 'm',
        bodyHtml: `<strong>${ui.esc(name)}</strong><div class="native-backup-list">
          ${jobs.map((job, i) => `<div class="native-backup-row"><div><strong>${ui.esc(job.name)}</strong>
          <div class="kpi-sub">${job.enabled ? schedules[job.schedule] : '已暂停'} · 保留 ${job.retain} 份</div></div>
          <button type="button" class="btn btn-sm" data-plan="${i}" ${job.running ? 'disabled' : ''}>编辑备份计划</button></div>`).join('') || '<div class="kpi-sub">此空间暂无冷备计划。</div>'}
          <button type="button" class="btn btn-primary" data-plan="new">新建备份计划</button></div>`
      });
      dialog.addEventListener('click', event => {
        const button = event.target.closest('[data-plan]');
        if (!button) return;
        dialog.addEventListener('close', () => editJob(jobs[button.dataset.plan], name), { once: true });
        dialog.close();
      });
    }

    function snapshots(host, name, path) {
      const jobs = jobsByNode[platform].filter(job => job.space === name);
      const samples = ['ob/项目/交付清单.md', '会议纪要/评审记录.txt', '标志/猫头线条对照.png'];
      host.innerHTML = `<div class="native-backup-list">
        <strong>Restic 冷备 · ${ui.esc(name)}</strong>
        ${path ? `<div class="records-path mono">${ui.esc(path)}</div>` : ''}
        <div class="kpi-sub">按计划保存快照。恢复会将整个快照提取至隔离目录，保留当前空间文件。</div>
        ${jobs.map((job, i) => `<section class="native-snapshots">
          <div class="native-backup-row"><strong>${ui.esc(job.name)}</strong>
            <button type="button" class="btn btn-sm" data-list="${i}">查看快照</button></div>
          <div data-snapshot-rows></div></section>`).join('') || '<p class="kpi-sub">此空间暂无关联的冷备计划。</p>'}
      </div>`;
      host.onclick = event => {
        const button = event.target.closest('button');
        if (!button) return;
        const panel = button.closest('.native-snapshots');
        if (!panel) return;
        const job = jobs[panel.querySelector('[data-list]').dataset.list];
        if (button.hasAttribute('data-list')) {
          panel.querySelector('[data-snapshot-rows]').innerHTML = job.snapshots.map((item, i) =>
            `<div class="native-backup-row" data-snapshot="${i}">
              <time class="mono">${item.at} · ${item.size}</time>
              ${path ? '<button type="button" class="btn btn-sm" data-check-file>查询此文件</button>' : ''}
              <button type="button" class="btn btn-sm" data-verify>${item.checked ? '校验通过' : '校验快照'}</button>
              <button type="button" class="btn btn-sm" data-isolate>恢复到隔离目录</button></div>`).join('') || '<p class="kpi-sub">尚无快照。</p>';
          return;
        }
        const item = job.snapshots[button.closest('[data-snapshot]').dataset.snapshot];
        if (button.hasAttribute('data-check-file')) {
          button.textContent = samples.includes(path) ? '冷备中有此文件' : '此路径未找到';
          button.disabled = true;
        } else if (button.hasAttribute('data-verify')) {
          item.checked = true;
          button.textContent = '校验通过';
          render();
        } else if (button.hasAttribute('data-isolate')) {
          button.dataset.confirm = 'yes';
          button.removeAttribute('data-isolate');
          button.textContent = '确认提取整个快照';
        } else if (button.dataset.confirm) {
          button.textContent = '已恢复到隔离目录 · 演示';
          button.disabled = true;
        }
      };
    }
    global.nativeBackup = {
      get platform() { return platform; }, plans, snapshots,
      archiveIssue: directory => locationIssue('local', { directory }).replace('备份路径', '归档位置'),
      query(name, path) {
        const dialog = ui.previewDialog({ title: '查询此文件的冷备快照', size: 'm', bodyHtml: '<div data-file-backup></div>' });
        snapshots(dialog.querySelector('[data-file-backup]'), name, path);
      }
    };
    return { setPlatform(value) { platform = value; render(); document.dispatchEvent(new Event('native-backup-update')); } };
  }

  global.renderBackupPage = renderBackupPage;
})(window);

