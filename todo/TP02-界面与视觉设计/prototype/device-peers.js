/* 设备管理原型 · 对端列表与设备连接面板。 */
(function (global) {
  const ui = global.SyncCatUI;
  const peers = [
    { id: 'office-a', name: 'Office-PC-A', role: 'SyncCat 桌面端', type: 'desktop', status: '在线' },
    { id: 'hub', name: 'HomeLab-Hub', role: 'Docker 服务节点', type: 'server', status: '在线' },
    { id: 'office-b', name: 'Office-PC-B', role: 'SyncCat 桌面端', type: 'desktop', status: '在线' },
    { id: 'nas', name: 'Old-NAS', role: '原生 Syncthing', type: 'native', status: '待机' },
    { id: 'mac', name: 'Mac-mini', role: 'SyncCat 桌面端', type: 'desktop', status: '离线', paused: true }
  ];
  const incoming = { name: 'Studio-Laptop', role: 'SyncCat 桌面端', type: 'desktop', time: '14:27' };
  const observations = {
    'office-a': {
      hub: { label: 'Tailscale Direct', detail: '18 ms', tone: 'blue', channel: 'tailnet' },
      'office-b': { label: '原生 QUIC', detail: '11 ms', tone: 'green', channel: 'native' },
      nas: { label: 'Tailscale DERP', detail: 'HomeLab 观测 · 64 ms', tone: 'amber', channel: 'tailnet' }
    },
    hub: {
      'office-a': { label: 'Tailscale Direct', detail: '18 ms', tone: 'blue', channel: 'tailnet' },
      nas: { label: 'Tailscale DERP', detail: '64 ms', tone: 'amber', channel: 'tailnet' }
    }
  };
  const limits = [0, 1, 5, 10, 25, 50].map(n => [String(n), n ? n + ' MiB/s' : '不限']);
  const glyphs = {
    desktop: '<rect x="2" y="3" width="16" height="11" rx="2"/><path d="M7 17h6m-3-3v3"/>',
    server: '<rect x="2.5" y="2.5" width="15" height="6" rx="1.5"/><rect x="2.5" y="11.5" width="15" height="6" rx="1.5"/><path d="M5.5 5.5h.5m-.5 9h.5m4-9h4m-4 9h4"/>',
    native: '<rect x="3" y="3" width="14" height="14" rx="2"/><path d="M7 6v6m3-6v6m3-6v6M7 14.5h1"/>'
  };

  function connection(localId, peer) {
    if (peer.status === '离线') return {
      label: '未知', detail: '今天 14:20 离线', tone: 'gray', channel: 'tailnet',
      status: '通道不可用', reason: '对端离线，无法建立所选通道。'
    };
    const observation = observations[localId]?.[peer.id];
    if (observation) return {
      ...observation,
      status: peer.status === '待机' ? '等待连接' : '已连接',
      reason: peer.status === '待机' ? '等待对端重新连接。' : ''
    };
    return {
      label: '未知', detail: '暂无路径样本', tone: 'gray', channel: 'native',
      status: '等待连接', reason: '暂无本机连接样本。'
    };
  }

  function selectField(label, key, options) {
    return `<label class="dpeer-field"><span>${label}</span>
      <select data-peer-field="${key}">${options.map(([id, name]) => `<option value="${id}">${name}</option>`).join('')}</select></label>`;
  }

  function peerIdentity(peer, nameHtml) {
    return `<div class="dpeer-identity">
      <span class="dpeer-icon dpeer-icon-${peer.type}" aria-hidden="true"><svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">${glyphs[peer.type]}</svg></span>
      <div>${nameHtml}<span class="dpeer-sub">${peer.role}</span></div>
    </div>`;
  }

  function peerRow(localId, peer) {
    const path = connection(localId, peer);
    const badge = peer.status === '在线' ? 'green' : peer.status === '待机' ? 'amber' : 'gray';
    const open = 'data-peer-action="expand" aria-controls="dpeer-editor" aria-expanded="false" aria-haspopup="dialog"';
    return `
      <tr class="dpeer-row" data-peer-id="${peer.id}">
        <td>${peerIdentity(peer, `<button type="button" class="dpeer-name" ${open}>${peer.name}</button>`)}</td>
        <td>${ui.statusBadge(peer.status, badge)}${peer.paused ? '<span class="dpeer-sub">同步已暂停</span>' : ''}</td>
        <td><span class="dpeer-path dpeer-path-${path.tone}">${path.label}</span><span class="dpeer-sub">${path.detail}</span></td>
        <td class="dpeer-action-cell"><button type="button" class="btn btn-sm dpeer-manage" ${open} aria-label="管理 ${peer.name} 的策略">管理策略<span class="dpeer-chevron" aria-hidden="true"></span></button></td>
      </tr>`;
  }

  function pendingRow() {
    return `<tr class="dpeer-row">
      <td>${peerIdentity(incoming, `<strong class="dpeer-pending-name">${incoming.name}</strong>`)}</td>
      <td>${ui.statusBadge('待本机确认', 'amber')}<span class="dpeer-sub">收到设备配对请求</span></td>
      <td>—</td>
      <td class="dpeer-action-cell"><div class="dpeer-actions">
        <button type="button" class="btn btn-sm" data-peer-action="reject">拒绝</button>
        <button type="button" class="btn btn-sm btn-primary" data-peer-action="accept">接受</button>
      </div></td>
    </tr>`;
  }

  function renderDevicePeers(host, initialLocalId, initialDefaultRoute, initialDeviceId) {
    let localId = initialLocalId;
    let defaultRoute = initialDefaultRoute;
    let deviceId = initialDeviceId;
    let openPeer = null;
    let trigger = null;
    host.innerHTML = ui.panelCard({
      title: '对端设备',
      tip: '按设备查看实际路径、选择连接通道和设置限速。',
      cls: 'dpeer-card',
      rightHtml: '<span class="kpi-sub" data-peer-count></span>',
      bodyHtml: `<div class="dpeer-workspace"><div class="dpeer-scroll"><table class="dpeer-table" aria-label="对端设备">
        <thead><tr><th scope="col">设备</th><th scope="col">状态</th><th scope="col">实际路径</th><th scope="col" class="dpeer-action-cell">操作</th></tr></thead>
        <tbody></tbody></table></div>
        <section class="dpeer-editor" id="dpeer-editor" role="dialog" aria-labelledby="dpeer-editor-caption dpeer-editor-name" hidden>
          <header class="dpeer-editor-head"><div><span class="dpeer-editor-caption" id="dpeer-editor-caption">设备策略</span><h3 id="dpeer-editor-name"></h3></div>
            <button type="button" class="icon-btn dpeer-close" data-peer-action="close-editor" aria-label="关闭策略面板" title="关闭策略面板">
              <svg aria-hidden="true" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5"><path d="m4 4 8 8m0-8-8 8"/></svg>
            </button>
          </header>
          <div class="dpeer-editor-body"></div>
          <div class="dpeer-actions dpeer-tools"></div>
        </section></div>`
    });
    const card = host.querySelector('.dpeer-card');
    const table = card.querySelector('tbody');
    const workspace = card.querySelector('.dpeer-workspace');
    const editor = workspace.querySelector('.dpeer-editor');
    const main = host.closest('main') || document.documentElement;

    function setDefaultRoute(label) {
      defaultRoute = label;
      const hint = editor.querySelector('[data-peer-default]');
      if (hint) hint.textContent = label ? '本机默认 · ' + label : '';
    }

    function renderList() {
      const items = peers.filter(peer => peer.id !== localId);
      table.innerHTML = (localId === 'office-a' ? pendingRow() : '') + items.map(peer => peerRow(localId, peer)).join('');
      const online = items.filter(peer => peer.status === '在线').length;
      card.querySelector('[data-peer-count]').textContent = `${online} / ${items.length} 在线`;
    }

    function markRow(expanded) {
      const row = trigger.closest('tr');
      row.classList.toggle('dpeer-open', expanded);
      row.querySelectorAll('[data-peer-action="expand"]').forEach(button => button.setAttribute('aria-expanded', String(expanded)));
    }

    function fitEditor() {
      const bottom = Math.min(global.innerHeight, main.getBoundingClientRect().bottom);
      const available = Math.max(96, Math.floor(bottom - workspace.getBoundingClientRect().top - 8));
      workspace.style.setProperty('--dpeer-available-height', available + 'px');
    }
    const editorBounds = new ResizeObserver(fitEditor);

    function closeEditor(restoreFocus = true) {
      if (!openPeer) return;
      markRow(false);
      editorBounds.disconnect();
      global.removeEventListener('resize', fitEditor);
      global.removeEventListener('scroll', fitEditor, true);
      editor.hidden = true;
      workspace.classList.remove('is-editing');
      if (restoreFocus) trigger.focus({ preventScroll: true });
      openPeer = null;
      trigger = null;
    }

    function toggleEditor(peer, button) {
      const same = openPeer === peer;
      closeEditor(false);
      if (same) return;
      openPeer = peer;
      trigger = button;
      const path = connection(localId, peer);
      const desktop = localId === 'office-a';
      editor.querySelector('h3').textContent = peer.name;
      editor.querySelector('.dpeer-editor-body').innerHTML = `
        <dl class="dpeer-path-facts"><div><dt>实际路径</dt><dd><span class="dpeer-path dpeer-path-${path.tone}">${path.label}</span> <span class="dpeer-sub">${path.detail}</span></dd></div>
          <div><dt>连接状态</dt><dd>${ui.statusBadge(path.status, path.reason ? 'amber' : 'green')}</dd></div></dl>
        ${path.reason ? `<div class="dpeer-path-feedback"><span>${path.reason}</span>${desktop ? '<button type="button" class="btn btn-sm" data-peer-action="retry">重试连接</button>' : ''}</div>` : ''}
        <div class="dpeer-fields">
          ${desktop ? selectField('所选通道', 'route', [['native', '原生通道'], ['tailnet', 'Tailnet 通道']]) : ''}
          ${selectField('上传上限', 'upload', limits)}
          ${selectField('下载上限', 'download', limits)}
        </div>
        ${desktop ? '<span class="dpeer-sub dpeer-default-route" data-peer-default></span>' : ''}`;
      editor.querySelector('.dpeer-tools').innerHTML = `
        ${desktop ? `<button type="button" class="btn btn-sm" data-peer-action="pause">${peer.paused ? '恢复同步' : '暂停同步'}</button>
        <button type="button" class="btn btn-sm dpeer-freeze" data-peer-action="remove">移除设备</button>` : ''}
        <button type="button" class="btn btn-sm dpeer-freeze" data-peer-action="freeze">冻结同步</button>`;
      const route = editor.querySelector('[data-peer-field="route"]');
      if (route) route.value = path.channel;
      setDefaultRoute(defaultRoute);
      markRow(true);
      editor.hidden = false;
      workspace.classList.add('is-editing');
      fitEditor();
      editorBounds.observe(main);
      global.addEventListener('resize', fitEditor);
      global.addEventListener('scroll', fitEditor, true);
      editor.querySelector('select').focus({ preventScroll: true });
    }

    function addDevice() {
      if (localId !== 'office-a') return;
      ui.previewDialog({
        title: '添加设备',
        actionLabel: '发送配对请求',
        bodyHtml: `<label class="preview-field"><span>对端 Device ID</span><input name="deviceId" class="mono" autocomplete="off" spellcheck="false"></label>
          <label class="preview-field"><span>设备名称（可选）</span><input name="deviceName" autocomplete="off"></label>
          <label class="preview-field"><span>本机 Device ID</span><input class="mono" value="${ui.esc(deviceId || '')}" readonly></label>
          <div class="preview-field-row"><button type="button" class="btn btn-sm" data-peer-copy-local>复制本机 Device ID</button></div>
          <p class="preview-note">在两台设备上交换 Device ID，并由对端确认配对请求。</p>`
      });
    }

    function openAction(action) {
      const peer = openPeer?.name;
      const pause = openPeer?.paused ? '恢复同步' : '暂停同步';
      const previews = {
        accept: ['接受配对', `接受 ${incoming.name} 的配对请求。配对后，可以从同步空间选择该设备进行共享。`],
        reject: ['拒绝配对', `拒绝 ${incoming.name} 的配对请求。`],
        pause: [pause, `${pause}会作用于本机与 ${peer} 之间共享的空间。`],
        remove: ['移除设备', `移除 ${peer} 后将停止与其共享。两台设备已有的文件都会保留。`],
        retry: ['重试连接', `核对 ${peer} 是否在线，并通过所选通道重新连接。`],
        freeze: ['冻结同步', `为本机与 ${peer} 之间的同步执行冻结验证。`]
      };
      const [title, text] = previews[action];
      ui.previewDialog({
        title,
        size: 's',
        actionLabel: title,
        bodyHtml: `<p class="preview-note">${text}</p>${action === 'freeze' ? '<label class="preview-field"><span>安全口令</span><input type="password" inputmode="numeric" autocomplete="off"></label>' : ''}`
      });
    }

    card.addEventListener('click', event => {
      const button = event.target.closest('[data-peer-action]');
      if (!button) return;
      const action = button.dataset.peerAction;
      if (action === 'expand') toggleEditor(peers.find(peer => peer.id === button.closest('tr').dataset.peerId), button);
      else if (action === 'close-editor') closeEditor();
      else openAction(action);
    });
    document.addEventListener('click', event => {
      if (deviceId && event.target.closest('[data-peer-copy-local]')) ui.copyRawText(deviceId, '已复制本机 Device ID');
    });
    document.addEventListener('keydown', event => {
      if (event.key !== 'Escape' || event.defaultPrevented || !openPeer || document.querySelector('dialog[open]')) return;
      closeEditor();
      event.preventDefault();
    });
    document.addEventListener('pointerdown', event => {
      if (!openPeer || document.querySelector('dialog[open]') || editor.contains(event.target)) return;
      if (table.contains(event.target) && event.target.closest('[data-peer-action="expand"]')) return;
      closeEditor(false);
    });

    renderList();
    return {
      setDefaultRoute, closeEditor, addDevice,
      getPairingNotice() {
        return localId === 'office-a' ? { name: incoming.name, time: incoming.time } : null;
      },
      focusPairingRequest() {
        const accept = table.querySelector('[data-peer-action="accept"]');
        if (!accept) return;
        closeEditor(false);
        accept.scrollIntoView({ block: 'nearest', inline: 'nearest' });
        accept.focus({ preventScroll: true });
      },
      setLocalDevice(id, label, nextDeviceId) {
        deviceId = nextDeviceId;
        if (id === localId) {
          if (label !== undefined) setDefaultRoute(label);
          return;
        }
        closeEditor(false);
        localId = id;
        defaultRoute = label;
        renderList();
      }
    };
  }

  global.renderDevicePeers = renderDevicePeers;
})(window);
