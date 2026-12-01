# 课程写作规范（供作者/Agent 使用）

本文件是 SyncCat 同步原理课程的**写作与实现规范**，不是课程内容本身。
所有课程页与速查页都必须遵守，以保证整套材料看起来是"一门课"，而不是一堆独立文章。

---

## 1. 读者与语气

- 读者：SyncCat 的产品与技术决策者，**自述没有网络基础**（尤其协议与传输），但需要能拿来做判断的深度。
- 语气：像一位耐心的同行工程师在讲台前讲解——先给全景，再拆细节，每个术语第一次出现时给"白话解释 + 英文原词"。
- **不做的事**：不假设读者懂 NAT / 端口 / 握手 / 加密套件 / 拥塞控制；不堆术语；不做"科普式简化"（要讲清代价与取舍，不只讲原理）。
- 中文交付；专有名词首次出现用「中文（English）」形式。

## 2. 文件骨架（每篇必须照此结构）

```html
<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>第 N 课 · 标题 | SyncCat 同步原理</title>
<link rel="preconnect" href="https://fonts.googleapis.com">
<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
<link href="https://fonts.googleapis.com/css2?family=DM+Serif+Display&family=Outfit:wght@400;500;600;700&family=Noto+Sans+SC:wght@400;500;700&family=JetBrains+Mono:wght@400;500&display=swap" rel="stylesheet">
<link rel="stylesheet" href="../assets/style.css">
</head>
<body>
<header class="masthead">
  <div class="wrap">
    <a class="wordmark" href="../index.html">Sync<span>Cat</span> · 同步原理课</a>
    <nav class="mast-nav">
      <a href="../index.html">课程目录</a>
      <a href="../reference/glossary.html">术语表</a>
      <a href="../reference/paths-cheatsheet.html">路径速查</a>
      <a href="../reference/sync-flow-cheatsheet.html">流程速查</a>
    </nav>
  </div>
</header>

<main class="wrap">
  <div class="hero">
    <div class="eyebrow">第 N 课 · 栏目名</div>
    <h1>课程标题</h1>
    <p class="lede">一句话核心结论（读者读完这一句就能说给别人听）。</p>
    <p class="meta">阅读时长约 X 分钟 · 依据 ……</p>
  </div>

  <section>…</section>  <!-- 2–5 个 section，每个一个知识点 -->

  <section>
    <h2>本课要点回顾</h2>
    <ul>
      <li>3–6 条要点，每条一句话复述本课核心结论，可加粗关键词。</li>
    </ul>
  </section>

  <section>
    <h2>延伸阅读</h2>
    <ul class="refs">…</ul>
    <div class="ask-ai"><strong>随时追问。</strong>我是你的老师。……</div>
  </section>

  <nav class="nextprev">
    <a href="上一课.html"><span class="dir">上一课</span><span class="ttl">……</span></a>
    <a href="下一课.html"><span class="dir">下一课</span><span class="ttl">……</span></a>
  </nav>
</main>

<footer class="footer">
  <div class="wrap">
    <p>SyncCat 同步原理课 · 教学材料独立于产品仓库维护，随 SyncCat 架构演进更新。</p>
    <p>事实依据：……</p>
  </div>
</footer>
<script src="../assets/quiz.js"></script>
</body>
</html>
```

速查页（`reference/`）用 `<main class="wrap wide">`，导航与页脚结构相同，但不需要 quiz 与 nextprev，
改为顶部 `<div class="hero">` + 若干表格/图形 + 底部"回到课程目录"链接。

## 3. 可用样式类（不要新增 CSS）

| 类 | 用途 |
| --- | --- |
| `.hero` `.eyebrow` `h1` `.lede` `.meta` | 标题区 |
| `.card` | 通用卡片容器 |
| `.callout` / `.callout.warm` | 强调框；内含 `<span class="callout-label">` |
| `.figure` + `<svg>` + `<figcaption>` | 图形容器（内联 SVG 必填 `viewBox`、`role="img"`、`aria-label`） |
| `.steps` / `.steps li` | 步骤时间轴；每项用 `<span class="step-title">` 与 `<span class="step-where">` |
| `.kv` / `.kv dt` / `.kv dd` | 键值说明表 |
| `.bench` / `.bench-track` / `.bench-fill` | 横向对比条 |
| `.badge.direct/.tailnet/.derp/.relay/.offline/.plain` | 路径徽章 |
| `table` / `thead` / `tbody` | 表格 |
| `.quiz` / `.quiz-item` / `.quiz-q` / `.quiz-opts` / `.quiz-opt` / `.quiz-feedback` / `.quiz-score` | **不启用**：用户要求纯科普讲解，不做测验、选择题与评分 |
| `.nextprev` / `.dir` / `.ttl` / `.empty` | 上下课导航 |
| `.refs` / `.ask-ai` / `.footer` | 结尾区 |

