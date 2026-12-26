/* 系统设置复用主原型的设备资料与表单组件。 */
(function (global) {
  const ui = global.SyncCatUI;
  const previewVersion = 'v' + global.syncCatPreviewVersion;
  const tabs = [
    ['general', '常规与资源'],
    ['sync', '同步与体验'],
    ['security', '安全与日志'],
    ['engine', '引擎与运行']
  ];
  const routes = {
    native: ['原生优先', '新连接优先使用 Syncthing 原生通道。'],
    tailscale: ['Tailscale 优先', '新连接优先使用 Tailnet 通道。'],
    tailnetOnly: ['仅 Tailscale', '新连接仅使用 Tailnet，通道不可用时等待重连。']
  };
  const exampleSecret = label => `<label class="preview-field"><span>${label}（示例）</span><input readonly placeholder="••••••••" autocomplete="off"></label>`;

  function settingInfo(name, detail = '', detailId = '') {
    return `<span class="setting-info"><span class="setting-name">${name}</span>${detail
      ? `<span class="setting-desc"${detailId ? ` id="${detailId}"` : ''}>${detail}</span>` : ''}</span>`;
  }

  function selectRow(name, key, value, choices, detail = '', detailId = '') {
    return `<label class="setting-row">${settingInfo(name, detail, detailId)}
      <select class="select-sm" data-settings-field="${key}" aria-label="${name}"${detailId ? ` aria-describedby="${detailId}"` : ''}>
        ${choices.map(([option, text]) => `<option value="${option}"${option === value ? ' selected' : ''}>${text}</option>`).join('')}
      </select></label>`;
  }

  function switchRow(name, key, detail, checked) {
    return `<label class="setting-row settings-switch-row">${settingInfo(name, detail)}
      <input type="checkbox" role="switch" class="settings-switch" data-settings-field="${key}" aria-label="${name}"${checked ? ' checked' : ''}></label>`;
  }

  function actionRow(name, detail, action, button) {
    return `<div class="setting-row">${settingInfo(name, detail)}
      <button type="button" class="btn btn-sm" data-settings-action="${action}">${button}</button></div>`;
  }

  function settingsCard(title, rows) {
    return ui.panelCard({ title, bodyHtml: `<div class="setting-list">${rows}</div>` });
  }

  function factCard(title, items) {
    return ui.panelCard({
      title,
      bodyHtml: `<dl class="setting-list settings-facts">${items.map(([label, value, copyable, diagnostics]) => {
        const display = ui.esc(value || '—');
        const content = diagnostics ? `<button class="btn btn-sm" type="button" data-settings-developer>${display}</button>`
          : copyable && value ? `<button type="button" class="settings-copy-value mono" data-settings-copy="${display}"
          data-copy-label="${label}" aria-label="复制${label}" title="点击复制">${display}</button>` : display;
        return `<div class="setting-row"><dt>${label}</dt><dd>${content}</dd></div>`;
      }).join('')}</dl>`
    });
  }

  function generalCards(desktop, preferences) {
    const appearance = settingsCard('外观', selectRow('主题', 'theme', document.body.dataset.theme || 'light',
      [['light', '浅色'], ['dark', '深色']]));
    if (!desktop) return appearance;
    return appearance + settingsCard('启动与托盘',
      switchRow('登录后静默自启', 'autostart', '登录系统后从托盘启动。', preferences.autostart) +
      switchRow('托盘图标显示状态', 'trayStatus', '上传流光向上，下载向下，双向时呼吸。关闭后固定为蓝色。', preferences.trayStatus) +
      `<div class="setting-row">${settingInfo('关窗后继续同步', '释放 WebView，后台继续运行。从托盘打开时重建窗口。')}</div>`);
  }

  function syncCards(desktop, preferences) {
    const routeOptions = Object.entries(routes).map(([key, [label]]) => [key, label]);
    const limit = (name, key) => `<label class="preview-field"><span>${name}上限（KiB/s）</span>
      <input type="number" min="0" max="100000000" step="1" required name="${key}" value="${preferences[key]}"></label>`;
    const transfer = ui.panelCard({ title: '全局传输限速', tip: '输入 0 表示不限速。', bodyHtml: `
      <form class="settings-rate-form" data-limits>
        <div class="settings-rate-fields">${limit('上传', 'upload')}${limit('下载', 'download')}</div>
        ${desktop ? '' : exampleSecret('当前管理员密码')}
        <div class="records-filter-row"><button class="btn btn-primary" type="submit">保存限速</button>
          <span class="kpi-sub" role="status" data-limits-result></span></div>
      </form>` });
    const routing = settingsCard('路线样例（待确认）',
      selectRow('本机默认路线', 'route', preferences.route, routeOptions, routes[preferences.route][1], 'settingsRouteNote'));
    const pending = name => `<label class="setting-row">${settingInfo(name, '暂未接入')}
      <input type="checkbox" class="settings-switch" disabled role="switch"></label>`;
    const reminders = settingsCard('同步提示',
      switchRow('对端下载进度', 'remoteProgress', '仅打开当前队列时查询，缺少样本时保留待同步。', preferences.remoteProgress) +
      switchRow('监听异常提醒', 'watchNotices', '界面打开时提示新故障，关闭后空间仍显示异常。', preferences.watchNotices) +
      switchRow('监听异常系统通知', 'watchSystem', '仅在界面运行且系统允许通知时发送，不含文件路径。原型不申请系统权限。', preferences.watchSystem));
    const replicas = settingsCard('服务节点',
      `<div class="setting-row">${settingInfo('加密副本', '在可信桌面端邀请设备时启用。接收端只保存密文，无法浏览。恢复文件含明文密钥，请离线保管，遗失后可能无法恢复。')}
        <span class="kpi-sub">${desktop ? '同步空间 → 邀请设备' : '仅接收密文'}</span></div>` +
      (desktop ? `<div class="setting-row settings-replica">${settingInfo('syncCat', '核对只检查本机凭据是否匹配。')}
        <div class="records-filter-row"><button class="btn btn-sm" data-settings-action="verifyReplica">核对凭据</button>
        <button class="btn btn-sm" data-settings-action="exportReplica">重新导出</button></div></div>` : ''));
    return transfer + `<div class="settings-card-stack">${reminders}${replicas}</div><div class="settings-card-stack">${routing}${desktop
      ? settingsCard('自动暂停', pending('计费网络暂停') + pending('低电量暂停')) : ''}</div>`;
  }

  function securityCards(desktop) {
    const security = desktop ? settingsCard('安全口令',
      `<div class="setting-row">${settingInfo('冻结与解冻验证', '暂未接入')}<button class="btn btn-sm" disabled>修改口令</button></div>`)
      : settingsCard('管理员密码', actionRow('修改管理员密码', '仅演示表单，不接收真实密码。', 'password', '修改密码'));
    const history = factCard('日志保留上限', [
      ['文件活动记录', '30 天 · 46.875 MiB'],
      ['常规网络记录', '7 天 · 32 MiB'],
      ['诊断会话记录', '14 天 · 64 MiB'],
      ['网络诊断（JSONL）', '打开网络诊断', false, true]
    ]);
    return security + history;
  }

  const services = {
    discovery: { title: '全局发现', public: '官方默认', mixed: '官方与自建混用', private: '仅自建', off: '关闭全局发现' },
    relay: { title: '同步中继', public: '官方公共中继', mixed: '公共与私有混用', private: '仅私有中继（本机监听）', off: '禁用中继' }
  };
  const defaults = () => ({
    concurrency: 0, remoteProgress: true, watchNotices: false, watchSystem: false, trayStatus: true,
    discovery: { mode: 'public', servers: [] }, relay: { mode: 'public', servers: [] },
    checked: '14:26:18'
  });

  function serviceSummary(key, values) {
    const current = values[key];
    const label = services[key][current.mode];
    if (current.mode === 'off') return label;
    const failed = current.servers.filter(address => new URL(address).hostname.endsWith('.invalid')).length;
    const ready = current.servers.length - failed + (current.mode === 'private' ? 0 : 1);
    return label + ' · 已就绪 ' + ready + ' · 异常 ' + failed;
  }

  function editService(key, values, desktop, refresh) {
    const service = services[key];
    const current = values[key];
    const discovery = key === 'discovery';
    const dialog = ui.previewAction({
      title: '配置' + service.title, actionLabel: '确认',
      bodyHtml: '<label class="preview-field"><span>' + service.title + '模式</span><select name="mode">' +
        ['public', 'mixed', 'private', 'off'].map(mode =>
          '<option value="' + mode + '"' + (current.mode === mode ? ' selected' : '') + '>' + service[mode] + '</option>').join('') +
        (current.undo ? '<option value="undo">恢复上一次配置</option>' : '') + '</select></label>' +
        '<label class="preview-field" data-addresses><span>' + (discovery ? '发现服务器' : '私有中继') + '地址（每行一个，最多 8 个）</span>' +
        '<textarea name="addresses" rows="3" maxlength="3207" spellcheck="false" autocomplete="off" placeholder="' +
        (discovery ? 'https://disco.example.org:8443/' : 'relay://relay.example.org:22067/?id=完整设备ID') + '"></textarea></label>' +
        '<p class="preview-note" data-policy></p><p class="preview-note">仅模拟连接，不发送网络请求。可用 .invalid 域名演示故障。请勿输入密码、账号或令牌。</p>' +
        (desktop ? '' : exampleSecret('当前管理员密码'))
    }, form => {
      const mode = form.elements.mode.value;
      const servers = addresses();
      const next = mode === 'undo' ? current.undo : { mode, servers: mode === 'off' ? current.servers : servers };
      values[key] = { ...next, undo: { mode: current.mode, servers: current.servers } };
      refresh();
    });
    const mode = dialog.querySelector('select');
    const field = dialog.querySelector('textarea');
    field.value = current.servers.join('\n');
    const addresses = () => field.disabled ? [] : field.value.split(/\r?\n/).map(line => line.trim()).filter(Boolean);
    function valid(address) {
      try {
        const url = new URL(address);
        if (address.length > 400 || !url.hostname.includes('.') && !url.hostname.startsWith('[') ||
            /[\s#%\\@]/.test(address) || url.username || url.password || url.port === '0' ||
            /^(127\.|0\.0\.0\.0$|\[::1?\]$)/.test(url.hostname)) return false;
        const pinned = /^\?id=[A-Z2-7]{7}(-[A-Z2-7]{7}){7}$/.test(url.search);
        return discovery ? url.protocol === 'https:' && ['/', '/v2/'].includes(url.pathname) && (!url.search || pinned)
          : url.protocol === 'relay:' && !!url.port && ['', '/'].includes(url.pathname) && pinned;
      } catch { return false; }
    }
    function update() {
      const custom = mode.value === 'mixed' || mode.value === 'private';
      dialog.querySelector('[data-addresses]').hidden = field.disabled = !custom;
      const list = addresses();
      field.setCustomValidity(list.some(a => !valid(a)) || new Set(list).size !== list.length ? '请检查地址格式，移除重复项。' : '');
      dialog.querySelector('.btn-primary').disabled = custom && (!list.length || list.length > 8) ||
        mode.value === current.mode && (!custom || list.join('\n') === current.servers.join('\n'));
      dialog.querySelector('[data-policy]').textContent = mode.value === 'undo' ? '恢复上次修改前的配置，撤销记录仅在本次服务运行期间保留。'
        : discovery ? '仅调整全局发现，保留局域网发现和 Tailscale 设置。关闭或仅自建时，部分设备可能无法相互发现。'
        : mode.value === 'private' ? '本机不会自动回退至公共池，对端仍可能提供公共中继地址，请同时配置对端。'
        : '保留直连端口和 Tailscale 设置。禁用中继可能导致无法直连的设备离线。';
    }
    mode.addEventListener('change', update);
    field.addEventListener('input', update);
    update();
  }

  function editConcurrency(values, desktop) {
    const dialog = ui.previewAction({
      title: '本机空间并发', actionLabel: '保存',
      bodyHtml: '<label class="preview-field"><span>同时处理的空间数</span><input name="count" type="number" min="0" max="64" step="1" required value="' +
        values.concurrency + '"></label><p class="preview-note">0 表示由引擎决定。设为 1 可减少多个空间同时争用磁盘，但其他空间可能需要等待。此设置影响本机所有空间。</p>' +
        (values.previous != null ? '<button class="btn btn-sm" type="button" data-restore>恢复上次设置</button>' : '') +
        (desktop ? '' : exampleSecret('当前管理员密码'))
    }, form => {
      values.previous = values.concurrency;
      values.concurrency = form.elements.count.valueAsNumber;
      ui.pushToast('已更新空间并发 · 样例');
    });
    const input = dialog.querySelector('[name=count]');
    const update = () => { dialog.querySelector('.btn-primary').disabled = !input.validity.valid || input.valueAsNumber === values.concurrency; };
    dialog.querySelector('[data-restore]')?.addEventListener('click', () => { input.value = values.previous; update(); });
    input.addEventListener('input', update);
    update();
  }

  function engineCards(desktop, profile, values) {
    const components = factCard('运行信息', [
      ['SyncCat', profile.appVersion, true],
      ['Syncthing', profile.engineVersion, true],
      ['锁定引擎版本', 'v2.1.7', true],
      ['Tailscale（tsnet）', profile.tailscaleVersion, true],
      ['运行环境', desktop ? '桌面客户端' : 'Docker 服务节点'],
      ...(desktop ? [['引擎配置目录', '%AppData%\\app.synccat.desktop\\managed-engine', true],
        ['应用数据目录', '%AppData%\\app.synccat.desktop', true]] : [])
    ]);
    const network = settingsCard('发现与中继',
      Object.entries(services).map(([key, service]) => actionRow(service.title, serviceSummary(key, values), key, '配置' + service.title)).join('') +
      actionRow(desktop ? '局域网发现已开启' : '局域网发现已关闭', values.checked + ' 读取引擎注册和监听状态，实际路径见网络状态。', 'checkNetwork', '检查连接'));
    const maintenance = network + settingsCard('引擎维护', actionRow('本机空间并发', '限制同时处理的同步空间数量。', 'concurrency', '设置并发') + actionRow('重启同步引擎', '同步会在重启期间短暂停止。', 'restart', '重启引擎'));
    if (!desktop) return components + `<div class="settings-card-stack">
      ${settingsCard('应用更新', `<div class="settings-rate-form" data-web-update>
        <select class="select-sm" aria-label="宿主机更新器样例" data-host-example>
          <option value="none">未接入宿主机更新器</option><option value="ready">宿主机更新器已接入</option>
          <option value="offline">宿主机更新器暂不可用</option>
        </select><div class="records-filter-row">
          <button class="btn btn-primary" type="button" data-web-check>检查更新</button>
          <button class="btn" type="button" data-settings-action="install" disabled>安装更新</button>
          <button class="btn" type="button" data-settings-action="credential">更新凭据</button>
          <button class="btn" type="button" data-settings-action="setup">接入说明</button>
        </div><span class="kpi-sub" role="status" data-web-status>尚未检查更新</span></div>`)}
      ${maintenance}</div>`;
    return components + `<div class="settings-card-stack">${settingsCard('应用更新', '<div data-update-preview></div>')}${maintenance}${settingsCard('卸载',
      actionRow('卸载 SyncCat', '保留同步空间中的原文件，可选择是否保留应用和引擎配置。', 'uninstall', '卸载选项'))}</div>`;
  }

  const actionDialogs = {
    password: {
      title: '修改管理员密码', actionLabel: '修改密码',
      bodyHtml: exampleSecret('新密码') + exampleSecret('确认新密码') + exampleSecret('当前管理员密码')
    },
    credential: {
      title: '更新凭据', actionLabel: '验证并保存',
      bodyHtml: exampleSecret('GitHub 细粒度令牌') + '<p class="preview-note">仅演示凭据入口，不接收真实令牌。</p>'
    },
    setup: {
      title: '宿主机更新器', size: 's',
      bodyHtml: '<p class="preview-note">在 Linux 宿主机启动发布包内的更新器，再通过 compose.update.yaml 将更新套接字接入当前 Compose 项目。</p>'
    },
    install: {
      title: '安装更新', actionLabel: '安装更新', size: 's',
      bodyHtml: `<p class="preview-note">模拟更新至 ${previewVersion}，当前容器不会发生变化。</p>` + exampleSecret('当前管理员密码')
    },
    restart: {
      title: '重启同步引擎',
      actionLabel: '确认重启',
      size: 's',
      bodyHtml: '<p class="preview-note">重启引擎将短暂停止当前传输，启动后重新连接设备。</p>'
    },
    uninstall: {
      title: '卸载 SyncCat',
      actionLabel: '确认卸载',
      size: 's',
      bodyHtml: '<p class="preview-note">同步空间中的原文件会保留。</p>' +
        '<label class="preview-field"><span>应用与引擎配置</span><select>' +
        '<option>保留配置</option><option>清除配置</option></select></label>'
    }
  };

  function renderSettingsPage(containerId, { onDefaultRouteChange, openDeveloperTools } = {}) {
    const host = document.getElementById(containerId);
    if (!host) return { setPlatform() {} };

    let platform = 'pc';
    let updateState = 'idle';
    let updateSample = 'normal';
    const preferences = {
      pc: { ...defaults(), route: 'tailscale', upload: '0', download: '0', autostart: true },
      web: { ...defaults(), route: 'tailscale', upload: '0', download: '0' }
    };
    global.syncCatPreviewPreference = key => preferences[platform][key];
    host.innerHTML = ui.pageHeader({ title: '系统设置' }) + `<div class="settings-layout">
      <div class="settings-tabs" role="tablist" aria-label="系统设置分类">
        ${tabs.map(([key, label], index) => `<button type="button" role="tab" id="settingsTab-${key}" data-settings-tab="${key}"
          aria-controls="settingsPane-${key}" aria-selected="${index === 0}" tabindex="${index === 0 ? 0 : -1}">${label}</button>`).join('')}
      </div>
      ${tabs.map(([key], index) => `<section class="settings-pane" id="settingsPane-${key}" role="tabpanel"
        aria-labelledby="settingsTab-${key}"${index === 0 ? '' : ' hidden'}></section>`).join('')}
    </div>`;
    const tabList = host.querySelector('.settings-tabs');
    const tabButtons = Array.from(tabList.querySelectorAll('[role="tab"]'));
    const panes = Object.fromEntries(tabs.map(([key]) => [key, host.querySelector('#settingsPane-' + key)]));

    function selectTab(button) {
      for (const tab of tabButtons) {
        const active = tab === button;
        tab.setAttribute('aria-selected', String(active));
        tab.tabIndex = active ? 0 : -1;
        panes[tab.dataset.settingsTab].hidden = !active;
      }
    }

    let profile = {};
    function renderPanels(nextProfile = {}) {
      profile = nextProfile;
      tabButtons[0].textContent = platform === 'pc' ? '常规与资源' : '外观';
      const desktop = platform === 'pc';
      const values = preferences[platform];
      panes.general.innerHTML = generalCards(desktop, values);
      panes.sync.innerHTML = syncCards(desktop, values);
      panes.security.innerHTML = securityCards(desktop);
      panes.engine.innerHTML = engineCards(desktop, profile, values);
      if (desktop) renderUpdate();
    }

    function renderUpdate(focusKey) {
      const update = host.querySelector('[data-update-preview]');
      if (!update) return;
      const messages = {
        idle: '尚未检查更新', checking: '正在检查更新', available: '可用版本 ' + previewVersion,
        downloading: '正在下载并校验更新包', failed: '更新包签名或哈希校验失败，保留当前版本',
        ready: '已下载并通过校验', waiting: '等待同步完成', installing: '正在安装并重启',
        current: '已更新至 ' + previewVersion
      };
      const nextActions = { idle: '检查更新', available: '下载更新', failed: '重新下载', ready: '安装重启', waiting: '模拟同步完成' };
      update.innerHTML = `<div class="records-filter-row">
        ${nextActions[updateState] ? `<button type="button" class="btn btn-primary" data-update-action>${nextActions[updateState]}</button>` : ''}
        <span class="kpi-sub" data-update-status role="status">${messages[updateState]}</span>
        <select class="select-sm" aria-label="更新校验样例" data-update-sample>
          <option value="normal"${updateSample === 'normal' ? ' selected' : ''}>校验通过样例</option>
          <option value="failure"${updateSample === 'failure' ? ' selected' : ''}>校验失败样例</option>
        </select>
      <button type="button" class="btn btn-sm" data-settings-action="credential">更新凭据</button></div>`;
      if (focusKey) update.querySelector(focusKey)?.focus({ preventScroll: true });
    }

    function advanceUpdate() {
      const next = {
        idle: ['checking', 'available'], available: ['downloading', updateSample === 'normal' ? 'ready' : 'failed'],
        failed: ['downloading', updateSample === 'normal' ? 'ready' : 'failed'],
        ready: ['waiting'], waiting: ['installing', 'current']
      }[updateState];
      if (!next) return;
      updateState = next[0];
      renderUpdate('[data-update-action]');
      if (next[1]) setTimeout(() => { updateState = next[1]; renderUpdate('[data-update-action]'); }, 650);
    }

    tabList.addEventListener('keydown', event => {
      const index = tabButtons.indexOf(event.target);
      if (index === -1) return;
      const next = {
        ArrowLeft: (index + tabButtons.length - 1) % tabButtons.length,
        ArrowRight: (index + 1) % tabButtons.length,
        Home: 0,
        End: tabButtons.length - 1
      }[event.key];
      if (next === undefined) return;
      event.preventDefault();
      selectTab(tabButtons[next]);
      tabButtons[next].focus();
    });

    host.addEventListener('submit', event => {
      const form = event.target;
      if (!form.matches('[data-limits]')) return;
      event.preventDefault();
      for (const key of ['upload', 'download']) preferences[platform][key] = form.elements[key].valueAsNumber;
      form.querySelector('[data-limits-result]').textContent = '已保存到当前演示';
    });
    host.addEventListener('input', event => {
      const form = event.target.closest('[data-limits]');
      if (form) form.querySelector('[data-limits-result]').textContent = '';
    });
    host.addEventListener('click', event => {
      if (event.target.closest('[data-web-check]')) {
        host.querySelector('[data-web-status]').textContent = `发现新版 ${previewVersion}（示例）`;
        host.querySelector('[data-settings-action="install"]').disabled = host.querySelector('[data-host-example]').value !== 'ready';
      }
      const tab = event.target.closest('[data-settings-tab]');
      if (tab) selectTab(tab);
      const action = event.target.closest('[data-settings-action]');
      if (action) {
        const key = action.dataset.settingsAction;
        const values = preferences[platform];
        const desktop = platform === 'pc';
        const refresh = () => {
          values.checked = new Date().toLocaleTimeString('zh-CN', { hour12: false });
          const replacement = document.createElement('template');
          replacement.innerHTML = engineCards(desktop, profile, values);
          action.closest('.card').replaceWith(replacement.content.querySelector('[data-settings-action="checkNetwork"]').closest('.card'));
          panes.engine.querySelector('[data-settings-action="' + key + '"]').focus({ preventScroll: true });
          ui.pushToast('已读取模拟连接状态');
        };
        if (services[key]) editService(key, values, desktop, refresh);
        else if (key === 'checkNetwork') refresh();
        else if (key === 'concurrency') editConcurrency(values, desktop);
        else if (key === 'verifyReplica' || key === 'exportReplica') {
          const verify = key === 'verifyReplica';
          ui.previewAction({ title: verify ? '核对离线恢复文件' : '导出恢复凭据', actionLabel: verify ? '模拟核对' : '模拟导出',
            bodyHtml: '<p class="preview-note">syncCat · SyncCat-recovery.json</p><p>恢复文件含明文密钥，请保存在同步空间外，切勿交给接收节点。原型不读取或生成实际文件。</p>'
          }, () => ui.pushToast(verify ? '恢复凭据与本机一致 · 样例' : '已模拟导出，请离线保管'));
        } else ui.previewDialog(actionDialogs[key]);
      }
      if (event.target.closest('[data-update-action]')) advanceUpdate();
      if (event.target.closest('[data-settings-developer]')) openDeveloperTools?.();
      const copy = event.target.closest('[data-settings-copy]');
      if (copy) ui.copyRawText(copy.dataset.settingsCopy, `已复制${copy.dataset.copyLabel}`);
    });

    host.addEventListener('change', event => {
      const field = event.target;
      if (field.matches('[data-host-example]')) {
        host.querySelector('[data-settings-action="setup"]').hidden = field.value === 'ready';
        host.querySelector('[data-settings-action="install"]').disabled = true;
        host.querySelector('[data-web-status]').textContent = '尚未检查更新';
        return;
      }
      if (field.matches('[data-update-sample]')) { updateSample = field.value; return; }
      const key = field.dataset.settingsField;
      if (!key) return;
      if (key === 'theme') {
        document.body.dataset.theme = field.value;
        return;
      }
      preferences[platform][key] = field.type === 'checkbox' ? field.checked : field.value;
      if (['remoteProgress', 'watchNotices', 'watchSystem', 'trayStatus'].includes(key)) {
        global.dispatchEvent(new CustomEvent('sync-cat-preview-preference', { detail: { platform, key, enabled: field.checked } }));
      }
      if (key === 'route') {
        const [label, detail] = routes[field.value];
        host.querySelector('#settingsRouteNote').textContent = detail;
        onDefaultRouteChange?.(label);
      }
    });

    renderPanels();
    return {
      setPlatform(next, profile) {
        platform = next === 'web' ? 'web' : 'pc';
        renderPanels(profile);
        onDefaultRouteChange?.(routes[preferences[platform].route][0]);
      }
    };
  }

  global.renderSettingsPage = renderSettingsPage;
})(window);
