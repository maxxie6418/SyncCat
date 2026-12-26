/* M0 样例。总概览与两个系统的托盘预览共用同一份队列及运行状态。 */
(function (global) {
  const queue = [
    { status: 'running', lib: 'Eagle 资源库', libColor: 'amber', folder: 'images/', progress: 68, direction: 'upload' },
    { status: 'running', lib: '设计素材', libColor: 'purple', folder: '渲染缓存/', progress: 41, direction: 'download' },
    { status: 'pending', lib: 'syncCat', libColor: 'blue', folder: 'ob/项目/交付清单.md', direction:'download', meta: '排队中' },
    { status: 'pending', lib: '工作资料', libColor: 'green', folder: '季度报表/', meta: '排队中' },
    { status: 'done', lib: '工作资料', libColor: 'green', folder: '财务归档/', meta: '10:38' },
    { status: 'done', lib: 'syncCat', libColor: 'blue', folder: 'ob/日记/', meta: '10:32' },
    { status: 'done', lib: 'Eagle 资源库', libColor: 'amber', folder: 'thumbnails/', meta: '10:15' },
    { status: 'done', lib: '设计素材', libColor: 'purple', folder: '终稿输出/', meta: '09:54' }
  ];

  const sampleIntervalMs = 5000;
  const pastSampleCount = 12;
  // 一组示例读数，按 [下载 MB/s, 上传 MB/s, 常驻内存 MB] 排列。
  const activeReadings = [
    [42.1, 18.2, 41], [40.8, 17.6, 41], [36.5, 16.8, 40], [38.7, 18.4, 40],
    [41.9, 20.1, 41], [45.3, 19.4, 42], [44.6, 16.9, 42], [39.8, 14.7, 41],
    [36.2, 15.2, 40], [38.1, 17.1, 40], [41.4, 18.9, 41], [43.6, 20.3, 42],
    [42.7, 19.1, 41]
  ];

  function createServicePreview(initialUptime, onChange) {
    let paused = false;
    let restarting = false;
    let lastStart = null;
    const sampleOrigin = Date.now();
    let currentTick = 0;

    function readSample(tick) {
      const index = (tick % activeReadings.length + activeReadings.length) % activeReadings.length;
      const [download, upload, memory] = activeReadings[index];
      if (restarting) return { download: 0, upload: 0, memory: 24 };
      if (paused) return { download: 0, upload: 0, memory };
      return { download, upload, memory };
    }

    const past = Array.from({ length: pastSampleCount }, (_, i) => readSample(i - pastSampleCount));

    // 只在读取与切换状态时结算旧采样格。长时间关闭预览后最多补最近一分钟。
    function advanceHistory(now) {
      const nextTick = Math.floor((now - sampleOrigin) / sampleIntervalMs);
      if (nextTick <= currentTick) return;
      const count = Math.min(nextTick - currentTick, pastSampleCount);
      past.splice(0, count);
      for (let tick = nextTick - count; tick < nextTick; tick++) {
        past.push(readSample(tick));
      }
      currentTick = nextTick;
    }

    function getState() {
      const now = Date.now();
      advanceHistory(now);
      const current = readSample(currentTick);
      const samples = [...past, current];
      const minutes = lastStart === null ? null : Math.max(0, Math.floor((now - lastStart) / 60000));
      return {
        paused, restarting,
        queue: queue.map(task => {
          if (task.status !== 'running') return task;
          const arrow = task.direction === 'upload' ? '↑' : '↓';
          return { ...task, meta: `${task.progress}% · ${arrow}${current[task.direction]}M` };
        }),
        uptime: lastStart === null ? initialUptime : (minutes < 1 ? '刚刚启动' : minutes + ' 分钟'),
        download: current.download + ' MB/s',
        upload: current.upload + ' MB/s',
        memory: current.memory,
        history: {
          download: samples.map(sample => sample.download),
          upload: samples.map(sample => sample.upload),
          memory: samples.map(sample => sample.memory)
        }
      };
    }

    return {
      getState,
      togglePause() {
        if (restarting) return;
        advanceHistory(Date.now());
        paused = !paused;
        onChange(paused ? '已暂停本机同步传输' : '已恢复本机同步传输');
      },
      restart() {
        if (restarting) return;
        advanceHistory(Date.now());
        restarting = true;
        onChange('正在重启本机同步服务');
        global.setTimeout(() => {
          lastStart = Date.now();
          advanceHistory(lastStart);
          restarting = false;
          onChange(paused ? '同步服务已重启，传输保持暂停' : '同步服务已重启，正在继续队列');
        }, 1600);
      }
    };
  }

  global.createServicePreview = createServicePreview;
})(window);