SVG 内部可用类名：`.svg-label`（正文标签）、`.svg-sub`（次要说明）、`.svg-node`（白底节点）、
`.svg-accent`（主色节点）、`.svg-warm`（暖色节点）、`.svg-line`（连线）、`.svg-flow`（带箭头主线）、`.svg-dash`（虚线）。

## 4. 硬性约束

1. **HTML 属性里禁止出现英文直双引号**。解释文案里要引用词语时，用中文书名号/引号「」或『』，否则属性会被截断。
2. **图形只能用内联 SVG 或 CSS**，禁止 ASCII 字符画（`┌─┐│` 之类）、禁止 emoji 当图标（图标用 lucide 风格 path，`stroke="currentColor"`）。
3. SVG 文字用 `.svg-label` / `.svg-sub`；中文标签字号不小于 11px，重要标签 12–13px。
4. 每一课**至少两张图**（一张全景图 + 一张对比/时序图），图必须能独立看懂。
5. 每课末尾必须有「本课要点回顾」：3–6 条要点，每条一句话复述核心结论，可加粗关键词。
   **不要提问、不要选项、不要判分、不出现任何测验组件**（用户明确要求纯科普讲解）。
6. 每课必须给出 **2–4 条延伸阅读**，其中至少一条是官方一手文档（带真实 URL），至少一条落到 SyncCat 自己的文档。
7. 引用事实时区分「官方文档事实」与「我们的产品化设想」，不要把设计稿里的设想说成官方已有能力。
8. 不写死具体测速数字（项目尚无实测数据）；需要数字时用"待 TP04 实测"标注。
9. 移动端不出现横向滚动（长表格可包在 `.figure` 风格的溢出容器里）。

## 5. 事实清单（写作必须遵守，不得自行发挥）

### 5.1 Syncthing 同步机制（来源：https://docs.syncthing.net/users/syncing.html）

- 块大小 128 KiB 到 16 MiB；同一文件内块等大，末块可更小。
- 每块计算 SHA256；得到块列表（offset / size / hash）。
- 发现变更的两种方式：文件系统通知（watcher）与定期全量扫描；默认 watcher 开启、全量扫描每小时一次；
  watcher 会把变更累积约 10 秒（`fsWatcherDelayS`）再触发扫描，删除再额外延后 1 分钟。
- 全量扫描按修改时间 / 大小 / 权限位判断变化，命中后才重新计算哈希（rehash）。
- 索引数据库在配置/数据目录，文件名形如 `index-*`。
- 冲突处理：较旧修改时间的文件被改名为 `<filename>.sync-conflict-<date>-<time>-<modifiedBy>.<ext>`；
  修改时间相同则比较设备 ID 前 63 位；冲突副本会被当作普通文件继续同步。
- 永不直接写目标文件：先写 `.syncthing.<file>.tmp`（Windows 为 `~syncthing~<file>.tmp`），
  完整后再改名覆盖；临时文件最多保留约一天。
- `.syncthing.` 与 `~syncthing~` 前缀属于 Syncthing 命名空间，会被自动忽略。

### 5.2 BEP v1 协议（来源：https://docs.syncthing.net/specs/bep-v1.html）

- 分层：BEP 运行在 TLS 1.3（或更高）之上，下层是可靠传输；传输协议必须保证可靠包送达。
- 设备身份使用预共享证书指纹（SHA-256），即 Device ID。
- 连接建立后、认证之前，双方必须交换 Hello 消息（magic 0x2EA7D90B，含设备名/客户端名/客户端版本）；认证不通过则断开。
- 消息类型：CLUSTER_CONFIG / INDEX / INDEX_UPDATE / REQUEST / RESPONSE / DOWNLOAD_PROGRESS / PING / CLOSE。
- ClusterConfig 必须是认证后的第一条消息，包含文件夹列表、设备列表、地址列表、index_id、max_sequence。
- Index 表示文件夹完整内容（取代旧索引）；IndexUpdate 是在既有索引上的增量补充。
- 增量索引（delta index）：靠 {index ID, 最大 sequence} 定位"上次同步到哪"，只补传序号更大的条目。
- Request 携带 folder / name / offset / size / hash；Response 携带 data 或错误码。
- 版本向量（Vector）由若干 {设备 ID 前 64 位, 计数} 组成，Folder+Name+Version 唯一确定某时刻的文件内容。
- 共享模式：SEND_RECEIVE / SEND_ONLY / RECEIVE_ONLY / RECEIVE_ENCRYPTED。
- Ping：若 90 秒内没有其他消息则发送，用于保活 NAT 映射。

