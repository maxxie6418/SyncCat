/* SyncCat 可复用 UI 组件工厂 & 全局交互运行时
 * 供原型所有页面直接调用（兼容 file:// 双击直接打开，无需构建工具）
 */
(function (global) {
  const icons = {
    sync: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 0 0-9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/><path d="M3 12a9 9 0 0 0 9 9 9.75 9.75 0 0 0 6.74-2.74L21 16"/><path d="M16 16h5v5"/></svg>',
    pause: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="6" y="4" width="4" height="16" rx="1"/><rect x="14" y="4" width="4" height="16" rx="1"/></svg>',
    play: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polygon points="6 4 20 12 6 20 6 4"/></svg>',
    plus: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 5v14"/><path d="M5 12h14"/></svg>',
    bell: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M18 8a6 6 0 0 0-12 0c0 5-1.5 6.5-2.5 8h17C19.5 14.5 18 13 18 8"/><path d="M10 20a2.2 2.2 0 0 0 4 0"/></svg>',
    mail: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="5" width="18" height="14" rx="2"/><path d="m3 7 9 6 9-6"/></svg>',
    monitor: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="4" width="18" height="13" rx="2"/><path d="M8 21h8m-4-4v4"/></svg>',
    folderOpen: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m6 14 1.5-2.9A2 2 0 0 1 9.24 10H20a2 2 0 0 1 1.94 2.5l-1.54 6a2 2 0 0 1-1.95 1.5H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H18a2 2 0 0 1 2 2v2"/></svg>',
    fileText: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M14.5 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7.5L14.5 2z"/><polyline points="14 2 14 8 20 8"/><line x1="16" y1="13" x2="8" y2="13"/><line x1="16" y1="17" x2="8" y2="17"/></svg>',
    fileCode: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M14.5 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7.5L14.5 2z"/><polyline points="14 2 14 8 20 8"/><path d="m10 13-2 2 2 2"/><path d="m14 17 2-2-2-2"/></svg>',
    image: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="9" cy="9" r="2"/><path d="m21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21"/></svg>',
    file: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M14.5 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7.5L14.5 2z"/><polyline points="14 2 14 8 20 8"/></svg>',
    download: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/></svg>',
    running: '<svg class="task-stat-ico running" data-tip="执行中：正在同步传输" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><path d="M21 12a9 9 0 1 1-6.22-8.56"/></svg>',
    pending: '<svg class="task-stat-ico pending" data-tip="待执行：已检出差异，排队等待同步" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><polyline points="12 7 12 12 15 14"/></svg>',
    done: '<svg class="task-stat-ico done" data-tip="已完成：本次目录同步完成" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="m9 12 2 2 4-4"/></svg>'
  };

  function esc(str) {
    return String(str ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  function statusBadge(text, variant = 'gray') {
    return `<span class="badge badge-${variant}">${esc(text)}</span>`;
  }

  function spaceLibTag(name, color = 'blue') {
    return `<span class="task-lib lib-${color}" title="${esc(name)}">${esc(name)}</span>`;
  }

  function progressBar(pct, done = false) {
    return `<div class="progress-track"><div class="progress-fill ${done ? 'done' : ''}" style="width:${Number(pct)}%"></div></div>`;
  }

  function iconBtn({ icon, label, tip, primary = false, id = '', onClick = '' }) {
    const idAttr = id ? `id="${esc(id)}"` : '';
    const clickAttr = onClick ? `onclick="${onClick}"` : '';
    return `<button type="button" class="icon-btn ${primary ? 'primary' : ''}" ${idAttr} aria-label="${esc(label)}" data-tip="${esc(tip)}" ${clickAttr}>${icons[icon] || ''}</button>`;
  }

  function pageHeader({ title, tip = '', rightHtml = '' }) {
    const tipHtml = tip ? `<span class="tip-icon" data-tip="${esc(tip)}">?</span>` : '';
    return `
      <div class="page-header">
        <div class="page-title-wrap">
          <h1 class="page-title">${esc(title)}</h1>
          ${tipHtml}
        </div>
        ${rightHtml}
      </div>`;
  }

  function kpiCard({ label, badgeHtml = '', valueHtml, subHtml }) {
    return `
      <div class="card">
        <div class="kpi-label"><span>${esc(label)}</span>${badgeHtml}</div>
        <div class="kpi-value">${valueHtml}</div>
        <div class="kpi-sub">${subHtml}</div>
      </div>`;
  }

  function panelCard({ title, tip = '', rightHtml = '', bodyHtml = '', cls = '' }) {
    const tipHtml = tip ? `<span class="tip-icon" data-tip="${esc(tip)}">?</span>` : '';
    return `
      <div class="card ${cls}">
        <div class="card-header">
          <span class="card-title">${esc(title)} ${tipHtml}</span>
          ${rightHtml}
        </div>
        ${bodyHtml}
      </div>`;
  }

  function taskRow({ status = 'done', lib, libColor = 'blue', folder, meta }) {
    const ico = icons[status] || icons.done;
    return `
      <div class="file-row">
        ${ico}
        ${spaceLibTag(lib, libColor)}
        <span class="file-row-path mono">${esc(folder)}</span>
        <span class="kpi-sub mono">${esc(meta)}</span>
      </div>`;
  }

  function previewChoices(label, options, selected) {
    return `<div class="preview-choices" role="group" aria-label="${esc(label)}">
      ${Object.entries(options).map(([value, title]) => `<button type="button" data-choice="${esc(value)}" aria-pressed="${value === selected}">${esc(title)}</button>`).join('')}
    </div>`;
  }

  function bindPreviewChoices(group, onChange) {
    function select(value) {
      for (const button of group.querySelectorAll('[data-choice]')) {
        button.setAttribute('aria-pressed', button.dataset.choice === value);
      }
    }
    group.addEventListener('click', event => {
      const button = event.target.closest('[data-choice]');
      if (!button || button.getAttribute('aria-pressed') === 'true') return;
      select(button.dataset.choice);
      onChange(button.dataset.choice);
    });
    return select;
  }

  function previewTabs(prefix, label, tabs) {
    return `<div class="settings-tabs" role="tablist" aria-label="${esc(label)}">
      ${Object.entries(tabs).map(([key, title], index) => `
        <button type="button" role="tab" id="${prefix}-tab-${key}" data-preview-tab="${key}"
          aria-controls="${prefix}-pane-${key}" aria-selected="${index === 0}" tabindex="${index ? -1 : 0}">${esc(title)}</button>`).join('')}
    </div>`;
  }

  function bindPreviewTabs(list, onChange) {
    const buttons = [...list.querySelectorAll('[data-preview-tab]')];
    function show(key, focus = false) {
      for (const button of buttons) {
        const selected = button.dataset.previewTab === key;
        button.setAttribute('aria-selected', selected);
        button.tabIndex = selected ? 0 : -1;
        document.getElementById(button.getAttribute('aria-controls')).hidden = !selected;
        if (selected && focus) button.focus();
      }
      onChange?.(key);
    }
    list.addEventListener('click', event => {
      const button = event.target.closest('[data-preview-tab]');
      if (button) show(button.dataset.previewTab);
    });
    list.addEventListener('keydown', event => {
      const current = buttons.indexOf(event.target);
      if (current === -1) return;
      const indexes = {
        ArrowLeft: (current + buttons.length - 1) % buttons.length,
        ArrowRight: (current + 1) % buttons.length,
        Home: 0,
        End: buttons.length - 1
      };
      const next = indexes[event.key];
      if (next === undefined) return;
      event.preventDefault();
      show(buttons[next].dataset.previewTab, true);
    });
    return show;
  }

  function previewDialog({ title, bodyHtml, actionLabel, size = 'm' }) {
    const trigger = document.activeElement;
    const layer = document.getElementById('previewModalLayer');
    const dialog = document.createElement('dialog');
    dialog.className = `preview-dialog preview-dialog-${size}`;
    dialog.setAttribute('aria-label', title);
    dialog.innerHTML = `<form method="dialog" class="preview-dialog-frame">
      <header><h2>${esc(title)}</h2><button class="icon-btn" aria-label="关闭">×</button></header>
      <div class="preview-dialog-body">${bodyHtml}</div>
      <footer><button class="btn">${actionLabel ? '取消' : '关闭'}</button>
        ${actionLabel ? `<button type="button" class="btn btn-primary" disabled>${esc(actionLabel)}</button>` : ''}</footer>
    </form>`;
    const background = [...layer.parentElement.children].filter(el => el !== layer && !el.inert);
    background.forEach(el => { el.inert = true; });
    function handleEscape(event) {
      if (event.key === 'Escape' && !event.defaultPrevented && dialog.open) {
        event.preventDefault();
        dialog.close();
      }
    }
    document.addEventListener('keydown', handleEscape);
    dialog.addEventListener('close', () => {
      document.removeEventListener('keydown', handleEscape);
      const restoreFocus = dialog.contains(document.activeElement) || document.activeElement === document.body;
      dialog.remove();
      layer.hidden = true;
      background.forEach(el => { el.inert = false; });
      if (restoreFocus && trigger?.isConnected) trigger.focus({ preventScroll: true });
    }, { once: true });
    layer.append(dialog);
    layer.hidden = false;
    dialog.show();
    return dialog;
  }

  function previewAction(options, onConfirm) {
    const dialog = previewDialog(options);
    const form = dialog.querySelector('form');
    const button = dialog.querySelector('.btn-primary');
    button.disabled = false;
    button.addEventListener('click', () => {
      if (!form.reportValidity() || onConfirm(form, dialog) === false) return;
      dialog.close();
    });
    return dialog;
  }

  function downloadPreview(name, contents, type = 'text/plain;charset=utf-8') {
    const url = URL.createObjectURL(new Blob([contents], { type }));
    const link = Object.assign(document.createElement('a'), { href: url, download: name });
    document.body.append(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  // 全局浮动 Toast
  function pushToast(msg) {
    const stack = document.getElementById('toastStack');
    if (!stack) return;
    if (stack.children.length >= 3) stack.removeChild(stack.firstElementChild);
    const item = document.createElement('div');
    item.className = 'toast-item';
    item.innerHTML = `<span>${esc(msg)}</span><button class="win-btn" onclick="this.parentElement.remove()">✕</button>`;
    stack.appendChild(item);
    setTimeout(() => { if (item.parentElement) item.remove(); }, 3000);
  }

  async function copyRawText(text, toastMsg) {
    let copied = false;
    try {
      await navigator.clipboard.writeText(text);
      copied = true;
    } catch {
      // 兼容浏览器直接打开本地 HTML 时的剪贴板限制。
      const previousFocus = document.activeElement;
      const field = document.createElement('textarea');
      field.value = text;
      field.setAttribute('readonly', '');
      field.style.cssText = 'position:fixed;left:0;top:0;opacity:0;pointer-events:none';
      document.body.append(field);
      field.select();
      try {
        copied = document.execCommand('copy');
      } catch {
        copied = false;
      } finally {
        field.remove();
        previousFocus?.focus({ preventScroll: true });
      }
    }
    if (!copied) pushToast('浏览器未允许复制，请手动复制该字段');
    else if (toastMsg) pushToast(toastMsg);
    return copied;
  }

  global.SyncCatUI = {
    icons,
    esc,
    statusBadge,
    spaceLibTag,
    progressBar,
    iconBtn,
    pageHeader,
    kpiCard,
    panelCard,
    taskRow,
    previewChoices,
    bindPreviewChoices,
    previewTabs,
    bindPreviewTabs,
    previewDialog,
    previewAction,
    downloadPreview,
    pushToast,
    copyRawText
  };
})(window);
