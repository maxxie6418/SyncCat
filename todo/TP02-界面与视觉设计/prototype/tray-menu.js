/* 系统托盘预览。两种桌面锚点使用同一份主窗口状态。 */
(function (global) {
  const ui = global.SyncCatUI;
  const logo = new URL('../../../src/frontend/src/assets/synccat-logo.svg', document.currentScript.src).href;
  const paths = {
    window: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 9h18"/>',
    wifi: '<path d="M2 9a15 15 0 0 1 20 0M5.5 12.5a10 10 0 0 1 13 0M9 16a5 5 0 0 1 6 0"/><circle cx="12" cy="19" r="1" fill="currentColor" stroke="none"/>',
    volume: '<path d="M4 10h3l4-4v12l-4-4H4zm11-2a6 6 0 0 1 0 8m3-11a10 10 0 0 1 0 14"/>',
    battery: '<rect x="2" y="7" width="18" height="10" rx="2"/><path d="M22 10v4M5 10v4m3-4v4m3-4v4m3-4v4"/>',
    chevron: '<path d="m6 14 6-6 6 6"/>',
    close: '<path d="m6 6 12 12M18 6 6 18"/>'
  };
  function icon(name) {
    return ui.icons[name] || `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${paths[name]}</svg>`;
  }

  function queueRow(task, index, state) {
    const running = task.status === 'running';
    const held = running && (state.paused || state.restarting);
    const type = held ? 'held' : task.status;
    const labels = { running: '执行中', pending: '待执行', done: '已完成', held: state.restarting ? '等待重启' : '已暂停' };
    const pct = task.progress ?? Number(/(\d+(?:\.\d+)?)%/.exec(task.meta)?.[1]);
    const percent = running && Number.isFinite(pct) ? Math.max(0, Math.min(100, pct)) : null;
    const rate = running && !held ? task.meta.replace(/\d+(?:\.\d+)?%\s*[·，,]?\s*/, '').trim()
      .replace(/^([↑↓])\s*(\d+(?:\.\d+)?)M$/, '$1 $2 MB/s') : '';
    const meta = task.status === 'done' ? task.meta : rate;
    const badge = ui.spaceLibTag(task.lib, task.libColor);
    return `<li><button type="button" class="tray-task tray-task-${type}" data-task="${index}"
      title="定位到同步空间 · ${ui.esc(task.lib)}" aria-label="${ui.esc(task.folder)}，${ui.esc(task.lib)}，${labels[type]}${percent === null ? '' : ' ' + percent + '%'}，定位到该空间">
      <span class="tray-task-symbol" aria-hidden="true">${icon(held ? 'pause' : task.status)}</span>
      <span class="tray-task-main"><span class="tray-task-folder">${ui.esc(task.folder)}</span><span class="tray-task-space">${badge}</span></span>
      <span class="tray-task-info"><span>${labels[type]}${percent === null ? '' : ' ' + percent + '%'}</span><small>${ui.esc(meta)}</small></span>
      ${percent === null ? '' : `<span class="tray-task-track" aria-hidden="true"><i style="width:${percent}%"></i></span>`}
    </button></li>`;
  }

  const metrics = {
    download: { label: '下载', unit: 'MB/s' },
    upload: { label: '上传', unit: 'MB/s' },
    memory: { label: '服务常驻', unit: 'MB' }
  };
  function trendChart(history) {
    const series = Object.entries(metrics).map(([key, metric]) => {
      const samples = history[key];
      return { key, ...metric, samples, min: Math.min(...samples), max: Math.max(...samples), latest: samples.at(-1) };
    });
    if (series.some(s => !s.samples.length)) return '<p class="tray-empty">等待采样</p>';
    const [down, up, memory] = series;
    const rateMax = Math.max(1, Math.ceil(down.max), Math.ceil(up.max));
    let memLow = Math.floor(memory.min), memHigh = Math.ceil(memory.max);
    if (memLow === memHigh) { memLow = Math.max(0, memLow - 1); memHigh += 1; }
    const format = number => String(Math.round(number * 10) / 10);
    const legend = series.map(s => `<span class="tray-legend-${s.key}" title="${s.label}范围 ${format(s.min)}–${format(s.max)} ${s.unit}">
      <i aria-hidden="true"></i>${s.key === 'memory' ? '内存' : s.label} <b>${format(s.latest)}</b></span>`).join('');
    const curves = series.map(s => {
      const low = s.key === 'memory' ? memLow : 0;
      const high = s.key === 'memory' ? memHigh : rateMax;
      const y = value => (13 + (high - value) * 45 / (high - low)).toFixed(1);
      const points = s.samples.map((value, i) => (32 + i * 216 / Math.max(1, s.samples.length - 1)).toFixed(1) + ',' + y(value)).join(' ');
      return `<g class="tray-series-${s.key}"><polyline points="${points}"/><circle cx="248" cy="${y(s.latest)}" r="2.5"/></g>`;
    }).join('');
    const description = series.map(s => `${s.label}当前 ${format(s.latest)} ${s.unit}，范围 ${format(s.min)} 至 ${format(s.max)} ${s.unit}`).join('。');
    return `<figcaption>${legend}</figcaption>
      <svg viewBox="0 0 280 75" role="img" aria-label="最近 60 秒下载、上传和服务常驻内存趋势。${description}">
        <path class="tray-chart-grid" d="M32 13h216M32 35.5h216M32 58h216"/>
        <path class="tray-chart-axis" d="M32 13v45h216V13"/>
        <g class="tray-chart-label"><text x="2" y="10">MB/s</text><text x="27" y="23" text-anchor="end">${rateMax}</text>
          <text x="27" y="60" text-anchor="end">0</text>
          <text x="278" y="10" text-anchor="end" class="tray-axis-memory">MB</text><text x="253" y="23" class="tray-axis-memory">${memHigh}</text>
          <text x="253" y="60" class="tray-axis-memory">${memLow}</text>
          <text x="32" y="72">60 秒前</text><text x="140" y="72" text-anchor="middle">30 秒前</text><text x="248" y="72" text-anchor="end">现在</text></g>
        ${curves}
      </svg>`;
  }

  function createTrayPreview(trigger, options) {
    const panelId = 'synccat-tray-panel';
    const profile = options.profile;
    const root = document.createElement('div');
    root.className = 'tray-preview';
    root.dataset.system = 'windows';
    root.hidden = true;
    root.innerHTML = `
      <section class="tray-panel" id="${panelId}" role="dialog" aria-label="SyncCat 托盘菜单" tabindex="-1">
        <header class="tray-heading">
          <button type="button" class="tray-brandmark" data-action="about" aria-label="关于 SyncCat" title="关于 SyncCat" aria-controls="tray-about-content" aria-pressed="false"><img src="${ui.esc(logo)}" alt=""></button>
          <div class="tray-heading-copy" data-info-heading><strong>SyncCat <small class="tray-version mono" title="${ui.esc(profile.versionLabel)}">${ui.esc(profile.appVersion)}</small></strong><span data-tray-uptime></span></div>
          <div class="tray-heading-copy" data-about-heading hidden><strong>关于 SyncCat</strong></div>
          <span data-tray-status role="status"></span>
          <button type="button" class="tray-dismiss" data-action="close" aria-label="关闭托盘预览">${icon('close')}</button>
        </header>
        <div class="tray-info-view">
        <div class="tray-queue-title"><div role="group" aria-label="同步任务">
          <button type="button" class="btn btn-sm" data-queue-tab="current" aria-pressed="true">当前队列</button>
          <button type="button" class="btn btn-sm" data-queue-tab="recent" aria-pressed="false">最近完成</button>
        </div><span data-tray-count></span></div>
        <div class="tray-queue-stage">
          <ol class="tray-queue" aria-label="最近同步队列"></ol>
          <div class="tray-chart-shelf tray-chart-inner" aria-hidden="true" inert id="tray-trend">
            <div class="tray-chart-head"><strong>运行趋势</strong><span>近 60 秒 · 每 5 秒</span></div>
            <figure class="tray-chart"></figure>
          </div>
        </div>
        <footer class="tray-footer">
          <div class="tray-normal">
            <div class="tray-metrics">
              ${Object.entries(metrics).map(([key, metric]) => `<button type="button" data-metric="${key}"
                aria-label="${metric.label}，查看运行趋势" aria-controls="tray-trend" aria-expanded="false"
                title="${key === 'memory' ? 'Go 管理服务与 Syncthing 引擎的私有驻留内存之和' : '查看最近 60 秒的传输趋势'}">
                <small>${metric.label}<i aria-hidden="true"></i></small><b data-tray-${key}></b></button>`).join('')}
            </div>
            <div class="tray-actions">
              <button type="button" class="btn btn-sm btn-primary" data-action="main">${icon('window')}打开主窗口</button>
              <button type="button" class="btn btn-sm" data-action="pause"></button>
              <button type="button" class="btn btn-sm" data-action="restart">${icon('sync')}重启服务</button>
            </div>
          </div>
          <div class="tray-confirm" role="group" aria-label="重启服务确认" hidden>
            <strong>重启同步服务？</strong><span>传输会短暂停止，服务启动后重新连接设备。</span>
            <div><button type="button" class="btn btn-sm" data-action="cancel">取消</button>
              <button type="button" class="btn btn-sm btn-primary" data-action="confirm">确认重启</button></div>
          </div>
        </footer>
        </div>
        <article class="tray-about" id="tray-about-content" aria-label="关于 SyncCat" hidden>
          <p>在自己的设备间同步文件和文件夹。</p>
          <dl>
            <div><dt>应用版本</dt><dd class="mono">${ui.esc(profile.appVersion)}</dd></div>
            <div><dt>同步引擎</dt><dd>Syncthing <span class="mono">${ui.esc(profile.engineVersion)}</span></dd></div>
            <div><dt>引擎许可</dt><dd class="mono">MPL-2.0</dd></div>
            <div><dt>组网方式</dt><dd>${ui.esc(profile.network)}</dd></div>
            <div><dt>当前设备</dt><dd class="mono">${ui.esc(profile.name)}</dd></div>
          </dl>
        </article>
      </section>
      <div class="tray-context" role="group" aria-label="托盘快捷菜单" hidden>
        <button type="button" class="btn btn-sm" data-action="main">打开主窗口</button>
        <button type="button" class="btn btn-sm" data-action="context-pause">暂停传输</button>
        <button type="button" class="btn btn-sm" data-action="context-resume">恢复传输</button>
        <button type="button" class="btn btn-sm" data-action="context-restart">重启服务</button>
        <button type="button" class="btn btn-sm" data-action="quit">退出 SyncCat</button>
      </div>
      <div class="tray-systembar">
        <div class="tray-switch" role="group" aria-label="托盘预览系统">
          <button type="button" data-system-choice="windows" aria-pressed="true">Windows</button>
          <button type="button" data-system-choice="macos" aria-pressed="false">macOS</button>
        </div>
        <div class="tray-native" role="group" aria-label="Windows 通知区域">
          <span class="tray-win-indicator" aria-hidden="true">${icon('chevron')}</span>
          <button type="button" class="tray-anchor" data-action="anchor" aria-controls="${panelId}" aria-expanded="true">
            <img src="${ui.esc(logo)}" alt=""><i aria-hidden="true"></i></button>
          <span aria-hidden="true">${icon('wifi')}</span>
          <span class="tray-win-indicator" aria-hidden="true">${icon('volume')}</span>
          <span class="tray-mac-indicator" aria-hidden="true">${icon('battery')}</span>
          <time class="tray-clock mono" aria-hidden="true"></time>
        </div>
      </div>`;
    document.body.appendChild(root);
    trigger.setAttribute('aria-haspopup', 'dialog');
    trigger.setAttribute('aria-controls', panelId);
    trigger.setAttribute('aria-expanded', 'false');
    const find = selector => root.querySelector(selector);
    const panel = find('.tray-panel');
    const queue = find('.tray-queue');
    const infoView = find('.tray-info-view');
    const shelf = find('.tray-chart-shelf');
    const chart = find('.tray-chart');
    const anchor = find('.tray-anchor');
    const context = find('.tray-context');
    const action = key => find('[data-action="' + key + '"]');
    let confirming = false;
    let about = false;
    let trendExpanded = false;
    let chartTimer = null;
    let queuePosition = 0;
    let previousQueueHtml = '';
    let queueTab = 'current';
    let anchorTimer = null;

    function updateChart(state) {
      const visible = trendExpanded && !about && !confirming && !panel.hidden && !root.hidden;
      shelf.setAttribute('aria-hidden', String(!visible));
      shelf.inert = !visible;
      for (const button of root.querySelectorAll('[data-metric]')) {
        button.setAttribute('aria-expanded', String(visible));
        const verb = visible ? '收起' : '展开';
        button.setAttribute('aria-label', metrics[button.dataset.metric].label + '，' + verb + '运行趋势');
        button.title = button.dataset.metric === 'memory' ? 'Go 管理服务与 Syncthing 引擎的私有驻留内存之和' : verb + '传输趋势';
      }
      if (!visible) {
        global.clearInterval(chartTimer);
        chartTimer = null;
        return;
      }
      if (chartTimer === null) chartTimer = global.setInterval(refresh, 5000);
      chart.innerHTML = trendChart((state || options.getState()).history);
      // 队列的视口保持原高，给最后一项预留滚出覆盖层的距离。
      shelf.parentElement.style.setProperty('--tray-trend-height', shelf.offsetHeight + 'px');
    }

    queue.addEventListener('focusin', event => {
      if (shelf.getAttribute('aria-hidden') !== 'false') return;
      const covered = event.target.getBoundingClientRect().bottom - shelf.getBoundingClientRect().top;
      if (covered > 0) queue.scrollTop += covered + 4;
    });

    function showPanel(open) {
      panel.hidden = !open;
      anchor.setAttribute('aria-expanded', String(open));
      if (!open) setConfirm(false);
      else refresh();
      (open ? panel : anchor).focus({ preventScroll: true });
    }

    function setConfirm(on) {
      confirming = on;
      find('.tray-normal').hidden = on;
      find('.tray-confirm').hidden = !on;
      updateChart();
    }

    function toggleAbout() {
      about = !about;
      if (about) queuePosition = queue.scrollTop;
      infoView.hidden = about;
      find('.tray-about').hidden = !about;
      find('[data-info-heading]').hidden = about;
      find('[data-about-heading]').hidden = !about;
      find('[data-tray-status]').hidden = about;
      const toggle = action('about');
      toggle.setAttribute('aria-pressed', String(about));
      toggle.title = about ? '返回托盘' : '关于 SyncCat';
      toggle.setAttribute('aria-label', toggle.title);
      if (confirming) setConfirm(false);
      refresh();
      if (!about) queue.scrollTop = queuePosition;
      toggle.focus({ preventScroll: true });
    }

    function place() {
      if (root.hidden) return;
      const top = root.dataset.system === 'macos'
        ? Math.max(8, Math.min(trigger.getBoundingClientRect().bottom + 8, window.innerHeight / 3)) : 8;
      root.style.setProperty('--tray-top', top + 'px');
      root.style.setProperty('--tray-height', Math.max(0, window.innerHeight - top - 12) + 'px');
    }

    function chooseSystem(system) {
      root.dataset.system = system;
      const name = system === 'macos' ? 'macOS 菜单栏' : 'Windows 通知区域';
      for (const button of root.querySelectorAll('[data-system-choice]')) {
        button.setAttribute('aria-pressed', String(system === button.dataset.systemChoice));
      }
      find('.tray-native').setAttribute('aria-label', name);
      anchor.setAttribute('aria-label', name + ' · SyncCat 托盘菜单');
      anchor.title = name + ' · SyncCat';
      place();
    }

    function refresh() {
      if (root.hidden) return;
      const state = options.getState();
      if (state.restarting && confirming) setConfirm(false);
      const busy = state.restarting;
      const status = busy ? '服务重启中' : state.paused ? '传输已暂停' : '运行中';
      root.dataset.state = busy ? 'restart' : state.paused ? 'paused' : 'active';
      find('[data-tray-status]').innerHTML = ui.statusBadge(status, busy ? 'blue' : state.paused ? 'amber' : 'green');
      find('[data-tray-uptime]').textContent = state.uptime === '刚刚启动' ? '服务刚刚启动' : '服务运行 ' + state.uptime;
      find('[data-tray-download]').textContent = '↓ ' + state.download;
      find('[data-tray-upload]').textContent = '↑ ' + state.upload;
      find('[data-tray-memory]').textContent = state.memory + ' MB';
      updateChart(state);
      for (const tab of root.querySelectorAll('[data-queue-tab]')) tab.setAttribute('aria-pressed', String(tab.dataset.queueTab === queueTab));
      const tasks = state.queue.map((task, index) => ({ task, index })).filter(({ task }) => (task.status === 'done') === (queueTab === 'recent'));
      queue.setAttribute('aria-label', queueTab === 'recent' ? '最近完成' : '当前队列');
      find('[data-tray-count]').textContent = tasks.length + ' 项';
      const nextHtml = tasks.map(({ task, index }) => queueRow(task, index, state)).join('') || '<li class="tray-empty">' + (queueTab === 'recent' ? '暂无完成记录' : '暂无同步任务') + '</li>';
      if (nextHtml !== previousQueueHtml) {
        const focusedTask = document.activeElement?.dataset.task;
        const scroll = queue.scrollTop;
        queue.innerHTML = nextHtml;
        previousQueueHtml = nextHtml;
        if (focusedTask !== undefined) queue.querySelector('[data-task="' + focusedTask + '"]')?.focus({ preventScroll: true });
        queue.scrollTop = scroll;
      }
      action('pause').innerHTML = icon(state.paused ? 'play' : 'pause') + (state.paused ? '恢复传输' : '暂停传输');
      action('pause').disabled = busy;
      action('restart').disabled = busy;
      action('restart').innerHTML = icon('sync') + (busy ? '重启中' : '重启服务');
      action('context-pause').disabled = busy || state.paused;
      action('context-resume').disabled = busy || !state.paused;
      action('context-restart').disabled = busy;
      find('.tray-clock').textContent = new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit' }).format(new Date());
    }

    function close(restoreFocus = true) {
      if (root.hidden) return;
      root.hidden = true;
      context.hidden = true;
      global.clearTimeout(anchorTimer);
      trigger.setAttribute('aria-expanded', 'false');
      setConfirm(false);
      if (restoreFocus && !trigger.disabled && trigger.getClientRects().length) trigger.focus({ preventScroll: true });
    }

    trigger.addEventListener('click', () => {
      if (!root.hidden) { close(); return; }
      root.hidden = false;
      trigger.setAttribute('aria-expanded', 'true');
      chooseSystem(root.dataset.system);
      showPanel(true);
    });
    root.addEventListener('click', event => {
      const button = event.target.closest('button');
      if (!button) return;
      if (button.dataset.systemChoice) { chooseSystem(button.dataset.systemChoice); return; }
      if (button.dataset.queueTab) { queueTab = button.dataset.queueTab; refresh(); return; }
      if (button.dataset.metric) {
        trendExpanded = !trendExpanded;
        refresh();
        return;
      }
      if (button.dataset.task !== undefined) {
        const task = options.getState().queue[Number(button.dataset.task)];
        if (task) { close(); options.openView('spaces', task.lib); }
        return;
      }
      switch (button.dataset.action) {
        case 'anchor':
          context.hidden = true;
          global.clearTimeout(anchorTimer);
          if (event.detail > 1) { close(); options.openView('overview'); }
          else if (event.detail === 0) showPanel(panel.hidden);
          else anchorTimer = global.setTimeout(() => showPanel(panel.hidden), 280);
          break;
        case 'about': toggleAbout(); break;
        case 'close': close(); break;
        case 'main': close(); options.openView('overview'); break;
        case 'pause': options.togglePause(); refresh(); break;
        case 'context-pause':
        case 'context-resume': options.togglePause(); refresh(); context.hidden = true; anchor.focus(); break;
        case 'quit':
          close();
          ui.previewAction({
            title: '退出 SyncCat', size: 's', actionLabel: '退出应用',
            bodyHtml: '<p>退出后，本机后台同步会停止。重新打开 SyncCat 后继续同步。</p>'
          }, () => options.quit?.());
          break;
        case 'context-restart':
        case 'restart': context.hidden = true; showPanel(true); setConfirm(true); action('cancel').focus(); break;
        case 'cancel': setConfirm(false); action('restart').focus(); break;
        case 'confirm': setConfirm(false); options.restart(); refresh(); panel.focus(); break;
      }
    });
    anchor.addEventListener('contextmenu', event => {
      event.preventDefault();
      global.clearTimeout(anchorTimer);
      panel.hidden = true;
      anchor.setAttribute('aria-expanded', 'false');
      context.hidden = false;
      refresh();
      context.querySelector('[data-action="main"]')?.focus();
    });
    root.addEventListener('keydown', event => {
      if (['ArrowDown','ArrowUp','Home','End'].includes(event.key) && panel.contains(event.target)) {
        const buttons = Array.from(panel.querySelectorAll('button:not(:disabled)')).filter(btn => btn.getClientRects().length);
        const current = buttons.indexOf(document.activeElement);
        const next = event.key === 'Home' ? 0 : event.key === 'End' ? buttons.length - 1 :
          event.key === 'ArrowDown' ? (current + 1) % buttons.length : (Math.max(0, current) + buttons.length - 1) % buttons.length;
        buttons[next]?.focus();
        event.preventDefault();
      }
    });
    document.addEventListener('keydown', event => {
      if (event.key !== 'Escape' || root.hidden) return;
      if (!context.hidden) { context.hidden = true; anchor.focus(); }
      else if (confirming) { setConfirm(false); action('restart').focus(); }
      else close();
      event.preventDefault();
    });
    function outside(event) {
      return !root.hidden && !root.contains(event.target) && !trigger.contains(event.target);
    }
    document.addEventListener('pointerdown', event => { if (outside(event)) close(false); });
    document.addEventListener('focusin', event => { if (outside(event)) close(false); });
    global.addEventListener('resize', place);
    global.addEventListener('scroll', place, { passive: true });
    return { refresh, close };
  }

  global.createTrayPreview = createTrayPreview;
})(window);
