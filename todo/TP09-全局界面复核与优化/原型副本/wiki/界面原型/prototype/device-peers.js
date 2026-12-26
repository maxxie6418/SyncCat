/* 设备管理原型 · 对端列表与设备连接面板。 */
(function (global) {
  const ui = global.SyncCatUI;
  const peers = [
    { id: 'office-a', name: 'Office-PC-A', role: 'SyncCat 桌面端', type: 'desktop', status: '在线' },
    { id: 'hub', name: 'HomeLab-Hub', role: 'Docker 服务节点', type: 'server', status: '在线' },
    { id: 'office-b', name: 'Office-PC-B', role: 'SyncCat 桌面端', type: 'desktop', status: '在线', version: 'v2.1.7', lastConnected: '今天 14:25',
      deviceId: 'D7SVXN9-A2C6YZQ-SM25LJ4-6PQQKJE-57GTVCM-R6FRYFB-HYCMQA6-NHTYISN' },
    { id: 'nas', name: 'Old-NAS', role: '原生 Syncthing', type: 'native', status: '待机' },
    { id: 'mac', name: 'Mac-mini', role: 'SyncCat 桌面端', type: 'desktop', status: '离线', paused: true, version: 'v2.1.7', lastConnected: '今天 14:20',
      deviceId: 'RXANKVY-KAQQGZY-UTRR55Q-FA36M34-PBC2JB3-EX7IRGA-7ERBDGA-HALW3FZ' }
  ];
  const incoming = { id: 'studio', name: 'Studio-Laptop', role: 'SyncCat 桌面端', type: 'desktop', time: '14:27',
    deviceId: 'JYB2XEQ-S6BCFQR-4QXJ27G-N5P3LZ5-RFQK3D2-TQ22Y39-6GWVS3E-K7LJ44U' };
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
      <div>${nameHtml}${peer.alias ? `<span class="dpeer-sub">对端名称 · ${ui.esc(peer.reportedName)}</span>` : ''}<span class="dpeer-sub">${peer.role}</span></div>
    </div>`;
  }

  function peerRow(localId, peer) {
    const path = connection(localId, peer);
    const badge = peer.status === '在线' ? 'green' : peer.status === '待机' ? 'amber' : 'gray';
    const open = 'data-peer-action="expand" aria-controls="dpeer-editor" aria-expanded="false" aria-haspopup="dialog"';
    return `
      <tr class="dpeer-row" data-peer-id="${peer.id}">
        <td>${peerIdentity(peer, `<button type="button" class="dpeer-name" data-peer-action="details" aria-haspopup="dialog">${ui.esc(peer.name)}</button>`)}
          ${peer.lastConnected ? `<span class="dpeer-sub">最近连接 · ${ui.esc(peer.lastConnected)}</span>` : ''}</td>
        <td>${ui.statusBadge(peer.status, badge)}${peer.frozen ? '<span class="dpeer-sub">同步已冻结</span>' : peer.paused ? '<span class="dpeer-sub">同步已暂停</span>' : ''}
          ${peer.auto ? '<span class="dpeer-sub">Tailnet 已自动关联</span>' : peer.blocked ? '<span class="dpeer-sub">Tailnet 已手动解绑</span>' : ''}</td>
        <td><span class="dpeer-path dpeer-path-${path.tone}">${path.label}</span><span class="dpeer-sub">${path.detail}</span></td>
        <td class="dpeer-action-cell"><button type="button" class="btn btn-sm dpeer-manage" ${open} aria-label="管理 ${ui.esc(peer.name)} 的策略">管理策略<span class="dpeer-chevron" aria-hidden="true"></span></button>
          <button type="button" class="btn btn-sm" data-peer-action="rename" aria-haspopup="dialog">修改备注</button></td>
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

  function renderDevicePeers(host, initialLocalId, initialDefaultRoute, initialDeviceId, { profiles = {}, onPairingChange, onPair, sharedSpaces, openSharedSpace, tailnetAvailable, onNameChange } = {}) {
    let localId = initialLocalId;
    let defaultRoute = initialDefaultRoute;
    let deviceId = initialDeviceId;
    let openPeer = null;
    let trigger = null;
    // Keep the original fixture name as a stable key for shares and navigation.
    // Each simulated node owns its remarks, route and manual unbind choice.
    function makeDevice(peer, alias = '') {
      const profile = Object.values(profiles).find(item => item.id === peer.id);
      const auto = peer.type !== 'native' && peer.status === '在线';
      return { ...peer, key: peer.name, alias, auto, compression: 'metadata',
        ...(profile && { deviceId: profile.deviceId, version: profile.engineVersion, lastConnected: '刚刚' }),
        binding: auto || peer.id === 'nas' ? peer.name : peer.id === 'mac' ? 'Mac-mini（已失效）' : '',
        get reportedName() { return profile?.name || peer.name; },
        get name() { return this.alias || this.reportedName; }
      };
    }
    const nodes = new Map(Object.values(profiles).map(profile => [profile.id, peers.map(peer => makeDevice(peer))]));
    let devices = nodes.get(localId);
    const findPeer = key => devices.find(peer => peer.key === key);
    let pairingUntil = 0;
    const pairingWindows = new Map();
    let pairingTimer;
    let incomingHandled = false;
    const canPair = () => localId === 'office-a' || localId === 'hub';
    host.innerHTML = ui.panelCard({
      title: '对端设备',
      tip: '按设备查看实际路径、选择连接通道和设置限速。',
      cls: 'dpeer-card',
      rightHtml: `<div class="header-actions"><span class="kpi-sub" data-peer-count></span>
        <span class="mono kpi-sub" data-pairing-status role="status"></span>
        <button type="button" class="btn btn-sm" data-peer-action="pair-window">允许配对 10 分钟</button></div>`,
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
      const items = devices.filter(peer => peer.id !== localId);
      table.innerHTML = (canPair() && pairingUntil && !incomingHandled ? pendingRow() : '') + items.map(peer => peerRow(localId, peer)).join('');
      const online = items.filter(peer => peer.status === '在线').length;
      card.querySelector('[data-peer-count]').textContent = `${online} / ${items.length} 在线`;
      card.querySelector('[data-peer-action="pair-window"]').hidden = !canPair();
      if (!canPair()) card.querySelector('[data-pairing-status]').textContent = '';
    }

    function changePairingWindow(open, message = '配对已关闭', previous) {
      clearInterval(pairingTimer);
      pairingUntil = open ? previous?.until ?? Date.now() + 600000 : 0;
      if (open) incomingHandled = previous?.handled ?? devices.some(peer => peer.id === incoming.id);
      closeEditor(false);
      renderList();
      const button = card.querySelector('[data-peer-action="pair-window"]');
      button.textContent = open ? '关闭配对' : '允许配对 10 分钟';
      const status = card.querySelector('[data-pairing-status]');
      if (open) {
        const update = () => {
          const seconds = Math.max(0, Math.ceil((pairingUntil - Date.now()) / 1000));
          if (!seconds) { changePairingWindow(false, '配对窗口已到期'); return; }
          if (canPair()) status.textContent = `配对剩余 ${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
        };
        update();
        pairingTimer = setInterval(update, 1000);
      } else status.textContent = message;
      onPairingChange?.();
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
      const binding = peer.binding;
      editor.querySelector('h3').textContent = peer.name;
      editor.querySelector('.dpeer-editor-body').innerHTML = `
        <dl class="dpeer-path-facts"><div><dt>实际路径</dt><dd><span class="dpeer-path dpeer-path-${path.tone}">${path.label}</span> <span class="dpeer-sub">${path.detail}</span></dd></div>
          <div><dt>连接状态</dt><dd>${ui.statusBadge(path.status, path.reason ? 'amber' : 'green')}</dd></div></dl>
        ${path.reason ? `<div class="dpeer-path-feedback"><span>${path.reason}</span>${desktop ? '<button type="button" class="btn btn-sm" data-peer-action="retry">重试连接</button>' : ''}</div>` : ''}
        <div class="dpeer-fields">
          ${selectField('所选通道', 'route', [['native', '原生通道'], ['tailnet', 'Tailnet 通道']])}
          ${selectField('上传上限', 'upload', limits)}
          ${selectField('下载上限', 'download', limits)}
        </div>
        <div class="records-filter-row"><button type="button" class="btn btn-sm" data-peer-action="compression">设置传输压缩</button>
          <span class="kpi-sub">${compression[peer.compression]}</span></div>
        <div class="records-filter-row"><span class="kpi-sub" data-tailnet-binding>${binding ? '绑定节点 · ' + ui.esc(binding) : '尚未绑定 Tailnet 节点'}</span>
          <button type="button" class="btn btn-sm" data-peer-action="bind">${binding ? '更换绑定' : '绑定 Tailnet 节点'}</button>
          ${binding ? '<button type="button" class="btn btn-sm" data-peer-action="unbind">解除绑定</button>' : ''}</div>
        <span class="dpeer-sub">${peer.auto ? 'Tailnet 已自动关联。传输通道可单独选择。' : peer.blocked ? '已手动解除绑定，如需恢复请手动绑定。'
          : !binding ? '双方在 SyncCat 授权同一 Tailnet 并核验身份后可自动关联。' : ''}
          ${binding ? '解绑后使用原生通道，停止自动关联。' : ''}</span>
        ${desktop ? '<span class="dpeer-sub dpeer-default-route" data-peer-default></span>' : ''}`;
      editor.querySelector('.dpeer-tools').innerHTML = `
        ${desktop ? `<button type="button" class="btn btn-sm" data-peer-action="pause">${peer.paused ? '恢复同步' : '暂停同步'}</button>
        <button type="button" class="btn btn-sm dpeer-freeze" data-peer-action="remove">移除设备</button>` : ''}
        <button type="button" class="btn btn-sm dpeer-freeze" data-peer-action="freeze">${peer.frozen ? '解冻同步' : '冻结同步'}</button>`;
      const route = editor.querySelector('[data-peer-field="route"]');
      route.value = peer.route ?? path.channel;
      route.querySelector('[value="tailnet"]').disabled = !binding;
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
      if (!canPair()) return;
      ui.previewDialog({
        title: '添加设备',
        actionLabel: '发送配对请求',
        bodyHtml: `<label class="preview-field"><span>对端 Device ID</span><input name="deviceId" class="mono" autocomplete="off" spellcheck="false"></label>
          <label class="preview-field"><span>本机备注（可选）</span><input name="alias" maxlength="80" placeholder="仅本机可见，留空使用对端名称" autocomplete="off"></label>
          <label class="preview-field"><span>本机 Device ID</span><input class="mono" value="${ui.esc(deviceId || '')}" readonly></label>
          <div class="preview-field-row"><button type="button" class="btn btn-sm" data-peer-copy-local>复制本机 Device ID</button></div>
          <p class="preview-note">在两台设备上交换 Device ID，并由对端确认配对请求。</p>`
      });
    }

    function refreshPolicy(peer) {
      closeEditor(false);
      renderList();
      toggleEditor(peer, table.querySelector(`[data-peer-id="${peer.id}"] .dpeer-manage`));
    }

    function openBinding(peer) {
      const binding = peer.binding;
      const proposed = devices.filter(item => item.id !== localId).map(item => item.key);
      const dialog = ui.previewAction({
        title: '绑定 Tailnet 节点', size: 'm', actionLabel: '确认绑定',
        bodyHtml: `<p class="preview-note">核对 ${ui.esc(peer.name)} 与其 Tailnet 节点身份后确认。</p>
          <label><input type="checkbox" data-show-all-tailnet> 显示全部可见节点</label>
          <label class="preview-field"><span>对应节点</span><select required name="node"></select></label>
          <p class="kpi-sub" data-binding-feedback role="status"></p>`
      }, form => {
        if (tailnetAvailable && !tailnetAvailable()) {
          form.querySelector('[data-binding-feedback]').textContent = '本机 Tailnet 接入未启用，请先完成授权。';
          return false;
        }
        peer.binding = form.elements.node.value;
        peer.auto = peer.blocked = false;
        refreshPolicy(peer);
        ui.pushToast('已更新节点绑定样例');
      });
      const checkbox = dialog.querySelector('[data-show-all-tailnet]');
      const select = dialog.querySelector('select');
      function updateNodes() {
        select.replaceChildren(new Option('选择对应节点', ''), ...(checkbox.checked ? proposed : binding && !binding.includes('失效') ? [binding] : []).map(name => new Option(name)));
        if (!checkbox.checked && binding && !binding.includes('失效')) select.value = binding;
      }
      checkbox.addEventListener('change', updateNodes);
      updateNodes();
    }

    const compression = { metadata: '仅元数据', always: '全部', never: '不压缩' };
    function openCompression(peer) {
      const dialog = ui.previewAction({
        title: '设备传输压缩', actionLabel: '确认',
        bodyHtml: `<p>${ui.esc(peer.name)}</p>
          <label class="preview-field"><span>传输压缩</span><select name="compression">
            ${Object.entries(compression).map(([key, value]) => `<option value="${key}"${peer.compression === key ? ' selected' : ''}>${value}</option>`).join('')}
          </select></label>
          <p class="preview-note">压缩文本可能节省带宽。图片和压缩包通常收益有限，可能增加 CPU 开销并触发重连。</p>
          ${localId === 'hub' ? '<label class="preview-field"><span>管理员密码（示例）</span><input readonly placeholder="••••••••"></label>' : ''}`
      }, form => {
        peer.compression = form.elements.compression.value;
        refreshPolicy(peer);
        ui.pushToast('已更新设备压缩设置 · 样例');
      });
      const select = dialog.querySelector('select');
      const confirm = dialog.querySelector('.btn-primary');
      confirm.disabled = true;
      select.addEventListener('change', () => { confirm.disabled = peer.compression === select.value; });
    }

    function openDetails(peer) {
      const spaces = sharedSpaces?.(peer.key) || [];
      const dialog = ui.previewDialog({
        title: peer.name, size: 'm',
        bodyHtml: `<dl class="records-facts">
          <div><dt>设备 ID</dt><dd class="mono">${ui.esc(peer.deviceId || '暂无记录')}</dd></div>
          <div><dt>对端上报名称</dt><dd>${ui.esc(peer.reportedName)}</dd></div>
          <div><dt>本机备注</dt><dd>${ui.esc(peer.alias || '未设置')}</dd></div>
          <div><dt>同步引擎版本</dt><dd>${ui.esc(peer.version ? 'Syncthing ' + peer.version : '暂无记录')}</dd></div>
          <div><dt>资料更新时间</dt><dd>${ui.esc(peer.versionAt || peer.lastConnected || '暂无记录')}</dd></div>
          <div><dt>最近连接</dt><dd>${ui.esc(peer.lastConnected || '暂无记录')}</dd></div>
          ${peer.type === 'desktop' && peer.status === '在线' ? '<div><dt>局域网发现</dt><dd>今天 14:24:36</dd></div>' : ''}
          ${peer.lastConnected ? `<div><dt>引擎最近见到</dt><dd>${ui.esc(peer.status === '在线' ? '刚刚' : peer.lastConnected)}</dd></div>` : ''}
          <div><dt>关联空间</dt><dd>${spaces.map(space =>
            `<button type="button" class="btn btn-sm" data-shared-space="${ui.esc(space.id)}">${ui.esc(space.name)}</button>`).join(' ') || '暂无关联空间'}</dd></div>
        </dl>`
      });
      dialog.addEventListener('click', event => {
        const button = event.target.closest('[data-shared-space]');
        if (!button) return;
        dialog.close();
        openSharedSpace?.(button.dataset.sharedSpace);
      });
    }

    function renamePeer(peer) {
      ui.previewAction({
        title: '修改本机备注', size: 's', actionLabel: '保存',
        bodyHtml: `<p>对端上报名称 · ${ui.esc(peer.reportedName)}</p><label class="preview-field"><span>本机备注</span><input name="alias" maxlength="80" value="${ui.esc(peer.alias)}"></label>
          <p class="preview-note">备注只在本机显示。清空后使用对端最近上报的名称。</p>`
      }, form => {
        peer.alias = form.elements.alias.value.trim();
        renderList();
        onNameChange?.();
      });
    }

    function openAction(action) {
      const peer = openPeer?.name;
      const pause = openPeer?.paused ? '恢复同步' : '暂停同步';
      const previews = {
        accept: ['接受配对', `核对 ${incoming.name} 的完整 Device ID。配对后可从同步空间邀请该设备。`],
        reject: ['拒绝配对', `拒绝 ${incoming.name} 的配对请求。`],
        pause: [pause, `${pause}会作用于本机与 ${peer} 之间共享的空间。`],
        remove: ['移除设备', `移除 ${peer} 后将停止与其共享。两台设备已有的文件都会保留。`],
        retry: ['重试连接', `核对 ${peer} 是否在线，并通过所选通道重新连接。`],
        freeze: [openPeer?.frozen ? '解冻同步' : '冻结同步', `对本机与 ${peer} 之间的同步执行安全口令验证。`]
      };
      const [title, text] = previews[action];
      const selected = openPeer;
      ui.previewAction({
        title,
        size: action === 'accept' ? 'm' : 's',
        actionLabel: title,
        bodyHtml: `<p class="preview-note">${ui.esc(text)}</p>${action === 'accept' ? `<code class="mono">${incoming.deviceId}</code>
          <p>对端上报名称 · ${incoming.name}</p><label class="preview-field"><span>本机备注（可选）</span><input name="alias" maxlength="80" placeholder="仅本机可见，留空使用对端名称"></label>` : ''}
          ${action === 'freeze' ? '<label class="preview-field"><span>安全口令（样例任意四位）</span><input type="password" required pattern="[0-9]{4}" inputmode="numeric" autocomplete="off"></label>' : ''}`
      }, form => {
        if (action === 'accept' || action === 'reject') {
          if (pairingUntil <= Date.now() || incomingHandled) return false;
          incomingHandled = true;
          if (action === 'accept') {
            devices.push(makeDevice({ ...incoming, status: '待机' }, form.elements.alias.value.trim()));
            onPair?.(incoming.name);
          }
          renderList();
          onPairingChange?.();
        } else if (action === 'pause' || action === 'freeze' || action === 'remove') {
          if (action === 'pause') selected.paused = !selected.paused;
          if (action === 'freeze') selected.frozen = !selected.frozen;
          if (action === 'remove') devices.splice(devices.indexOf(selected), 1);
          closeEditor(false);
          renderList();
        }
        ui.pushToast(`${title} · 样例`);
      });
    }

    card.addEventListener('click', event => {
      const button = event.target.closest('[data-peer-action]');
      if (!button) return;
      const action = button.dataset.peerAction;
      if (action === 'expand' || action === 'details' || action === 'rename') {
        const peer = devices.find(peer => peer.id === button.closest('tr')?.dataset.peerId);
        if (!peer) return;
        if (action === 'expand') toggleEditor(peer, button);
        else if (action === 'details') openDetails(peer);
        else renamePeer(peer);
      }
      else if (action === 'close-editor') closeEditor();
      else if (action === 'pair-window') changePairingWindow(!pairingUntil);
      else if (action === 'compression') openCompression(openPeer);
      else if (action === 'bind') openBinding(openPeer);
      else if (action === 'unbind') {
        Object.assign(openPeer, { binding: '', auto: false, blocked: true, route: 'native' });
        refreshPolicy(openPeer);
      }
      else openAction(action);
    });
    editor.addEventListener('change', event => {
      if (event.target.dataset.peerField !== 'route' || !openPeer) return;
      const value = event.target.value;
      const binding = openPeer.binding;
      if (value === 'tailnet' && (!binding || binding.includes('失效') || (tailnetAvailable && !tailnetAvailable()))) {
        event.target.value = openPeer.route ?? 'native';
        ui.pushToast('请先核对 Tailnet 授权并确认节点绑定');
        return;
      }
      openPeer.route = value;
      ui.pushToast('已更新所选通道 · 实际路径按观测显示');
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
      if (event.target.closest('.device-scope-switch')) return;
      if (table.contains(event.target) && event.target.closest('[data-peer-action="expand"]')) return;
      closeEditor(false);
    });

    renderList();
    return {
      setDefaultRoute, closeEditor, addDevice,
      displayName: key => findPeer(key)?.name || key,
      searchDevices: () => devices.map(peer => ({ key: peer.key, name: peer.name, reported: peer.reportedName, local: peer.id === localId, deviceId: peer.deviceId })),
      showDetails(name) {
        const device = findPeer(name);
        if (device && device.id !== localId) openDetails(device);
        else ui.pushToast('未找到对应的设备样例');
      },
      openPeer(name) {
        const device = findPeer(name);
        if (device && device.id !== localId && device !== openPeer) table.querySelector(`[data-peer-id="${device.id}"] .dpeer-manage`)?.click();
      },
      getPairingNotice() {
        return canPair() && pairingUntil && !incomingHandled ? { name: incoming.name, time: incoming.time } : null;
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
        pairingWindows.set(localId, { until: pairingUntil, handled: incomingHandled });
        localId = id;
        devices = nodes.get(localId);
        defaultRoute = label;
        const previous = pairingWindows.get(localId);
        changePairingWindow(previous?.until > Date.now(), '', previous);
      }
    };
  }

  global.renderDevicePeers = renderDevicePeers;
})(window);
