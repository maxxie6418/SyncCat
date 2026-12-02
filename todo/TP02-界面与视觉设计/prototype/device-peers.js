/* 设备管理原型 · 本机与已配对设备的连接策略。 */
(function (global) {
  const ui = global.SyncCatUI;
  const peers = [
    { id: 'office-a', name: 'Office-PC-A', role: 'SyncCat 桌面端', type: 'desktop', status: '在线' },
    { id: 'hub', name: 'HomeLab-Hub', role: 'Docker 服务节点', type: 'server', status: '在线' },
    { id: 'office-b', name: 'Office-PC-B', role: 'SyncCat 桌面端', type: 'desktop', status: '在线' },
    { id: 'nas', name: 'Old-NAS', role: '原生 Syncthing', type: 'native', status: '待机' },
    { id: 'mac', name: 'Mac-mini', role: 'SyncCat 桌面端', type: 'desktop', status: '离线' }
  ];
  const observations = {
    'office-a': {
      hub: ['Tailscale Direct', '18 ms', 'blue'],
      'office-b': ['物理直连', '11 ms', 'green'],
      nas: ['Tailscale DERP', 'HomeLab 观测 · 64 ms', 'amber']
    },
    hub: {
      'office-a': ['Tailscale Direct', '18 ms', 'blue'],
      nas: ['Tailscale DERP', '64 ms', 'amber']
    }
  };
  const routes = [
    ['inherit', '继承本机'], ['native', '原生优先'],
    ['tailscale', 'Tailscale 优先'], ['tailscale-only', '仅 Tailscale']
  ];
  const limits = [0, 1, 5, 10, 25, 50].map(n => [String(n), n ? n + ' MiB/s' : '不限']);
  const states = new Map();

  function policy(localId, peerId) {
    const key = localId + '/' + peerId;
    if (!states.has(key)) {
      states.set(key, { route: 'inherit', upload: '0', download: '0', frozen: false, lastTest: '' });
    }
    return states.get(key);
  }

  const glyphs = {
    desktop: '<rect x="2" y="3" width="16" height="11" rx="2"/><path d="M7 17h6m-3-3v3"/>',
    server: '<rect x="2.5" y="2.5" width="15" height="6" rx="1.5"/><rect x="2.5" y="11.5" width="15" height="6" rx="1.5"/><path d="M5.5 5.5h.5m-.5 9h.5m4-9h4m-4 9h4"/>',
    native: '<rect x="3" y="3" width="14" height="14" rx="2"/><path d="M7 6v6m3-6v6m3-6v6M7 14.5h1"/>'
  };

  function selectField(label, key, options) {
    const html = options.map(([id, name]) =>
      `<option value="${id}">${name}</option>`).join('');
    return `<label class="dpeer-field"><span>${label}</span>
      <select data-peer-field="${key}">${html}</select></label>`;
  }

  function speedMessage(peer, state) {
    if (peer.type === 'native') return '最近被动速率 3.8 MB/s · HomeLab 观测';
    if (peer.status === '离线') return '设备上线后可测速';
    if (state.frozen) return '恢复同步后可测速';
    return state.lastTest || '使用内存字节流模拟';
  }

  function availableForTest(peer, state) {
    return peer.type !== 'native' && peer.status !== '离线' && !state.frozen;
  }

  function hasOverrides(state) {
    return state.route !== 'inherit' || state.upload !== '0' || state.download !== '0';
  }

  function peerRow(localId, peer) {
    const state = policy(localId, peer.id);
    const path = peer.status === '离线'
      ? ['未连接', '今天 14:20 离线', 'gray']
      : observations[localId][peer.id] || ['待观测', '暂无路径样本', 'gray'];
    const badge = peer.status === '在线' ? 'green' : peer.status === '待机' ? 'amber' : 'gray';
    return `
      <tr class="dpeer-row" data-peer-id="${peer.id}">
        <td><div class="dpeer-identity">
          <span class="dpeer-icon dpeer-icon-${peer.type}" aria-hidden="true"><svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">${glyphs[peer.type]}</svg></span>
          <div><button type="button" class="dpeer-name" data-peer-action="expand" aria-controls="dpeer-editor" aria-expanded="false" aria-haspopup="dialog">${peer.name}</button><span class="dpeer-sub">${peer.role}</span></div>
        </div></td>
        <td>${ui.statusBadge(peer.status, badge)}
          <span data-peer-frozen class="dpeer-sub dpeer-frozen"${state.frozen ? '' : ' hidden'}>同步已冻结</span>
          <span data-peer-custom class="dpeer-sub dpeer-custom"${hasOverrides(state) ? '' : ' hidden'}>自定义策略</span></td>
        <td><span class="dpeer-path dpeer-path-${path[2]}">${path[0]}</span><span class="dpeer-sub">${path[1]}</span></td>
        <td class="dpeer-action-cell"><button type="button" class="btn btn-sm dpeer-manage" data-peer-action="expand" aria-label="管理 ${peer.name} 的策略" aria-controls="dpeer-editor" aria-expanded="false" aria-haspopup="dialog">管理策略<span class="dpeer-chevron" aria-hidden="true"></span></button></td>
      </tr>`;
  }

  function renderDevicePeers(host, initialLocalId, initialDefaultRoute) {
    let localId = initialLocalId;
    let defaultRoute = initialDefaultRoute;
    let openPeer = null;
    let trigger = null;
    let timer = null;
    const forLocal = () => peers.filter(peer => peer.id !== localId);
    host.innerHTML = ui.panelCard({
      title: '已配对设备',
      tip: '连接偏好、限速和冻结仅作用于当前设备与所选对端的同步。',
      cls: 'dpeer-card',
      rightHtml: '<span class="kpi-sub" data-peer-count></span>',
      bodyHtml: `<div class="dpeer-workspace"><div class="dpeer-scroll"><table class="dpeer-table" aria-label="已配对的云端设备">
        <thead><tr><th scope="col">设备</th><th scope="col">状态</th><th scope="col">观测路径</th><th scope="col" class="dpeer-action-cell">操作</th></tr></thead>
        <tbody></tbody></table></div>
        <section class="dpeer-editor" id="dpeer-editor" role="dialog" aria-labelledby="dpeer-editor-caption dpeer-editor-name" hidden>
          <header class="dpeer-editor-head"><div><span class="dpeer-editor-caption" id="dpeer-editor-caption">设备策略</span><h3 id="dpeer-editor-name"></h3></div>
            <button type="button" class="icon-btn dpeer-close" data-peer-action="close-editor" aria-label="关闭策略面板" title="关闭策略面板">
              <svg aria-hidden="true" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5"><path d="m4 4 8 8m0-8-8 8"/></svg>
            </button>
          </header>
          <div class="dpeer-editor-body">
            <div class="dpeer-fields">
              ${selectField('连接偏好', 'route', routes)}
              ${selectField('上传上限', 'upload', limits)}
              ${selectField('下载上限', 'download', limits)}
            </div>
            <div class="dpeer-tools">
              <div class="dpeer-speed"><button type="button" class="btn btn-sm" data-peer-action="speed">模拟测速</button>
                <span class="dpeer-sub" data-peer-speed-status role="status"></span></div>
              <button type="button" class="btn btn-sm dpeer-freeze" data-peer-action="freeze">冻结同步</button>
            </div>
          </div>
        </section></div>
        <dialog class="dpeer-dialog" aria-labelledby="dpeer-dialog-title" aria-describedby="dpeer-dialog-desc">
          <form class="dpeer-dialog-form">
            <header><h2 id="dpeer-dialog-title"></h2></header>
            <div class="dpeer-dialog-body"><p id="dpeer-dialog-desc"></p>
              <label class="dpeer-field"><span>安全口令</span><input type="password" name="pin" inputmode="numeric" autocomplete="off" maxlength="4" autofocus aria-describedby="dpeer-pin-hint dpeer-pin-error"></label>
              <span class="dpeer-sub" id="dpeer-pin-hint">原型演示口令 1234</span>
              <span class="dpeer-error" id="dpeer-pin-error" role="alert"></span>
            </div>
            <footer><button type="button" class="btn" data-peer-action="cancel">取消</button>
              <button type="submit" class="btn btn-primary" data-peer-confirm></button></footer>
          </form>
        </dialog>`
    });
    const card = host.querySelector('.dpeer-card');
    const table = card.querySelector('tbody');
    const workspace = card.querySelector('.dpeer-workspace');
    const editor = workspace.querySelector('.dpeer-editor');
    const main = host.closest('main') || document.documentElement;
    const dialog = card.querySelector('dialog');
    const pin = dialog.querySelector('input');
    const error = dialog.querySelector('[role=alert]');
    const activeRow = () => trigger.closest('tr');

    function setDefaultRoute(label) {
      defaultRoute = label;
      editor.querySelector('[data-peer-field="route"] option[value="inherit"]').textContent = label ? '继承本机 · ' + label : '继承本机';
    }

    function renderList() {
      const items = forLocal();
      table.innerHTML = items.map(peer => peerRow(localId, peer)).join('');
      setDefaultRoute(defaultRoute);
      card.querySelector('[data-peer-count]').textContent =
        items.filter(peer => peer.status !== '离线').length + ' / ' + items.length + ' 在线';
    }

    function stopTest(message) {
      if (timer === null) return;
      global.clearInterval(timer);
      timer = null;
      const state = policy(localId, openPeer.id);
      state.lastTest = message;
      editor.querySelector('[data-peer-action="speed"]').textContent = '模拟测速';
      editor.querySelector('[data-peer-speed-status]').textContent = message;
    }

    function markRow(expanded) {
      const row = activeRow();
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
      if (dialog.open) dialog.close();
      stopTest('测速已取消');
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

    function updateTools() {
      const state = policy(localId, openPeer.id);
      const freeze = editor.querySelector('[data-peer-action="freeze"]');
      freeze.textContent = state.frozen ? '恢复同步' : '冻结同步';
      freeze.classList.toggle('dpeer-resume', state.frozen);
      editor.querySelector('[data-peer-action="speed"]').disabled = !availableForTest(openPeer, state);
      editor.querySelector('[data-peer-speed-status]').textContent = speedMessage(openPeer, state);
    }

    function toggleEditor(peer, button) {
      const same = openPeer === peer;
      closeEditor(false);
      if (same) return;
      openPeer = peer;
      trigger = button;
      const state = policy(localId, peer.id);
      editor.querySelector('h3').textContent = peer.name;
      for (const select of editor.querySelectorAll('[data-peer-field]')) select.value = state[select.dataset.peerField];
      updateTools();
      markRow(true);
      editor.hidden = false;
      workspace.classList.add('is-editing');
      fitEditor();
      editorBounds.observe(main);
      global.addEventListener('resize', fitEditor);
      global.addEventListener('scroll', fitEditor, true);
      editor.querySelector('[data-peer-field="route"]').focus({ preventScroll: true });
    }

    function simulateTest(button) {
      if (timer !== null) {
        stopTest('测速已取消');
        return;
      }
      if (!availableForTest(openPeer, policy(localId, openPeer.id))) return;
      const label = editor.querySelector('[data-peer-speed-status]');
      button.textContent = '取消测速';
      label.textContent = '模拟测速中 · 0%';
      let progress = 0;
      timer = global.setInterval(() => {
        progress += 25;
        if (progress < 100) label.textContent = '模拟测速中 · ' + progress + '%';
        else stopTest(openPeer.id === 'office-b' ? '模拟结果 ↑ 29.0 · ↓ 34.8 MiB/s' : '模拟结果 ↑ 21.4 · ↓ 28.0 MiB/s');
      }, 500);
    }

    function openPinDialog() {
      const state = policy(localId, openPeer.id);
      const action = state.frozen ? '恢复同步' : '冻结同步';
      const local = peers.find(peer => peer.id === localId);
      dialog.querySelector('h2').textContent = action;
      dialog.querySelector('p').textContent = '此操作将' + (state.frozen ? '恢复' : '暂停') + ' ' + local.name + ' 与 ' + openPeer.name + ' 之间的同步。';
      const confirm = dialog.querySelector('[data-peer-confirm]');
      confirm.textContent = '确认' + (state.frozen ? '恢复' : '冻结');
      confirm.classList.toggle('dpeer-danger', !state.frozen);
      error.textContent = '';
      pin.value = '';
      pin.removeAttribute('aria-invalid');
      dialog.showModal();
      pin.focus();
    }

    card.addEventListener('click', event => {
      const button = event.target.closest('[data-peer-action]');
      if (!button) return;
      switch (button.dataset.peerAction) {
        case 'expand':
          toggleEditor(peers.find(peer => peer.id === button.closest('tr').dataset.peerId), button);
          break;
        case 'speed': simulateTest(button); break;
        case 'close-editor': closeEditor(); break;
        case 'freeze': openPinDialog(); break;
        case 'cancel': dialog.close(); break;
      }
    });
    editor.addEventListener('change', event => {
      const field = event.target.closest('[data-peer-field]');
      if (!field) return;
      const state = policy(localId, openPeer.id);
      state[field.dataset.peerField] = field.value;
      activeRow().querySelector('[data-peer-custom]').hidden = !hasOverrides(state);
      const label = field.closest('label').querySelector('span').textContent;
      ui.pushToast(openPeer.name + ' 已更新' + label + ' · ' + field.selectedOptions[0].textContent);
    });
    dialog.querySelector('form').addEventListener('submit', event => {
      event.preventDefault();
      if (pin.value !== '1234') {
        error.textContent = '口令有误，请重新输入。';
        pin.setAttribute('aria-invalid', 'true');
        pin.select();
        return;
      }
      stopTest('测速已取消');
      const state = policy(localId, openPeer.id);
      state.frozen = !state.frozen;
      activeRow().querySelector('[data-peer-frozen]').hidden = !state.frozen;
      updateTools();
      dialog.close();
      ui.pushToast(openPeer.name + (state.frozen ? ' 与本机的同步已冻结' : ' 与本机的同步已恢复'));
    });
    dialog.addEventListener('close', () => { pin.value = ''; });
    document.addEventListener('keydown', event => {
      if (event.key !== 'Escape' || event.defaultPrevented || !openPeer || dialog.open) return;
      closeEditor();
      event.preventDefault();
    });
    document.addEventListener('pointerdown', event => {
      if (!openPeer || dialog.open || editor.contains(event.target)) return;
      if (table.contains(event.target) && event.target.closest('[data-peer-action="expand"]')) return;
      closeEditor(false);
    });

    renderList();
    return {
      setDefaultRoute, closeEditor,
      setLocalDevice(id, label) {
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
