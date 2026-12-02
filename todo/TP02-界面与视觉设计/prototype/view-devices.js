/* 设备管理原型：策略在本次打开页面期间按设备保存。 */
(function (global) {
  const ui = global.SyncCatUI;
  const appVersion = 'v0.1.0-m0';
  const engineVersion = 'v2.0.7';
  // M0 视觉示例，正式集成后由 Go 构建元数据提供 tsnet 所属模块的版本。
  const tailscaleVersion = 'v1.82.0';
  const guiPort = 22014;
  const syncPort = 22010;
  const installation = {
    appVersion, engineVersion, tailscaleVersion, guiAddress: '127.0.0.1:' + guiPort, syncPort,
    versionLabel: `SyncCat ${appVersion}+st${engineVersion.slice(1)}`,
    portsLabel: `GUI :${guiPort} / 数据 :${syncPort}`,
    network: 'Tailscale · 内嵌 tsnet'
  };
  const profiles = {
    pc: {
      ...installation,
      id: 'office-a', name: 'Office-PC-A', type: 'Windows · 桌面节点', ip: '100.84.12.9', localIp: '192.168.1.109',
      deviceId: 'B72WHX2-7MXSC27-SN6JT3J-WMD7YG4-MYDNML5-ZQZ76W7-2LOV4ZM-75EP4QA',
      runtime: 'Windows 11 · Build 26100 · x64', networkInterface: '以太网', managementUi: 'Tauri 2 桌面端', uptime: '3 天 14 小时',
      configDir: '%AppData%\\SyncCat\\config', dataDir: '%LocalAppData%\\SyncCat\\data',
      metrics: {
        cpu: { current: 2.4, mean: 1.8, samples: [1, 1.4, 1.2, 1.7, 1.6, 2.3, 1.8, 1.6, 1.9, 2.1, 1.7, 2.4] },
        memory: { current: 118, mean: 49, samples: [42, 41, 42, 40, 41, 44, 42, 44, 60, 112, 111, 118] },
        disk: { current: 12.4, mean: 3.2, samples: [1, 1.5, 1.3, 4, 2, 1, 2, 7, 3, 2.5, 5, 12.4] }
      }
    },
    web: {
      ...installation,
      id: 'hub', name: 'HomeLab-Hub', type: 'Docker · 服务节点', ip: '100.84.12.2', localIp: '172.18.0.2',
      deviceId: 'SLYBLSE-ERYGDZ3-HFDSGL7-WSPZG5N-QNQHYAF-KT34SLR-3UEK6ER-HEKP2QT',
      runtime: 'Linux 容器 · amd64', networkInterface: 'eth0 · Docker 桥接网络', managementUi: 'HomeLab Web', uptime: '28 天 6 小时',
      configDir: '/config/synccat', dataDir: '/var/lib/synccat',
      metrics: {
        cpu: { current: 1.6, mean: 1.2, samples: [0.8, 1, 0.9, 1.2, 1.7, 1.2, 1.1, 0.9, 1, 1.1, 1.3, 1.6] },
        memory: { current: 64, mean: 58, samples: [52, 53, 52, 54, 54, 58, 56, 58, 58, 63, 62, 64] },
        disk: { current: 8.6, mean: 4.1, samples: [2, 3, 5, 4, 3, 3, 5, 7, 5, 4, 6, 8.6] }
      }
    }
  };
  const routes = {
    native: ['原生优先', '新连接优先使用 Syncthing 原生通道。'],
    tailscale: ['Tailscale 优先', '新连接优先使用 Tailscale 尾网通道。'],
    tailnetOnly: ['仅 Tailscale', '新连接仅使用尾网通道，尾网不可用时等待重连。']
  };

  function deviceIcon(isDesktop) {
    const shape = isDesktop
      ? '<rect x="2.5" y="3.5" width="19" height="13" rx="2"/><path d="M8 21h8m-4-4.5V21"/>'
      : '<rect x="3" y="3" width="18" height="7" rx="2"/><rect x="3" y="14" width="18" height="7" rx="2"/><path d="M7 6.5h1m-1 11h1"/>';
    return `<svg viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round">${shape}</svg>`;
  }

  function resourceMetric(label, unit, { current, mean, samples }) {
    const peak = Math.max(...samples);
    const points = samples.map((sample, i) =>
      `${i * 48 / (samples.length - 1)},${22 - sample / peak * 18}`).join(' ');
    return `<div class="device-metric">
      <span class="device-caption">${label}</span>
      <div class="device-reading">
        <strong class="mono">${current}<small>${unit}</small></strong>
        <svg viewBox="0 0 48 24" aria-hidden="true" focusable="false">
          <polygon points="0,24 ${points} 48,24" fill="var(--brand-soft)"/>
          <polyline points="${points}" fill="none" stroke="var(--brand)" stroke-width="1.5" stroke-linejoin="round"/>
        </svg>
      </div>
      <span class="device-caption">24h 均值 <span class="mono">${mean}${unit === '%' ? '%' : ' ' + unit}</span></span>
    </div>`;
  }

  function copyValue(label, value, display = value) {
    return `<button type="button" class="device-copy" data-device-copy="${ui.esc(value)}" data-copy-label="${ui.esc(label)}" aria-label="复制${ui.esc(label)}" aria-description="${ui.esc(display)}" title="复制${ui.esc(label)}">
      <span>${ui.esc(display)}</span><svg viewBox="0 0 18 18" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.5"><rect x="6" y="6" width="9" height="9" rx="1.8"/><path d="M4 11H3.5A1.5 1.5 0 0 1 2 9.5v-6A1.5 1.5 0 0 1 3.5 2h6A1.5 1.5 0 0 1 11 3.5V4"/></svg></button>`;
  }

  function summary(profile, isDesktop) {
    return `<section class="card device-summary" aria-label="当前设备与资源用量">
      <div class="device-identity">
        <span class="device-glyph">${deviceIcon(isDesktop)}</span>
        <div class="device-identity-text">
          <div class="device-caption">当前设备 <span class="device-online">在线</span></div>
          <h2 aria-label="${ui.esc(profile.name)}">${copyValue('设备名称', profile.name)}</h2>
          <div class="device-caption">${profile.type} <span class="mono">${copyValue('Tailnet IP', profile.ip)}</span></div>
        </div>
      </div>
      <div class="device-metrics">
        ${resourceMetric('CPU', '%', profile.metrics.cpu)}
        ${resourceMetric('内存', 'MB', profile.metrics.memory)}
        ${resourceMetric('磁盘 I/O', 'MB/s', profile.metrics.disk)}
      </div>
    </section>`;
  }

  function deviceDetails(profile, isDesktop) {
    const pathLabel = isDesktop ? '' : '（容器内）';
    return ui.panelCard({
      title: '本机资料',
      tip: '本地 IP 和组件版本为原型示例。HomeLab 显示容器网卡地址。点击设备 ID 可复制完整值。',
      bodyHtml: `<dl class="device-facts">
        <div class="device-fact device-fact-id"><dt>设备 ID</dt><dd class="mono">${copyValue('设备 ID', profile.deviceId)}</dd></div>
        <div class="device-fact"><dt>运行环境</dt><dd>${profile.runtime}</dd></div>
        <div class="device-fact"><dt>节点在线时长</dt><dd>${profile.uptime}</dd></div>
        <div class="device-fact"><dt>SyncCat 版本</dt><dd class="mono">${copyValue('SyncCat 版本', profile.appVersion)}</dd></div>
        <div class="device-fact"><dt>Syncthing 版本</dt><dd class="mono">${copyValue('Syncthing 版本', profile.engineVersion)}</dd></div>
        <div class="device-fact"><dt>Tailscale（tsnet）版本</dt><dd class="mono">${copyValue('Tailscale 版本', profile.tailscaleVersion)}</dd></div>
        <div class="device-fact"><dt>本地 IP${isDesktop ? '' : '（容器网卡）'}</dt><dd class="mono">${copyValue('本地 IP', profile.localIp)}</dd></div>
        <div class="device-fact"><dt>管理界面</dt><dd>${profile.managementUi}</dd></div>
        <div class="device-fact"><dt>网络接口</dt><dd>${profile.networkInterface}</dd></div>
        <div class="device-fact"><dt>组网方式</dt><dd>${profile.network}</dd></div>
        <div class="device-fact"><dt>引擎管理监听</dt><dd class="mono">${copyValue('引擎管理监听', profile.guiAddress)}</dd></div>
        <div class="device-fact"><dt>同步数据端口</dt><dd class="mono">${profile.syncPort} · TCP / QUIC</dd></div>
        <div class="device-fact"><dt>配置目录${pathLabel}</dt><dd class="mono">${copyValue('配置目录', profile.configDir)}</dd></div>
        <div class="device-fact"><dt>数据目录${pathLabel}</dt><dd class="mono">${copyValue('数据目录', profile.dataDir)}</dd></div>
      </dl>`
    });
  }

  function rateFields(policy) {
    return `<div class="device-rate-fields">${[['upload', '上传上限'], ['download', '下载上限']].map(([key, label]) =>
      `<label>${label}<select class="select-sm" data-local-policy="${key}" aria-label="本机${label}">
        ${[0, 1, 5, 10, 25, 50].map(rate =>
          `<option value="${rate}" ${rate === policy[key] ? 'selected' : ''}>${rate ? rate + ' MiB/s' : '不限'}</option>`).join('')}
      </select></label>`).join('')}</div>`;
  }

  function pauseSwitch(key, label, detail, checked) {
    return `<label class="setting-row device-switch-row">
      <span class="setting-info"><span class="setting-name">${label}</span><span class="setting-desc">${detail}</span></span>
      <input type="checkbox" role="switch" aria-label="${label}" data-local-policy="${key}" ${checked ? 'checked' : ''}>
    </label>`;
  }

  function localPolicies(policy, isDesktop) {
    const routeChoices = `<div class="segmented device-route-choices" role="radiogroup" aria-label="本机默认路由">
      ${Object.entries(routes).map(([key, [label]]) =>
        `<label><input type="radio" name="device-default-route" data-local-policy="route" value="${key}" ${key === policy.route ? 'checked' : ''}><span>${label}</span></label>`).join('')}
      </div>
      <p class="device-route-note" aria-live="polite">${routes[policy.route][1]}</p>`;
    const routeCard = ui.panelCard({
      title: isDesktop ? '本机传输策略' : '默认路由', tip: '手动选择本机发起新连接时使用的通道。上下行上限适用于本机的总传输量，可为单台远端设备另外设限。',
      cls: 'device-policy-card', bodyHtml: routeChoices + (isDesktop ? rateFields(policy) : '')
    });
    const secondCard = isDesktop ? ui.panelCard({
      title: '自动暂停', tip: '条件解除后恢复由该条件暂停的同步。手动冻结的设备仍需手动解冻。',
      cls: 'device-policy-card',
      bodyHtml: `<div class="setting-list device-switch-list">
        ${pauseSwitch('metered', '计费网络暂停', '连入标记为计费的网络时暂停同步', policy.metered)}
        ${pauseSwitch('battery', '低电量暂停', '使用电池且电量低于 20% 时暂停同步', policy.battery)}
      </div>`
    }) : ui.panelCard({
      title: '传输限速', tip: '限制此服务节点的总传输速率。单台远端设备可再设置更低的上限。',
      cls: 'device-policy-card', bodyHtml: rateFields(policy)
    });
    return `<div class="device-policy-grid">${routeCard}${secondCard}</div>`;
  }

  function renderDevicesPage(containerId) {
    const host = document.getElementById(containerId);
    let platform = 'pc';
    const policies = {
      pc: { route: 'tailscale', upload: 0, download: 0, metered: true, battery: true },
      web: { route: 'tailscale', upload: 0, download: 0 }
    };
    host.innerHTML = ui.pageHeader({
      title: '设备管理',
      tip: '管理当前设备的默认策略，以及它与每台远端设备之间的同步。原型使用示例读数，设置在本次打开期间保留。'
    }) + `
      <div role="tablist" class="device-tabs" aria-label="设备管理范围">
        <button type="button" role="tab" id="tabLocalDevice" aria-controls="panelLocalDevice" aria-selected="true">本机设备</button>
        <button type="button" role="tab" id="tabCloudDevices" aria-controls="panelCloudDevices" aria-selected="false" tabindex="-1">云端设备</button>
      </div>
      <section role="tabpanel" id="panelLocalDevice" aria-labelledby="tabLocalDevice" class="device-local"></section>
      <section role="tabpanel" id="panelCloudDevices" aria-labelledby="tabCloudDevices" class="device-peers-host" hidden></section>`;
    const local = host.querySelector('.device-local');
    const peers = global.renderDevicePeers(host.querySelector('.device-peers-host'), profiles.pc.id, routes[policies.pc.route][0]);
    const tabs = Array.from(host.querySelectorAll('[role="tab"]'));

    function selectTab(selected) {
      if (selected.id === 'tabLocalDevice') peers.closeEditor(false);
      tabs.forEach(tab => {
        const active = tab === selected;
        tab.setAttribute('aria-selected', String(active));
        tab.tabIndex = active ? 0 : -1;
        document.getElementById(tab.getAttribute('aria-controls')).hidden = !active;
      });
    }

    tabs.forEach((tab, index) => {
      tab.addEventListener('click', () => selectTab(tab));
      tab.addEventListener('keydown', event => {
        const next = { ArrowLeft: 1 - index, ArrowRight: 1 - index, Home: 0, End: 1 }[event.key];
        if (next === undefined) return;
        event.preventDefault();
        selectTab(tabs[next]);
        tabs[next].focus();
      });
    });

    function renderLocal() {
      const isDesktop = platform === 'pc';
      const profile = profiles[platform];
      local.innerHTML = summary(profile, isDesktop) + deviceDetails(profile, isDesktop) + localPolicies(policies[platform], isDesktop);
    }

    local.addEventListener('click', event => {
      const field = event.target.closest('[data-device-copy]');
      if (field) ui.copyRawText(field.dataset.deviceCopy, `已复制${field.dataset.copyLabel}`);
    });

    local.addEventListener('change', event => {
      const control = event.target;
      const key = control.dataset.localPolicy;
      if (!key) return;
      const policy = policies[platform];
      if (key === 'route') {
        policy.route = control.value;
        peers.setDefaultRoute(routes[policy.route][0]);
        local.querySelector('.device-route-note').textContent = routes[policy.route][1];
        ui.pushToast(`${profiles[platform].name} 的默认路由已设为${routes[policy.route][0]}`);
      } else if (control.type === 'checkbox') {
        policy[key] = control.checked;
        ui.pushToast(`${control.getAttribute('aria-label')}已${control.checked ? '开启' : '关闭'}`);
      } else {
        policy[key] = Number(control.value);
        ui.pushToast(`${control.getAttribute('aria-label')}已设为${control.selectedOptions[0].textContent}`);
      }
    });
    renderLocal();
    return {
      closePeerPolicy: () => peers.closeEditor(false),
      setPlatform(next) {
        if (next !== platform) {
          platform = next;
          renderLocal();
          peers.setLocalDevice(profiles[platform].id, routes[policies[platform].route][0]);
        }
        return profiles[platform];
      }
    };
  }

  global.renderDevicesPage = renderDevicesPage;
})(window);
