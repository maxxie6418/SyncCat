/* SyncCat 总概览页面（直接复用 SyncCatUI 标准组件渲染） */
(function (global) {
  const ui = global.SyncCatUI;

  function renderOverviewPage(containerId, initialState) {
    const host = document.getElementById(containerId);
    if (!host) return;

    const headerHtml = ui.pageHeader({
      title: '总概览',
      tip: '汇总服务运行状态与在线时长、同步空间、在线设备、实时网络拓扑、任务队列与当前设备应用状态。',
      rightHtml: `
        <div class="header-actions">
          <button type="button" class="btn btn-sm" id="btnRecentActivity">最近变动</button>
          <button type="button" class="btn btn-sm" id="btnQuickSearch" title="Ctrl+K">快速检索</button>
          ${ui.iconBtn({ icon: 'sync', id: 'btnOverviewScan', label: '扫描全部', tip: '扫描全部：扫描所有同步目录，检测差异后自动触发更新队列', onClick: "SyncCatUI.pushToast('已扫描全部空间，差异已加入更新队列')" })}
          ${ui.iconBtn({ icon: 'pause', id: 'btnPauseTransfer', label: '暂停传输', tip: '暂停传输：暂时中止所有网络传输（点击可恢复）', onClick: 'togglePauseTransfer()' })}
          ${ui.iconBtn({ icon: 'plus', label: '新建空间', tip: '添加一个新的本地同步空间', primary: true, onClick: 'openNewSpace()' })}
          <div class="overview-notification-area">
            <button type="button" class="icon-btn overview-notifications" aria-haspopup="dialog" aria-controls="overviewNoticePanel"
              aria-expanded="false" aria-label="待处理通知" data-tip="待处理通知">
              ${ui.icons.bell}<span class="overview-notification-count mono" aria-hidden="true" hidden></span>
            </button>
            <section class="preview-dialog overview-notice-panel" id="overviewNoticePanel" role="dialog" aria-labelledby="overviewNoticeTitle" hidden>
              <div class="preview-dialog-frame">
                <header><h2 id="overviewNoticeTitle">待处理通知</h2><button type="button" class="icon-btn" aria-label="关闭通知" data-close-overview-notices>×</button></header>
                <div class="preview-dialog-body"></div>
                <footer><button type="button" class="btn" data-close-overview-notices>关闭</button></footer>
              </div>
            </section>
          </div>
        </div>`
    });
    const row1Html = `
      <div class="grid-3">
        ${ui.kpiCard({
          label: '服务状态',
          badgeHtml: '<span data-overview-badge></span>',
          valueHtml: '<span class="status-dot" data-overview-dot style="width:8px;height:8px;"></span><span data-overview-service style="font-size:18px;"></span>',
          subHtml: '<span class="mono">本次运行 <span data-overview-uptime></span> · 全网累计 28天06h <span class="tip-icon" style="width:13px;height:13px;font-size:9px;" data-tip="本次运行从本机服务上次启动起算。全网仍有任意节点在线时持续累计。">?</span></span>'
        })}
        ${ui.kpiCard({
          label: '同步空间',
          valueHtml: '4 个',
          subHtml: '<span data-overview-space-count></span>'
        })}
        ${ui.kpiCard({
          label: '在线设备',
          valueHtml: '4 / 5',
          subHtml: '4 台在线 · 1 台离线'
        })}
      </div>`;

    const topoBodyHtml = `
      <div class="topo-canvas">
        <svg class="topo-lines" viewBox="0 0 1000 400" preserveAspectRatio="none">
          <path d="M130,200 Q315,90 525,96" fill="none" stroke="var(--brand-soft)" stroke-width="6" vector-effect="non-scaling-stroke" />
          <path d="M130,200 Q315,90 525,96" fill="none" stroke="var(--brand)" stroke-width="2.2" vector-effect="non-scaling-stroke" class="topo-flow-out" />
          <path d="M525,304 Q315,314 130,200" fill="none" stroke="var(--green-soft)" stroke-width="6" vector-effect="non-scaling-stroke" />
          <path d="M525,304 Q315,314 130,200" fill="none" stroke="var(--green)" stroke-width="2.2" vector-effect="non-scaling-stroke" class="topo-flow-out" />
          <line x1="525" y1="96" x2="870" y2="96" stroke="var(--amber)" stroke-width="1.8" stroke-dasharray="5 4" vector-effect="non-scaling-stroke" />
          <line x1="525" y1="96" x2="870" y2="304" stroke="var(--border-strong)" stroke-width="1.5" stroke-dasharray="3 4" vector-effect="non-scaling-stroke" />
        </svg>

        <span class="topo-pill" data-overview-rate="upload" style="left:33%;top:27%;color:var(--brand);border-color:rgba(37,99,235,0.35);"></span>
        <span class="topo-pill" data-overview-rate="download" style="left:33%;top:73%;color:var(--green);border-color:rgba(5,150,105,0.35);"></span>
        <span class="topo-pill" style="left:70.5%;top:24%;color:var(--amber);border-color:rgba(217,119,6,0.35);">64ms</span>

        <div class="topo-node-card is-local" style="left:13%;top:50%;" data-node-name="Office-PC-A (本机)" data-node-status="在线" data-node-uptime="3天 14h" data-node-last="刚刚" data-node-up="51.8 GB" data-node-down="96.4 GB">
          <div class="tnc-top"><span class="tnc-dot"></span><span>Office-PC-A (本机)</span></div>
          <div class="tnc-sub mono">100.84.12.9 · 在线</div>
        </div>
        <div class="topo-node-card is-hub" style="left:52.5%;top:24%;" data-node-name="HomeLab-Hub" data-node-status="在线" data-node-uptime="28天 06h" data-node-last="刚刚" data-node-up="312.4 GB" data-node-down="184.6 GB">
          <div class="tnc-top"><span class="tnc-dot"></span><span>HomeLab-Hub</span></div>
          <div class="tnc-sub" style="color:var(--purple);">Docker 服务 · 18ms</div>
        </div>
        <div class="topo-node-card is-direct" style="left:52.5%;top:76%;" data-node-name="Office-PC-B" data-node-status="在线" data-node-uptime="1天 09h" data-node-last="2 分钟前" data-node-up="68.2 GB" data-node-down="42.5 GB">
          <div class="tnc-top"><span class="tnc-dot"></span><span>Office-PC-B</span></div>
          <div class="tnc-sub" style="color:var(--green);">办公节点 · 11ms</div>
        </div>
        <div class="topo-node-card is-relay" style="left:87%;top:24%;" data-node-name="Old-NAS" data-node-status="待机" data-node-uptime="19天 11h" data-node-last="1 小时前" data-node-up="24.0 GB" data-node-down="109.3 GB">
          <div class="tnc-top"><span class="tnc-dot"></span><span>Old-NAS</span></div>
          <div class="tnc-sub">原生 ST · 待机</div>
        </div>
        <div class="topo-node-card is-offline" style="left:87%;top:76%;" data-node-name="Mac-mini" data-node-status="离线" data-node-uptime="已离线 4h20m" data-node-last="今天 14:20" data-node-up="12.6 GB" data-node-down="38.9 GB">
          <div class="tnc-top"><span class="tnc-dot" style="background:var(--text-muted);"></span><span>Mac-mini</span></div>
          <div class="tnc-sub">离线 · 上次 14:20</div>
        </div>
      </div>
      <div class="topo-legend">
        <div class="legend-items">
          <span><span class="legend-dot" style="background:var(--green);"></span>原生 TCP/QUIC</span>
          <span><span class="legend-dot" style="background:var(--brand);"></span>Tailscale Direct</span>
          <span><span class="legend-dot" style="background:var(--amber);"></span>中继 (DERP/Relay)</span>
          <span><span class="legend-dot" style="background:var(--text-muted);"></span>离线</span>
        </div>
        <span>虚线流动方向 = 实时数据流向</span>
      </div>`;

    const row2Html = `
      <div class="grid-3-2 row-topo">
        ${ui.panelCard({
          title: '实时网络拓扑与数据流向',
          tip: '线条颜色代表连接类型，动态虚线流动方向代表实时数据上传/下载方向。',
          rightHtml: '<span class="kpi-sub mono" data-overview-streams></span>',
          bodyHtml: topoBodyHtml
        })}
        ${ui.panelCard({
          title: '任务队列',
          tip: '扫描发现的差异会自动进入任务队列，窗口拉高时可展示更多队列条目。',
          rightHtml: '<div class="overview-queue-actions"><span class="kpi-sub mono" data-overview-queue-count></span><button type="button" class="btn btn-sm" id="btnShowQueue">查看全部</button></div>',
          bodyHtml: '<div class="queue-scroll"></div>'
        })}
      </div>`;

    const spacesBodyHtml = `
      <div class="spaces-scroll tbl-scroll">
        <table>
          <thead><tr><th>空间</th><th>本地路径</th><th>设备</th><th>状态</th></tr></thead>
          <tbody>
            <tr><td><strong>syncCat</strong></td><td class="kpi-sub mono">E:\\SyncCat (含 /ob)</td><td class="kpi-sub">4 台</td><td data-overview-conflicts="syncCat"></td></tr>
            <tr><td><strong>Eagle 资源库</strong></td><td class="kpi-sub mono">D:\\EagleLibrary</td><td class="kpi-sub">3 台</td><td data-overview-space-progress></td></tr>
            <tr><td><strong>工作资料</strong></td><td class="kpi-sub mono">D:\\Work\\Docs</td><td class="kpi-sub">4 台</td><td>${ui.statusBadge('已同步', 'green')}</td></tr>
            <tr><td><strong>设计素材</strong></td><td class="kpi-sub mono">E:\\SyncCat\\设计</td><td class="kpi-sub">2 台</td><td data-overview-conflicts="设计素材"></td></tr>
          </tbody>
        </table>
      </div>`;

    const stateBodyHtml = `
      <div class="speed-row">
        <div class="speed-item"><span>下载</span><strong class="mono" data-overview-rate="download" style="color:var(--green);"></strong></div>
        <div class="speed-item"><span>上传</span><strong class="mono" data-overview-rate="upload" style="color:var(--brand);"></strong></div>
      </div>
      <svg class="wave-svg" viewBox="0 0 320 56" preserveAspectRatio="none">
        <defs>
          <linearGradient id="dlGrad" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stop-color="var(--green)" stop-opacity="0.22" />
            <stop offset="100%" stop-color="var(--green)" stop-opacity="0.01" />
          </linearGradient>
          <linearGradient id="ulGrad" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stop-color="var(--brand)" stop-opacity="0.16" />
            <stop offset="100%" stop-color="var(--brand)" stop-opacity="0.01" />
          </linearGradient>
        </defs>
        <line x1="0" y1="18" x2="320" y2="18" stroke="var(--border)" stroke-dasharray="2 3" stroke-width="0.8" vector-effect="non-scaling-stroke" />
        <line x1="0" y1="38" x2="320" y2="38" stroke="var(--border)" stroke-dasharray="2 3" stroke-width="0.8" vector-effect="non-scaling-stroke" />
        <path d="M0,22 C24,18 42,27 64,21 C86,15 104,24 128,17 C152,11 172,22 196,16 C220,10 242,20 264,14 C284,9 304,17 320,15 L320,56 L0,56 Z" fill="url(#dlGrad)" />
        <path d="M0,22 C24,18 42,27 64,21 C86,15 104,24 128,17 C152,11 172,22 196,16 C220,10 242,20 264,14 C284,9 304,17 320,15" fill="none" stroke="var(--green)" stroke-width="1.8" stroke-linecap="round" vector-effect="non-scaling-stroke" />
        <path d="M0,40 C28,37 48,43 72,39 C96,35 116,42 140,37 C164,32 188,41 212,36 C236,31 260,39 284,35 C300,32 310,36 320,34 L320,56 L0,56 Z" fill="url(#ulGrad)" />
        <path d="M0,40 C28,37 48,43 72,39 C96,35 116,42 140,37 C164,32 188,41 212,36 C236,31 260,39 284,35 C300,32 310,36 320,34" fill="none" stroke="var(--brand)" stroke-width="1.6" stroke-linecap="round" vector-effect="non-scaling-stroke" />
      </svg>
      <div class="total-pair mono">
        <span>累计下载 <strong>96.4 GB</strong></span>
        <span>累计上传 <strong>51.8 GB</strong></span>
      </div>
      <div class="state-divider"></div>
      <div class="meter-row" data-overview-meter="memory" data-unit=" MB" data-max="256" data-tip="内存图表量程 0–256 MB">
        <div class="meter-head"><span>内存占用</span><strong class="mono"></strong></div>
        ${ui.progressBar(0, true)}
      </div>
      <div class="meter-row" data-overview-meter="cpu" data-unit="%" data-max="100">
        <div class="meter-head"><span>CPU 占用</span><strong class="mono"></strong></div>
        ${ui.progressBar(0, false)}
      </div>`;

    const row3Html = `
      <div class="grid-3-2 row-bottom">
        ${ui.panelCard({
          title: '同步空间速览',
          rightHtml: '<span class="kpi-sub">仅展示已配置同步空间</span>',
          bodyHtml: spacesBodyHtml
        })}
        ${ui.panelCard({
          title: '当前应用状态',
          rightHtml: '<span class="badge badge-blue mono" id="currDevBadge"></span>',
          bodyHtml: stateBodyHtml,
          cls: 'state-card'
        })}
      </div>`;

    host.innerHTML = [headerHtml, row1Html, row2Html, row3Html].join('');
    const notificationArea = host.querySelector('.overview-notification-area');
    const notificationButton = notificationArea.querySelector('.overview-notifications');
    const notificationCount = notificationButton.querySelector('.overview-notification-count');
    const noticePanel = notificationArea.querySelector('#overviewNoticePanel');
    const noticeBody = noticePanel.querySelector('.preview-dialog-body');
    const noticeCloseButton = noticePanel.querySelector('[data-close-overview-notices]');
    let notifications = [];

    function setNotifications(items) {
      notifications = items;
      notificationCount.textContent = items.length;
      notificationCount.hidden = !items.length;
      notificationButton.setAttribute('aria-label', items.length ? `待处理通知，${items.length} 项` : '待处理通知');
      if (noticeBody.contains(document.activeElement)) noticeCloseButton.focus({ preventScroll: true });
      noticeBody.innerHTML = noticeListHtml();
    }

    function noticeListHtml() {
      return notifications.length ? `<ul class="overview-notice-list">
        ${notifications.map((item, index) => `<li class="overview-notice">
          <span class="overview-notice-icon ${item.icon === 'monitor' ? 'overview-notice-device' : ''}" aria-hidden="true">${ui.icons[item.icon]}</span>
          <div class="overview-notice-info"><strong>${ui.esc(item.title)}</strong>
            <span>${ui.esc(item.description)} · <time class="mono" datetime="${ui.esc(item.time)}">${ui.esc(item.time)}</time></span></div>
          <button type="button" class="btn btn-sm" data-overview-notice="${index}">${ui.esc(item.actionLabel)}</button>
        </li>`).join('')}
      </ul>` : '<p class="overview-notice-empty">暂无待处理通知</p>';
    }

    function closeNotifications() {
      if (noticePanel.hidden) return;
      if (noticePanel.contains(document.activeElement)) notificationButton.focus({ preventScroll: true });
      noticePanel.hidden = true;
      notificationButton.setAttribute('aria-expanded', 'false');
    }

    notificationButton.addEventListener('click', () => {
      if (!noticePanel.hidden) { closeNotifications(); return; }
      noticePanel.hidden = false;
      notificationButton.setAttribute('aria-expanded', 'true');
      document.getElementById('globalTooltip').classList.remove('show');
      noticeCloseButton.focus({ preventScroll: true });
    });
    noticePanel.addEventListener('click', event => {
      if (event.target.closest('[data-close-overview-notices]')) { closeNotifications(); return; }
      const button = event.target.closest('[data-overview-notice]');
      if (!button) return;
      closeNotifications();
      notifications[button.dataset.overviewNotice].open();
    });
    document.addEventListener('click', event => {
      // 切换画幅或平台时保持通知打开，便于直接核对布局和清单。
      if (noticePanel.hidden || notificationArea.contains(event.target) || event.target.closest('#platformSwitch, #sizeSwitch')) return;
      closeNotifications();
    }, { capture: true });
    document.addEventListener('keydown', event => {
      if (event.key !== 'Escape' || event.defaultPrevented || noticePanel.hidden) return;
      event.preventDefault();
      closeNotifications();
    });

    function setServiceState({ paused, restarting, uptime, queue, upload, download }) {
      const onHold = paused || restarting;
      const holdLabel = restarting ? '等待服务' : '已暂停';
      const running = queue.filter(item => item.status === 'running').length;
      const pending = queue.filter(item => item.status === 'pending').length;
      host.querySelector('[data-overview-service]').textContent = restarting ? '重启中' : '运行中';
      host.querySelector('[data-overview-uptime]').textContent = uptime;
      host.querySelector('[data-overview-badge]').innerHTML = onHold
        ? ui.statusBadge(restarting ? '重新连接' : '传输已暂停', 'amber')
        : ui.statusBadge('正常', 'green');
      const statusDot = host.querySelector('[data-overview-dot]');
      statusDot.style.background = restarting ? 'var(--amber)' : '';
      statusDot.style.boxShadow = restarting ? '0 0 0 3px var(--amber-soft)' : '';

      const pauseButton = host.querySelector('#btnPauseTransfer');
      const pauseAction = paused ? '恢复传输' : '暂停传输';
      pauseButton.disabled = restarting;
      pauseButton.classList.toggle('paused', paused);
      pauseButton.innerHTML = paused ? ui.icons.play : ui.icons.pause;
      pauseButton.setAttribute('aria-label', pauseAction);
      pauseButton.dataset.tip = restarting ? '服务重启中' : pauseAction;
      host.querySelector('#btnOverviewScan').disabled = restarting;

      for (const element of host.querySelectorAll('[data-overview-rate]')) {
        const isUpload = element.dataset.overviewRate === 'upload';
        element.textContent = isUpload ? '↑ ' + upload : '↓ ' + download;
      }
      host.querySelector('[data-overview-streams]').textContent = (onHold ? 0 : running) + ' 路传输中';
      for (const path of host.querySelectorAll('.topo-flow-out')) {
        path.style.animationPlayState = onHold ? 'paused' : 'running';
      }

      host.querySelector('[data-overview-space-count]').textContent =
        '3 已同步 · 1 ' + (onHold ? holdLabel : '扫描中');
      host.querySelector('[data-overview-space-progress]').innerHTML =
        ui.statusBadge(onHold ? holdLabel : '扫描中', onHold ? 'amber' : 'blue') +
        (onHold ? '' : '<small class="kpi-sub"> 已扫描 84 / 100 MB · 8 MB/s</small>');
      host.querySelector('[data-overview-queue-count]').textContent = restarting
        ? `${running + pending} 等待服务`
        : `${running} ${paused ? '已暂停' : '执行'} · ${pending} 待执行`;
      host.querySelector('.queue-scroll').innerHTML = queue.map(item => {
        if (!onHold || item.status === 'done') return ui.taskRow(item);
        const context = Number.isFinite(item.progress) ? `${item.progress}% · ` : '';
        const label = item.status === 'pending' && paused && !restarting ? '排队中' : holdLabel;
        return ui.taskRow({ ...item, status: 'pending', meta: context + label });
      }).join('');
    }

    setServiceState(initialState);
    return {
      setServiceState, setNotifications, closeNotifications,
      setConflicts(files) {
        for (const cell of host.querySelectorAll('[data-overview-conflicts]')) {
          const count = files.filter(file => file.space === cell.dataset.overviewConflicts).length;
          cell.innerHTML = count ? ui.statusBadge(count + ' 冲突', 'amber') : ui.statusBadge('已同步', 'green');
        }
      }
    };
  }

  global.renderOverviewPage = renderOverviewPage;
})(window);
