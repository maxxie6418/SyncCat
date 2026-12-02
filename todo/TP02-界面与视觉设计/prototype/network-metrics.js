/* 网络状态原型 · 全网吞吐、节点收发与当前连接路径。 */
(function (global) {
  const ui = global.SyncCatUI;
  const sampleCount = 13;
  const paths = [
    ['physical', '物理直连'], ['ts-direct', 'Tailscale Direct'],
    ['st-relay', 'Syncthing Relay'], ['derp', 'Tailscale DERP']
  ];

  function format(value) {
    return String(Number(value.toFixed(1)));
  }

  function visibleLinks(links, node) {
    const pairs = new Set();
    return links.filter(link => {
      if (node && link.from !== node.id && link.to !== node.id) return false;
      const pair = [link.from, link.to].sort().join('/');
      if (pairs.has(pair)) return false;
      pairs.add(pair);
      return true;
    });
  }

  function rateSeries(links, node) {
    const sent = Array(sampleCount).fill(0);
    const received = Array(sampleCount).fill(0);
    for (const link of links) {
      const fromHere = !node || node.id === link.from;
      const outgoing = fromHere ? 'forward' : 'reverse';
      const incoming = fromHere ? 'reverse' : 'forward';
      for (let i = 0; i < sampleCount - 1; i++) {
        sent[i] += link[outgoing + 'History'][i];
        received[i] += link[incoming + 'History'][i];
      }
      if (link.connected && node?.status !== '离线') {
        sent[sampleCount - 1] += link[outgoing];
        received[sampleCount - 1] += link[incoming];
      }
    }
    return node
      ? [{ key: 'send', label: '发送', values: sent }, { key: 'receive', label: '接收', values: received }]
      : [{ key: 'total', label: '全网吞吐', values: sent.map((value, i) => value + received[i]) }];
  }

  function trend(series) {
    const max = Math.max(1, Math.ceil(Math.max(...series.flatMap(s => s.values))));
    const curves = series.map(s => {
      const points = s.values.map((value, i) =>
        `${i * 100 / (sampleCount - 1)},${(100 - 100 * value / max).toFixed(2)}`);
      return `<polyline class="nmet-series-${s.key}" points="${points.join(' ')}"/>`;
    }).join('');
    const desc = series.map(s => `${s.label}，当前 ${format(s.values.at(-1))}，近 60 秒峰值 ${format(Math.max(...s.values))} MB/s`).join('。');
    return `<div class="nmet-trend" role="img" aria-label="${desc}">
      <div class="nmet-y-axis mono"><span>${max}</span><span>${format(max / 2)}</span><span>0</span></div>
      <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
        <path class="nmet-grid" d="M0 0h100M0 50h100M0 100h100"/>${curves}
      </svg>
      <div class="nmet-time-axis"><span>60 秒前</span><span>30 秒前</span><span>现在</span></div>
    </div>`;
  }

  function speedCard(links, node) {
    const series = rateSeries(links, node);
    const figures = series.map(s => `<div class="speed-item nmet-reading nmet-series-${s.key}">
      <span class="nmet-label"><i aria-hidden="true"></i>${s.label}</span>
      <strong class="mono">${format(s.values.at(-1))}<small>MB/s</small></strong></div>`).join('');
    let note = '';
    if (series.every(s => s.values.at(-1) === 0)) {
      const prefix = node?.status === '离线' ? '设备离线' : '当前无传输';
      const activity = series.some(s => s.values.some(v => v > 0));
      note = `<p class="nmet-note">${prefix} · ${activity ? '图中保留近 60 秒记录' : '近 60 秒无传输'}</p>`;
    }
    return ui.panelCard({
      title: '传输速率',
      tip: '每 5 秒采样。全网累计每条链路两个方向的流量，各计一次。选择节点后按该设备的发送与接收分别统计。',
      rightHtml: `<span class="nmet-scope">${ui.esc(node?.name || '全网')}</span>`,
      cls: 'nmet-card',
      bodyHtml: `<div class="speed-row nmet-readings">${figures}</div>${trend(series)}${note}`
    });
  }

  function distributionCard(links) {
    const active = links.filter(link => link.connected && link.path !== 'offline');
    const rows = paths.map(([key, label]) => {
      const count = active.filter(link => link.path === key).length;
      const pct = active.length ? count * 100 / active.length : 0;
      return `<li class="nmet-path nmet-path-${key}">
        <span>${label}</span><span class="nmet-track" aria-hidden="true"><i style="width:${pct}%"></i></span>
        <span class="nmet-count mono">${count} 条</span><b class="mono">${active.length ? format(pct) + '%' : '—'}</b></li>`;
    }).join('');
    return ui.panelCard({
      title: '路径分布', tip: '按当前已连接的链路数计算占比，包含已连接但当前无传输的链路。仅统计当前选中范围。',
      rightHtml: `<span class="nmet-scope">已连接 ${active.length} 条</span>`, cls: 'nmet-card',
      bodyHtml: `<ul class="nmet-paths">${rows}</ul>`
    });
  }

  global.renderNetworkMetrics = function renderNetworkMetrics(host, snapshot, selectedId) {
    const selected = snapshot.nodes.find(node => node.id === selectedId);
    const links = visibleLinks(snapshot.links, selected);
    host.classList.add('nmet-stack');
    host.innerHTML = speedCard(links, selected) + distributionCard(links);
  };
})(window);
