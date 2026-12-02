/* SyncCat 视觉与组件复用规范页（严格按原子设计体系 L0 -> L5 结构呈现） */
(function (global) {
  const ui = global.SyncCatUI;

  const AI_HANDOFF_PROMPT = `请严格遵循 SyncCat 原子设计视觉规范（todo/TP02-界面与视觉设计/prototype/tokens.css & components.css & components.js）扩充新页面：
1. 层级架构（Atomic Design）：
   - L0 令牌：全站读取 tokens.css 双主题变量，严禁硬编码十六进制色，数字/速率/时间/IP/版本统一 .mono。
   - L1 原子：使用 StatusDot / StatusBadge / TaskStateIcon / SpaceLibTag / IconBtn / TipIcon / ProgressTrack。
   - L2 分子：使用 SyncCatUI.pageHeader / kpiCard / taskRow，扁平无二次套框。
   - L3 有机体：面板使用 SyncCatUI.panelCard，表格包 .tbl-scroll，叠层遵守 Tooltip≤264 / Popover 332 / Toast 320 / Modal S·M·L。
   - L4 模板：弹性首页用 .view-fill + .grid-3/.grid-3-2；长内容页用 .view-doc（flex:none 防卡片挤压）。
   - L5 页面：新页面放在 todo/TP02-界面与视觉设计/prototype/view-<name>.js，须验证 1080p/720p/960 窄窗与浅深双主题。`;

  const SNIPPETS = {
    pageHeader: `SyncCatUI.pageHeader({
  title: '同步空间',
  tip: '管理已配置的同步目录与重点关注子目录',
  rightHtml: '<div class="header-actions">' +
    SyncCatUI.iconBtn({ icon: 'sync', label: '扫描全部', tip: '扫描全部目录并触发队列' }) +
    SyncCatUI.iconBtn({ icon: 'plus', label: '新建空间', tip: '添加同步空间', primary: true }) +
  '</div>'
})`,
    kpiCard: `SyncCatUI.kpiCard({
  label: '同步空间',
  badgeHtml: SyncCatUI.statusBadge('正常', 'green'),
  valueHtml: '4 个',
  subHtml: '3 已同步 · 1 同步中'
})`,
    taskRow: `SyncCatUI.taskRow({
  status: 'running', // 'running' | 'pending' | 'done'
  lib: 'Eagle 资源库',
  libColor: 'amber', // 'blue' | 'green' | 'amber' | 'purple'
  folder: 'images/',
  meta: '68% · ↑18.2M'
})`
  };

  function atomCard({ name, badge = 'Atom', demoHtml, formulaHtml }) {
    return `
      <div class="atom-card">
        <div class="atom-head">
          <span class="atom-name">${ui.esc(name)}</span>
          <span class="atom-lvl">${ui.esc(badge)}</span>
        </div>
        <div class="atom-demo">${demoHtml}</div>
        <div class="atom-formula">${formulaHtml}</div>
      </div>`;
  }

  function compBlock({ name, desc, formula, demoHtml, snippetKey }) {
    const code = SNIPPETS[snippetKey] || '';
    return `
      <div class="spec-comp-card">
        <div class="spec-comp-head">
          <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap;">
            <span class="spec-comp-name">${ui.esc(name)}</span>
            <span class="atom-lvl">Molecule</span>
          </div>
          <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap;">
            <span class="kpi-sub">${ui.esc(desc)}</span>
            <button type="button" class="btn btn-sm" onclick="copySpecSnippet('${ui.esc(snippetKey)}')">复制调用</button>
          </div>
        </div>
        <div class="atom-formula">${formula}</div>
        <div class="spec-comp-demo">${demoHtml}</div>
        <pre class="spec-snippet">${ui.esc(code)}</pre>
      </div>`;
  }

  function renderVisualRulesPage(containerId) {
    const host = document.getElementById(containerId);
    if (!host) return;

    const headerHtml = ui.pageHeader({
      title: '视觉与组件复用规范（原子结构）',
      tip: '按 L0 设计令牌 -> L1 原子 -> L2 分子 -> L3 有机体 -> L4 模板 -> L5 页面 分层拆解，供前端实现与后续 AI 接手复用。',
      rightHtml: `
        <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap;">
          <button type="button" class="btn btn-sm" onclick="copyAiHandoff()">复制 AI 接手规范</button>
          <button type="button" class="btn btn-primary btn-sm" onclick="switchMainView('overview')">返回总概览</button>
        </div>`
    });

    const atomNavHtml = `
      <div class="atom-nav">
        <span class="kpi-sub" style="margin-right:4px;">原子层级导览：</span>
        <button type="button" class="atom-chip" onclick="scrollSpecSec('sec-l0')"><span class="atom-lvl">L0</span>设计令牌</button>
        <button type="button" class="atom-chip" onclick="scrollSpecSec('sec-l1')"><span class="atom-lvl">L1</span>原子 Atoms</button>
        <button type="button" class="atom-chip" onclick="scrollSpecSec('sec-l2')"><span class="atom-lvl">L2</span>分子 Molecules</button>
        <button type="button" class="atom-chip" onclick="scrollSpecSec('sec-l3')"><span class="atom-lvl">L3</span>有机体 Organisms</button>
        <button type="button" class="atom-chip" onclick="scrollSpecSec('sec-l4')"><span class="atom-lvl">L4</span>模板 Templates</button>
        <button type="button" class="atom-chip" onclick="scrollSpecSec('sec-l5')"><span class="atom-lvl">L5</span>页面与接手</button>
      </div>`;

    /* L0: 设计令牌 */
    const l0Swatches = `
      <div class="spec-swatches">
        <div class="spec-swatch"><span class="spec-swatch-chip" style="background:var(--bg-canvas)"></span><div><div class="spec-swatch-name">--bg-canvas</div><div class="spec-swatch-role">#f3f5f8 / #090d13 · 画布底</div></div></div>
        <div class="spec-swatch"><span class="spec-swatch-chip" style="background:var(--bg-sidebar)"></span><div><div class="spec-swatch-name">--bg-sidebar</div><div class="spec-swatch-role">#f8fafc / #0e131b · 侧栏底</div></div></div>
        <div class="spec-swatch"><span class="spec-swatch-chip" style="background:var(--bg-card)"></span><div><div class="spec-swatch-name">--bg-card</div><div class="spec-swatch-role">#ffffff / #161d28 · 卡片面</div></div></div>
        <div class="spec-swatch"><span class="spec-swatch-chip" style="background:var(--bg-subtle)"></span><div><div class="spec-swatch-name">--bg-subtle</div><div class="spec-swatch-role">#f1f5f9 / #1c2432 · 浅底/拓扑</div></div></div>
        <div class="spec-swatch"><span class="spec-swatch-chip" style="background:var(--border-strong)"></span><div><div class="spec-swatch-name">--border</div><div class="spec-swatch-role">#e2e8f0 / #242f40 · 1px 细框</div></div></div>
        <div class="spec-swatch"><span class="spec-swatch-chip" style="background:var(--text-primary)"></span><div><div class="spec-swatch-name">--text-primary</div><div class="spec-swatch-role">#0f172a / #f1f5f9 · 主文本</div></div></div>
        <div class="spec-swatch"><span class="spec-swatch-chip" style="background:var(--brand)"></span><div><div class="spec-swatch-name">--brand</div><div class="spec-swatch-role">#2563eb / #3b82f6 · 主色/TS/上传</div></div></div>
        <div class="spec-swatch"><span class="spec-swatch-chip" style="background:var(--green)"></span><div><div class="spec-swatch-name">--green</div><div class="spec-swatch-role">#059669 / #10b981 · 直连/下载/完成</div></div></div>
        <div class="spec-swatch"><span class="spec-swatch-chip" style="background:var(--amber)"></span><div><div class="spec-swatch-name">--amber</div><div class="spec-swatch-role">#d97706 / #f59e0b · 中继/待执行</div></div></div>
        <div class="spec-swatch"><span class="spec-swatch-chip" style="background:var(--red)"></span><div><div class="spec-swatch-name">--red</div><div class="spec-swatch-role">#dc2626 / #ef4444 · 冲突/告警</div></div></div>
        <div class="spec-swatch"><span class="spec-swatch-chip" style="background:var(--purple)"></span><div><div class="spec-swatch-name">--purple</div><div class="spec-swatch-role">#7c3aed / #a78bfa · 服务节点</div></div></div>
        <div class="spec-swatch"><span class="spec-swatch-chip" style="background:var(--text-muted)"></span><div><div class="spec-swatch-name">--text-muted</div><div class="spec-swatch-role">#64748b / #94a3b8 · 辅助/离线</div></div></div>
      </div>`;

    const l0TypeScale = `
      <div class="spec-typescale">
        <div class="spec-tsrow"><span class="spec-ts-var">.page-title</span><span class="spec-ts-meta">16.5 / 18px · 650</span><span style="font-size:16px;font-weight:650;">页面主标题</span></div>
        <div class="spec-tsrow"><span class="spec-ts-var">.kpi-value</span><span class="spec-ts-meta">18 / 21px · 700</span><span class="mono" style="font-size:18px;font-weight:700;">4 个 · 4 / 5</span></div>
        <div class="spec-tsrow"><span class="spec-ts-var">.card-title</span><span class="spec-ts-meta">13 / 14px · 600</span><span style="font-size:13px;font-weight:600;">卡片标题</span></div>
        <div class="spec-tsrow"><span class="spec-ts-var">body / table</span><span class="spec-ts-meta">12 / 12.5px</span><span>表格正文与队列目录</span></div>
        <div class="spec-tsrow"><span class="spec-ts-var">.kpi-sub</span><span class="spec-ts-meta">11 / 12px</span><span style="font-size:11px;color:var(--text-muted);">辅助说明与图例</span></div>
        <div class="spec-tsrow"><span class="spec-ts-var">.mono</span><span class="spec-ts-meta">tabular-nums</span><span class="mono" style="font-size:12.5px;">↓ 42.1 MB/s · v0.1.0-m0</span></div>
      </div>`;

    /* L1: 原子层 Atoms */
    const l1AtomsHtml = `
      <div class="atom-grid">
        ${atomCard({
          name: 'SyncCat 猫头标志',
          demoHtml: '<img class="app-logo" src="../../src/frontend/src/assets/synccat-logo.svg" alt="圆颊平额猫头" style="width:64px;height:64px;margin:0">',
          formulaHtml: 'B · 圆颊平额。顶栏使用 <code>26px</code> 图标，托盘预览使用 <code>32px</code> 按钮。'
        })}
        ${atomCard({
          name: 'StatusDot',
          demoHtml: '<span class="status-dot"></span><span class="tnc-dot" style="background:var(--text-muted);"></span><span style="font-size:11.5px;color:var(--text-secondary);">在线 / 离线圆点</span>',
          formulaHtml: '尺寸 <code>7×7px</code> · 在线带 <code>3px</code> 柔光环或脉冲动画'
        })}
        ${atomCard({
          name: 'StatusBadge',
          demoHtml: ui.statusBadge('已同步', 'green') + ui.statusBadge('同步中', 'blue') + ui.statusBadge('1 冲突', 'amber') + ui.statusBadge('异常', 'red') + ui.statusBadge('服务', 'purple') + ui.statusBadge('离线', 'gray'),
          formulaHtml: '函数 <code>SyncCatUI.statusBadge(text, variant)</code> · 胶囊圆角 <code>999px</code>'
        })}
        ${atomCard({
          name: 'TaskStateIcon',
          demoHtml: ui.icons.running + ui.icons.pending + ui.icons.done + '<span class="kpi-sub">悬停看文字语义</span>',
          formulaHtml: '尺寸 <code>15×15px</code> SVG · 旋转蓝/时钟橙/对勾绿 · 禁替代纯文本'
        })}
        ${atomCard({
          name: 'SpaceLibTag',
          demoHtml: ui.spaceLibTag('syncCat', 'blue') + ui.spaceLibTag('工作资料', 'green') + ui.spaceLibTag('Eagle 资源库', 'amber') + ui.spaceLibTag('设计素材', 'purple'),
          formulaHtml: '无边框轻色倾 <code>color-mix 9%</code> · 队列列内固定等宽居中'
        })}
        ${atomCard({
          name: 'IconBtn',
          demoHtml: '<div class="header-actions">' +
            ui.iconBtn({ icon: 'sync', label: '扫描', tip: '示例：扫描全部' }) +
            ui.iconBtn({ icon: 'pause', label: '暂停', tip: '示例：暂停传输' }) +
            ui.iconBtn({ icon: 'plus', label: '新建', tip: '示例：新建空间', primary: true }) +
          '</div>',
          formulaHtml: '尺寸 <code>32×32px</code> (1080p <code>34px</code>) · 纯图标必配 <code>data-tip</code>'
        })}
        ${atomCard({
          name: 'TipIcon & ProgressTrack',
          demoHtml: '<span class="tip-icon" data-tip="所有长解释统一收敛在此">?</span><div style="flex:1;min-width:110px;display:flex;flex-direction:column;gap:5px;">' + ui.progressBar(100, true) + ui.progressBar(68, false) + '</div>',
          formulaHtml: '<code>?</code> 圆形 <code>16px</code>；进度条高 <code>4.5px</code> 圆角'
        })}
      </div>`;

    /* L2: 分子层 Molecules */
    const l2MoleculesHtml = `
      <div style="display:flex;flex-direction:column;gap:10px;">
        ${compBlock({
          name: 'PageHeader',
          desc: '页头标准件',
          formula: '构成：<code>h1.page-title</code> + <code>TipIcon(?)</code> + 右侧 <code>.header-actions(IconBtn × N)</code>',
          snippetKey: 'pageHeader',
          demoHtml: ui.pageHeader({
            title: '示例页面标题',
            tip: '所有边界与原理说明收进此处',
            rightHtml: '<div class="header-actions">' +
              ui.iconBtn({ icon: 'sync', label: '扫描全部', tip: '示例：扫描全部' }) +
              ui.iconBtn({ icon: 'pause', label: '暂停传输', tip: '示例：暂停传输' }) +
              ui.iconBtn({ icon: 'plus', label: '新建空间', tip: '示例：新建空间', primary: true }) +
            '</div>'
          })
        })}
        ${compBlock({
          name: 'KpiCard',
          desc: '顶部宏观指标卡（严格 3 层，禁堆砌）',
          formula: '构成：<code>.kpi-label (+StatusBadge)</code> + <code>.kpi-value(MonoNumber)</code> + <code>.kpi-sub</code>',
          snippetKey: 'kpiCard',
          demoHtml: `<div class="grid-3">${
            ui.kpiCard({ label: '服务状态', badgeHtml: ui.statusBadge('正常', 'green'), valueHtml: '<span class="status-dot" style="width:8px;height:8px;"></span><span style="font-size:17px;">运行中</span>', subHtml: '<span class="mono">本机在线：3天14h · 服务累计：28天06h</span>' }) +
            ui.kpiCard({ label: '同步空间', valueHtml: '4 个', subHtml: '3 已同步 · 1 同步中' }) +
            ui.kpiCard({ label: '在线设备', valueHtml: '4 / 5', subHtml: '4 台在线 · 1 台离线' })
          }</div>`
        })}
        ${compBlock({
          name: 'TaskQueueRow',
          desc: '4 列对齐任务队列行',
          formula: '构成：<code>TaskStateIcon(16px)</code> + <code>SpaceLibTag(84/90px)</code> + <code>目录名(.mono 1fr)</code> + <code>进度/时间(auto)</code>',
          snippetKey: 'taskRow',
          demoHtml: `<div style="background:var(--bg-card);border-radius:var(--radius-sm);padding:4px 8px;border:1px solid var(--border);">${
            ui.taskRow({ status: 'running', lib: 'Eagle 资源库', libColor: 'amber', folder: 'images/', meta: '68% · ↑18.2M' }) +
            ui.taskRow({ status: 'pending', lib: 'syncCat', libColor: 'blue', folder: 'ob/', meta: '排队中' }) +
            ui.taskRow({ status: 'done', lib: '工作资料', libColor: 'green', folder: '财务归档/', meta: '10:38' })
          }</div>`
        })}
        <div class="atom-grid">
          ${atomCard({
            name: 'TopoNodeCard + TopoPill',
            badge: 'Molecule',
            demoHtml: '<div class="topo-node-card is-local" style="position:relative;left:auto;top:auto;transform:none;width:auto;min-width:140px;"><div class="tnc-top"><span class="tnc-dot"></span><span>Office-PC-A</span></div><div class="tnc-sub mono">100.84.12.9 · 在线</div></div><span class="topo-pill" style="position:relative;left:auto;top:auto;transform:none;color:var(--brand);">↑ 18.2 MB/s</span>',
            formulaHtml: '原生 HTML 节点（<code>StatusDot</code> + 设备名 + 副状态）与纯速度/延迟胶囊，不随 SVG 缩放变形'
          })}
          ${atomCard({
            name: 'SpeedPair & MeterRow',
            badge: 'Molecule',
            demoHtml: '<div style="width:100%;display:flex;flex-direction:column;gap:6px;"><div class="speed-row"><div class="speed-item"><span>下载</span><strong class="mono" style="color:var(--green);font-size:13px;">↓42.1M</strong></div><div class="speed-item"><span>上传</span><strong class="mono" style="color:var(--brand);font-size:13px;">↑18.2M</strong></div></div><div class="meter-row"><div class="meter-head"><span>内存</span><strong class="mono">118 MB</strong></div>' + ui.progressBar(28, true) + '</div></div>',
            formulaHtml: '扁平直接铺在 <code>.card</code> 内，禁止外加边框底盒'
          })}
        </div>
      </div>`;

    /* L3: 有机体层 Organisms */
    const l3OrganismsHtml = `
      <div class="tbl-scroll">
        <table class="spec-tbl">
          <thead>
            <tr><th style="width:150px">有机体 Organism</th><th style="width:200px">由哪些分子/原子组成</th><th style="width:150px">尺寸与定位约束</th><th>职责与禁止项</th></tr>
          </thead>
          <tbody>
            <tr><td>WindowChrome</td><td>Logo + 应用版本 + ST 版本 + 窗控</td><td class="spec-code">栏高 32px · 单键 44×32px</td><td>双版本使用等宽字。桌面窗控贴右并排，Web 显示 HomeLab 标识。</td></tr>
            <tr><td>SidebarNav + Identity</td><td>分组标签 + 子页菜单 + IdentityCard + Popover</td><td class="spec-code">248 / 236 / 196 / 176px</td><td>设备卡默认显示两行摘要。展开详情可查看本地 IP、尾网 IP 和三项独立版本，并逐项复制。</td></tr>
            <tr><td>HybridTopoPanel</td><td>SVG non-scaling 连线 + TopoNodeCard + 图例</td><td class="spec-code">随第二排 flex:1 延伸</td><td>无箭头，虚线流动表达方向、颜色区分类型；悬停节点看在线/最近/累计</td></tr>
            <tr><td>TaskQueuePanel</td><td>PanelCard + .queue-scroll + TaskQueueRow × N</td><td class="spec-code">随第二排 flex:1 扩容</td><td>承接窗口拉高自动多显示条目，内部滚动，不撑破外框</td></tr>
            <tr><td>SpaceOverviewTable</td><td>PanelCard + .spaces-scroll + DataTable</td><td class="spec-code">max-height: 224px</td><td>列含空间/本地路径/设备/状态，超出内部滚动</td></tr>
            <tr><td>AppStatePanel</td><td>PanelCard + SpeedPair + Waveform + 累计 + MeterRow</td><td class="spec-code">波形锁定 64 / 74px</td><td>全卡片扁平无二次套框；波形图严禁随窗口高度拉伸变形</td></tr>
            <tr><td>OverlaySystem</td><td>Tooltip / 节点卡 / 身份卡 / Toast / Modal(S·M·L)</td><td class="spec-code">264 / 224 / 332 / 320px</td><td>脱离文档流零推挤；Modal S/M/L（420×270 / 580×420 / 800×520）仅体部滚动</td></tr>
          </tbody>
        </table>
      </div>`;

    /* L4: 模板层 Templates */
    const l4TemplatesHtml = `
      <div class="spec-grid-2">
        <div class="atom-card">
          <div class="atom-head"><span class="atom-name">Template A · 弹性工作台 (.view-fill)</span><span class="atom-lvl">Template</span></div>
          <div class="atom-formula">
            用于 <b>总概览</b> 等一屏监控页：<br/>
            1. 第一排 <code>.grid-3</code> 等宽 3 卡（固定高）。<br/>
            2. 第二排 <code>.grid-3-2.row-topo</code>（<code>flex:1</code> 吃掉全部垂直增量）。<br/>
            3. 第三排 <code>.grid-3-2.row-bottom</code>（<code>flex:none</code> 限高贴底）。<br/>
            4. <code>.grid-3-2</code> 右列用 <code>--col-gap</code> 公式严格对齐顶部「在线设备」。
          </div>
        </div>
        <div class="atom-card">
          <div class="atom-head"><span class="atom-name">Template B · 滚动文档/管理页 (.view-doc)</span><span class="atom-lvl">Template</span></div>
          <div class="atom-formula">
            用于 <b>视觉规则 / 同步空间 / 设备 / 设置</b> 等长列表页：<br/>
            1. 容器设 <code>.view-doc (flex:none)</code> + <code>.card (flex-shrink:0)</code>，禁止卡片被垂直压缩重叠。<br/>
            2. 双栏使用 <code>.spec-grid-2</code>，表格外包 <code>.tbl-scroll</code>。<br/>
            3. 响应式断点：<code>@container app (max-width: 1059px)</code> 折行单列，<code>≤780px</code> 3列变1列。
          </div>
        </div>
      </div>`;

    /* L5: 页面与 AI 接手规范 */
    const l5PagesHtml = `
      <div class="spec-rules-list">
        <div class="spec-rule"><span class="spec-rn">1</span><span><b>任务包文件组织：</b>所有视觉原型与原子模块集中存放在 <code>todo/TP02-界面与视觉设计/</code>，主入口为 <code>界面原型-main.html</code>，共享样式与组件库位于同级 <code>prototype/</code>（兼容 <code>file://</code> 双击直开）。</span></div>
        <div class="spec-rule"><span class="spec-rn">2</span><span><b>扩充新页面步骤：</b>在 <code>prototype/</code> 下新建 <code>view-&lt;name&gt;.js</code>，优先调用 <code>SyncCatUI</code> 中的原子与分子拼装有机体，并在左侧导航与 <code>switchMainView</code> 中注册页面。</span></div>
        <div class="spec-rule"><span class="spec-rn">3</span><span><b>不可违背的设计红线：</b>不给卡片内指标二次套灰底边框；不把长解释文案直铺主区；不让图表随窗口高度无限拉扯；不遗漏窄屏 <code>&lt;1060px</code> 单列降级验证。</span></div>
      </div>`;

    host.innerHTML = [
      headerHtml,
      atomNavHtml,
      `<div id="sec-l0">` + ui.panelCard({
        title: 'L0 · 设计令牌（Design Tokens · tokens.css）',
        rightHtml: '<span class="kpi-sub">双主题唯一真相源</span>',
        bodyHtml: l0Swatches + '<div class="state-divider"></div>' + l0TypeScale
      }) + `</div>`,
      `<div id="sec-l1">` + ui.panelCard({
        title: 'L1 · 原子层（Atoms · 不可再分的最小 UI 单元）',
        rightHtml: '<span class="kpi-sub">全局统一语义</span>',
        bodyHtml: l1AtomsHtml
      }) + `</div>`,
      `<div id="sec-l2">` + ui.panelCard({
        title: 'L2 · 分子层（Molecules · 原子组合成的功能单元）',
        rightHtml: '<span class="kpi-sub">点击「复制调用」直接复用</span>',
        bodyHtml: l2MoleculesHtml
      }) + `</div>`,
      `<div id="sec-l3">` + ui.panelCard({
        title: 'L3 · 有机体层（Organisms · 独立可复用业务区块与叠层体系）',
        rightHtml: '<span class="kpi-sub">零抖动脱离文档流</span>',
        bodyHtml: l3OrganismsHtml
      }) + `</div>`,
      `<div id="sec-l4">` + ui.panelCard({
        title: 'L4 · 模板层（Templates · 栅格对齐与多分辨率骨架）',
        rightHtml: '<span class="kpi-sub">@container app 四档响应</span>',
        bodyHtml: l4TemplatesHtml
      }) + `</div>`,
      `<div id="sec-l5">` + ui.panelCard({
        title: 'L5 · 页面层与 AI 接手清单（Pages & AI Handoff）',
        rightHtml: '<button type="button" class="btn btn-sm" onclick="copyAiHandoff()">复制 AI 规范提示词</button>',
        bodyHtml: l5PagesHtml
      }) + `</div>`
    ].join('');
  }

  global.scrollSpecSec = function (id) {
    const el = document.getElementById(id);
    const reduceMotion = global.matchMedia('(prefers-reduced-motion: reduce)').matches;
    if (el) el.scrollIntoView({ behavior: reduceMotion ? 'auto' : 'smooth', block: 'start' });
  };

  global.copySpecSnippet = function (key) {
    const code = SNIPPETS[key];
    if (code) ui.copyRawText(code, `已复制 ${key} 组件调用片段`);
  };

  global.copyAiHandoff = function () {
    ui.copyRawText(AI_HANDOFF_PROMPT, '已复制 AI 原子设计接手规范');
  };

  global.renderVisualRulesPage = renderVisualRulesPage;
})(window);