### 5.3 发现与中继（来源：https://docs.syncthing.net/users/stdiscosrv.html 与 /users/relaying.html）

- 发现服务器（stdiscosrv）只负责"帮忙找到对方的地址"，不承载文件数据；默认使用官方公共集群（`default`），也可自建，默认端口 8443。
- 中继（relay）只在直连失败时启用；中继转发的是已加密数据，端到端加密不被破坏；
  但中继方能看到你的 IP、设备 ID 与流量体积；连接期间会周期性重试直连，成功即切回直连。
- 中继配置形如 `relay://<host>[:port]/?id=<relay device ID>`。

### 5.4 Tailscale 与 tsnet（来源：https://tailscale.com/docs/concepts/what-is-tailscale 与 https://tailscale.com/docs/features/tsnet）

- Tailscale 基于开源 WireGuard 协议建立点对点加密连接，组成 tailnet（网状虚拟网络）。
- 跨 NAT 与防火墙无需端口映射或复杂防火墙规则；尽量去中心化，流量直接走设备之间，避免中心网关瓶颈。
- 官方协调服务只负责身份、节点信息与连接协调，不承载文件数据；直连失败时可经 DERP 中继或 Peer Relay 转发。
- `tsnet` 是把 Tailscale 嵌入 Go 程序的库，使用**用户态 TCP/IP 栈**；无需安装系统级守护进程，也不需要管理员权限或虚拟网卡驱动。
- `tsnet.Server.Start()` 会创建节点并输出一个 Tailscale 授权登录 URL（也可改用 auth key 预授权）。
- `tsnet.Server.Listen(...)` / `Dial(...)` 暴露标准 `net` 接口；同一台机器可运行多个身份、拥有不同 IP 与 ACL。
- 官方文档明确：tailnet 内 IP 与设备强绑定，tsnet 的价值之一是让一台机器承载多个独立身份。

### 5.5 SyncCat 自身设计（来源：wiki/技术架构方案v2.md 与 docs/讨论方案/p2p-sync-architecture-discussion.md）

- 技术栈：桌面端 Tauri 2 + React + TypeScript；Go 管理服务（Sidecar / 容器主进程）；同步引擎为官方 Syncthing v2.0+ 二进制（不 Fork）。
- Go 管理层通过 REST API / Events API 与引擎解耦；不修改官方源码；版本锁在 `src/scripts/syncthing.lock.json`。
- 静默托管：Windows 下用 `CREATE_NO_WINDOW` 隐藏控制台窗口；使用独立配置/数据库目录，避开官方默认端口 8384（GUI）与 22000（同步）。
- 网络适配器抽象 `NetworkProvider`：统一暴露节点发现、建连代理（Listen/Dial）、路径类型上报（直连 / Relay / DERP）、延迟与速度采样。
- 三种手动网络模式：原生优先、Tailscale 优先、仅 Tailscale；不做黑盒自动热切换。
- 四类路径徽章配色（与界面原型一致）：绿=物理直连、蓝=Tailnet、琥珀=DERP、灰=ST Relay/离线。
- 用户阅读层日志回答"什么时间、哪台设备、做了什么、文件从哪来到哪去"，来自 Events API；
  AI 诊断层为脱敏 JSONL，按模块 `syncthing_engine` / `tsnet_net` / `agent_lifecycle` / `speed_probe` 分类。
- 主动测速必须走两端 Go 服务之间的内存字节流，严禁往同步目录写测试文件。
- 服务节点（Docker）提供常驻副本、Web 文件查阅、Rclone/Restic 独立冷备；备份目标严禁加入普通双向同步任务。
- 资源库保护走"沿用原生监听与扫描时机 + 切换设备前手动核验"，不做协同级文件锁。

## 6. 验收清单（每篇交付前自检）

- [ ] 结构与骨架一致（head / masthead / hero / section / 要点回顾 / refs / nextprev / footer）
- [ ] 至少 2 张内联 SVG，且 `viewBox` 齐全、无 ASCII 画、无 emoji 图标
- [ ] 含「本课要点回顾」（3–6 条），且全文无测验组件、无 `quiz.js` 引用
- [ ] 延伸阅读含 ≥1 条官方一手文档真实 URL 与 ≥1 条 SyncCat 内部文档链接
- [ ] 事实与第 5 节一致；无编造的实测数字
- [ ] 上下课导航链接指向真实存在的文件
- [ ] 移动端不横向溢出
