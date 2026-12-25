/* 双端常规观测和深度诊断的独立交互样例。 */
(function (global) {
  const ui = global.SyncCatUI;
  const peers = ['Office-PC-B', 'HomeLab-Hub', 'Old-NAS', 'Mac-mini'];
  const periods = [['1', '最近 1 小时'], ['24', '最近 24 小时'], ['168', '最近 7 天']];
  const versions = { synccat: global.syncCatPreviewVersion, syncthing: 'v2.1.7', tsnet: 'v1.104.7' };
  const base = Date.UTC(2026, 11, 4, 15, 32);
  const rows = [
    [2, 'Office-PC-B', '原生 QUIC', '已连接', '12.4 MB / 7.8 MB'],
    [4, 'HomeLab-Hub', 'Tailnet 直连', '已连接', '18.6 MB / 9.2 MB'],
    [7, 'Office-PC-B', 'Tailnet · 路径未知', '切换后重连', '未知'],
    [11, 'Old-NAS', 'ST Relay', '通道恢复', '3.2 MB / 1.8 MB'],
    [15, 'Mac-mini', '未知', '读取超时 · 观测缺口', '未知'],
    [68, 'Office-PC-B', '原生 TCP', '断开后恢复', '24.0 MB / 3.1 MB'],
    [102, 'HomeLab-Hub', 'Tailnet DERP', '中继转直连', '6.2 MB / 2.4 MB'],
    [1560, 'Office-PC-B', '原生 QUIC', '已连接', '84.0 MB / 12.0 MB']
  ];

  const timeOf = minutes => new Date(base - minutes * 60000).toISOString().slice(0, 16).replace('T', ' ');
  const selectOptions = options => options.map(([id, label]) => `<option value="${ui.esc(id)}">${ui.esc(label)}</option>`).join('');

  function createObservationHistory(host, { diagnostic = false } = {}) {
    host.innerHTML = `<div class="records-filters">
      <select class="select-sm" aria-label="观测对端" data-observation-peer>${selectOptions([['', '全部对端'], ...peers.map(peer => [peer, peer])])}</select>
      <select class="select-sm" aria-label="观测时段" data-observation-hours>${selectOptions(diagnostic ? [['0.25', '最近 15 分钟'], ...periods, ['336', '最近 14 天']] : periods)}</select>
      <span class="kpi-sub records-filter-count" data-observation-latest></span>
      ${diagnostic ? '<button type="button" class="btn btn-sm" data-diagnostics-export>导出脱敏 JSONL</button>' : ''}
    </div><div data-observation-results></div>`;
    const peer = host.querySelector('[data-observation-peer]');
    const hours = host.querySelector('[data-observation-hours]');
    hours.value = '1';
    const result = host.querySelector('[data-observation-results]');
    let extra = [];
    let visible = [];
    function render() {
      visible = [...extra, ...rows].filter(([minutes, name]) => minutes <= Number(hours.value) * 60 && (!peer.value || peer.value === name));
      host.querySelector('[data-observation-latest]').textContent = '最近观测 · ' + (visible.length ? timeOf(visible[0][0]) : '未知');
      result.innerHTML = visible.length ? `<div class="records-table-scroll"><table class="records-table" aria-label="${diagnostic ? '诊断时间线' : '历史观测'}">
        <thead><tr><th scope="col">时间</th><th scope="col">对端</th><th scope="col">实际路径</th><th scope="col">观测结果</th><th scope="col">${diagnostic ? '收发或进程资源' : '收发增量'}</th></tr></thead>
        <tbody>${visible.map(([minutes, name, route, event, detail]) => `<tr><td class="mono">${timeOf(minutes)}</td>
          <td>${ui.esc(name)}</td><td>${ui.esc(route)}</td><td>${ui.esc(event)}</td><td class="mono">${ui.esc(detail)}</td></tr>`).join('')}</tbody>
      </table></div>` : '<p class="records-empty">当前时段暂无记录</p>';
    }
    host.addEventListener('change', render);
    host.querySelector('[data-diagnostics-export]')?.addEventListener('click', () => {
      const routeTypes = { '原生 QUIC': 'native-quic', '原生 TCP': 'native-tcp', 'ST Relay': 'st-relay', 'Tailnet 直连': 'tailnet-direct', 'Tailnet DERP': 'tailnet-derp' };
      const exportRows = visible.map(([minutes, name, route, event]) => ({
        kind: 'example', time: timeOf(minutes), peer: 'peer-' + String(peers.indexOf(name) + 1).padStart(2, '0'),
        route: routeTypes[route] ?? 'unknown',
        status: event.includes('缺口') ? 'observation_gap' : event.includes('诊断') ? 'diagnostic_session' : 'connection_observed'
      }));
      exportRows.unshift({ kind: 'metadata', example: true, versions, hours: Number(hours.value) });
      ui.previewAction({ title: '导出脱敏诊断记录', size: 's', actionLabel: '导出 JSONL',
        bodyHtml: '<p>将下载当前筛选范围内的模拟数据，包含组件版本、活动时间、设备代号和路径类型。实际导出会在摘要中标注存储缺口。</p>' }, () => {
        ui.downloadPreview('synccat-diagnostics.jsonl', exportRows.map(row => JSON.stringify(row)).join('\n') + '\n', 'application/x-ndjson');
      });
    });
    render();
    return {
      setPeer(name) { peer.value = peers.includes(name) ? name : ''; render(); },
      setSession(name, running) {
        extra = [[0, name, '原生 QUIC', running ? '深度诊断采样中' : '深度诊断已结束', 'CPU 4.1% · 内存 68 MB · I/O 1.2 MB/s']];
        this.setPeer(name);
      }
    };
  }

  function renderDeveloperPage(id) {
    const host = document.getElementById(id);
    host.innerHTML = ui.pageHeader({ title: '网络诊断', tip: '按需采集本机连接、切换和短时进程资源。' }) + `
      <section class="card">
        <div class="card-header"><h2 class="card-title">深度网络诊断</h2><span class="mono kpi-sub" data-diagnostic-clock role="timer"></span></div>
        <div class="records-filter-row">
          <select class="select-sm" data-diagnostic-target aria-label="诊断对端">${selectOptions([['', '选择对端设备'], ...peers.map(peer => [peer, peer])])}</select>
          <button type="button" class="btn btn-primary" data-diagnostic-run disabled>开始诊断</button>
          <span class="kpi-sub" data-diagnostic-state role="status">未运行</span>
          <span class="kpi-sub" data-diagnostic-sample>最近采样 · 暂无</span>
        </div>
        <p class="kpi-sub">一次采集一台对端，最多 15 分钟。采样期间会增加后台开销。</p>
        <p class="kpi-sub">引擎监听地址变更 · 今天 14:26:18</p>
        <p class="kpi-sub mono">示例版本　SyncCat ${versions.synccat} · Syncthing ${versions.syncthing} · tsnet ${versions.tsnet}</p>
      </section>
      <section class="card"><div class="card-header"><h2 class="card-title">诊断记录</h2><span class="kpi-sub">仅导出模拟数据，存储缺口会写入实际导出摘要。</span></div><div data-diagnostic-history></div></section>`;
    const target = host.querySelector('[data-diagnostic-target]');
    const button = host.querySelector('[data-diagnostic-run]');
    const clock = host.querySelector('[data-diagnostic-clock]');
    const status = host.querySelector('[data-diagnostic-state]');
    const history = createObservationHistory(host.querySelector('[data-diagnostic-history]'), { diagnostic: true });
    const sample = host.querySelector('[data-diagnostic-sample]');
    let until = 0;
    let timer;
    function end(message) {
      clearInterval(timer);
      until = 0;
      target.disabled = false;
      clock.textContent = '';
      button.textContent = '开始诊断';
      status.textContent = message;
      history.setSession(target.value, false);
    }
    function tick() {
      const now = Date.now();
      sample.textContent = '最近采样 · ' + new Date(Math.min(now, until)).toLocaleTimeString('zh-CN', { hour12: false });
      const seconds = Math.max(0, Math.ceil((until - now) / 1000));
      if (!seconds) { end('已到期'); return; }
      clock.textContent = `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
    }
    target.addEventListener('change', () => {
      button.disabled = !target.value;
      history.setPeer(target.value);
    });
    button.addEventListener('click', () => {
      if (until) { end('已结束'); return; }
      until = Date.now() + 15 * 60000;
      target.disabled = true;
      button.textContent = '结束诊断';
      status.textContent = '采集中';
      history.setSession(target.value, true);
      tick();
      timer = setInterval(tick, 1000);
    });
  }
  global.createObservationHistory = createObservationHistory;
  global.renderDeveloperPage = renderDeveloperPage;
})(window);

