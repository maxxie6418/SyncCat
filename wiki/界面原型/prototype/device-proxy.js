/* Windows 桌面出口样本。每项结论归属于对应的进程、目标和采样时间。 */
(function (global) {
  const ui = global.SyncCatUI;
  const enginePath = 'C:\\Apps\\SyncCat\\syncthing.exe';
  const agentPath = 'C:\\Apps\\SyncCat\\synccat-agent.exe';
  const records = {
    quic: {
      peer: 'Office-PC-B', context: '异地电脑', channel: '原生 QUIC', exit: 'proxied', time: '14:34:20',
      target: '203.0.113.68:22000', ip: '203.0.113.68', processPath: enginePath,
      socket: '203.0.113.68:22000 · UDP', systemProxy: '已关闭', explicit: '未设置 ALL_PROXY', ingress: 'TUN 接管', route: '目标路由指向 TUN 虚拟网卡',
      title: '这条连接被 TUN 分流到代理节点',
      reason: '同步引擎没有指定代理。本机的 TUN 规则接管了发往 Office-PC-B 的 UDP 流量，交给代理节点转发。',
      trace: '代理客户端记录了 syncthing.exe 到该 UDP 目标的连接。它命中默认代理规则，随后 5 秒经同一代理节点发送 3.1 MiB。'
    },
    lan: {
      peer: 'Old-NAS', context: '家中 NAS', channel: '原生 TCP', exit: 'direct', time: '14:32:08',
      target: '192.168.1.20:22000', ip: '192.168.1.20', processPath: enginePath,
      socket: '192.168.1.20:22000 · TCP', systemProxy: '手动开启', explicit: '未设置 ALL_PROXY', ingress: 'TUN 接管', route: '目标路由指向 TUN 虚拟网卡',
      title: '这条连接已从本机直达 NAS',
      reason: 'TUN 接收了这条连接，随后命中了 NAS 的直出规则。同步数据通过本机局域网送达。',
      trace: '代理客户端记录了 syncthing.exe 到该 NAS 的 TCP 连接。它命中目标地址的 DIRECT 规则，随后 5 秒直出发送 2.4 MiB。'
    },
    relay: {
      peer: '远程节点', context: '通过同步中继', channel: 'ST Relay', exit: 'unknown', time: '14:36:17',
      target: '198.51.100.8:22067', ip: '198.51.100.8', processPath: enginePath,
      socket: '127.0.0.1:7890 · TCP', systemProxy: '手动开启', explicit: 'ALL_PROXY 已配置', ingress: '本机显式代理', route: '引擎连接到本机代理端口',
      title: '已连到本机代理，最终出口未知',
      reason: '引擎把去往 ST Relay 的连接交给了本机代理。还缺少它以哪个出口连接中继的记录。',
      trace: '引擎中继会话与本机代理的 TCP 套接字已关联。缺少同一时间段到中继的匹配规则、实际出站和发送字节记录。',
      inspect: '在代理客户端按采样时间找到来自引擎的 TCP 连接，核对它到中继的目标地址、出站名称和字节增量。'
    },
    tailnet: {
      peer: 'HomeLab-Hub', context: 'M2 预览', channel: 'TS Direct', exit: 'unknown', time: '14:41:53',
      target: '203.0.113.24:41641', ip: '203.0.113.24', processPath: agentPath,
      socket: '203.0.113.24:41641 · UDP', systemProxy: '未采集', explicit: '引擎未设置 ALL_PROXY', ingress: '虚拟网卡', route: '外层目标路由指向虚拟网卡',
      title: '尾网已直连，本机出口待确认',
      reason: '两端在 Tailscale 上直接通信。Go 后台的外层 UDP 流量进入了虚拟网卡，后续出口尚无记录。',
      trace: '已关联引擎 TCP 桥会话与 tsnet 对端。当前只有外层目标路由，缺少代理客户端对这条 UDP 连接的出站记录。',
      inspect: '在代理客户端按采样时间查 SyncCat 后台进程到外层 UDP 地址的记录，核对命中规则、出站名称和字节增量。'
    }
  };
  const exitLabels = { proxied: '经代理转发', direct: '本机直出', unknown: '出口未知' };

  function copyRow(label, value) {
    return `<div class="proxy-copy"><code class="mono">${ui.esc(value)}</code>
      <button class="btn btn-sm" type="button" data-proxy-copy="${ui.esc(value)}">${label}</button></div>`;
  }

  function routeDiagram(s) {
    const relay = s.channel === 'ST Relay';
    const hops = [
      ['本机', 'Office-PC-A', s.processPath.split('\\').pop()],
      ['接入方式', s.ingress, s.ingress === '本机显式代理' ? s.socket : s.route],
      ['实际出口', exitLabels[s.exit], { proxied: '代理节点代发', direct: '本机接口', unknown: '缺少出站记录' }[s.exit]],
      [relay ? '同步中继' : '对端', relay ? s.channel : s.peer, s.target]
    ];
    return `<ol class="proxy-route" aria-label="本机发出的传输路线">${hops.map(([label, name, detail], i) =>
      `<li class="${i === 2 ? 'proxy-hop-' + s.exit : ''}"><small>${label}</small><strong>${ui.esc(name)}</strong><span class="${i === 0 || i === 3 || (i === 1 && relay) ? 'mono' : ''}">${ui.esc(detail)}</span></li>`).join('')}</ol>`;
  }

  function evidence(s) {
    const lines = [
      ['系统代理', s.systemProxy], ['应用显式代理', s.explicit],
      ['路由线索', s.route], ['联网进程', s.processPath, 'mono'], ['进程连接到', s.socket, 'mono'], ['外层目标', s.target, 'mono']
    ];
    return `<details class="proxy-evidence"><summary>查看采样依据</summary>
      <p>${ui.esc(s.trace)}</p><dl>${lines.map(([key, value, cls = '']) =>
        `<div><dt>${key}</dt><dd class="${cls}">${ui.esc(value)}</dd></div>`).join('')}</dl>
      ${s.exit === 'direct' && s.ip && s.ingress === 'TUN 接管' ? copyRow('复制已命中规则', 'IP-CIDR,' + s.ip + '/32,DIRECT,no-resolve') : ''}
    </details>`;
  }

  function directGuide(s) {
    const process = s.processPath.split('\\').pop();
    const processGuide = `<p>可对以下完整进程路径设置 DIRECT。该规则会影响 ${ui.esc(process)} 的其他连接。</p>
      ${copyRow('复制进程路径', s.processPath)}`;
    const ruleGuide = s.ip ? `<strong>在代理客户端添加目标地址规则</strong><p>在规则模式下，将 ${ui.esc(s.ip)} 设为 DIRECT，放在当前命中的通用代理规则之前。使用 mihomo 时可复制下方规则。</p>
      ${copyRow('复制地址规则', 'IP-CIDR,' + s.ip + '/32,DIRECT,no-resolve')}
      <small>这会影响本机所有应用发往该 IP 的连接。目标地址变化后需更新规则。</small>
      <details class="proxy-alternative"><summary>按联网进程配置</summary>${processGuide}</details>`
      : `<strong>核对联网进程</strong>${processGuide}`;
    return `<div class="proxy-guide" id="proxyDirectGuide" hidden>
      <ol class="proxy-steps">
        <li>${ruleGuide}</li>
        <li><strong>应用规则并重建连接</strong><p>在代理客户端保存配置，让这条同步连接重新建立，然后同步一个文件。若有显式代理设置，也要分别核对其实际行为。</p></li>
        <li><strong>核对这次传输的出口</strong><p>查找同一进程到 ${ui.esc(s.target)} 的连接，确认命中 DIRECT 且传输期间字节数增加。若仍命中代理，检查规则顺序和目标最新地址。</p></li>
      </ol></div>`;
  }

  function actions(s) {
    if (s.exit === 'direct') return `<div class="proxy-next"><h4>无需更改设置</h4><p>当前连接已从本机直出，可以保持现有设置。</p></div>`;
    if (s.exit === 'unknown') return `<div class="proxy-next"><h4>先确认代理客户端的实际出口</h4>
      <p>${ui.esc(s.inspect)}</p><p class="proxy-check-target"><span>核对目标</span> <code class="mono">${ui.esc(s.target)}</code></p>
      <p>传输期间字节增加时，DIRECT 表示本机直出，代理节点名称表示经该节点转发。查不到对应记录时保留“出口未知”。</p>
      <label><input type="checkbox" data-match-exit> 已核对时间、进程、目标和实际出站，确认传输字节增加</label>
      <div class="proxy-decisions">
        <button type="button" class="btn" disabled data-review="direct">记录为本机直出</button>
        <button type="button" class="btn" disabled data-review="proxied">记录为代理转发</button>
      </div></div>`;
    return `<div class="proxy-next"><h4>希望这条连接怎么走？</h4>
      <div class="proxy-decisions"><button type="button" class="btn" data-proxy-choice="keep" aria-pressed="false">保留当前代理</button>
        <button type="button" class="btn btn-primary" data-proxy-choice="guide" aria-controls="proxyDirectGuide" aria-expanded="false">查看直出设置</button></div>
      <p class="proxy-keep" hidden>继续使用当前代理同步，无需修改分流规则。</p>${directGuide(s)}</div>`;
  }

  function renderRecord(s) {
    return `<header class="proxy-verdict"><div><span class="proxy-channel">${ui.esc(s.peer)} <span>·</span> ${ui.esc(s.channel)}</span>
      <h3>${ui.esc(s.title)}</h3></div><small>采样 <time class="mono">${ui.esc(s.time)}</time></small></header>
      <p class="proxy-explanation">${ui.esc(s.reason)}</p>
      ${routeDiagram(s)}<div class="proxy-environment"><span>系统代理 <b>${ui.esc(s.systemProxy)}</b></span><span>应用代理 <b>${ui.esc(s.explicit)}</b></span></div>
      ${actions(s)}${evidence(s)}`;
  }

  function renderDeviceProxyPanel(host) {
    host.innerHTML = ui.panelCard({
      cls: 'device-proxy-panel', title: '本机同步线路', rightHtml: '<span class="device-caption">Windows 桌面 · 采样示例</span>',
      bodyHtml: `<div class="proxy-workspace"><div class="proxy-picker" role="group" aria-label="选择同步连接">
        ${Object.entries(records).map(([key, s]) => `<button type="button" data-connection="${key}" aria-controls="proxyRecord"><strong>${s.peer}</strong>
          <small>${s.context} · ${s.channel}</small><span class="proxy-exit" data-exit="${s.exit}">${exitLabels[s.exit]}</span></button>`).join('')}</div>
        <section class="proxy-record" id="proxyRecord" aria-label="所选连接的线路与操作"></section></div>
        <span role="status" class="proxy-feedback"></span>`
    });
    const record = host.querySelector('.proxy-record');
    const feedback = host.querySelector('[role="status"]');
    const reviews = new Map();
    let selected;
    record.addEventListener('change', event => {
      if (!event.target.matches('[data-match-exit]')) return;
      record.querySelectorAll('[data-review]').forEach(button => { button.disabled = !event.target.checked; });
    });
    function selectConnection(key) {
      if (!Object.hasOwn(records, key)) return false;
      host.querySelectorAll('[data-connection]').forEach(button => button.setAttribute('aria-pressed', String(button.dataset.connection === key)));
      selected = key;
      const original = records[key];
      const exit = reviews.get(key);
      const sample = exit ? {
        ...original, exit, title: exitLabels[exit] + '（人工核对）',
        reason: '人工结果只对应本次取样，重新取样后失效。',
        trace: '已人工核对同期连接的进程、目标、实际出站和传输字节增量。'
      } : original;
      const badge = host.querySelector('[data-connection="' + key + '"] .proxy-exit');
      badge.dataset.exit = sample.exit;
      badge.textContent = exitLabels[sample.exit] + (exit ? '（人工核对）' : '');
      record.innerHTML = renderRecord(sample) + (exit ? '<button type="button" class="btn" data-resample>重新取样</button>' : '');
      feedback.textContent = '';
      return true;
    }
    host.addEventListener('click', async event => {
      const button = event.target.closest('button');
      if (!button) return;
      if (button.dataset.connection) selectConnection(button.dataset.connection);
      if (button.dataset.review && record.querySelector('[data-match-exit]')?.checked) {
        reviews.set(selected, button.dataset.review);
        selectConnection(selected);
      }
      if (button.hasAttribute('data-resample')) {
        reviews.delete(selected);
        selectConnection(selected);
      }
      if (button.dataset.proxyChoice) {
        const guide = record.querySelector('.proxy-guide');
        const openGuide = button.dataset.proxyChoice === 'guide' && guide.hidden;
        const keep = button.dataset.proxyChoice === 'keep';
        guide.hidden = !openGuide;
        record.querySelector('[data-proxy-choice="guide"]').setAttribute('aria-expanded', String(openGuide));
        record.querySelector('[data-proxy-choice="keep"]').setAttribute('aria-pressed', String(keep));
        record.querySelector('.proxy-keep').hidden = !keep;
        feedback.textContent = '';
      }
      if (button.dataset.proxyCopy) {
        const ok = await ui.copyRawText(button.dataset.proxyCopy);
        if (button.isConnected) feedback.textContent = ok ? '已复制到剪贴板' : '复制失败，请选中文字后复制。';
      }
    });
    selectConnection('quic');
    return selectConnection;
  }

  global.deviceProxyRecords = records;
  global.renderDeviceProxyPanel = renderDeviceProxyPanel;
})(window);
