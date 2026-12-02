/* 只读网络拓扑。连线、方向、路径和速率均来自本次观测。 */
(function (global) {
  const ui = global.SyncCatUI;
  const ns = 'http://www.w3.org/2000/svg';
  const pathNames = { physical: '局域网直连', 'ts-direct': 'TS Direct', derp: 'DERP 中继', 'st-relay': 'ST Relay', offline: '未连接' };
  const layouts = {
    wide: {
      width: 752, height: 324,
      nodes: { 'office-a': [88, 160], hub: [379, 66], 'office-b': [379, 255], nas: [664, 66], mac: [664, 255] },
      // 每条已知连接的曲线控制点和标签中心，使用无方向的设备组合索引。
      links: {
        'hub/office-a': [[207, 68], [207, 57]], 'office-a/office-b': [[207, 252], [207, 267]],
        'hub/nas': [[521, 66], [521, 45]], 'hub/mac': [[576, 153], [555, 204]],
        'hub/office-b': [[379, 160], [439, 157]], 'nas/office-a': [[325, -27], [476, 17]],
        'mac/office-a': [[307, 328], [476, 301]], 'nas/office-b': [[554, 192], [583, 125]],
        'mac/office-b': [[521, 255], [521, 279]], 'mac/nas': [[664, 160], [696, 157]]
      }
    },
    narrow: {
      width: 434, height: 408,
      nodes: { 'office-a': [81, 62], hub: [353, 62], 'office-b': [81, 223], nas: [353, 223], mac: [219, 361] },
      links: {
        'hub/office-a': [[217, 62], [217, 94]], 'office-a/office-b': [[-3, 143], [91, 143]],
        'hub/nas': [[436, 144], [342, 143]], 'hub/mac': [[210, 215], [248, 270]],
        'hub/office-b': [[194, 149], [196, 109]], 'nas/office-a': [[244, 135], [269, 168]],
        'mac/office-a': [[124, 232], [148, 281]], 'nas/office-b': [[217, 223], [217, 203]],
        'mac/office-b': [[126, 336], [109, 309]], 'mac/nas': [[309, 337], [323, 306]]
      }
    }
  };
  const glyphs = {
    desktop: '<rect x="2" y="3" width="16" height="11" rx="2"/><path d="M7 17h6m-3-3v3"/>',
    hub: '<rect x="2.5" y="2.5" width="15" height="6" rx="1.5"/><rect x="2.5" y="11.5" width="15" height="6" rx="1.5"/><path d="M5.5 5.5h.5m-.5 9h.5m4-9h4m-4 9h4"/>',
    nas: '<rect x="3" y="3" width="14" height="14" rx="2"/><path d="M7 6v6m3-6v6m3-6v6M7 14.5h1"/>'
  };
  let instance = 0;

  // 只移动设备与标注的锚点，避免宽屏放大卡片、窄窗压小读数。
  function layoutFor(width) {
    const narrow = width < 580;
    const base = narrow ? layouts.narrow : layouts.wide;
    const height = narrow ? 300 : Math.round(Math.min(254, Math.max(228, width * .13 + 140)));
    const inset = 76;
    const oldInset = base.nodes['office-a'][0];
    const xScale = (width - 2 * inset) / (base.width - 2 * oldInset);
    const point = ([x, y]) => [inset + (x - oldInset) * xScale, y * height / base.height];
    const nodes = Object.fromEntries(Object.entries(base.nodes).map(([id, p]) => [id, point(p)]));
    const links = Object.fromEntries(Object.entries(base.links).map(([id, pair]) => [id, pair.map(point)]));
    return { width, height, nodes, links, card: [132, 46] };
  }

  function boundary(center, towards, size) {
    const dx = towards[0] - center[0], dy = towards[1] - center[1];
    const factor = Math.min((size[0] / 2 + 4) / Math.abs(dx), (size[1] / 2 + 4) / Math.abs(dy));
    return [center[0] + dx * factor, center[1] + dy * factor];
  }

  function nodeBody(node, layout, local) {
    const [w, h] = layout.card;
    const x = -w / 2, y = -h / 2;
    const glyph = glyphs[node.id] || glyphs.desktop;
    const role = node.role.replace('Docker 服务节点', 'Docker 节点').replace('原生 Syncthing', '原生 ST');
    return `<title>${ui.esc([node.name, node.role, node.status, node.ip].filter(Boolean).join(' · '))}</title>
      <rect class="ntop-node-box" x="${x}" y="${y}" width="${w}" height="${h}" rx="7"/>
      <g transform="translate(${x + 8} ${y + 7}) scale(.8)" class="ntop-device-icon" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round" stroke-linecap="round">${glyph}</g>
      <text class="ntop-node-name" x="${x + 29}" y="${y + 20}">${ui.esc(node.name)}</text>
      <circle class="ntop-dot" cx="${x + 15}" cy="${y + 32}" r="2.5"/>
      <text class="ntop-node-meta" x="${x + 24}" y="${y + 36}">${ui.esc(node.status)} · ${ui.esc(role)}</text>
      ${local ? `<g class="ntop-local-tag" transform="translate(${x + 9} ${y - 6})"><rect width="28" height="12" rx="3"/><text x="14" y="9" text-anchor="middle">本机</text></g>` : ''}`;
  }

  function linkShape(link, layout, selected, prefix, names) {
    const a = layout.nodes[link.from], b = layout.nodes[link.to];
    if (!a || !b || link.from === link.to) return null;
    const pair = [link.from, link.to].sort().join('/');
    const [[cx, cy], [lx, ly]] = layout.links[pair];
    const start = boundary(a, [cx, cy], layout.card);
    const end = boundary(b, [cx, cy], layout.card);
    const type = link.connected && pathNames[link.path] ? link.path : 'offline';
    const label = type === 'offline' ? pathNames.offline : link.pathLabel || pathNames[type];
    const active = type !== 'offline';
    const rate = link.forward + link.reverse;
    const suffix = active ? [link.latency == null ? '' : link.latency + ' ms', rate > 0 ? Number(rate.toFixed(1)) + ' MB/s' : '待机'].filter(Boolean).join(' · ') : '';
    const described = names.get(link.from) + ' 与 ' + names.get(link.to) + '，' + label +
      (active ? '，正向 ' + link.forward + ' MB/s，反向 ' + link.reverse + ' MB/s' + (link.latency == null ? '' : '，时延 ' + link.latency + ' 毫秒') : '');
    const dim = selected && selected !== link.from && selected !== link.to ? ' ntop-muted' : '';
    const style = 'ntop-path-' + type + dim;
    const marker = 'url(#' + prefix + type + ')';
    return {
      line: `<g class="${style}" role="img" aria-label="${ui.esc(described)}"><title>${ui.esc(described)}</title>
        <path class="ntop-wire" d="M${start} Q${cx},${cy} ${end}" ${active && link.reverse > 0 ? `marker-start="${marker}"` : ''} ${active && link.forward > 0 ? `marker-end="${marker}"` : ''}/></g>`,
      label: `<g class="ntop-link-label ${style}" aria-hidden="true" transform="translate(${lx} ${ly})">
        <text class="ntop-path-name" text-anchor="middle">${ui.esc(label)}</text>
        ${suffix ? `<text class="ntop-path-reading" y="13" text-anchor="middle">${ui.esc(suffix)}</text>` : ''}</g>`
    };
  }

  function createNetworkTopology(host, onSelect) {
    const prefix = 'ntop-' + (++instance) + '-';
    const defs = Object.keys(pathNames).filter(type => type !== 'offline').map(type =>
      `<marker id="${prefix}${type}" class="ntop-path-${type}" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" markerUnits="userSpaceOnUse" orient="auto-start-reverse"><path d="M0 0 8 4 0 8 2 4Z" fill="var(--ntop-line)"/></marker>`).join('');
    const legend = Object.entries(pathNames).map(([type, name]) =>
      `<span class="ntop-legend-item ntop-path-${type}"><i aria-hidden="true"></i>${name}</span>`).join('');
    host.innerHTML = ui.panelCard({
      title: '设备拓扑', tip: '选择设备以查看关联链路。箭头指示当前传输方向，速率为该链路双向合计。',
      cls: 'ntop-card', rightHtml: '<span class="ntop-count"></span>',
      bodyHtml: `<div class="ntop-scroll"><svg class="ntop-canvas" role="group" aria-label="设备与当前连接">
        <defs>${defs}</defs><g class="ntop-lines"></g><g class="ntop-labels"></g><g class="ntop-nodes"></g>
        </svg></div><div class="ntop-legend" aria-label="连接类型">${legend}</div>`
    });
    const surface = host.querySelector('.ntop-scroll');
    const svg = host.querySelector('.ntop-canvas');
    const layer = svg.querySelector('.ntop-nodes');
    const nodeElements = new Map();
    let snapshot = null;
    let selected = null;
    let layout = layoutFor(640);

    function update(nextSnapshot, selectedId) {
      snapshot = nextSnapshot;
      selected = selectedId;
      const width = svg.clientWidth;
      if (width && width !== layout.width) layout = layoutFor(width);
      svg.setAttribute('viewBox', `0 0 ${layout.width} ${layout.height}`);
      const names = new Map(snapshot.nodes.map(node => [node.id, node.name]));
      const edges = snapshot.links.map(link => linkShape(link, layout, selected, prefix, names)).filter(Boolean);
      svg.querySelector('.ntop-lines').innerHTML = edges.map(edge => edge.line).join('');
      svg.querySelector('.ntop-labels').innerHTML = edges.map(edge => edge.label).join('');
      for (const [id, el] of nodeElements) {
        if (!names.has(id)) { el.remove(); nodeElements.delete(id); }
      }
      for (const node of snapshot.nodes) {
        if (!layout.nodes[node.id]) continue;
        let el = nodeElements.get(node.id);
        if (!el) {
          el = document.createElementNS(ns, 'g');
          el.dataset.node = node.id;
          el.setAttribute('role', 'button');
          el.setAttribute('tabindex', '0');
          layer.appendChild(el);
          nodeElements.set(node.id, el);
        }
        const local = node.id === snapshot.localId;
        const status = node.status === '离线' ? 'offline' : node.status === '待机' ? 'idle' : 'online';
        const body = nodeBody(node, layout, local);
        if (body !== el._ntopBody) { el.innerHTML = body; el._ntopBody = body; }
        el.setAttribute('class', `ntop-node ntop-${status}${local ? ' ntop-local' : ''}${node.id === 'hub' ? ' ntop-hub' : ''}`);
        el.setAttribute('transform', 'translate(' + layout.nodes[node.id].join(' ') + ')');
        el.setAttribute('aria-label', node.name + (local ? '，本机' : '') + '，' + node.status + '，' + node.role);
        el.setAttribute('aria-pressed', String(node.id === selected));
      }
      const online = snapshot.nodes.filter(node => node.status !== '离线').length;
      host.querySelector('.ntop-count').textContent = online + ' / ' + snapshot.nodes.length + ' 在线';
    }
    function select(target) {
      const id = target.dataset.node;
      const next = selected === id ? null : id;
      onSelect(next);
    }
    layer.addEventListener('click', event => {
      const node = event.target.closest('[data-node]');
      if (node) select(node);
    });
    layer.addEventListener('keydown', event => {
      if (event.key !== 'Enter' && event.key !== ' ') return;
      const node = event.target.closest('[data-node]');
      if (node) { event.preventDefault(); select(node); }
    });
    const observer = new ResizeObserver(() => {
      if (snapshot && svg.clientWidth && svg.clientWidth !== layout.width) update(snapshot, selected);
    });
    observer.observe(surface);
    return { update };
  }

  global.createNetworkTopology = createNetworkTopology;
})(window);
