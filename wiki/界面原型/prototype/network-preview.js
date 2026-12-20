/* M0 只读观测样例。每对有观测记录的设备共用一条双向链路。 */
(function (global) {
  const nodes = [
    { id: 'office-a', name: 'Office-PC-A', role: '桌面节点', status: '在线', ip: '100.84.12.9', uptime: '3 天 14 小时', lastSeen: '刚刚' },
    { id: 'hub', name: 'HomeLab-Hub', role: 'Docker 服务节点', status: '在线', ip: '100.84.12.2', uptime: '28 天 6 小时', lastSeen: '刚刚' },
    { id: 'office-b', name: 'Office-PC-B', role: '桌面节点', status: '在线', ip: '100.84.12.15', uptime: '1 天 9 小时', lastSeen: '刚刚' },
    { id: 'nas', name: 'Old-NAS', role: '原生 Syncthing', status: '待机', ip: '100.84.12.31', uptime: '19 天 11 小时', lastSeen: '刚刚' },
    { id: 'mac', name: 'Mac-mini', role: '桌面节点', status: '离线', ip: '—', uptime: '—', lastSeen: '今天 14:20' }
  ];

  const pathLabels = {
    physical: '原生同步',
    'ts-direct': 'Tailscale Direct',
    derp: 'Tailscale DERP',
    'st-relay': 'Syncthing Relay',
    offline: '离线'
  };

  // 历史事件保存完成时的传输方向与路径，即使对端之后离线也可回看。
  const completed = [
    { time: '14:28:12', from: 'office-a', to: 'hub', space: 'syncCat', file: 'ob/2026-12-02-架构日志.md', size: '42 KB', path: 'ts-direct' },
    { time: '14:22:05', from: 'office-b', to: 'office-a', space: 'syncCat', file: 'ob/工作流清单.md', size: '18 KB', path: 'physical' },
    { time: '14:15:18', from: 'office-a', to: 'office-b', space: 'Eagle 资源库', file: 'metadata.json', size: '4.2 MB', path: 'physical' },
    { time: '14:10:33', from: 'office-b', to: 'office-a', space: '工作资料', file: '季度报表/2026Q4-预算表.xlsx', size: '2.4 MB', path: 'physical' },
    { time: '13:42:19', from: 'hub', to: 'nas', space: '工作资料', file: '会议纪要/产品评审记录.docx', size: '310 KB', path: 'derp' },
    { time: '昨天 21:40', from: 'mac', to: 'office-a', space: 'syncCat', file: 'ob/每日复盘/2026-12-01.md', size: '9 KB', path: 'st-relay' }
  ];

  function samples(state, direction) {
    const values = state.history[direction].slice();
    values[values.length - 1] = state.paused || state.restarting ? 0 : parseFloat(state[direction]);
    return values;
  }

  function quietHistory() {
    return Array(13).fill(0);
  }

  function link(from, to, path, latency, connected, forwardHistory = quietHistory()) {
    return {
      from, to, path, pathLabel: pathLabels[path], latency: connected ? latency : null, connected,
      forward: forwardHistory[forwardHistory.length - 1], reverse: 0,
      forwardHistory, reverseHistory: quietHistory()
    };
  }

  function activeEvent(connection, task, time, filename, size) {
    let status = '进行中';
    if (!connection.connected) status = '等待重连';
    else if (!connection.forward) status = '已暂停';
    return {
      time, from: connection.from, to: connection.to,
      space: task.lib, file: task.folder + filename, size,
      path: connection.path, pathLabel: connection.pathLabel, status, progress: task.progress
    };
  }

  function getNetworkSnapshot(platform, pcState, hubState) {
    const pcDownload = samples(pcState, 'download');
    const pcUpload = samples(pcState, 'upload');
    const hubDownload = samples(hubState, 'download');
    // A 发出的字节只计一次。每一格同时受发送端和接收端的状态约束。
    const toHub = pcUpload.map((rate, i) => Math.min(rate, hubDownload[i]));
    const uploadLink = link('office-a', 'hub', 'ts-direct', 18, !pcState.restarting && !hubState.restarting, toHub);
    const downloadLink = link('office-b', 'office-a', 'physical', 11, !pcState.restarting, pcDownload);
    uploadLink.duration = '1 小时 12 分';
    downloadLink.duration = '35 分钟';
    uploadLink.requested = 'Tailnet 通道';
    uploadLink.pathLabel = 'TS Direct';
    downloadLink.requested = '原生通道';
    downloadLink.pathLabel = '原生 QUIC';
    // 只挂接本机对应的连接样本。传输事件与远端视角各自保留原有的观测范围。
    if (platform === 'pc') {
      for (const [connection, key] of [[uploadLink, 'tailnet'], [downloadLink, 'quic']]) {
        const record = global.deviceProxyRecords?.[key];
        if (connection.connected && record) connection.latestLocalSample = { key, record };
      }
    }
    const links = [
      uploadLink,
      downloadLink,
      { ...link('hub', 'nas', 'derp', 64, !hubState.restarting), requested: 'Tailnet 通道' },
      { ...link('hub', 'mac', 'offline', null, false), requested: '原生通道', reason: '对端离线' }
    ];
    const transfers = pcState.queue.filter(task => task.status === 'running').map(task => {
      if (task.direction === 'upload') {
        return activeEvent(uploadLink, task, '14:29:45', 'UI主视觉概念图.png', '1.8 MB');
      }
      return activeEvent(downloadLink, task, '14:29:40', '预览帧_012.png', '12.4 MB');
    });
    return {
      localId: platform === 'web' ? 'hub' : 'office-a',
      nodes: nodes.map(node => ({ ...node })), links,
      events: transfers.concat(completed.map(event => ({
        ...event, pathLabel: pathLabels[event.path], status: '已完成'
      })))
    };
  }

  global.getNetworkSnapshot = getNetworkSnapshot;
})(window);
