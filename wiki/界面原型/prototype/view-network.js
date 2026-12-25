/* 网络页按同一次采样联动拓扑、速率和记录。 */
(function (global) {
  const ui = global.SyncCatUI;
  const tabs = { events: '最近传输', history: '观测历史', nodes: '节点状态', links: '链路明细', compare: '通道对比' };
  const columns = {
    events: ['时间', '文件', '同步空间', '方向', '大小', '进度', '状态'],
    nodes: ['节点', '同步状态', '实际路径', '所选通道', '活跃路径', '收发速率', 'Tailnet 状态', '路径采样', '流量采样', '角色', 'Tailnet IP', '本机运行时长／对端最近连接'],
    links: ['对端设备', '所选通道', '实际链路', '流量状态', '接收', '发送', '本机出口', '连接时长', 'RTT', '路径采样', '流量采样'],
    compare: ['同步通道', '常用路径', '平均发送', '平均接收', '峰值吞吐', '直连占比', '传输样本']
  };
  const comparison = [
    { channel: '原生通道', path: 'physical', pathLabel: '原生 QUIC', send: '24.8 MB/s', receive: '21.6 MB/s', peak: '35.4 MB/s', direct: '92%', count: '26 次' },
    { channel: 'Tailnet 通道', path: 'ts-direct', pathLabel: 'TS Direct', send: '18.1 MB/s', receive: '16.5 MB/s', peak: '27.3 MB/s', direct: '75%', count: '16 次' }
  ];
  const formatRate = value => (value ? value.toFixed(1) : '0') + ' MB/s';
  const involves = (entry, id) => !id || entry.from === id || entry.to === id;
  const transferState = event => event.status === '已完成' ? 'complete' : event.status === '进行中' ? 'syncing' : 'waiting';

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

  function pathLabel(entry, label = entry.pathLabel) {
    const relay = entry.path === 'st-relay' ? `<small class="mono">${ui.esc(entry.address || 'relay.example.org:22067')}</small>` : '';
    return `<span class="net-path" data-path="${ui.esc(entry.path)}">${ui.esc(label)}</span>${relay}`;
  }

  function nodeBadge(node) {
    const tone = { '在线': 'green', '待机': 'amber', '离线': 'gray' };
    return ui.statusBadge(node.status, tone[node.status]);
  }

  function endpoints(entry, names, arrow) {
    return `<span class="net-endpoints"><span>${ui.esc(names[entry.from])}</span><span class="net-arrow">${arrow}</span><span>${ui.esc(names[entry.to])}</span></span>`;
  }

  function transferRow(event, localId) {
    const complete = event.status === '已完成';
    const tone = complete ? 'green' : event.status === '进行中' ? 'blue' : 'amber';
    const relay = event.path === 'st-relay' ? '<small>' + pathLabel(event) + '</small>' : '';
    const direction = event.from === localId ? '发送' : event.to === localId ? '接收' : '未知';
    return `<tr><td class="mono">${ui.esc(event.time)}</td>
      <td class="net-file-cell"><span class="net-file-name" title="${ui.esc(event.file)}">${ui.esc(event.file)}</span><small class="net-space-inline">${ui.esc(event.space)}</small></td>
      <td class="net-space-col">${ui.esc(event.space)}</td>
      <td>${direction}${relay}</td><td class="mono">${ui.esc(event.size)}</td>
      <td class="mono">${event.progress == null ? '未知' : ui.esc(event.progress) + '%'}</td><td>${ui.statusBadge(event.status, tone)}</td></tr>`;
  }

  function nodeRow(node, snapshot) {
    let send = 0, receive = 0;
    for (const link of snapshot.links.filter(item => item.connected && involves(item, node.id))) {
      send += node.id === link.from ? link.forward : link.reverse;
      receive += node.id === link.from ? link.reverse : link.forward;
    }
    const direct = snapshot.links.find(link => involves(link, node.id) && involves(link, snapshot.localId) && node.id !== snapshot.localId);
    const path = direct?.connected ? pathLabel(direct) : '—';
    const sampled = direct?.latestLocalSample?.record.time || '—';
    return `<tr><td><button type="button" class="net-node-link" data-net-node="${node.id}">${ui.esc(node.name)}</button></td>
      <td>${nodeBadge(node)}</td><td>${path}</td><td>${ui.esc(direct?.requested || '—')}</td>
      <td>${direct?.connected && send + receive > 0 ? path : '—'}</td>
      <td class="mono">${node.status === '离线' ? '—' : '↑ ' + formatRate(send) + '<small>↓ ' + formatRate(receive) + '</small>'}</td>
      <td>${['ts-direct', 'derp'].includes(direct?.path) && direct.connected ? '已连接' : '未知'}</td>
      <td>${ui.esc(sampled)}</td><td>${ui.esc(sampled)}</td>
      <td>${ui.esc(node.role)}</td><td class="mono">${ui.esc(node.ip)}</td>
      <td class="mono">${ui.esc(node.id === snapshot.localId ? node.uptime : node.lastSeen)}</td></tr>`;
  }

  function linkRow(link, names, localId) {
    const status = link.connected ? (link.forward + link.reverse > 0 ? '传输中' : '空闲') : (link.path === 'offline' ? '未连接' : '等待重连');
    const tone = { '传输中': 'blue', '空闲': 'green', '未连接': 'gray', '等待重连': 'amber' };
    const sample = link.latestLocalSample;
    const exits = { direct: '本机直出（DIRECT）', proxied: '经代理节点转发', unknown: '未知' };
    let exit = '未知';
    if (sample) {
      const { record, key } = sample;
      const label = exits[record.exit] || '未知';
      exit = `<span class="net-exit" data-exit="${ui.esc(record.exit)}">${label}</span>
        <button type="button" class="net-sample-link" data-net-proxy="${ui.esc(key)}"
          aria-label="查看${ui.esc(record.peer)}的最近采样 ${ui.esc(record.time)}">最近采样 <span class="mono">${ui.esc(record.time)}</span> ›</button>`;
    }
    const local = involves(link, localId);
    const peer = local ? ui.esc(names[link.from === localId ? link.to : link.from]) : endpoints(link, names, '⇄');
    const rate = forward => link.connected && local ? formatRate(forward ? link.forward : link.reverse) : '—';
    const sampled = ui.esc(sample?.record.time || '—');
    return `<tr><td>${peer}</td><td>${ui.esc(link.requested || '—')}</td>
      <td>${link.connected ? pathLabel(link, sample?.record.channel) : '—'}</td>
      <td>${ui.statusBadge(status, tone[status])}${link.reason ? '<small>' + ui.esc(link.reason) + '</small>' : ''}</td>
      <td class="mono">${rate(link.to === localId)}</td><td class="mono">${rate(link.from === localId)}</td>
      <td>${exit}</td><td class="mono">${link.connected ? ui.esc(link.duration || '未知') : '—'}</td>
      <td class="mono">${link.latency == null ? '未知' : link.latency + ' ms'}</td>
      <td>${sampled}</td><td>${sampled}</td></tr>`;
  }

  function compareRow(entry) {
    return `<tr><th scope="row">${entry.channel}</th><td>${pathLabel(entry)}</td>
      ${[entry.send, entry.receive, entry.peak, entry.direct, entry.count].map(value => `<td class="mono">${value}</td>`).join('')}</tr>`;
  }

  function openMemoryTest() {
    ui.previewDialog({
      title: '内存测速', actionLabel: '开始测速',
      bodyHtml: `<div class="preview-field-row">
        <label class="preview-field"><span>目标设备</span><select><option>Office-PC-B</option></select></label>
        <label class="preview-field"><span>测速通道</span><select><option>原生通道</option><option>Tailnet 通道</option></select></label>
      </div>
      <p class="preview-note">两端通过内存传输探测数据，记录该通道的延迟和吞吐。</p>
      <div class="tbl-scroll"><table aria-label="测速结果">
        <thead><tr><th scope="col">实际路径</th><th scope="col">往返延迟</th><th scope="col">发送速率</th><th scope="col">接收速率</th></tr></thead>
        <tbody><tr><td>待测</td><td>—</td><td>—</td><td>—</td></tr></tbody>
      </table></div>`
    });
  }

  function createNetworkPage(containerId, getSnapshot, openProxyConnection) {
    const host = document.getElementById(containerId);
    let selectedId = null;
    let activeTab = 'events';
    let snapshot;
    let previousTable = '';
    host.innerHTML = ui.pageHeader({
      title: '网络状态',
      tip: '本机网络观测样例。文件状态与链路观测各自展示，缺证据的字段显示未知。',
      rightHtml: '<div class="segmented net-scopes" role="tablist" aria-label="网络观测范围"></div>'
    }) + `<div class="net-scope-panel" id="net-scope-panel" role="tabpanel">
      <div class="grid-3-2 net-workspace"><div class="net-map"></div><div class="net-metrics"></div></div>
      <section class="card net-records" aria-label="网络观测记录">
        <div class="net-record-head"><div class="net-tabs" role="tablist" aria-label="观测记录类型">
          ${Object.entries(tabs).map(([key, title], i) => `<button type="button" id="net-tab-${key}" role="tab" aria-controls="net-record-table" data-net-tab="${key}" tabindex="${i ? -1 : 0}" aria-selected="${i === 0}">${title}</button>`).join('')}
        </div><div class="net-record-tools"><span class="net-row-count"></span>
          <input type="search" aria-label="筛选最近传输文件" placeholder="文件名或路径" data-net-file>
          <input type="search" aria-label="筛选传输空间" placeholder="同步空间" data-net-space>
          <select class="select-sm" aria-label="传输状态筛选" data-net-status><option value="all">全部状态</option><option value="syncing">传输中</option><option value="waiting">等待中</option><option value="complete">本机完成</option></select>
        </div></div>
        <div id="net-record-table" class="tbl-scroll net-table-scroll" role="tabpanel" aria-labelledby="net-tab-events" tabindex="0"></div>
      </section>
      <section class="card" data-network-history-panel hidden><div class="card-header"><h2 class="card-title">常规观测历史</h2><span class="kpi-sub mono">7 天 / 32 MiB</span></div><div data-network-history></div></section>
      </div>`;
    const map = host.querySelector('.net-map');
    const metrics = host.querySelector('.net-metrics');
    const scopes = host.querySelector('.net-scopes');
    const scopePanel = host.querySelector('.net-scope-panel');
    const filter = host.querySelector('[data-net-status]');
    const fileFilter = host.querySelector('[data-net-file]');
    const spaceFilter = host.querySelector('[data-net-space]');
    const historyPanel = host.querySelector('[data-network-history-panel]');
    const table = host.querySelector('.net-table-scroll');
    const tabButtons = Array.from(host.querySelectorAll('[data-net-tab]'));
    const topology = global.createNetworkTopology(map, selectNode);
    const history = global.createObservationHistory(host.querySelector('[data-network-history]'));
    const facts = document.createElement('div');
    facts.className = 'net-node-facts';
    map.querySelector('.card').append(facts);

    function selectNode(id) {
      selectedId = id || null;
      history.setPeer(snapshot.nodes.find(node => node.id === selectedId)?.name);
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
      const items = [{ id: '', name: '本机链路' }, ...snapshot.nodes];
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
      historyPanel.hidden = activeTab !== 'history';
      table.hidden = activeTab === 'history';
      fileFilter.hidden = spaceFilter.hidden = filter.hidden = activeTab !== 'events';
      if (activeTab === 'history') {
        host.querySelector('.net-row-count').textContent = '';
        return;
      }
      const names = Object.fromEntries(snapshot.nodes.map(n => [n.id, n.name]));
      let rows;
      if (activeTab === 'events') {
        rows = snapshot.events.filter(e => involves(e, snapshot.localId) && involves(e, selectedId) &&
          (transferState(e) !== 'complete' || e.to === snapshot.localId) &&
          e.file.toLowerCase().includes(fileFilter.value.trim().toLowerCase()) &&
          e.space.toLowerCase().includes(spaceFilter.value.trim().toLowerCase()) &&
          (filter.value === 'all' || transferState(e) === filter.value))
          .map(e => transferRow(e, snapshot.localId));
      } else if (activeTab === 'nodes') {
        rows = snapshot.nodes.filter(n => !selectedId || n.id === selectedId).map(n => nodeRow(n, snapshot));
      } else if (activeTab === 'links') {
        rows = snapshot.links.filter(link => involves(link, selectedId)).map(link => linkRow(link, names, snapshot.localId));
      } else {
        const hasComparison = snapshot.localId === 'office-a' && (!selectedId || selectedId === 'office-a' || selectedId === 'office-b');
        rows = hasComparison ? comparison.map(compareRow) : [];
      }
      const message = { events: '当前范围内没有符合条件的传输记录', compare: '当前范围内暂无同一对设备的双通道样本。' }[activeTab] || '当前范围内暂无观测记录';
      const headers = columns[activeTab];
      const compareTools = activeTab === 'compare' && rows.length ? `<div class="net-compare-tools">
        <div><strong>Office-PC-A ⇄ Office-PC-B</strong><span>近 24 小时 · 传输样例</span></div>
        <button type="button" class="btn btn-sm" data-net-memory>内存测速</button>
      </div>` : '';
      const html = `${compareTools}<table aria-label="${tabs[activeTab]}"><thead><tr>${headers.map(col => `<th scope="col"${col === '同步空间' ? ' class="net-space-col"' : ''}>${col}</th>`).join('')}</tr></thead>
        <tbody>${rows.join('') || `<tr><td class="net-empty" colspan="${headers.length}">${message}</td></tr>`}</tbody></table>`;
      host.querySelector('.net-row-count').textContent = activeTab === 'compare' ? '' : `${rows.length} ${activeTab === 'nodes' ? '台' : '条'}`;
      if (html === previousTable) return;
      const focused = table.contains(document.activeElement) ? document.activeElement : null;
      const focusedNode = focused?.dataset.netNode;
      const focusedSample = focused?.dataset.netProxy;
      table.innerHTML = html;
      previousTable = html;
      if (focusedNode) table.querySelector(`[data-net-node="${focusedNode}"]`)?.focus({ preventScroll: true });
      if (focusedSample) table.querySelector(`[data-net-proxy="${focusedSample}"]`)?.focus({ preventScroll: true });
    }

    fileFilter.addEventListener('input', displayTable);
    spaceFilter.addEventListener('input', displayTable);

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
      if (e.target.closest('[data-net-memory]')) return openMemoryTest();
      const sample = e.target.closest('[data-net-proxy]');
      if (sample) return openProxyConnection(sample.dataset.netProxy);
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
