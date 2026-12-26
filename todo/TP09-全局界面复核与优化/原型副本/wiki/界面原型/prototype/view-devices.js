/* 设备管理原型：本机资料、网络状态和对端策略。 */
(function (global) {
  const ui = global.SyncCatUI;
  const appVersion = 'v' + global.syncCatPreviewVersion;
  const engineVersion = 'v2.1.7';
  // 与本轮候选版本一致的原型样例。
  const tailscaleVersion = 'v1.104.7';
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
      id: 'office-a', name: 'Office-PC-A', type: 'Windows · 桌面节点', ip: '100.84.12.9',
      interfaces: [
        { name: '以太网', ipv4: ['192.168.1.109'], ipv6: ['2001:db8:84:12::109', '2001:db8:84:12:2911:45df:dafe:8a64'] },
        { name: 'Bettbox', ipv4: ['198.18.0.1'], ipv6: ['fdfe:dcba:9876::1'] },
        { name: 'vEthernet (WSL (Hyper-V firewall))', ipv4: ['172.18.224.1'], ipv6: [] }
      ],
      deviceId: 'B72WHX2-7MXSC27-SN6JT3J-WMD7YG4-MYDNML5-ZQZ76W7-2LOV4ZM-75EP4QA',
      runtime: 'Windows 11 · Build 26100 · x64', managementUi: 'Tauri 2 桌面端', uptime: '3 天 14 小时',
      configDir: '%AppData%\\SyncCat\\config', dataDir: '%LocalAppData%\\SyncCat\\data',
      metrics: {
        cpu: { current: 2.4, mean: 1.8, samples: [1, 1.4, 1.2, 1.7, 1.6, 2.3, 1.8, 1.6, 1.9, 2.1, 1.7, 2.4] },
        memory: { current: 118, mean: 49, samples: [42, 41, 42, 40, 41, 44, 42, 44, 60, 112, 111, 118] },
        disk: { current: 12.4, mean: 3.2, samples: [1, 1.5, 1.3, 4, 2, 1, 2, 7, 3, 2.5, 5, 12.4] }
      }
    },
    web: {
      ...installation,
      id: 'hub', name: 'HomeLab-Hub', type: 'Docker · 服务节点', ip: '100.84.12.2', interfaces: [{ name: 'eth0', ipv4: ['172.18.0.2'], ipv6: [] }],
      deviceId: 'SLYBLSE-ERYGDZ3-HFDSGL7-WSPZG5N-QNQHYAF-KT34SLR-3UEK6ER-HEKP2QT',
      runtime: 'Linux 容器 · amd64', managementUi: 'HomeLab Web', uptime: '28 天 6 小时',
      configDir: '/config/synccat', dataDir: '/var/lib/synccat',
      metrics: {
        cpu: { current: 1.6, mean: 1.2, samples: [0.8, 1, 0.9, 1.2, 1.7, 1.2, 1.1, 0.9, 1, 1.1, 1.3, 1.6] },
        memory: { current: 64, mean: 58, samples: [52, 53, 52, 54, 54, 58, 56, 58, 58, 63, 62, 64] },
        disk: { current: 8.6, mean: 4.1, samples: [2, 3, 5, 4, 3, 3, 5, 7, 5, 4, 6, 8.6] }
      }
    }
  };
  function tailnetCard(profile, enabled, retains) {
    return ui.panelCard({
      title: 'Tailnet 授权', cls: 'device-tailnet-card',
      rightHtml: ui.statusBadge(enabled ? '已授权' : retains ? '已停用 · 保留授权' : '待授权', enabled ? 'green' : 'gray'),
      bodyHtml: `<div class="device-tailnet-content">
        <dl class="device-tailnet-facts">
          <div><dt>Tailnet 地址</dt><dd class="mono">${ui.esc(profile.ip)}</dd></div>
          <div><dt>接入方式</dt><dd>SyncCat 内嵌 tsnet</dd></div>
        </dl>
        <div class="header-actions"><button type="button" class="btn" data-tailnet-auth-preview>${enabled ? '查看浏览器授权' : '启用 Tailnet'}</button>
          ${enabled ? '<button type="button" class="btn btn-sm" data-tailnet-stop>停用接入</button>' : ''}</div>
      </div>`
    });
  }

  function openTailnetAuthPreview(onAuthorize) {
    ui.previewAction({
      title: 'Tailnet 浏览器授权',
      actionLabel: '模拟授权成功',
      bodyHtml: `<div class="device-auth-preview">
        <section><div class="device-auth-heading"><h3>浏览器授权</h3>${ui.statusBadge('等待授权', 'amber')}</div>
          <div class="device-auth-action"><p>在 Tailscale 官方浏览器页登录后，回到 SyncCat 查看节点地址。</p></div></section>
        <section><div class="device-auth-heading"><h3>重新授权</h3>${ui.statusBadge('授权链接已过期', 'red')}</div>
          <div class="device-auth-action"><p>重新授权后，检查原有的节点绑定是否仍然有效。</p></div></section>
      </div>`
    }, onAuthorize);
  }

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
      <span class="device-caption">近 24 小时样本均值 <span class="mono">${mean}${unit === '%' ? '%' : ' ' + unit}</span></span>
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
          <div class="device-caption">${profile.type} ${profile.ip ? `<span class="mono">${copyValue('Tailnet IP', profile.ip)}</span>` : ''}</div>
        </div>
      </div>
      <div class="device-metrics">
        ${resourceMetric('CPU', '%', profile.metrics.cpu)}
        ${resourceMetric('内存', 'MB', profile.metrics.memory)}
        ${resourceMetric('磁盘 I/O', 'MB/s', profile.metrics.disk)}
      </div>
    </section>`;
  }

  function networkCard(profile, isDesktop) {
    const rows = profile.interfaces;
    const groups = rows.filter(row => row.ipv6.length);
    const address = ip => `<button class="net-copy" data-device-copy="${ip}" data-copy-label="本地 IP" title="复制 ${ip}">${ip}</button>`;
    function list(items, id, all = false) {
      const title = all ? '全部 IPv6 地址' : items[0].name + ' · IPv6';
      const label = all ? '查看全部 IPv6' : items[0].ipv6.length + ' 个地址';
      return `<button class="${all ? 'net-all' : 'net-toggle'}" popovertarget="${id}" aria-label="${all ? label : title + '，' + label}">${label}</button>
        <div class="net-pop" id="${id}" popover="auto" role="group" aria-label="${title}">
          <div class="net-bar"><strong>${title}</strong><button aria-label="关闭地址列表" popovertarget="${id}" popovertargetaction="hide">×</button></div>
          ${items.map(row => (all ? '<div class="net-label">' + row.name + '</div>' : '') + row.ipv6.map(address).join('')).join('')}
        </div>`;
    }
    return ui.panelCard({
      title: '网络接口 · ' + rows.length,
      tip: isDesktop ? '点击单个 IP 地址可复制。' : '显示容器网卡。点击单个 IP 地址可复制。',
      rightHtml: groups.length ? list(groups, 'ipv6-all', true) : '',
      bodyHtml: `<div class="net-table">
        <div class="net-row net-head"><span>接口名称</span><span>IPv4</span><span>IPv6</span></div>
        ${rows.map((row, index) => `<div class="net-row">
          <div class="net-name" title="${row.name}">${row.name}</div>
          <div class="net-ip" data-label="IPv4">${row.ipv4.map(address).join('') || '—'}</div>
          <div class="net-ip" data-label="IPv6">${row.ipv6.length ? list([row], 'ipv6-' + index) : '—'}</div>
        </div>`).join('')}
      </div>`
    });
  }

  function placeAddresses(panel, trigger) {
    const rect = trigger.getBoundingClientRect();
    const width = Math.min(352, innerWidth - 24);
    const side = rect.right + 8 + width <= innerWidth - 12;
    const above = rect.top - 16;
    const below = innerHeight - rect.bottom - 16;
    const flip = !side && below < 180 && above > below;
    const left = side ? rect.right + 8 : Math.max(12, rect.right - width);
    const top = side ? Math.max(12, Math.min(rect.top - 8, innerHeight - 268)) : rect.bottom + 4;
    Object.assign(panel.style, {
      left: left + 'px', top: flip ? 'auto' : top + 'px',
      bottom: flip ? innerHeight - rect.top + 4 + 'px' : 'auto',
      maxHeight: Math.min(256, side ? innerHeight - 24 : flip ? above : below) + 'px',
    });
  }

  function deviceDetails(profile, isDesktop) {
    return ui.panelCard({
      title: '本机资料',
      rightHtml: '<button type="button" class="btn btn-sm" data-rename-local>修改本机名称</button>',
      tip: '点击设备 ID 可复制完整值。',
      bodyHtml: `<dl class="device-facts">
        <div class="device-fact device-fact-id"><dt>设备 ID</dt><dd class="mono">${copyValue('设备 ID', profile.deviceId)}</dd></div>
        <div class="device-fact"><dt>运行环境</dt><dd>${profile.runtime}</dd></div>
        <div class="device-fact"><dt>引擎运行时长</dt><dd>${profile.uptime}</dd></div>
        <div class="device-fact"><dt>管理界面</dt><dd>${profile.managementUi}</dd></div>
        <div class="device-fact"><dt>组网方式</dt><dd>${profile.network}</dd></div>
        <div class="device-fact"><dt>引擎管理监听</dt><dd class="mono">${copyValue('引擎管理监听', profile.guiAddress)}</dd></div>
        <div class="device-fact"><dt>同步数据端口</dt><dd class="mono">${profile.syncPort} · TCP / QUIC</dd></div>
      </dl>`
    });
  }

  function bindDeviceTabs(list, onSelect) {
    const tabs = Array.from(list.querySelectorAll('[role="tab"]'));
    function activate(selected) {
      tabs.forEach(tab => {
        const active = tab === selected;
        tab.setAttribute('aria-selected', String(active));
        tab.tabIndex = active ? 0 : -1;
        document.getElementById(tab.getAttribute('aria-controls')).hidden = !active;
      });
      onSelect(selected);
    }
    tabs.forEach((tab, index) => {
      tab.addEventListener('click', () => activate(tab));
      tab.addEventListener('keydown', event => {
        const next = {
          ArrowLeft: (index + tabs.length - 1) % tabs.length,
          ArrowRight: (index + 1) % tabs.length,
          Home: 0, End: tabs.length - 1
        }[event.key];
        if (next === undefined) return;
        event.preventDefault();
        activate(tabs[next]);
        tabs[next].focus();
      });
    });
  }

  function renderDevicesPage(containerId, { onPairingChange, onPair, sharedSpaces, openSharedSpace, onNameChange } = {}) {
    const host = document.getElementById(containerId);
    let platform = 'pc';
    let selectedCategory = 'profile';
    const hostnames = { pc: profiles.pc.name, web: profiles.web.name };
    const tailnet = { pc: { enabled: true, retains: true }, web: { enabled: true, retains: true } };
    const defaultRoutes = { pc: 'Tailscale 优先', web: 'Tailscale 优先' };
    host.innerHTML = ui.pageHeader({
      title: '设备管理',
      tip: '查看本机资料和网络状态，管理与各对端设备之间的同步。',
      rightHtml: '<button type="button" class="btn btn-primary device-add-peer">添加设备</button>'
    }) + `
      <div class="device-toolbar">
        <div role="tablist" class="device-function-tabs" aria-label="本机功能"></div>
        <div role="tablist" class="device-scope-switch" aria-label="设备管理范围">
          <button type="button" role="tab" id="tabLocalDevice" aria-controls="panelLocalDevice" aria-selected="true">本机设备</button>
          <button type="button" role="tab" id="tabCloudDevices" aria-controls="panelCloudDevices" aria-selected="false" tabindex="-1">已配对设备</button>
        </div>
      </div>
      <section role="tabpanel" id="panelLocalDevice" aria-labelledby="tabLocalDevice" class="device-local"></section>
      <section role="tabpanel" id="panelCloudDevices" aria-labelledby="tabCloudDevices" class="device-peers-host" hidden></section>`;
    const local = host.querySelector('.device-local');
    const functions = host.querySelector('.device-function-tabs');
    const addPeer = host.querySelector('.device-add-peer');
    const localTab = host.querySelector('#tabLocalDevice');
    const cloudTab = host.querySelector('#tabCloudDevices');
    let selectProxyConnection;
    const peers = global.renderDevicePeers(host.querySelector('.device-peers-host'), profiles.pc.id,
      defaultRoutes.pc, profiles.pc.deviceId, { profiles, onPairingChange, onPair, sharedSpaces, openSharedSpace,
        onNameChange: () => onNameChange?.(profiles[platform]), tailnetAvailable: () => tailnet[platform].enabled });
    bindDeviceTabs(host.querySelector('.device-scope-switch'), selected => {
      functions.hidden = platform !== 'pc' || selected !== localTab;
      if (selected === localTab) peers.closeEditor(false);
    });

    function renderLocal() {
      const isDesktop = platform === 'pc';
      const profile = profiles[platform];
      functions.hidden = !isDesktop || localTab.getAttribute('aria-selected') !== 'true';
      const details = deviceDetails(profile, isDesktop) + networkCard(profile, isDesktop) + tailnetCard(profile, tailnet[platform].enabled, tailnet[platform].retains);
      if (!isDesktop) {
        functions.replaceChildren();
        local.innerHTML = summary(profile, false) + `<div class="device-settings-content">${details}</div>`;
        selectProxyConnection = null;
        return;
      }

      const categories = [
        { id: 'profile', label: '本机资料', content: details },
        { id: 'proxy', label: '代理与 TUN', content: '' }
      ];
      const menu = categories.map(({ id, label }) =>
        `<button type="button" role="tab" id="local-tab-${id}" data-category="${id}"
          aria-controls="local-panel-${id}" aria-selected="${id === selectedCategory}" tabindex="${id === selectedCategory ? 0 : -1}">${label}</button>`).join('');
      const panels = categories.map(({ id, content }) =>
        `<section class="device-settings-pane" role="tabpanel" id="local-panel-${id}"
          aria-labelledby="local-tab-${id}" ${id === selectedCategory ? '' : 'hidden'}>${content}</section>`).join('');
      functions.innerHTML = menu;
      local.innerHTML = summary(profile, true) + `<div class="device-settings-content">${panels}</div>`;
      selectProxyConnection = global.renderDeviceProxyPanel(local.querySelector('#local-panel-proxy'));
      bindDeviceTabs(functions, tab => {
        selectedCategory = tab.dataset.category;
      });
    }

    addPeer.addEventListener('click', () => {
      cloudTab.click();
      peers.addDevice();
    });

    local.addEventListener('beforetoggle', event => {
      const panel = event.target;
      if (panel.matches('.net-pop') && event.newState === 'open') placeAddresses(panel, panel.previousElementSibling);
    }, true);
    function dismissAddresses(event) {
      const panel = local.querySelector('.net-pop:popover-open');
      if (panel && panel !== event.target) panel.hidePopover();
    }
    window.addEventListener('resize', dismissAddresses);
    document.addEventListener('scroll', dismissAddresses, true);

    local.addEventListener('click', event => {
      if (event.target.closest('[data-rename-local]')) {
        const profile = profiles[platform];
        ui.previewAction({
          title: '修改本机名称', size: 's', actionLabel: '保存',
          bodyHtml: `<label class="preview-field"><span>本机名称</span><input name="name" maxlength="80" value="${ui.esc(profile.name)}"></label>
            <p class="preview-note">留空恢复系统主机名。对端收到新名称后仍优先显示各自的备注。</p>`
        }, form => {
          profile.name = form.elements.name.value.trim() || hostnames[platform];
          renderLocal();
          onNameChange?.(profile);
        });
      }
      const field = event.target.closest('[data-device-copy]');
      if (field) ui.copyRawText(field.dataset.deviceCopy, `已复制${field.dataset.copyLabel}`);
      if (event.target.closest('[data-tailnet-auth-preview]')) openTailnetAuthPreview((_form, dialog) => {
        tailnet[platform] = { enabled: true, retains: true };
        dialog.addEventListener('close', renderLocal, { once: true });
      });
      if (event.target.closest('[data-tailnet-stop]')) ui.previewAction({
        title: '停用 Tailnet 接入', size: 's', actionLabel: '确认停用',
        bodyHtml: '<label><input type="checkbox" name="retain" checked> 保留本机授权</label><p>仍可从设备策略中选择原生通道。</p>'
      }, (form, dialog) => {
        tailnet[platform] = { enabled: false, retains: form.elements.retain.checked };
        dialog.addEventListener('close', renderLocal, { once: true });
      });
    });

    renderLocal();
    return {
      closePeerPolicy: () => peers.closeEditor(false),
      openAdd: () => { cloudTab.click(); peers.addDevice(); },
      openPeers: () => cloudTab.click(),
      displayName: peers.displayName,
      searchDevices: peers.searchDevices,
      openLocal() { localTab.click(); host.querySelector('#local-tab-profile')?.click(); },
      openDetails(name) { cloudTab.click(); peers.showDetails(name); },
      openPeer(name) { cloudTab.click(); peers.openPeer(name); },
      openTailnet: () => { localTab.click(); host.querySelector('#local-tab-profile')?.click(); local.querySelector('[data-tailnet-auth-preview]')?.click(); },
      getPairingNotice: () => peers.getPairingNotice(),
      focusPairingRequest() {
        cloudTab.click();
        peers.focusPairingRequest();
      },
      openProxyConnection(key) {
        if (!selectProxyConnection?.(key)) return;
        localTab.click();
        host.querySelector('#local-tab-proxy').click();
        local.querySelector('[data-connection][aria-pressed="true"]')?.focus();
      },
      setDefaultRoute(label) {
        defaultRoutes[platform] = label;
        peers.setDefaultRoute(label);
      },
      setPlatform(next) {
        if (next !== platform) {
          platform = next;
          renderLocal();
          const profile = profiles[platform];
          peers.setLocalDevice(profile.id, defaultRoutes[platform], profile.deviceId);
        }
        return profiles[platform];
      }
    };
  }

  global.renderDevicesPage = renderDevicesPage;
})(window);
