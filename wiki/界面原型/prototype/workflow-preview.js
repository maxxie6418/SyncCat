/* 首次引导与跨页面检索复用原型已有操作。 */
(function (global) {
  const ui = global.SyncCatUI;

  function createWorkflowPreview({ platform, spaces, peers, events, openView, openSpace, openPeer, openActivity, openCreate, openPairing, openTailnet }) {
    let step = 0;

    function openGuide() {
      const isDesktop = platform() === 'pc';
      const steps = [
        { title: '确认同步服务就绪', note: '查看总概览中的服务状态，服务就绪后可以创建同步空间。', action: '查看总概览', open: () => openView('overview') },
        { title: '创建一个同步空间', note: '指定真实文件所在的目录，保留原有目录结构。', action: '新建同步空间', open: openCreate },
        ...(isDesktop ? [
          { title: '允许设备配对', note: '接收方打开 10 分钟配对窗口，发起方输入完整 Device ID。', action: '管理设备配对', open: openPairing },
          { title: '接入 Tailnet', note: '需要走 Tailnet 时完成浏览器授权，再核对设备绑定。', action: '查看 Tailnet 授权', open: openTailnet }
        ] : []),
        { title: '邀请已配对设备', note: '在空间的成员区域邀请设备。对端确认后按本机的证据查看共享状态。', action: '进入同步空间', open: () => openView('spaces') }
      ];
      step = Math.min(step, steps.length - 1);
      const dialog = ui.previewDialog({ title: '首次使用引导', size: 'm', actionLabel: '下一步', bodyHtml: '<section data-guide-content></section>' });
      const primary = dialog.querySelector('.btn-primary');
      const footer = dialog.querySelector('footer');
      footer.querySelector('.btn').textContent = '跳过';
      const previous = document.createElement('button');
      previous.type = 'button';
      previous.className = 'btn';
      previous.textContent = '上一步';
      footer.insertBefore(previous, primary);
      function renderStep() {
        const item = steps[step];
        dialog.querySelector('[data-guide-content]').innerHTML = `<div class="card">
          <span class="kpi-sub mono">${step + 1} / ${steps.length}</span><h3 class="card-title">${item.title}</h3>
          <p>${item.note}</p><div><button type="button" class="btn" data-guide-open>${item.action}</button></div>
        </div>`;
        previous.disabled = step === 0;
        primary.disabled = false;
        primary.textContent = step === steps.length - 1 ? '完成引导' : '下一步';
      }
      previous.addEventListener('click', () => { step--; renderStep(); });
      primary.addEventListener('click', () => {
        if (step === steps.length - 1) { step = 0; dialog.close(); return; }
        step++;
        renderStep();
      });
      dialog.addEventListener('click', event => {
        if (!event.target.closest('[data-guide-open]')) return;
        dialog.addEventListener('close', steps[step].open, { once: true });
        dialog.close();
      });
      renderStep();
    }

    function openSearch() {
      const nav = [...document.querySelectorAll('[data-main-view]:not(.hidden)')].map(button =>
        ({ text: button.firstElementChild?.textContent.trim() || button.textContent.trim(), type: '页面', open: () => openView(button.dataset.mainView) }));
      const all = [...nav, ...spaces().map(name => ({ text: name, type: '空间', open: () => openSpace(name) })),
        ...peers().map(peer => ({ text: peer.name, type: peer.local ? '本机设备' : peer.name === peer.reported ? '设备' : '设备 · ' + peer.reported,
          id: peer.deviceId, open: () => openPeer(peer) })),
        ...[...new Map(events().map(item => [item.space + '/' + item.path, item])).values()].map(item =>
          ({ text: item.path, type: item.space + ' · 活动', open: () => openActivity(item.space, item.path) }))];
      const dialog = ui.previewDialog({ title: '快速检索', size: 'm',
        bodyHtml: '<label class="preview-field"><span>搜索空间、设备、页面或活动</span><input type="search" data-quick-query></label><div data-quick-results></div>' });
      const input = dialog.querySelector('[data-quick-query]');
      const result = dialog.querySelector('[data-quick-results]');
      let matches;
      function render() {
        const query = input.value.trim().toLowerCase();
        matches = all.filter(item => [item.text, item.type, item.id].join(' ').toLowerCase().includes(query)).slice(0, 12);
        result.innerHTML = matches.length ? `<ul class="quick-results">${matches.map((item, i) => `<li><button type="button" class="recovery-item" data-quick-result="${i}"><strong>${ui.esc(item.text)}</strong><small>${ui.esc(item.type)}</small></button></li>`).join('')}</ul>` : '<p class="records-empty">没有找到匹配项</p>';
      }
      function open(index) {
        if (!matches[index]) return;
        dialog.addEventListener('close', matches[index].open, { once: true });
        dialog.close();
      }
      input.addEventListener('input', render);
      input.addEventListener('keydown', event => {
        if (event.key !== 'Enter') return;
        event.preventDefault();
        open(0);
      });
      result.addEventListener('click', event => {
        const button = event.target.closest('[data-quick-result]');
        if (button) open(Number(button.dataset.quickResult));
      });
      render();
      input.focus();
    }

    return { openGuide, openSearch };
  }

  global.createWorkflowPreview = createWorkflowPreview;
})(window);

