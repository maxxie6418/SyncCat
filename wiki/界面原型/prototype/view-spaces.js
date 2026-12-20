/* SyncCat 同步空间页面（方案 1：贴边贯通式二级目录列表栏 + 右侧独立滚动详情区） */
(function (global) {
  const ui = global.SyncCatUI;

  const SPACES_DATA = [
    {
      id: 'synccat-main-9a2f',
      name: 'syncCat',
      color: 'blue',
      pcPath: 'E:\\SyncCat',
      webPath: '/data/synccat/syncCat',
      status: '已同步',
      statusType: 'green',
      progress: 100,
      files: '12,480 项',
      size: '48.6 GB',
      lastSync: '刚刚',
      paused: false,
      mode: 'sendreceive',
      versioning: 'staggered30',
      scanMode: 'watch60',
      ignores: 3,
      subfolders: [
        { name: 'ob/', status: '已同步 · 100%', dotColor: 'var(--green)' }
      ],
      peers: [
        { name: 'HomeLab-Hub', tag: 'Docker 服务', link: 'TS Direct', linkColor: 'var(--brand)', pct: 100, rate: '已同步', last: '刚刚' },
        { name: 'Office-PC-B', tag: '', link: '原生通道', linkColor: 'var(--green)', pct: 100, rate: '已同步', last: '2 分钟前' },
        { name: 'Old-NAS', tag: '原生 ST', link: 'DERP 中继', linkColor: 'var(--amber)', pct: 100, rate: '已同步', last: '18 分钟前' },
        { name: 'Mac-mini', tag: '', link: '离线', linkColor: 'var(--text-muted)', pct: 98, rate: '待上线补齐', last: '今天 14:20' }
      ],
      history: [
        { time: '14:28:12', type: 'push', label: '推送', badge: 'blue', path: 'ob/2026-12-02-架构日志.md', peer: 'HomeLab-Hub', size: '42 KB · 成功' },
        { time: '14:22:05', type: 'pull', label: '接收', badge: 'green', path: 'ob/工作流清单.md', peer: 'Office-PC-B', size: '18 KB · 成功' },
        { time: '13:50:40', type: 'batch', label: '批量折叠', badge: 'amber', path: 'ob/attachments/ (新增 28 项)', peer: 'HomeLab-Hub', size: '14.6 MB · 成功' },
        { time: '11:15:09', type: 'push', label: '推送', badge: 'blue', path: 'SyncCat-设计备忘.md', peer: 'Old-NAS', size: '124 KB · 成功' },
        { time: '昨天 21:40', type: 'pull', label: '接收', badge: 'green', path: 'ob/每日复盘/2026-12-01.md', peer: 'Mac-mini', size: '9 KB · 成功' }
      ]
    },
    {
      id: 'eagle-lib-4c18',
      name: 'Eagle 资源库',
      color: 'amber',
      pcPath: 'D:\\EagleLibrary',
      webPath: '/data/synccat/eagle',
      status: '同步中 94%',
      statusType: 'blue',
      progress: 94,
      files: '24,610 项',
      size: '86.2 GB',
      lastSync: '传输中',
      paused: false,
      mode: 'sendreceive',
      versioning: 'simple5',
      scanMode: 'watch60',
      ignores: 2,
      subfolders: [
        { name: 'images/', status: '同步中 68%', dotColor: 'var(--brand)' }
      ],
      peers: [
        { name: 'HomeLab-Hub', tag: 'Docker 服务', link: 'TS Direct', linkColor: 'var(--brand)', pct: 94, rate: '↑ 18.2 MB/s', last: '传输中' },
        { name: 'Office-PC-B', tag: '', link: '原生通道', linkColor: 'var(--green)', pct: 100, rate: '已同步', last: '4 分钟前' },
        { name: 'Mac-mini', tag: '', link: '离线', linkColor: 'var(--text-muted)', pct: 89, rate: '离线挂起', last: '今天 14:20' }
      ],
      history: [
        { time: '14:29:45', type: 'batch', label: '批量折叠', badge: 'amber', path: 'images/ (新增 320 项)', peer: 'HomeLab-Hub', size: '68% 传输中' },
        { time: '14:15:18', type: 'push', label: '推送', badge: 'blue', path: 'metadata.json', peer: 'Office-PC-B', size: '4.2 MB · 成功' },
        { time: '13:40:02', type: 'pull', label: '接收', badge: 'green', path: 'thumbnails/UI参考图_084.webp', peer: 'Office-PC-B', size: '860 KB · 成功' },
        { time: '昨天 19:12', type: 'push', label: '推送', badge: 'blue', path: 'tags.json', peer: 'Mac-mini', size: '1.1 MB · 成功' }
      ]
    },
    {
      id: 'work-docs-7b03',
      name: '工作资料',
      color: 'green',
      pcPath: 'D:\\Work\\Docs',
      webPath: '/data/synccat/work-docs',
      status: '已同步',
      statusType: 'green',
      progress: 100,
      files: '7,420 项',
      size: '19.8 GB',
      lastSync: '18 分钟前',
      paused: false,
      mode: 'sendreceive',
      versioning: 'simple5',
      scanMode: 'watch60',
      ignores: 4,
      subfolders: [],
      peers: [
        { name: 'HomeLab-Hub', tag: 'Docker 服务', link: 'TS Direct', linkColor: 'var(--brand)', pct: 100, rate: '已同步', last: '18 分钟前' },
        { name: 'Office-PC-B', tag: '', link: '原生通道', linkColor: 'var(--green)', pct: 100, rate: '已同步', last: '18 分钟前' },
        { name: 'Old-NAS', tag: '原生 ST', link: 'DERP 中继', linkColor: 'var(--amber)', pct: 100, rate: '已同步', last: '1 小时前' },
        { name: 'Mac-mini', tag: '', link: '离线', linkColor: 'var(--text-muted)', pct: 100, rate: '已同步', last: '今天 14:20' }
      ],
      history: [
        { time: '14:10:33', type: 'pull', label: '接收', badge: 'green', path: '季度报表/2026Q4-预算表.xlsx', peer: 'Office-PC-B', size: '2.4 MB · 成功' },
        { time: '12:04:19', type: 'push', label: '推送', badge: 'blue', path: '会议纪要/产品评审记录.docx', peer: 'HomeLab-Hub', size: '310 KB · 成功' },
        { time: '10:38:01', type: 'push', label: '推送', badge: 'blue', path: '财务归档/报销清单-11月.pdf', peer: 'Old-NAS', size: '5.8 MB · 成功' },
        { time: '昨天 18:05', type: 'pull', label: '接收', badge: 'green', path: '合同模板/合作协议v3.pdf', peer: 'Office-PC-B', size: '1.9 MB · 成功' }
      ]
    },
    {
      id: 'design-assets-8e5c',
      name: '设计素材',
      color: 'purple',
      pcPath: 'E:\\SyncCat\\设计',
      webPath: '/data/synccat/design',
      status: '1 冲突',
      statusType: 'amber',
      progress: 82,
      files: '3,810 项',
      size: '31.8 GB',
      lastSync: '10:21',
      paused: false,
      mode: 'sendreceive',
      versioning: 'staggered30',
      scanMode: 'scan300',
      ignores: 1,
      subfolders: [],
      peers: [
        { name: 'HomeLab-Hub', tag: 'Docker 服务', link: 'TS Direct', linkColor: 'var(--brand)', pct: 100, rate: '已同步', last: '10:21' },
        { name: 'Office-PC-B', tag: '', link: '原生通道', linkColor: 'var(--green)', pct: 82, rate: '↓ 42.1 MB/s', last: '传输中' },
        { name: 'Old-NAS', tag: '原生 ST', link: '—', linkColor: 'var(--text-muted)', share: '邀请已发出', rate: '等待对端接受', last: '—' },
        { name: 'Mac-mini', tag: '', link: '未连接', linkColor: 'var(--text-muted)', pct: 0, share: '已接受', rate: '等待连接', last: '—' }
      ],
      history: [
        { time: '10:21:08', type: 'conflict', label: '冲突', badge: 'red', path: '标志/猫头线条对照.png', peer: 'Office-PC-B', size: '29.3 KB · 待处理' },
        { time: '10:18:40', type: 'pull', label: '接收', badge: 'green', path: '渲染缓存/预览帧_012.png', peer: 'Office-PC-B', size: '12.4 MB · 成功' },
        { time: '09:42:11', type: 'push', label: '推送', badge: 'blue', path: '组件库/Icons-v2.fig', peer: 'HomeLab-Hub', size: '28.0 MB · 成功' },
        { time: '昨天 17:30', type: 'batch', label: '批量折叠', badge: 'amber', path: '字体包/ (更新 14 项)', peer: 'HomeLab-Hub', size: '96.2 MB · 成功' }
      ]
    }
  ];

  const COLOR_MAP = {
    blue: 'var(--brand)',
    green: 'var(--green)',
    amber: 'var(--amber)',
    purple: 'var(--purple)'
  };

  const PAIRED_DEVICES = ['Office-PC-B', 'HomeLab-Hub', 'Old-NAS', 'Mac-mini'];
  const SPACE_INVITATION = { name: '交接清单', id: 'handoff-notes-3d2e', from: 'Office-PC-B', time: '14:24' };

  function localDirectoryField(path) {
    return `<div class="preview-field-row">
      <label class="preview-field"><span>本机目录</span><input name="directory" type="text" required class="mono" value="${ui.esc(path)}"></label>
    </div>`;
  }

  function syncModeField(joining = false) {
    return `<label class="preview-field"><span>同步模式</span><select name="mode"><option value="sendreceive">双向同步</option>${joining ? '<option value="receiveonly">固定只读接收</option>' : ''}</select></label>`;
  }

  function renderSpacesPage(containerId, { activityPreview, openBrowser, openActivity, openConflict, openDevice, onInvitationChange } = {}) {
    const host = document.getElementById(containerId);
    if (!host) return { setPlatform() {}, openCreate() {}, getInvitationNotice: () => null, focusIncomingInvitation() {} };

    let activeId = SPACES_DATA[0].id;
    let platform = 'pc';
    let historyFilter = 'all';
    const linkInvites = new Map();
    const previewIncomingLink = 'https://synccat.example/join?invite=preview-incoming';
    let linkIssueCount = 0;
    let previewLinkUsed = false;
    let searchQuery = '';
    let invitationPending = true;
    const pairedDevices = [...PAIRED_DEVICES];
    const peerKey = name => platform === 'web' && name === 'HomeLab-Hub' ? 'Office-PC-A' : name;
    let displayName = key => key;
    const peerName = name => displayName(peerKey(name));
    const stoppedShares = new Map();
    const resolvedConflicts = { pc: new Set(), web: new Set() };
    const pendingConflict = record => record.type === 'conflict' && !resolvedConflicts[platform].has(record);

    function spaceBadge(space) {
      if (space.paused) return ui.statusBadge('已暂停', 'gray');
      if (space.status.includes('冲突') && !space.history.some(pendingConflict)) {
        return ui.statusBadge(space.progress === 100 ? '已同步' : '同步中', space.progress === 100 ? 'green' : 'blue');
      }
      return ui.statusBadge(space.status, space.statusType);
    }

    function getActiveSpace() {
      return SPACES_DATA.find(s => s.id === activeId) || SPACES_DATA[0];
    }

    function openCreate() {
      ui.previewAction({
        title: '新建同步空间',
        actionLabel: '创建空间',
        bodyHtml: '<label class="preview-field"><span>空间名称</span><input name="name" required type="text" value="项目资料"></label>' +
          localDirectoryField(platform === 'web' ? '/data/synccat/project' : 'D:\\SyncCat\\项目资料') + syncModeField() +
          '<p class="preview-note">创建后可将空间分享给已配对设备。</p>'
      }, form => {
        const alphabet = 'abcdefghijklmnopqrstuvwxyz234567';
        const id = 'sp-' + [...crypto.getRandomValues(new Uint8Array(12))].map(value => alphabet[value & 31]).join('');
        addSpace(id, form.elements.name.value.trim(), form.elements.directory.value.trim());
      });
    }

    function addSpace(id, name, path, joined = false, mode = 'sendreceive') {
      const pathKey = platform === 'web' ? 'webPath' : 'pcPath';
      const existing = SPACES_DATA.find(space => space[pathKey]?.toLowerCase() === path.toLowerCase());
      if (existing) { selectSpace(existing.id); ui.pushToast('已打开当前目录对应的已有空间'); return; }
      SPACES_DATA.push({
        id, name, joined, color: 'blue', pcPath: path, webPath: path,
        status: '等待同步', statusType: 'gray', progress: 0, files: '0 项', size: '0 B', lastSync: '—',
        mode, versioning: 'staggered30', scanMode: 'watch60', ignores: 0, subfolders: [], history: [],
        peers: joined ? [{ name: SPACE_INVITATION.from, share: '已接受 · 等待连接', link: '等待连接', rate: '未知', last: '—' }] : []
      });
      selectSpace(id);
    }

    function openInvite() {
      const space = getActiveSpace();
      const available = pairedDevices.filter(name => !space.peers.some(peer => peer.name === name));
      const options = {
        title: '邀请设备加入空间',
        actionLabel: available.length ? '发出邀请' : undefined,
        size: 's',
        bodyHtml: `<p class="preview-note">同步空间 · ${ui.esc(space.name)}</p>` + (available.length
          ? `<label class="preview-field"><span>已配对设备</span><select name="peer">
              ${available.map(name => `<option value="${ui.esc(name)}">${ui.esc(peerName(name))}</option>`).join('')}
            </select></label>`
          : '<p class="preview-note">已配对设备都已加入该空间或已收到邀请。</p>')
      };
      if (!available.length) { ui.previewDialog(options); return; }
      ui.previewAction(options, form => {
        space.peers.push({ name: form.elements.peer.value, share: '邀请已发出', link: '—', rate: '等待对端接受', last: '—' });
        refreshDetailOnly();
      });
    }

    function openLinkSettings() {
      const space = getActiveSpace();
      let view = 'edit';
      const dialog = ui.previewAction({
        title: '空间邀请链接', size: 'm', actionLabel: '生成并复制',
        bodyHtml: `<p class="preview-note">${ui.esc(space.name)} · 15 分钟内可供一台设备加入。重新生成将替换未使用的旧链接。</p>
          <div data-link-edit>
          <label class="preview-field"><span>同步模式</span><select name="mode"><option value="sendreceive">双向同步</option><option value="receiveonly">接收端仅接收</option></select></label>
          <label class="preview-field"><span>邀请口令（可选）</span><input type="password" name="password" inputmode="numeric" pattern="[0-9]{4,12}" maxlength="12" placeholder="4 至 12 位数字" /></label>
          <label class="preview-field"><span>接收方 Docker 管理地址（可选）</span><input type="url" name="receiveAt" /></label></div>
          <p class="kpi-sub" role="status" data-link-status></p>
          <div data-link-result hidden><label class="preview-field"><span>已生成的示例链接</span><input name="issued" readonly /></label></div>`
      }, form => {
        if (view === 'revoke') {
          linkInvites.delete(space.id);
          form.elements.issued.value = '';
          form.elements.password.value = '';
          show('edit', '此空间已无未使用的邀请链接。');
          return false;
        }
        if (view === 'edit') {
          const address = form.elements.receiveAt.value.trim();
          const target = address ? new URL(address) : null;
          if (target && (target.protocol !== 'https:' && !(target.protocol === 'http:' && ['localhost', '127.0.0.1', '[::1]'].includes(target.hostname))
            || target.pathname !== '/' || target.username || target.password || target.search || target.hash)) {
            show('edit', '请填写接收方 Docker 管理端的源地址。');
            return false;
          }
          const url = (target ? target.origin + '/#join=' : 'synccat://join/') + encodeURIComponent(`preview-${space.id}-${++linkIssueCount}`);
          const mode = form.elements.mode.value, password = form.elements.password.value;
          linkInvites.set(space.id, { url, name: space.name, mode, password, active: true });
          form.elements.issued.value = url;
          form.elements.password.value = '';
          show('result', (mode === 'receiveonly' ? '接收端仅接收' : '双向同步') + (password ? ' · 已设口令' : ' · 无口令'));
        }
        ui.copyRawText(form.elements.issued.value, '已复制示例邀请链接');
        return false;
      });
      const footer = dialog.querySelector('footer');
      const primary = footer.querySelector('.btn-primary');
      const revoke = Object.assign(document.createElement('button'), { type: 'button', className: 'btn', textContent: '撤销未使用链接' });
      const reset = Object.assign(document.createElement('button'), { type: 'button', className: 'btn', textContent: '重新设置', hidden: true });
      primary.before(revoke, reset);
      revoke.addEventListener('click', () => show('revoke', '撤销未使用链接？已加入的设备不受影响。'));
      reset.addEventListener('click', () => show('edit', ''));
      function show(next, status) {
        view = next;
        const edit = dialog.querySelector('[data-link-edit]');
        edit.hidden = next !== 'edit';
        edit.querySelectorAll('input,select').forEach(input => { input.disabled = edit.hidden; });
        dialog.querySelector('[data-link-result]').hidden = next !== 'result';
        dialog.querySelector('[data-link-status]').textContent = status;
        revoke.hidden = next === 'revoke';
        reset.hidden = next !== 'result';
        primary.textContent = { edit: '生成并复制', revoke: '确认撤销', result: '再次复制' }[next];
      }
    }

    function openJoinLink() {
      ui.previewAction({
        title: '通过链接加入', size: 'm', actionLabel: '查看邀请',
        bodyHtml: `<label class="preview-field"><span>邀请链接</span><input type="url" required name="invite" value="${previewIncomingLink}" /></label>
          <p class="kpi-sub" role="status" data-invite-error></p>`
      }, (form, dialog) => {
        const url = form.elements.invite.value.trim();
        const entry = url === previewIncomingLink ? { name: '交接清单', mode: 'sendreceive', password: '2468', active: !previewLinkUsed }
          : Array.from(linkInvites.values()).find(item => item.url === url);
        if (!entry?.active) {
          form.querySelector('[data-invite-error]').textContent = '此邀请链接不可用或已撤销。';
          return false;
        }
        const directoryField = platform === 'web'
          ? '<label class="preview-field"><span>存储位置</span><select name="storage"><option value="/spaces/">默认存储</option><option value="/nas-spaces/">NAS 存储</option></select></label>' +
            '<label class="preview-field"><span>服务器目录名</span><input name="directory" value="交接清单" maxlength="120" required /></label>'
          : localDirectoryField('D:\\SyncCat\\交接清单');
        dialog.addEventListener('close', () => ui.previewAction({
          title: '确认加入空间', size: 'm', actionLabel: '确认加入',
          bodyHtml: `<p class="preview-note">${ui.esc(entry.name)} · ${entry.mode === 'receiveonly' ? '接收端仅接收' : '双向同步'}</p>
            ${entry.password ? '<label class="preview-field"><span>邀请口令</span><input name="password" type="password" inputmode="numeric" required /></label>' : ''}
            ${url === previewIncomingLink ? '<p class="kpi-sub">示例口令 2468</p>' : ''}
            ${directoryField}<p class="kpi-sub" role="status" data-invite-error></p>`
        }, joining => {
          if (entry.password && joining.elements.password.value !== entry.password) {
            joining.querySelector('[data-invite-error]').textContent = '邀请口令不正确。';
            return false;
          }
          if (url === previewIncomingLink) previewLinkUsed = true;
          else entry.active = false;
          const directory = (joining.elements.storage?.value || '') + joining.elements.directory.value.trim();
          addSpace('link-preview-' + Date.now(), entry.name, directory, true, entry.mode);
        }), { once: true });
      });
    }

    function openIncomingInvitation(accept) {
      const invitation = SPACE_INVITATION;
      const description = `<p class="preview-note">${ui.esc(invitation.from)} · ${ui.esc(invitation.name)}<br>
        Folder ID <span class="mono">${ui.esc(invitation.id)}</span></p>`;
      ui.previewAction(accept ? {
        title: '接受空间分享',
        actionLabel: '接受并加入',
        bodyHtml: description + localDirectoryField('D:\\SyncCat\\交接清单') + syncModeField(true) +
          '<label class="preview-field"><span>目录状态样例</span><select name="directoryState"><option value="empty">新建或空目录</option><option value="nonempty">已有文件</option></select></label><p class="kpi-sub" data-directory-error role="status"></p>'
      } : {
        title: '拒绝空间分享',
        actionLabel: '确认拒绝',
        size: 's',
        bodyHtml: description + '<p class="preview-note">本机会持续忽略该设备对同一空间的邀请。仅想稍后处理，请取消。</p>'
      }, form => {
        if (accept && form.elements.directoryState.value !== 'empty') {
          form.querySelector('[data-directory-error]').textContent = '此目录已有文件，请改选新建或空目录。';
          return false;
        }
        if (accept) addSpace(invitation.id, invitation.name, form.elements.directory.value.trim(), true, form.elements.mode.value);
        invitationPending = false;
        host.querySelector('#spaceIncoming').classList.add('hidden');
        onInvitationChange?.();
      });
    }

    function stopSharing(space, name) {
      const peer = space.peers.find(item => item.name === name);
      const title = peer.share === '邀请已发出' ? '撤回邀请' : '停止分享';
      ui.previewAction({
        title, size: 's', actionLabel: title,
        bodyHtml: `<p>${ui.esc(space.name)} · ${ui.esc(peerName(name))}</p><p>双方已有的文件及其他设备的共享关系继续保留。</p>`
      }, () => {
        space.peers.splice(space.peers.indexOf(peer), 1);
        stoppedShares.set(space.id, `${title}完成 · ${peerName(name)}`);
        refreshDetailOnly();
      });
    }

    function openVerification() {
      const space = getActiveSpace();
      const dialog = ui.previewDialog({ title: '同步检测', size: 'm',
        bodyHtml: `<p><strong>${ui.esc(space.name)}</strong> · 切换设备前核验整个空间</p>
          <label class="preview-field"><span>目标设备</span><select data-verify-target>${space.peers.map(({ name }) => `<option value="${ui.esc(name)}">${ui.esc(peerName(name))}</option>`).join('')}</select></label>
          <div data-verify-result role="status"></div>
          <p class="preview-note">样例仅展示对端索引及近期可见冲突，单个文件是否落盘仍需另行核对。</p>` });
      const target = dialog.querySelector('[data-verify-target]');
      const update = () => {
        const peer = space.peers.find(item => item.name === target.value);
        const stale = !peer || peer.link === '离线' || peer.link === '未连接' || peer.pct == null;
        const conflicts = space.history.some(pendingConflict);
        const state = peer?.share === '邀请已发出' ? ['仍在等待', 'amber', '请在目标设备上接受分享。']
          : stale ? ['证据不足', 'gray', '目标离线或缺少可确认的观测，连通后可重试。']
          : conflicts || spPending(peer) ? ['仍在等待', 'amber', '当前仍有同步项或冲突需要处理。']
            : ['对端索引已追平', 'green', '本次观测没有待同步或待删除项。'];
        dialog.querySelector('[data-verify-result]').innerHTML = `<div class="card">${ui.statusBadge(state[0], state[1])}<span>${state[2]}</span>${peer?.last ? `<span class="kpi-sub">最近观测 · ${ui.esc(peer.last)}</span>` : ''}</div>`;
      };
      const spPending = peer => peer.pct < 100 || space.paused || space.progress < 100;
      target.addEventListener('change', update);
      update();
    }

    function buildMasterListRowsHtml() {
      const q = searchQuery.trim().toLowerCase();
      const filtered = SPACES_DATA.filter(item => {
        if (!q) return true;
        const p = platform === 'web' ? item.webPath : item.pcPath;
        return item.name.toLowerCase().includes(q) || p.toLowerCase().includes(q);
      });

      if (!filtered.length) {
        return `<div class="kpi-sub" style="padding:20px 14px;text-align:center;">未匹配到相关同步文件夹</div>`;
      }

      return filtered.map(item => {
        const isActive = item.id === activeId;
        const itemPath = platform === 'web' ? item.webPath : item.pcPath;
        const badge = spaceBadge(item);
        const accent = COLOR_MAP[item.color] || 'var(--brand)';

        const subDockHtml = item.subfolders.length ? `
          <div class="space-sub-dock">
            ${item.subfolders.map(sub => `
              <div class="space-sub-row">
                <div class="space-sub-left">
                  <span class="space-sub-glyph">└</span>
                  <span class="tnc-dot" style="background:${sub.dotColor};width:6px;height:6px;"></span>
                  <span class="space-sub-name">${ui.esc(sub.name)}</span>
                  <span class="kpi-sub">${ui.esc(sub.status)}</span>
                </div>
                <button type="button" class="icon-btn-xs" data-sub-scan="${ui.esc(item.name)}/${ui.esc(sub.name)}" data-tip="局部快扫此子目录（切换设备前核验）" aria-label="快扫子目录">
                  ${ui.icons.sync}
                </button>
              </div>`).join('')}
          </div>` : '';

        return `
          <div class="space-list-row ${isActive ? 'active' : ''}">
            <button type="button" class="space-item-btn" data-space-id="${ui.esc(item.id)}">
              <div class="space-item-top">
                <div class="space-item-name">
                  <span class="space-row-ico" style="color:${accent};display:inline-flex;">${ui.icons.folderOpen}</span>
                  <span style="white-space:nowrap;overflow:hidden;text-overflow:ellipsis;">${ui.esc(item.name)}</span>
                </div>
                ${badge}
              </div>
              <div class="space-item-meta">
                <span class="space-item-path">${ui.esc(itemPath)}</span>
                <span class="mono" style="flex-shrink:0;">${ui.esc(item.files)} · ${ui.esc(item.size)}</span>
              </div>
              <div class="space-item-bar">${ui.progressBar(item.progress, item.progress === 100)}</div>
            </button>
            ${subDockHtml}
          </div>`;
      }).join('');
    }

    function buildDetailPaneHtml() {
      const sp = getActiveSpace();
      const localPath = platform === 'web' ? sp.webPath : sp.pcPath;
      const statusBadge = spaceBadge(sp);

      const openBtnTip = '在内容浏览中打开此空间';
      const detailHeaderHtml = `
        <div class="page-header">
          <div class="page-title-wrap">
            <span class="legend-dot" style="background:${COLOR_MAP[sp.color] || 'var(--brand)'};width:9px;height:9px;margin:0;"></span>
            <h1 class="page-title">${ui.esc(sp.name)}</h1>
            ${statusBadge}
          </div>
          <div class="header-actions">
            ${ui.iconBtn({ icon: 'sync', label: '扫描此空间', tip: '立即扫描当前空间本地变更', id: 'btnSpaceScan' })}
            ${ui.iconBtn({ icon: 'folderOpen', label: '浏览空间', tip: openBtnTip, id: 'btnSpaceBrowse' })}
            ${ui.iconBtn({ icon: sp.paused ? 'play' : 'pause', id: 'btnSpacePause', label: sp.paused ? '恢复同步' : '暂停同步', tip: sp.paused ? '恢复此空间同步' : '暂停此空间同步' })}
          </div>
        </div>`;

      const detailCardHtml = ui.panelCard({
        title: '空间详情',
        bodyHtml: `
          <div class="kv-grid-4">
            <div class="kv-cell">
              <span class="kv-cell-label">${platform === 'web' ? '容器映射路径' : '本地路径'}（点击复制）</span>
              <span class="kv-cell-val mono kv-copyable" data-copy-val="${ui.esc(localPath)}" data-copy-label="空间路径" title="${ui.esc(localPath)}">${ui.esc(localPath)}</span>
            </div>
            <div class="kv-cell">
              <span class="kv-cell-label">Folder ID（点击复制）</span>
              <span class="kv-cell-val mono kv-copyable" data-copy-val="${ui.esc(sp.id)}" data-copy-label="Folder ID">${ui.esc(sp.id)}</span>
            </div>
            <div class="kv-cell">
              <span class="kv-cell-label">目录规模</span>
              <span class="kv-cell-val mono">${ui.esc(sp.files)} · ${ui.esc(sp.size)}</span>
            </div>
            <div class="kv-cell">
              <span class="kv-cell-label">当前进度 · 最近同步 ${ui.esc(sp.lastSync)}</span>
              <div style="display:flex;align-items:center;gap:8px;margin-top:2px;">
                <div style="flex:1;">${ui.progressBar(sp.progress, sp.progress === 100)}</div>
                <span class="mono" style="font-size:11.5px;font-weight:650;">${sp.progress}%</span>
              </div>
            </div>
          </div>`
      });

      function progressLabel(peer) {
        if (peer.link === '离线' || peer.link === '未连接') return '待核对';
        if (peer.pct == null) return '等待接受';
        if (sp.paused) return '已暂停';
        return peer.pct === 100 && sp.progress === 100 ? '已追平' : '同步中';
      }
      const peersRowsHtml = sp.peers.map(p => `
        <tr>
          <td>
            <button type="button" class="btn btn-sm" data-share-peer="${ui.esc(peerKey(p.name))}">${ui.esc(peerName(p.name))}</button>
            ${p.tag && peerKey(p.name) === p.name ? ` <span class="badge badge-gray" style="font-size:10px;padding:1px 6px;">${ui.esc(p.tag)}</span>` : ''}
          </td>
          <td>${ui.statusBadge(p.share || '已共享', p.share === '邀请已发出' ? 'amber' : 'green')}
            <button type="button" class="btn btn-sm" data-stop-share="${ui.esc(p.name)}">${p.share === '邀请已发出' ? '撤回邀请' : '停止分享'}</button></td>
          <td>
            <span style="display:inline-flex;align-items:center;gap:6px;">
              <span class="legend-dot" style="background:${p.linkColor};margin:0;"></span>
              <span>${ui.esc(p.link)}</span>
            </span>
          </td>
          <td style="min-width:130px;">
            <div style="display:flex;align-items:center;gap:7px;">
              ${p.pct == null ? '' : `<div style="flex:1;" title="${p.pct}%">${ui.progressBar(p.pct, progressLabel(p) === '已追平')}</div>
                ${platform === 'pc' ? `<span class="kpi-sub mono">${p.pct}%</span>` : ''}`}
              <span class="kpi-sub mono" style="text-align:right;">${progressLabel(p)}</span>
            </div>
          </td>
          <td class="kpi-sub mono">${p.link === '离线' || p.link === '未连接' ? '最近观测 · ' : ''}${ui.esc(p.last)}</td>
        </tr>`).join('');

      const preview = activityPreview(platform);
      const types = { add: '新增', modify: '修改', delete: '删除', transfer: '完成', conflict: '冲突', archive: '归档', restore: '恢复' };
      const historyType = item => item.type === 'resolved' ? 'conflict' : item.type;
      const filteredHistory = preview.events.filter(item => item.space === sp.name &&
        (historyFilter === 'all' || historyType(item) === historyFilter))
        .sort((a, b) => b.at.localeCompare(a.at)).slice(0, 5);
      const pending = preview.getPendingConflicts();
      const historyRowsHtml = filteredHistory.length
        ? filteredHistory.map(h => {
          const conflict = h.type === 'conflict' && pending.some(file => file.id === h.fileId);
          return `<tr>
            <td class="kpi-sub mono" style="white-space:nowrap;">${ui.esc(h.at.slice(5, 16).replace('T', ' '))}</td>
            <td>${ui.esc(types[historyType(h)])}</td>
            <td style="max-width:240px;overflow-wrap:anywhere;"><button type="button" class="btn btn-sm" data-space-event="${ui.esc(h.path)}" data-type="${historyType(h)}">${ui.esc(h.path)}</button></td>
            <td class="kpi-sub">${ui.esc(h.device ? displayName(h.device) : '未知')}</td>
            <td class="kpi-sub">${conflict ? `<button type="button" class="btn btn-sm" data-space-conflict="${ui.esc(h.path)}">查看冲突</button>` : ui.esc(h.summary || '已记录')}</td>
          </tr>`;
        }).join('')
        : '<tr><td colspan="5" class="kpi-sub" style="text-align:center;padding:14px 6px;">暂无符合条件的活动</td></tr>';

      const syncInfoCardHtml = ui.panelCard({
        title: '同步信息',
        tip: '查看共享此空间的设备连接状态与已观测的文件活动记录。同目录的短时批量变动会合并显示。',
        rightHtml: `<div class="header-actions">${sp.peers.length ? '<button type="button" class="btn btn-sm" id="btnSpaceVerify">同步检测</button>' : ''}
          <button type="button" class="btn btn-sm" id="btnSpaceInvite">邀请设备</button>
          <button type="button" class="btn btn-sm" id="btnSpaceLink">邀请链接</button></div>`,
        bodyHtml: `
          <div class="tbl-scroll">
            <table>
              <thead><tr><th>关联设备</th><th>分享状态</th><th>连接方式</th><th>对端进度</th><th>最近观测</th></tr></thead>
              <tbody>${peersRowsHtml}</tbody>
            </table>
          </div>
          ${stoppedShares.has(sp.id) ? `<p class="kpi-sub" role="status">${ui.esc(stoppedShares.get(sp.id))}</p>` : ''}
          <div class="state-divider"></div>
          <div class="subsec-head">
            <span class="subsec-title">文件活动记录 <span class="kpi-sub mono">(最近 ${filteredHistory.length} 条)</span></span>
            <div class="header-actions">
              <select class="select-sm" aria-label="筛选当前空间活动" data-history-filter>
                ${Object.entries({ all: '全部类型', ...types }).map(([id, label]) => `<option value="${id}" ${id === historyFilter ? 'selected' : ''}>${label}</option>`).join('')}
              </select>
              <button type="button" class="btn btn-sm" data-space-activity>查看日志</button>
            </div>
          </div>
          <div class="history-scroll tbl-scroll">
            <table>
              <thead><tr><th style="width:92px;">时间</th><th style="width:76px;">操作</th><th>文件 / 目录路径</th><th style="width:105px;">对端设备</th><th style="width:110px;">体积 / 结果</th></tr></thead>
              <tbody>${historyRowsHtml}</tbody>
            </table>
          </div>`
      });

      const settingsCardHtml = ui.panelCard({
        title: '基础设置',
        rightHtml: platform === 'web' ? '<span class="kpi-sub">修改即生效</span>' : '',
        bodyHtml: `
          <div class="setting-list">
            <div class="setting-row">
              <div class="setting-info">
                <span class="setting-name">同步模式</span>
                <span class="setting-desc">控制本机目录与远端节点的读写方向</span>
              </div>
              <select class="select-sm" data-setting="mode">
                <option value="sendreceive" ${sp.mode === 'sendreceive' ? 'selected' : ''}>双向同步 (发送与接收)</option>
                <option value="sendonly" ${sp.mode === 'sendonly' ? 'selected' : ''}>仅发送 (本地作为主副本)</option>
                ${sp.joined ? `<option value="receiveonly" ${sp.mode === 'receiveonly' ? 'selected' : ''}>固定只读接收</option>` : ''}
              </select>
            </div>
            <div class="setting-row">
              <div class="setting-info">
                <span class="setting-name">历史版本保留 <span class="tip-icon" style="width:14px;height:14px;font-size:9px;" data-tip="封装 Syncthing File Versioning，防止误删或覆盖。">?</span></span>
                <span class="setting-desc">远端覆盖或删除文件时在本机留存旧版本</span>
              </div>
              <select class="select-sm" data-setting="versioning">
                <option value="simple5" ${sp.versioning === 'simple5' ? 'selected' : ''}>简洁保留 (最近 5 个版本)</option>
                <option value="staggered30" ${sp.versioning === 'staggered30' ? 'selected' : ''}>阶段清理 (保留 30 天)</option>
                <option value="none" ${sp.versioning === 'none' ? 'selected' : ''}>关闭版本保留</option>
              </select>
            </div>
            <div class="setting-row">
              <div class="setting-info">
                <span class="setting-name">扫描与监听策略</span>
                <span class="setting-desc">文件系统监听与后台全盘扫描兜底频率</span>
              </div>
              <select class="select-sm" data-setting="scanMode">
                <option value="watch60" ${sp.scanMode === 'watch60' ? 'selected' : ''}>实时监听 + 每 60s 校验</option>
                <option value="scan300" ${sp.scanMode === 'scan300' ? 'selected' : ''}>实时监听 + 每 5 分钟校验</option>
                <option value="manual" ${sp.scanMode === 'manual' ? 'selected' : ''}>仅手动触发扫描</option>
              </select>
            </div>
            <div class="setting-row">
              <div class="setting-info">
                <span class="setting-name">忽略规则 (.stignore)</span>
                <span class="setting-desc">排除临时文件或缓存目录，避免无效同步</span>
              </div>
              <button type="button" class="btn btn-sm" id="btnSpaceIgnoreRules">已配置 ${sp.ignores} 条</button>
            </div>
          </div>`
      });

      return `${detailHeaderHtml}<div class="spaces-col-stack">${detailCardHtml}${syncInfoCardHtml}${settingsCardHtml}</div>`;
    }

    function selectSpace(id) {
      activeId = id;
      historyFilter = 'all';
      refreshListAndDetail();
      host.querySelector('#spacesDetailPane').scrollTop = 0;
    }

    function bindListEvents() {
      const listEl = host.querySelector('#spaceListScroll');
      if (!listEl) return;
      listEl.querySelectorAll('[data-space-id]').forEach(btn => {
        btn.addEventListener('click', () => selectSpace(btn.dataset.spaceId));
      });
      listEl.querySelectorAll('[data-sub-scan]').forEach(btn => {
        btn.addEventListener('click', (e) => {
          e.stopPropagation();
          ui.pushToast(`已触发子目录局部快扫：${btn.dataset.subScan}`);
        });
      });
    }

    function bindDetailEvents() {
      const detailEl = host.querySelector('#spacesDetailPane');
      if (!detailEl) return;
      detailEl.querySelector('#btnSpaceScan')?.addEventListener('click', () => {
        ui.pushToast(`已触发「${getActiveSpace().name}」增量扫描`);
      });
      detailEl.querySelector('#btnSpaceIgnoreRules')?.addEventListener('click', () => {
        const space = getActiveSpace();
        ui.pushToast(`「${space.name}」当前生效 ${space.ignores} 条 .stignore 忽略规则`);
      });

      detailEl.querySelector('[data-history-filter]')?.addEventListener('change', event => {
        historyFilter = event.target.value;
        refreshDetailOnly();
      });
      detailEl.querySelectorAll('[data-space-event]').forEach(button => {
        button.addEventListener('click', () => openActivity?.(getActiveSpace().name, button.dataset.spaceEvent, button.dataset.type));
      });

      detailEl.querySelectorAll('[data-copy-val]').forEach(el => {
        el.addEventListener('click', () => {
          ui.copyRawText(el.dataset.copyVal, `已复制${el.dataset.copyLabel}：${el.dataset.copyVal}`);
        });
      });

      const pauseBtn = detailEl.querySelector('#btnSpacePause');
      if (pauseBtn) {
        if (getActiveSpace().paused) pauseBtn.classList.add('paused');
        pauseBtn.addEventListener('click', () => {
          const sp = getActiveSpace();
          if (platform === 'web') {
            sp.paused = !sp.paused;
            ui.pushToast(sp.paused ? `已暂停同步空间「${sp.name}」` : `已恢复同步空间「${sp.name}」`);
            refreshListAndDetail();
            return;
          }
          const resume = sp.paused;
          ui.previewDialog({
            title: resume ? '恢复空间同步' : '暂停空间同步',
            actionLabel: resume ? '恢复同步' : '暂停同步',
            size: 's',
            bodyHtml: `<p class="preview-note">${resume ? '恢复' : '暂停'}「${ui.esc(sp.name)}」的同步。其他空间继续运行。</p>`
          });
        });
      }

      detailEl.querySelector('#btnSpaceInvite')?.addEventListener('click', openInvite);
      detailEl.querySelector('#btnSpaceLink')?.addEventListener('click', openLinkSettings);
      detailEl.querySelector('#btnSpaceBrowse')?.addEventListener('click', () => openBrowser?.(getActiveSpace().name));
      detailEl.querySelector('#btnSpaceVerify')?.addEventListener('click', openVerification);
      detailEl.querySelectorAll('[data-share-peer]').forEach(button => {
        button.addEventListener('click', () => openDevice?.(button.dataset.sharePeer));
      });
      detailEl.querySelector('[data-space-activity]')?.addEventListener('click', () => openActivity?.(getActiveSpace().name, '', historyFilter === 'all' ? '' : historyFilter));
      detailEl.querySelectorAll('[data-stop-share]').forEach(button => {
        button.addEventListener('click', () => stopSharing(getActiveSpace(), button.dataset.stopShare));
      });
      detailEl.querySelectorAll('[data-space-conflict]').forEach(button => {
        button.addEventListener('click', () => openConflict?.(getActiveSpace().name, button.dataset.spaceConflict));
      });
      detailEl.querySelectorAll('[data-setting]').forEach(sel => {
        sel.addEventListener('change', () => {
          const sp = getActiveSpace();
          if (sel.dataset.setting === 'mode' && (sp.mode === 'receiveonly' || sel.value === 'receiveonly')) {
            const mode = sel.value;
            sel.value = sp.mode;
            if (mode === sp.mode) return;
            ui.previewAction({
              title: '解除后重新加入', actionLabel: '确认重新加入',
              bodyHtml: `<p>保留当前原文件，以相同共享关系选择一个空目录重新加入。</p>
                ${localDirectoryField((platform === 'web' ? sp.webPath : sp.pcPath) + '-重新加入')}
                <p>新模式 · ${mode === 'receiveonly' ? '固定只读接收' : '双向同步或仅发送'}</p>`
            }, form => {
              const next = form.elements.directory.value.trim();
              const key = platform === 'web' ? 'webPath' : 'pcPath';
              if (!next || SPACES_DATA.some(space => space[key] === next)) {
                ui.pushToast('请选择另一个空目录');
                return false;
              }
              sp[key] = next;
              sp.mode = mode;
              refreshDetailOnly();
            });
            return;
          }
          sp[sel.dataset.setting] = sel.value;
          const label = sel.options[sel.selectedIndex].textContent;
          ui.pushToast(`「${sp.name}」已更新设置：${label}`);
        });
      });
    }

    function refreshListOnly() {
      const rows = host.querySelector('#spaceListRows');
      if (!rows) return;
      rows.innerHTML = buildMasterListRowsHtml();
      bindListEvents();
    }

    function refreshDetailOnly() {
      const detailEl = host.querySelector('#spacesDetailPane');
      if (!detailEl) return;
      detailEl.innerHTML = buildDetailPaneHtml();
      bindDetailEvents();
    }

    function refreshListAndDetail() {
      refreshListOnly();
      refreshDetailOnly();
    }

    function renderShell() {
      const syncedCount = SPACES_DATA.filter(s => !s.paused && s.progress === 100).length;
      host.innerHTML = `
        <div class="spaces-split">
          <aside class="spaces-master-col">
            <div class="spaces-master-top">
              <div class="spaces-master-title-row">
                <div class="page-title-wrap">
                  <h1 class="page-title" style="font-size:15px;">同步文件夹</h1>
                  <span class="tip-icon" data-tip="左侧为所有已加入同步的文件夹，个别重点关注子目录内嵌于所属空间下；点击查看右侧详情与文件活动记录。">?</span>
                </div>
                <div class="header-actions">
                  ${ui.iconBtn({ icon: 'sync', label: '扫描全部空间', tip: '扫描全部空间并触发更新队列', onClick: "SyncCatUI.pushToast('已扫描全部同步空间，差异已加入队列')" })}
                  ${ui.iconBtn({ icon: 'plus', label: '新建同步空间', tip: '添加一个新的同步空间', primary: true, id: 'btnSpaceCreate' })}
                </div>
              </div>
              <div class="search-box">
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/></svg>
                <input type="text" class="search-input" id="spaceSearchInput" placeholder="搜索空间名称或路径..." value="${ui.esc(searchQuery)}" />
              </div>
              <button type="button" class="btn btn-sm" id="btnSpaceJoinLink">通过链接加入</button>
            </div>
            <div class="space-list-scroll" id="spaceListScroll">
              <div class="space-list-content">
                <div id="spaceListRows">${buildMasterListRowsHtml()}</div>
                <section class="space-invitation" id="spaceIncoming" aria-labelledby="spaceInvitationLabel">
                  <div class="space-invitation-summary">
                    <span class="space-invitation-icon" aria-hidden="true">${ui.icons.mail}</span>
                    <div class="space-invitation-info">
                      <div class="space-invitation-heading">
                        <h2 id="spaceInvitationLabel">待接收分享</h2>
                        <time class="mono" datetime="${ui.esc(SPACE_INVITATION.time)}">${ui.esc(SPACE_INVITATION.time)}</time>
                      </div>
                      <p class="space-invitation-meta">${ui.esc(SPACE_INVITATION.name)} · ${ui.esc(SPACE_INVITATION.from)}</p>
                    </div>
                  </div>
                  <div class="header-actions space-invitation-actions">
                    <button type="button" class="btn btn-sm" id="btnSpaceReject">拒绝</button>
                    <button type="button" class="btn btn-sm btn-primary" id="btnSpaceAccept">接受分享</button>
                  </div>
                </section>
              </div>
            </div>
            <div class="spaces-master-foot mono">
              <span>${SPACES_DATA.length} 个空间 · ${syncedCount} 已同步</span>
              <span>186.4 GB</span>
            </div>
          </aside>

          <section class="spaces-detail-pane" id="spacesDetailPane">
            ${buildDetailPaneHtml()}
          </section>
        </div>`;

      host.querySelector('#btnSpaceCreate').addEventListener('click', openCreate);
      host.querySelector('#btnSpaceJoinLink').addEventListener('click', openJoinLink);
      host.querySelector('#btnSpaceAccept').addEventListener('click', () => openIncomingInvitation(true));
      host.querySelector('#btnSpaceReject').addEventListener('click', () => openIncomingInvitation(false));
      const searchInput = host.querySelector('#spaceSearchInput');
      if (searchInput) {
        searchInput.addEventListener('input', (e) => {
          searchQuery = e.target.value;
          refreshListOnly();
        });
      }
      bindListEvents();
      bindDetailEvents();
    }

    renderShell();

    return {
      openCreate, openVerify: openVerification,
      setDeviceNames(resolve) { displayName = resolve; refreshListAndDetail(); },
      sharedSpaces: key => SPACES_DATA.filter(space => space.peers.some(peer => peerKey(peer.name) === key)),
      openById(id) {
        host.querySelector('#spaceSearchInput').value = searchQuery = '';
        selectSpace(id);
      },
      addPairedDevice(name) { if (!pairedDevices.includes(name)) pairedDevices.push(name); },
      getNames: () => SPACES_DATA.map(space => space.name),
      markConflictResolved(file) {
        if (!file) return;
        const space = SPACES_DATA.find(item => item.name === file.space);
        const record = space?.history.find(item => item.path === file.path && item.type === 'conflict');
        if (!record) return;
        resolvedConflicts[platform].add(record);
        refreshListAndDetail();
      },
      getInvitationNotice() {
        if (platform === 'web' || !invitationPending) return null;
        const { name, from, time } = SPACE_INVITATION;
        return { name, from, time };
      },
      focusIncomingInvitation() {
        if (platform === 'web' || !invitationPending) return;
        host.querySelector('#spaceIncoming').scrollIntoView({ block: 'nearest', inline: 'nearest' });
        host.querySelector('#btnSpaceAccept').focus({ preventScroll: true });
      },
      openSpace(name, { focusVersioning = false } = {}) {
        const space = SPACES_DATA.find(item => item.name === name);
        if (!space) return;
        searchQuery = '';
        host.querySelector('#spaceSearchInput').value = '';
        selectSpace(space.id);
        if (focusVersioning) {
          const field = host.querySelector('[data-setting="versioning"]');
          field.scrollIntoView({ block: 'nearest' });
          field.focus({ preventScroll: true });
        }
      },
      getVersioning: name => SPACES_DATA.find(item => item.name === name)?.versioning,
      setPlatform(nextPlatform) {
        platform = nextPlatform === 'web' ? 'web' : 'pc';
        host.querySelector('#spaceIncoming').classList.toggle('hidden', platform === 'web' || !invitationPending);
        refreshListAndDetail();
      }
    };
  }

  global.renderSpacesPage = renderSpacesPage;
})(window);
