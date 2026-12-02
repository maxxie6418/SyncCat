/* 网络页按同一次采样联动拓扑、速率和记录。 */
(function (global) {
  const ui = global.SyncCatUI;
  const tabs = { events: '最近传输', nodes: '节点状态', links: '链路明细' };
  const columns = {
    events: ['时间', '传输内容', '同步空间', '来源 → 目标', '传输路径', '大小', '状态'],
    nodes: ['节点 / 角色', '状态', 'Tailnet IP', '发送 / 接收', '在线时长', '最近在线'],
    links: ['端点 A ⇄ 端点 B', '观测路径', '往返延迟', 'A → B', 'B → A', '链路状态']
  };
  const formatRate = value => (value ? value.toFixed(1) : '0') + ' MB/s';
  const involves = (entry, id) => !id || entry.from === id || entry.to === id;

  function bindTabKeys(list) {
    list.addEventListener('keydown', event => {
      const tabs = Array.from(list.children);
      const index = tabs.indexOf(event.target);
      if (index === -1) return;
      const count = tabs.length;
      const next = { ArrowLeft: (index - 1 + count) % count, ArrowRight: (index + 1) % count, Home: 0, End: count - 1 }[event.key];
      if (next === undefined) return;
      event.preventDefault();
      tabs[next].focus();
      tabs[next].click();
    });
  }

  function pathLabel(entry) {
    return `<span class="net-path" data-path="${ui.esc(entry.path)}">${ui.esc(entry.pathLabel)}</span>`;
  }

  function nodeBadge(node) {
    const tone = { '在线': 'green', '待机': 'amber', '离线': 'gray' };
    return ui.statusBadge(node.status, tone[node.status]);
  }

  function endpoints(entry, names, arrow) {
    return `<span class="net-endpoints"><span>${ui.esc(names[entry.from])}</span><span class="net-arrow">${arrow}</span><span>${ui.esc(names[entry.to])}</span></span>`;
  }

  function transferRow(event, names) {
    const complete = event.status === '已完成';
    const tone = complete ? 'green' : event.status === '进行中' ? 'blue' : 'amber';
    const status = event.progress == null ? event.status : `${event.status} ${event.progress}%`;
    return `<tr><td class="mono">${ui.esc(event.time)}</td>
      <td class="net-file-cell"><span class="net-file-name" title="${ui.esc(event.file)}">${ui.esc(event.file)}</span><small class="net-space-inline">${ui.esc(event.space)}</small></td>
      <td class="net-space-col">${ui.esc(event.space)}</td>
      <td>${endpoints(event, names, '→')}</td><td>${pathLabel(event)}</td>
      <td class="mono">${ui.esc(event.size)}</td><td>${ui.statusBadge(status, tone)}</td></tr>`;
  }

  function nodeRow(node, snapshot) {
    let send = 0, receive = 0;
    for (const link of snapshot.links.filter(item => item.connected && involves(item, node.id))) {
      send += node.id === link.from ? link.forward : link.reverse;
      receive += node.id === link.from ? link.reverse : link.forward;
    }
    return `<tr><td><button type="button" class="net-node-link" data-net-node="${node.id}">${ui.esc(node.name)}</button><small>${ui.esc(node.role)}${node.id === snapshot.localId ? ' · 本机' : ''}</small></td>
      <td>${nodeBadge(node)}</td><td class="mono">${ui.esc(node.ip)}</td>
      <td class="mono">${node.status === '离线' ? '—' : '↑ ' + formatRate(send) + '<small>↓ ' + formatRate(receive) + '</small>'}</td>
      <td class="mono">${ui.esc(node.uptime)}</td><td>${ui.esc(node.lastSeen)}</td></tr>`;
  }

  function linkRow(link, names) {
    const status = link.connected ? (link.forward + link.reverse > 0 ? '传输中' : '空闲') : (link.path === 'offline' ? '未连接' : '等待重连');
    const tone = { '传输中': 'blue', '空闲': 'green', '未连接': 'gray', '等待重连': 'amber' };
    return `<tr><td>${endpoints(link, names, '⇄')}</td><td>${link.path === 'offline' ? '—' : pathLabel(link)}</td>
      <td class="mono">${link.latency == null ? '—' : link.latency + ' ms'}</td>
      <td class="mono">${link.connected ? formatRate(link.forward) : '—'}</td><td class="mono">${link.connected ? formatRate(link.reverse) : '—'}</td>
      <td>${ui.statusBadge(status, tone[status])}</td></tr>`;
  }

  function createNetworkPage(containerId, getSnapshot) {
    const host = document.getElementById(containerId);
    let selectedId = null;
    let activeTab = 'events';
    let snapshot;
    let previousTable = '';
    host.innerHTML = ui.pageHeader({
      title: '网络状态',
      tip: '这里展示本机和服务节点汇总的观测样例。箭头指向接收端，速率为被动采样。',
      rightHtml: '<div class="segmented net-scopes" role="tablist" aria-label="网络观测范围"></div>'
    }) + `<div class="net-scope-panel" id="net-scope-panel" role="tabpanel">
      <div class="grid-3-2 net-workspace"><div class="net-map"></div><div class="net-metrics"></div></div>
      <section class="card net-records" aria-label="网络观测记录">
        <div class="net-record-head"><div class="net-tabs" role="tablist" aria-label="观测记录类型">
          ${Object.entries(tabs).map(([key, title], i) => `<button type="button" id="net-tab-${key}" role="tab" aria-controls="net-record-table" data-net-tab="${key}" tabindex="${i ? -1 : 0}" aria-selected="${i === 0}">${title}</button>`).join('')}
        </div><div class="net-record-tools"><span class="net-row-count"></span>
          <select class="select-sm" aria-label="传输状态筛选" data-net-status><option value="all">全部状态</option><option value="unfinished">未完成</option><option value="done">已完成</option></select>
        </div></div>
        <div id="net-record-table" class="tbl-scroll net-table-scroll" role="tabpanel" aria-labelledby="net-tab-events" tabindex="0"></div>
      </section></div>`;
    const map = host.querySelector('.net-map');
    const metrics = host.querySelector('.net-metrics');
    const scopes = host.querySelector('.net-scopes');
    const scopePanel = host.querySelector('.net-scope-panel');
    const filter = host.querySelector('[data-net-status]');
    const table = host.querySelector('.net-table-scroll');
    const tabButtons = Array.from(host.querySelectorAll('[data-net-tab]'));
    const topology = global.createNetworkTopology(map, selectNode);
    const facts = document.createElement('div');
    facts.className = 'net-node-facts';
    map.querySelector('.card').append(facts);

    function selectNode(id) {
      selectedId = id || null;
      for (const tab of scopes.children) {
        const selected = tab.dataset.netScope === (selectedId || '');
        tab.classList.toggle('active', selected);
        tab.tabIndex = selected ? 0 : -1;
        tab.setAttribute('aria-selected', String(selected));
        if (selected) scopePanel.setAttribute('aria-labelledby', tab.id);
      }
      table.scrollLeft = 0;
      render();
    }

    function mountScopeTabs() {
      const items = [{ id: '', name: '全网' }, ...snapshot.nodes];
      for (const item of items) {
        const tab = document.createElement('button');
        tab.type = 'button';
        tab.id = 'net-scope-' + (item.id || 'all');
        tab.dataset.netScope = item.id;
        tab.setAttribute('role', 'tab');
        tab.setAttribute('aria-controls', scopePanel.id);
        tab.textContent = item.name;
        tab.addEventListener('click', () => selectNode(item.id));
        scopes.append(tab);
      }
      selectNode(null);
    }

    function displayTable() {
      const names = Object.fromEntries(snapshot.nodes.map(n => [n.id, n.name]));
      let rows;
      if (activeTab === 'events') {
        rows = snapshot.events.filter(e => involves(e, selectedId) &&
          (filter.value === 'all' || (e.status === '已完成') === (filter.value === 'done')))
          .map(e => transferRow(e, names));
      } else if (activeTab === 'nodes') {
        rows = snapshot.nodes.filter(n => !selectedId || n.id === selectedId).map(n => nodeRow(n, snapshot));
      } else {
        rows = snapshot.links.filter(link => involves(link, selectedId)).map(link => linkRow(link, names));
      }
      const message = activeTab === 'events' ? '当前范围内没有符合条件的传输记录' : '当前范围内暂无观测记录';
      const headers = columns[activeTab];
      const html = `<table aria-label="${tabs[activeTab]}"><thead><tr>${headers.map(col => `<th scope="col"${col === '同步空间' ? ' class="net-space-col"' : ''}>${col}</th>`).join('')}</tr></thead>
        <tbody>${rows.join('') || `<tr><td class="net-empty" colspan="${headers.length}">${message}</td></tr>`}</tbody></table>`;
      host.querySelector('.net-row-count').textContent = `${rows.length} ${activeTab === 'nodes' ? '台' : '条'}`;
      if (html === previousTable) return;
      const focusedNode = table.contains(document.activeElement) && document.activeElement.dataset.netNode;
      table.innerHTML = html;
      previousTable = html;
      if (focusedNode) table.querySelector(`[data-net-node="${focusedNode}"]`)?.focus({ preventScroll: true });
    }

    function render() {
      topology.update(snapshot, selectedId);
      global.renderNetworkMetrics(metrics, snapshot, selectedId);
      const node = snapshot.nodes.find(n => n.id === selectedId);
      facts.hidden = !node;
      if (node) {
        facts.innerHTML = `<strong>${ui.esc(node.name)}</strong><span>${ui.esc(node.role)}</span>
          <span>Tailnet IP <b class="mono">${ui.esc(node.ip)}</b></span>
          <span>${node.status === '离线' ? '最近在线 ' + ui.esc(node.lastSeen) : '在线时长 ' + ui.esc(node.uptime)}</span>`;
      }
      displayTable();
    }

    function setTab(key) {
      activeTab = key;
      for (const button of tabButtons) {
        const selected = button.dataset.netTab === key;
        button.setAttribute('aria-selected', String(selected));
        button.tabIndex = selected ? 0 : -1;
      }
      table.setAttribute('aria-labelledby', 'net-tab-' + key);
      filter.hidden = key !== 'events';
      table.scrollLeft = 0;
      displayTable();
    }

    filter.addEventListener('change', displayTable);
    table.addEventListener('click', e => {
      const button = e.target.closest('[data-net-node]');
      if (button) { selectNode(button.dataset.netNode); setTab('links'); tabButtons[2].focus({ preventScroll: true }); }
    });
    bindTabKeys(scopes);
    bindTabKeys(host.querySelector('.net-tabs'));
    tabButtons.forEach(button => {
      button.addEventListener('click', () => setTab(button.dataset.netTab));
    });
    return {
      refresh() {
        snapshot = getSnapshot();
        if (scopes.childElementCount) render();
        else mountScopeTabs();
      }
    };
  }
  global.createNetworkPage = createNetworkPage;
})(window);
