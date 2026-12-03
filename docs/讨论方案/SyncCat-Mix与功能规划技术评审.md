# SyncCat Mix 与功能规划技术评审

> 评审日期 2026-12-02。用途为 TP01 讨论与 M0 技术探路。技术结论基于当前仓库、官方文档及注明版本的上游源码，运行、性能及跨平台兼容性仍待实测。

## 1. 结论与仓库现状

现有总体选型可行。**官方 Syncthing 承担文件同步，Go 承担引擎托管、产品逻辑与可选组网，Tauri/Rust 承担桌面系统能力，React/TS 共享桌面和 Web 界面，Docker 服务节点独立提供 Web 与备份。** 最大的投入在各层之间的契约、数据安全、真实状态证明，以及跨平台交付。

| 最影响决策的原型承诺 | 核对结果及可交付口径 |
| --- | --- |
| 一体登录后自动配对 | 每台 SyncCat 可用官方浏览器流程加入 Tailnet。Syncthing 设备信任与 Folder 共享各需确认，界面可在同一向导串联。 |
| 原生优先、TS 优先、仅 TS、故障回退 | 三种策略需要明确谁管理入站、出站和重连。仅 Tailnet 可按节点和连接约束实现并验收。并列候选地址只能提供候选可达性，确定优先和可靠回退须另做控制和验证。 |
| 子目录快扫、插队和“可切换” | 支持本机局部扫描；优先接口对象是队列中的单文件。“可切换”应基于指定目标已报告的最新状态，有离线或证据缺失时显示待确认。 |
| 精确全网文件去向与拓扑 | 单节点可展示直连邻居、接入路径、可观察事件及对端报告的空间进度。全网拓扑需要额外采集，逐文件每一跳及真实操作时间只能按证据标注。 |
| 30 天 / 20 版与冲突处理自动归档 | Simple 版本保留支持按文件配置两项上限，适用于远端更新或删除导致的本地替换。本机主动覆盖、冲突解决和编辑前保留需有 SyncCat 自己的安全写入流程。 |
| Web 文件查看、轻编辑与冷备 | 服务节点首版可交付授权空间内的浏览、预览与下载；远程轻编辑及恢复覆盖有独立的鉴权、并发与数据安全成本。冷备用独立加密快照仓库，与普通同步隔离。 |

**实际开发位置。** `src/` 只有目录占位和 SVG 资源，尚无应用源码、`src/VERSION` 或 `src/scripts/syncthing.lock.json`。Mix 的吞吐、资源数字、PIN、冻结、向导和切换结果使用演示数据及本地脚本。离线 Syncthing API 文档也标记版本待锁定。核对时上游发布页将 Syncthing v2.1.7 标为 Latest，可作为 M0 候选；`v2.0.7`、`41 MB`、`43.6 MB/s`、`78%` 等现有数字分别属于设计示例或演示值。详见 [Mix 原型](../../todo/TP02-界面与视觉设计/界面原型-Mix完整版.html)、[TP01 早期功能参考](../../todo/TP01-功能设计与规划讨论/早期功能构思与原型参考.md)、[架构 v2.3](../../wiki/技术架构方案v2.md)、[UI 视觉与交互规范](../../wiki/UI视觉与交互规范.md)、[本地 API 缓存说明](../../Syncthing-API-docs/README.md)和 [Syncthing 发布页](https://github.com/syncthing/syncthing/releases/tag/v2.1.7)。

以下工作量为**单一工程师等效人日的粗估**，包含功能开发和该功能的基本验证。低约 1–3 人日，中约 4–8 人日，高约 9–18 人日，专项表示估前需验证或会超出该区间。功能行共享底座和测试，整期估算见第 7 节。官方能力以具体文档、SDK 或上游实现为依据，SyncCat 界面文案和模块契约属于评审建议。

## 2. 设备、网络与跨网行为

### 2.1 授权、配对与原生节点

| 功能 | 官方条件与 SyncCat 实现口径 | 成本 / 建议阶段 |
| --- | --- | --- |
| 桌面首次授权、独立身份 | `tsnet` 是进程内用户态节点，独立状态目录可持久化身份。首跑获取官方登录 URL，由系统浏览器完成授权，Go 观察入网状态并处理待批准、取消、注销、过期与授权重试。M1 引导仍可完成原生同步，TS 步骤在 M2 按能力出现。 [tsnet](https://tailscale.com/docs/features/tsnet) · [Go SDK](https://pkg.go.dev/tailscale.com/tsnet#Server) · [设备批准](https://tailscale.com/docs/features/access-control/device-management/device-approval) · [密钥过期](https://tailscale.com/docs/features/access-control/key-expiry) | 中；M2 |
| 管理员集中发放、无头注册 | 官方 OAuth **client** 是 client credentials，可用管理员配置的 scope 和 tag 生成 auth key。另有 OAuth **app** 设备发放的授权码流程，要求管理员注册、用户在同一 Tailnet、回调及 client secret。一般桌面推荐官方交互登录，HomeLab 可由用户提供一次性 auth key，受管部署再评估管理员发放；桌面安装包不得携带共享 OAuth secret。 [OAuth clients](https://tailscale.com/docs/features/oauth-clients) · [OAuth apps 设备发放](https://tailscale.com/docs/features/oauth-apps/device-provisioning) · [tsnet 认证](https://tailscale.com/docs/reference/tsnet-server-api) | 中；受管发放专项 |
| 配对码、待确认设备/空间、首次引导 | 两端需相互信任 Syncthing Device ID，然后共享并接受相同 Folder ID。产品可先用手动 ID、一次性配对码或二维码携带经核对的设备信息，再通过 REST 完成配置；纯短码自动交换还需可达的信令或握手。Tailnet 邻居仅作为候选设备；自动匹配 Syncthing ID 需要对端 SyncCat 公布身份并由用户确认。发现、配对、接受共享分步展示，允许重试和恢复。 [Syncthing 入门](https://docs.syncthing.net/intro/getting-started.html) · [Config REST](https://docs.syncthing.net/rest/config.html) · [待接入设备](https://docs.syncthing.net/rest/cluster-pending-devices-get.html) · [待接收空间](https://docs.syncthing.net/rest/cluster-pending-folders-get.html) | 手动低–中，自动码中–高；M1 → M2 |
| 冻结、解冻、全部暂停与 PIN | Syncthing 有设备暂停及 `paused`、空间暂停。设备冻结影响本机与该设备的直接同步关系，已存在远端的文件及经第三台共享设备传播的更新仍由各节点配置决定。PIN 用于本机操作验证，正式版用独立设定、限频与审计；Web 的身份和高风险操作再次鉴权由服务端控制。自动暂停原因要独立记录，解除低电等条件时只恢复由该条件暂停的项。 [Pause REST](https://docs.syncthing.net/rest/system-pause-post.html) · [Config REST](https://docs.syncthing.net/rest/config.html) | 暂停低；PIN 与状态仲裁中；M1 基础、M3 完善 |
| 原生 ST + TS NAS 与接入状态 | 主动互通取决于双方设备/空间配置、可达 TCP 地址、端口、访问策略、NAS 版本与权限。原生 NAS 的状态显示可选，通过 HTTPS/可信通道由 Go 保存 API Key、白名单读取少量端点。Syncthing API Key 具备写配置等权限，“只读”是 SyncCat 产品接口的约束。古老版本按端点探测降级。DSM 7 官方 TS 包默认允许入站，其他应用主动出站需按官方条件启用 TUN；优先验证桌面主动连 NAS 的形态。 [Syncthing REST 认证](https://docs.syncthing.net/dev/rest.html) · [Synology 出站条件](https://tailscale.com/docs/integrations/synology) | 互通中，广泛 NAS 兼容专项；M2 互通验证，状态接入低优 |

### 2.2 数据通道与路由策略

**M0 推荐探路用每个已配对目标的显式 TCP 桥接。** 出站时，Go 为对应设备提供环回端口，Syncthing 以 `tcp://127.0.0.1:端口` 连接，Go 再通过 `tsnet.Dial` 连对端 Tailnet。入站时，对端 Go 通过 `tsnet.Listen` 收到 TCP 后原样转发到本地 Syncthing 同步监听，Syncthing 之间继续验证 Device ID 并处理 BEP/TLS。Bridge 维护明确的 Device ID、Tailnet 节点及流标识，处理 ACL、半关闭、超时、生命周期和并发。入站转成环回连接后要保留桥自己的观测；同一监听位同时收取多种入口时，准确关联到 Syncthing 连接是验证项。官方 SOCKS/HTTP 代理是出站能力，配置作用在进程层；它可以作为探路备选，逐设备策略与入站仍需设计。SDK 有 UDP `ListenPacket`，而 QUIC 经过桥接需要额外的数据报映射、超时管理及测试，首条 Tailnet 路径先跑 TCP。 [tsnet Go SDK](https://pkg.go.dev/tailscale.com/tsnet#Server) · [Syncthing 代理](https://docs.syncthing.net/users/proxying.html) · [BEP 规范](https://docs.syncthing.net/specs/bep-v1.html)。

| 策略 | 工程条件 | 成本 / 建议 |
| --- | --- | --- |
| 原生连接 | 交给 ST 发起原生 TCP/QUIC，按配置使用发现和 ST Relay。ST 自身存在转为直连的行为，TS 本身也会在 DERP、Peer Relay、Direct 间重新探测；应用层保持用户所选策略。 [Syncthing Relay](https://docs.syncthing.net/users/relaying.html) · [Tailscale 连接类型](https://tailscale.com/docs/reference/connection-types) | 低；M1 |
| 优先原生 / 优先 Tailnet | ST 可配置静态地址与 `dynamic`，内部优先等级按 TCP/QUIC、LAN/WAN、Relay 等处理，同分组可能并行拨号。环回代理在 ST 眼中是 TCP，当作候选同时配置时不得描绘为有序回退。真优先需要管理候选和双向入站、独立验证断开到重连耗时及自动恢复条件。 [ST 配置](https://docs.syncthing.net/users/config.html) · [v2.1.7 优先级配置源码](https://github.com/syncthing/syncthing/blob/v2.1.7/lib/config/optionsconfiguration.go) · [拨号选择源码](https://github.com/syncthing/syncthing/blob/v2.1.7/lib/connections/service.go) | 手动选定通道中–高；可靠自动回退专项，先实测再承诺 |
| 仅 Tailnet | 全节点严格模式可让 ST 只绑定受管桥可达的环回地址，由桥消费 Tailnet 流；控制原生发现、ST Relay、NAT/端口映射、环回以外的入/出站、已建立连接，并测试 Tailnet 断开时同步暂停。启用严格模式仍可能走 Tailscale DERP 或 Peer Relay。若要求禁用 Tailscale 官方 DERP，需要 tailnet 策略权限并评估可达性。 [ST 配置](https://docs.syncthing.net/users/config.html) · [Tailnet policy 与 DERP](https://tailscale.com/docs/reference/syntax/policy-file#derpmap) | 高；M2 探路，验证后显示为严格策略 |
| 某空间“仅 TS”、中继隐私 | ST 的连接和 ACL 约束主要落在设备/节点上，同一设备连接承载多个 Folder。首版以整个节点或已验证的设备连接策略展示。单空间强隔离需隔离设备组或引擎实例，涉及额外身份、资源、配置迁移。公网 ST Relay 转发加密数据，运营方可见注册时的公网 IP、Device ID 和流量规模；全局发现也有元数据暴露面。 [允许的远端网段](https://docs.syncthing.net/advanced/device-allowednetworks.html) · [安全说明](https://docs.syncthing.net/users/security.html) · [BEP](https://docs.syncthing.net/specs/bep-v1.html) | 按空间隔离高/专项 |
| 借用系统 Tailscale、私有 DERP、全机 VPN | 系统 TS 是独立适配器，需检测实际路由、LocalAPI 权限、网络冲突和官方客户端版本；使用系统出口时仍要测吞吐。私有 DERP 或 Peer Relay 是 tailnet 运维决策，有管理员权限和部署、维护成本；调整需验证控制面、ACL、丢包和回退。自带全机 VPN 涉及系统权限、网络接口和签名，超出当前规划。 [LocalAPI SDK](https://pkg.go.dev/tailscale.com/client/local) · [DERP](https://tailscale.com/docs/reference/derp-servers) · [Peer Relay](https://tailscale.com/docs/features/peer-relay) | 系统 TS 中–高；DERP/全机 VPN 专项 |

从网络策略到同步状态分两层取证。ST `/rest/system/connections` 给引擎所见的连接类型、地址和计数；直接连接显示“原生直连 TCP/QUIC”或“ST Relay”。桥接连接需同时有 Go 流量关联和 Tailscale 活跃连接的状态证据，再显示“TS Direct / TS DERP / TS Peer Relay”；缺证据、非活跃或多个链路并行时显示未知或混合。只有 Tailnet 地址、`Relay` 区域字段或本次 `ping` 的路径都不足以单独证明某批文件的实际走向。记录采样时间、计数重置及路径切换窗口。 [ST Connections REST](https://docs.syncthing.net/rest/system-connections-get.html) · [Tailscale 状态字段](https://pkg.go.dev/tailscale.com/ipn/ipnstate#PeerStatus) · [Tailscale 路径判断](https://tailscale.com/docs/reference/connection-types)。

| 界面能力 | 可交付口径 | 成本 / 建议 |
| --- | --- | --- |
| 概览在线数、全网拓扑画布和箭头 | 默认展示本机已配置设备、本机直接观测边及状态时效。在线分别指 Tailnet 可见、引擎在线、Web/API 可达，面板保留各自含义；灰线表示当前无观测或已离线，并标注来源。全网边需要每台授权节点报送观察值、去重及过期。拓扑箭头可显示采样窗口收发方向，具体文件的转发链另有取证成本。 | 本机图中；全网采集中–高，M2+ |
| 瞬时/均值/峰值、被动档案、三网直连占比、RTT | 计数差除以时间得到观察到的吞吐，包含协议开销，按设备或可归因连接记录。RTT 只显示量测来源及时间，无测量显示空缺。运营商标签由测试配置或用户标记；计算占比前注明分母是样本时长、建连次数或字节量，并保留未知分组。没有数据期间显示样本不足。 [ST Connections REST](https://docs.syncthing.net/rest/system-connections-get.html) · [Tailscale 路径采样](https://tailscale.com/docs/reference/connection-types) | 中–高；M2 |
| 内存流测速 | 两端 SyncCat Go 之间授权测速，限制并发、时长和数据量，支持单向/双向、取消、计费暂停和测量时间。展示探测通道的吞吐与 RTT；真实文件速度还受磁盘、扫描、索引和文件数量影响。原生 NAS 通过引擎计数提供被动值。Tailscale 底层直连/中继按测速期间采样。 | 中；M0 可做最小验证，产品化 M3 |

## 3. 同步空间、内容与恢复

| 功能 | 官方能力、实现及验收口径 | 成本 / 建议阶段 |
| --- | --- | --- |
| 建空间、选择目录、共享、开目录、进度、调试错误 | 用 Folder ID 做跨设备标识，路径由各节点单独配置；创建、授权、对端接受是可恢复的小步骤。REST 提供配置、状态、就绪/待处理、完成度、错误等视图。桌面 Rust 调系统定位文件夹，Web 展示授权空间和相对路径。持续进度以空间和设备为单位；`DownloadProgress`/`db/need` 可补充本机接收进度，Mix 某文件对应目标、路径、即时速率等需另有证据。 [Config](https://docs.syncthing.net/rest/config.html) · [DB Completion](https://docs.syncthing.net/rest/db-completion-get.html) · [DB Need](https://docs.syncthing.net/rest/db-need-get.html) · [Events](https://docs.syncthing.net/dev/events.html) · [Tauri Opener](https://v2.tauri.app/plugin/opener/) | 中；M1 |
| 双向 / 只发送 / 只接收 / “不向外发送” | 原生是 `sendreceive`、`sendonly`、`receiveonly`、`receiveencrypted`。只接收意味着本地修改不会上传，集群收到的版本仍可转送。“完全不向外传文件”是不同需求，需要独立的拓扑或其他传输机制。Receive Encrypted 是非信任设备接收密文，官方仍提示测试性质，接收端无法作为用户浏览的明文原始目录。建议首版只展示与原始文件承诺相容的前三项。 [Folder Types](https://docs.syncthing.net/users/foldertypes.html) · [Untrusted Devices](https://docs.syncthing.net/users/untrusted.html) | 前三项低；纯单向数据策略/密文节点专项 |
| 监控、扫描、续传、限速、暂停、隐藏文件和元数据 | 同步与分块校验由 ST 完成；文件监听延迟和全量扫描间隔以 Folder 配置，关键小文件模板按实测调参。忽略规则含本机 `.stignore` 和引擎保留路径。隐藏目录可同步，但别把隐藏属性、ACL、扩展属性、符号链接、大小写行为和 NTFS/macOS/Linux 元数据都承诺一致。限速单位为 KiB/s，按全局/设备并结合 LAN 限速及环回桥的影响验证。 [同步原理](https://docs.syncthing.net/users/syncing.html) · [配置](https://docs.syncthing.net/users/config.html) · [忽略规则](https://docs.syncthing.net/users/ignoring.html) · [FAQ 同步内容](https://docs.syncthing.net/users/faq.html#what-things-are-synced) | 中；M1 基础，跨平台调优随验证 |
| Eagle / Obsidian / 通用文档 / 大文件模板、策略批改与导出 | 模板是 SyncCat 配置组合，需保留库结构和必要的隐藏配置，区分高频私有设置与要共享的文件，按应用与文件系统做样本验证。导出应使用有版本号的白名单 DTO，批改逐空间反馈成败与重试；过滤现有忽略规则之前先显示影响范围。 [Eagle 同步帮助](https://eagle.cool/support/article/why-eagle-libraries-dont-sync-between-computers) · [Obsidian 数据存储](https://obsidian.md/help/data-storage) · [Obsidian 同步说明](https://obsidian.md/help/sync-notes) | 模板中；批改中；M1/M3 |
| 重点关注整空间或子目录、“局部 2 秒”“应用已退出”“100% 一致” | 将重点标记保存在 SyncCat，`POST /rest/db/scan?folder=…&sub=…` 扫本机目录；v2.1.7 等待初扫，并在同一空间的运行器内串行。`db/prio` 仅提前本机下载队列中的已有单文件。切换前以指定源/目标、在线与数据时间、扫完后的状态、待同步/错误/冲突和用户确认关闭应用出具核验；Folder completion 是空间级指标。子目录可以对本机和对端待同步列表做有界分页、前缀过滤，再用对端回报或索引版本补证。未扫完、离线、超时、仍有写入均显示待确认。应用退出现阶段由用户确认。 [DB Scan](https://docs.syncthing.net/rest/db-scan-post.html) · [v2.1.7 扫描实现](https://github.com/syncthing/syncthing/blob/v2.1.7/lib/model/folder.go#L307-L330) · [DB Prio](https://docs.syncthing.net/rest/db-prio-post.html) · [DB Completion](https://docs.syncthing.net/rest/db-completion-get.html) · [DB Remote Need](https://docs.syncthing.net/rest/db-remoteneed-get.html) | 标记和本地快扫中；可核验目标进度高；M0 验证，M3 完整 |
| 版本留存、历史浏览与恢复 | ST File Versioning 按节点、空间配置；Simple 可同时设置保留数量和清理天数，Staggered 使用固定时间梯度和最大年龄。归档来自远端触发的替换或删除；历史主要存放在配置了版本保留的节点。REST 有版本枚举和恢复，恢复主路径属于会再次同步的写操作；先预览/导出原版本，执行时检查版本和权限。 [File Versioning](https://docs.syncthing.net/users/versioning.html) · [版本列表](https://docs.syncthing.net/rest/folder-versions-get.html) · [版本恢复](https://docs.syncthing.net/rest/folder-versions-post.html) | 配置低–中；历史浏览/恢复中；M1 配置、M3 完善 |
| 文本/图片/PSD 冲突，保留本地/保留副本/导出两份，批量处理 | ST 把冲突副本作为普通文件继续传播；自研冲突识别与聚合，文本 Diff、常见图片并排、二进制显示时间/大小/摘要并支持另存或系统打开。完成本地覆盖前由 SyncCat 把被淘汰版本安全归档到受保护路径，校验两份输入未改变，再发布写入并逐项回报；本地操作不应依赖 ST 代做归档。PSD 的图层、画板、色彩空间差异需专用解析，完整结构对比是独立项目。 [Syncthing 冲突处理](https://docs.syncthing.net/users/syncing.html#conflicting-changes) · [Adobe PSD/PSB 规格](https://www.adobe.com/devnet-apps/photoshop/fileformatashtml/) | 基础 Diff/安全处理高，批处置中，PSD 专项；M3 |

### 3.1 Web 内容浏览和轻编辑

- **服务节点首版只读，高。** 按已绑定的空间 ID 和相对路径授权，平台侧能力是目录分页、缩略图、图片和受限文本预览、下载、审计。文件接口使用 Go 受根限制的 `os.Root` 或等价方案，并限定可见文件类型、大小和特殊目录；只读文件访问器与负责同步写入的 ST 分权。预览内容作为数据使用，危险类型以附件下载；限制解码尺寸、预览并发和缓存，确保浏览器不会执行同步目录中的主动内容。Docker 目录显式挂载、UID/GID 和目录可写性在 NAS 上验收。 [Go 根目录限制](https://go.dev/blog/osroot) · [Go os.Root](https://pkg.go.dev/os#Root) · [Docker bind mounts](https://docs.docker.com/engine/storage/bind-mounts/)。
- **桌面有限预览与 Web 写入分别估算。** 桌面 M1 先打开本地文件夹或交由系统应用处理。桌面轻编辑可作为仅在窗口打开时运行的功能。Web 上传、保存 Markdown、恢复覆盖、批量操作均需要独立授权、再次鉴权、审计、基于内容版本的并发检查及安全替换，建议单列确认。保存成功表示文件已落地，之后由监听/扫描进入同步，按钮文案宜为“已保存，等待同步”。浏览器下载后可用本机程序打开；网页系统打开/定位远端所在系统目录属于另一项宿主能力。 [Tauri Opener](https://v2.tauri.app/plugin/opener/) · [Syncthing 扫描机制](https://docs.syncthing.net/users/syncing.html)。
- **FileBrowser Quantum 的使用判断。** 官方项目具备目录授权、预览、用户和认证等能力，可做对照原型或独立部署证据；作为正式依赖还要验证与共享 React、统一登录、空间权限、操作审计和升级的整合。当前拟议主线是 Go 提供克制的只读接口，优先统一权限和维护面。 [FileBrowser Quantum 官方文档](https://filebrowserquantum.com/en/docs/)。

## 4. 桌面托管、日志与系统体验

| 功能 | 官方条件与 SyncCat 实现口径 | 成本 / 建议阶段 |
| --- | --- | --- |
| 静默托管与既有应用共存 | Tauri 按目标架构打包 Go sidecar；Rust 监督 Go，Go 管理官方 ST，使用独立配置、数据和私钥，应用锁防止同实例重复启动。ST GUI/REST 绑定专用环回端口，原生同步单独配置 TCP/UDP 端口，同时核对本地发现 UDP 21027、NAT 映射和 tsnet 底层监听。ST 使用 `--no-browser` 与随包更新策略，Windows 两段进程创建都要验证无控制台。处理端口碰撞、优雅停机、进程树清理、异常重启退避和就绪探针；`--no-restart` 仍可有引擎 monitor，不能据此假设只有一个 ST PID。 [Tauri Sidecar](https://v2.tauri.app/develop/sidecar/) · [ST CLI](https://docs.syncthing.net/users/syncthing.html) · [ST 防火墙端口](https://docs.syncthing.net/users/firewall.html) · [Windows 进程创建标志](https://learn.microsoft.com/en-us/windows/win32/procthread/process-creation-flags) | 中–高；M1 |
| 托盘销毁/重建、静默自启、托盘卡片、通知 | Tauri 支持托盘、销毁并重建 WebView 窗口和各平台自启。退托盘时关闭渲染窗口及订阅，Go 与 ST 持续工作；统计核验实际进程树，区分渲染器、浏览器、GPU 等运行时进程。托盘常驻使用原生图标/菜单，悬浮卡若需 WebView 则按需创建和释放，Linux/Wayland 等行为按桌面环境降级。首版承诺用户会话登录后的静默自启，登录前系统服务属于额外部署。 [Tauri 托盘](https://v2.tauri.app/learn/system-tray/) · [销毁 WebView 窗口](https://tauri.app/reference/javascript/api/namespacewebviewwindow/#destroy) · [自动启动](https://v2.tauri.app/plugin/autostart/) · [通知](https://v2.tauri.app/plugin/notification/) · [WebView2 进程与性能](https://learn.microsoft.com/microsoft-edge/webview2/concepts/performance) | 中–高；M1 托盘/自启，M3 悬浮卡与通知 |
| 计费热点、电源变化及低电暂停 | Windows 用网络费用类型/通知及电源状态；macOS 用 Network.framework 的 expensive 路径提示及 IOKit 电源状态；Linux 依赖 NetworkManager 和 UPower，需支持缺失、未知和推断状态。规则区分接电、未知、低电阈值和恢复滞回，后台运行且可与手动冻结并存。同一设备多出口或用户态代理时要实测 OS 的费用判断能否对应同步出口。 [Windows 网络费用](https://learn.microsoft.com/windows/win32/api/netlistmgr/nn-netlistmgr-inetworkcostmanager) · [Windows 电源](https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-getsystempowerstatus) · [Apple isExpensive](https://developer.apple.com/documentation/network/nwpath/isexpensive) · [Apple IOPowerSources](https://developer.apple.com/documentation/iokit/iopowersources_h) · [NetworkManager](https://www.networkmanager.dev/docs/api/latest/nm-dbus-types.html) · [UPower](https://upower.freedesktop.org/docs/UPower/) | Windows 中，多平台高；M3 |
| 实时和 24h 均值、索引规模、磁盘告警 | Go/Rust 采样明确的进程与指标，将 Rust、Go、ST、渲染进程的统计范围标注清楚。区分工作集/RSS、堆统计和整机磁盘 I/O；近 24h 均值随采样覆盖率一起显示，有间断时按观测窗口。索引条数使用版本适配后的空间统计，避免读取 ST 的内部 SQLite。未启用拓展按“无拓展进程/任务常驻”验收，通用壳和产品占用按实际平台测量。 [ST System Status](https://docs.syncthing.net/rest/system-status-get.html) · [DB Status](https://docs.syncthing.net/rest/db-status-get.html) · [WebView2 性能](https://learn.microsoft.com/microsoft-edge/webview2/concepts/performance) | 中；M1 验证基线，M2/M3 指标展示 |
| 浅/深色、固定浮层、五步引导、搜索与通知中心 | React 共用页面、组件和主题，直达命令按设备/空间/活动元数据或功能模块查询。Mix 的布局对比和规范弹窗用于原型评审，正式页面按已定 UI 规范选定布局。桌面与 Web 分别绑定系统能力和下载能力，快搜快捷键默认是应用内，注意 macOS 修饰键、小窗口与可访问焦点。 | UI 中；M1 核心体验，M3 搜索/通知等完善 |
| 用户流水、聚合、筛选与导出 | 明确订阅本机/远端变化事件；`LocalChangeDetected` 表示扫到变化的时间，`RemoteChangeDetected.modifiedBy` 是短修改者标识，`ItemFinished` 给本机接收结果，`RemoteIndexUpdated` 和 `FolderCompletion` 给远端索引或空间级进展。用“本机检测”“对端已报告”“疑似重命名”“等待确认”明确证据；可选对端 SyncCat 上报可加强部分文件的落地证据。按空间、目录、事件类型和观察来源聚合，考虑 10 秒超 20 条时限制明细持久量并保留摘要。单次删除超 50 项可以做观察后的告警，阻挡删除传播需要另行设计。 [事件长轮询](https://docs.syncthing.net/rest/events-get.html) · [LocalChangeDetected](https://docs.syncthing.net/events/localchangedetected.html) · [RemoteChangeDetected](https://docs.syncthing.net/events/remotechangedetected.html) · [ItemFinished](https://docs.syncthing.net/events/itemfinished.html) · [FolderCompletion](https://docs.syncthing.net/events/foldercompletion.html) · [官方审计边界](https://docs.syncthing.net/users/faq.html#does-the-audit-log-contain-every-change) | 高；M3 |
| AI 诊断流、错误中心和一键导出 | ST v2 的设施级结构化日志、错误列表以及 TS 连接状态是输入，Go 生成可筛选 JSONL，事件流和引擎重启分段。消息、绝对路径及 URL 都可能带敏感信息，先构造允许字段、归一化错误再落盘，导出只带脱敏后的事件、拓扑与版本摘要。日志能力只展示来源实际提供的原因，网络探测和内部链路样本区分开。 [ST v2 变更](https://github.com/syncthing/syncthing/blob/v2.1.7/relnotes/v2.0.md) · [ST Log](https://docs.syncthing.net/rest/system-log-get.html) · [ST Log Levels](https://docs.syncthing.net/rest/system-loglevels-get.html) · [TS 通知接口](https://pkg.go.dev/tailscale.com/client/local#Client.WatchIPNBus) | 中–高；M2 |
| 两层按天数、实际体积滚动 | 流水 DB 在事件与游标同事务写入；游标缺口或引擎重启后重取当前状态并记历史缺口。日志目录按实际磁盘空间验收，SQLite 删除行后还需处理主库空闲页和 WAL，持续读与导出不能拖住检查点。实现分批淘汰、写入配额和回收策略，统一文档中的 30 天/50 MB 与 14 天/20 MB × 5 的单位及短时超量口径。 [SQLite WAL](https://www.sqlite.org/wal.html) · [SQLite VACUUM](https://sqlite.org/lang_vacuum.html) · [ST 事件游标](https://docs.syncthing.net/rest/events-get.html) | 中；M2 诊断、M3 流水 |
| 锁版本、配置导出、重置、卸载和原生接管 | 两个版本真相源分别为 `src/VERSION` 与 ST lock，按 OS/架构下载官方资产并校验 SHA256，禁止引擎独立升级，打包注入版本并保留可取得对应源码的许可通知。脱敏配置导出用于策略迁移；保留 Device ID 必须迁移证书及私钥，Folder ID 来自配置。迁移要求停原实例、校验路径与版本、保留原配置供回滚并验证 SQLite 正向迁移；老 NAS 长期离线需验证 v2 墓碑保留期限相关行为。卸载和重置前按登记的应用目录与已配置同步根、版本目录做交叠检查，有交叠时保留用户内容，清理流程不跟随外部链接。原生 GUI 仅保留本机排障入口并受权限控制。 [ST 官方发布](https://github.com/syncthing/syncthing/releases) · [ST 配置位置](https://docs.syncthing.net/users/config.html#configuration-file-locations) · [Device ID](https://docs.syncthing.net/dev/device-ids.html) · [MPL FAQ](https://www.mozilla.org/en-US/MPL/2.0/FAQ/) | 锁版、导出、保护性卸载中；原样接管高，另行确认 |

打包验收要覆盖 Windows WebView2、macOS 系统 WebView 与签名公证、Linux WebKitGTK 和各桌面环境的托盘差异。安装包和常驻资源分别以各架构的实际产物和进程采样为准。 [Tauri 系统依赖](https://v2.tauri.app/start/prerequisites/) · [macOS 签名](https://v2.tauri.app/distribute/sign/macos/) · [Windows 签名](https://v2.tauri.app/distribute/sign/windows/)。

## 5. Docker 服务节点、冷备与拓展

| 功能 | 官方条件与 SyncCat 实现口径 | 成本 / 建议阶段 |
| --- | --- | --- |
| 服务节点常驻副本，离线不影响其他节点 | A、B、Hub 均信任并分享相应 Folder；Hub 保存明文副本，可接收 A 的版本并等待 B 上线。A/B 彼此也必须直接配对和分享。只有 SyncCat 服务节点负责数据以外的 Web、汇总和备份能力，设备信任和生效配置继续由各节点持有。Hub 的存在不能替代 A/B 的网络可达性。 [Syncthing 入门](https://docs.syncthing.net/intro/getting-started.html) · [BEP](https://docs.syncthing.net/specs/bep-v1.html) | 中；M2 |
| Docker 部署、Web 点开即用 | 建议优先 Linux Docker Bridge 单容器，Go 自身可挂载前端与 `tsnet`，显式发布需要的原生端口，持久化引擎、应用、Tailnet 状态和同步目录，校验 NAS 文件权限、重启身份与存储容量。Host 模式共享端口，平台条件不同；尾网 Sidecar 用户态仍需显式转发，内核态需要 `/dev/net/tun` 及额外能力。访问 Web 的外部浏览器需要可达入口（局域网/私有 HTTPS 反代，或访问机已有 Tailnet 路由）。桌面内嵌 tsnet 不会自动给系统浏览器增加 Tailnet 路由。Web 端独立登录、会话与每空间授权，Syncthing GUI/REST 和 Go 内部控制口不向浏览器开放。 [Docker Host](https://docs.docker.com/engine/network/drivers/host/) · [Docker 多架构](https://docs.docker.com/build/building/multi-platform/) · [TS Docker 参数](https://tailscale.com/docs/features/containers/docker/docker-params) · [Tailscale HTTPS](https://tailscale.com/docs/how-to/set-up-https-certificates) | 高；M2 |
| 按时独立冷备、保留、检查与四步恢复 | 优先 Restic 做加密去重快照、列举、检查、保留和恢复；S3 可直接用 Restic 后端，WebDAV 可经 Restic 的 Rclone 后端，实际服务的行为和凭据隔离逐个测试。任务涵盖串行互斥、超时、重试、部分失败与定期校验，用 `forget` 清快照、`prune` 回收存储。恢复向导选快照→选隔离目录→查看清单/检查并恢复到隔离区→核验结果与归档。默认恢复到同步目录之外，重新导入须单独确认。活跃库需要约定静默窗口或支持的文件系统快照，文件级备份本身不保证应用级一致性。备份目标凭据、保留和删除权限独立，防勒索能力取决于目标的隔离、快照或不可变策略。 [Restic 后端](https://restic.readthedocs.io/en/stable/030_preparing_a_new_repo.html) · [备份](https://restic.readthedocs.io/en/stable/040_backup.html) · [仓库校验](https://restic.readthedocs.io/en/stable/045_working_with_repos.html) · [恢复](https://restic.readthedocs.io/en/stable/050_restore.html) · [保留](https://restic.readthedocs.io/en/stable/060_forget.html) · [Rclone WebDAV](https://rclone.org/webdav/) | 高；M3 |
| 全网配置快照、导出目录 | 每个节点先有本地脱敏策略快照，再用授权报告汇总版本与时间。全网快照是非同一时刻的汇总，离线节点应标出缺失；保密身份材料需要定义用途、加密封装、保管与恢复授权，单独评估。导出到本机或服务端时限定可用目录及权限，避免导出后被同步覆盖。 | 本地中；全网高；M3 或后续 |
| S3 / OSS / R2 镜像、双向对象存储 | Rclone 支持复制和镜像，`sync` 会按源删除目标多余内容，`bisync` 要维护前次清单、冲突和重同步状态，后端的 mtime、hash、权限及对象命名能力各异。仅建议作为服务节点独立任务评估，先定单向复制/镜像及删除语义，双向需要另立项，隔离于 RESTIC/WebDAV 备份目的地。 [Rclone Copy](https://rclone.org/commands/rclone_copy/) · [Sync](https://rclone.org/commands/rclone_sync/) · [Bisync](https://rclone.org/bisync/) · [S3](https://rclone.org/s3/) | 单向中–高，双向专项；M3+ |
| 全文检索、只读 MCP、拓展中心 | 普通快搜只查产品元数据；全文需要受限目录抽取、增量索引、授权过滤和资源预算。SQLite FTS5 可作为候选，中文分词与二进制解析需额外验证。MCP 可先提供少量只读状态工具，从 Go 业务接口取授权数据，按传输方式选择身份授权，限定返回字段和目录范围。拓展按需启动，默认仅有静态能力清单。 [SQLite FTS5](https://www.sqlite.org/fts5.html) · [MCP 授权规范](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization) | 元数据低–中；全文与 MCP 高/专项；M3+ |

开源参考的使用限于已核验的相关能力。SyncTrayzor、Syncthing Tray 与 syncthing-macos 可作为进程、托盘与设置交互的对照；它们各自的依赖、权限与平台实现仍需在 SyncCat 的 Tauri/Go 方案中评估。Headscale、NetBird 等属于网络提供者备选，采纳时需要重做身份、网络政策与互通验证。讨论稿里其他云盘、同步和备份产品用于交互或产品边界参考。 [SyncTrayzor](https://github.com/GermanCoding/SyncTrayzor) · [Syncthing Tray](https://github.com/Martchus/syncthingtray) · [Syncthing macOS](https://github.com/syncthing/syncthing-macos) · [Headscale](https://github.com/juanfont/headscale) · [NetBird](https://github.com/netbirdio/netbird)。

## 6. 建议的总体架构与模块接口

```mermaid
flowchart LR
  subgraph desktop["普通桌面节点"]
    UI["共享 React 界面"] --> Shell["Tauri / Rust"]
    Shell -->|"本机 IPC"| Agent["Go agent"]
    Agent -->|"环回 REST / Events"| ST["官方 Syncthing"]
    Agent --> Bridge["可选 tsnet TCP 桥"]
    Bridge <-->|"原始 BEP 流"| ST
  end
  subgraph server["Docker 服务节点"]
    Web["共享 React 界面 / 浏览器"] -->|"应用鉴权 + HTTP"| Server["Go server"]
    Server -->|"环回 REST / Events"| SST["官方 Syncthing"]
    Server --> SBridge["可选 tsnet TCP 桥"]
    SBridge <-->|"原始 BEP 流"| SST
    Server --> Files["授权空间文件访问"]
    Server --> Backup["按需 Restic / Rclone"]
  end
  ST <-->|"原生 TCP / QUIC / ST Relay"| SST
  Bridge <-->|"Tailnet TCP，路径独立观测"| SBridge
  NAS["无 Docker 原生 ST + TS"] -.->|"标准同步，状态接入可选"| ST
```

### 6.1 模块职责、接口与状态归属

| 位置 / 模块 | 对调用方负责的最小接口 | 状态与运行边界 |
| --- | --- | --- |
| `src/frontend` · 分页视图与能力声明 | 查询运行能力、订阅状态、发起业务动作，统一处理等待、离线、过期或部分完成。系统打开、选择目录、下载由桌面/浏览器适配器实现。 | UI 选择、缓存与交互状态；后端生效配置为权威。桌面和 Web 以运行能力及权限决定哪些操作可用。 |
| `src/desktop/src-tauri` · 桌面系统适配 | 启停 Go、唤醒窗口、托盘状态、目录选择/定位、自启、电源和网络费用信号。前端只可调用批准的应用指令。 | Rust 持有窗口、托盘、生命周期和平台信号。Go 持有暂停与恢复规则。 |
| `src/agent/cmd` · 应用入口与协议适配 | `synccat-agent` 提供仅本机的产品接口，`synccat-server` 提供鉴权后的 Web 接口。两端复用同一业务读写入口与版本化 DTO。 | 桌面优先 Rust IPC 后转给 Go 的受保护本机端点，如子进程管道或带凭据的专用环回端口。Web 用同源会话、权限和源校验。浏览器、WebView 与原生 NAS 均看不到本机 ST API Key。 |
| `internal/syncthing` · 引擎托管与版本适配 | 启停与就绪、读取状态快照、订阅规范化事件、修改经过批准的设备/空间配置。对关键操作读回确认，报告是否需要重启。 | 当前安装只跑一个受管实例。实际同步配置、索引、证书、私钥由 ST 管理；SyncCat 通过 REST/Events 对接。目标版本差异由该模块抹平。停机之前保持私钥、数据库和同步数据相互独立。 |
| `internal/sync`（建议）· 设备、空间与核验 | 配对、共享、应用模板、暂停原因协调、按目标核验，执行时带稳定业务 ID，返回各步骤的结果。 | Go 存产品级 ID 映射、重点关注和规则。ST 存真正的 Device/Folder 生效配置。配置写入串行，避免 REST PATCH 数组覆盖现有共享；重启后用引擎实际状态对账。 |
| `internal/network` · `NetworkProvider`、桥接与观测 | 网络提供者公开运行状态、候选对端、监听/拨号能力及路径样本。路由策略协调模块把用户意图转换为引擎监听与地址配置。 | M1 仅预留契约，ST 原生数据链路仍由 ST 处理。M2 加入 tsnet 适配、TCP 桥和观察关联。系统 TS 若采纳则新增适配；主动测速和指标导出各为独立调用方。 |
| `internal/logger` 与资源采样模块 | 提供事件游标、摘要与趋势查询、受限导出。诊断先脱敏、流水按场景聚合，报告数据来源和时间范围。 | 流水 SQLite、诊断 JSONL、资源/链路时间序列各自有配额。采集失败不阻断同步。服务节点可选聚合多节点授权报送，断线时保留上次时标。 |
| `internal/files` · 授权目录与安全文件操作 | 给定授权空间、相对路径和操作类型，读取目录、预览、下载；若后续批准编辑/恢复，使用独立动作和版本校验。 | 本模块集中解析空间根、检查权限和受限打开文件。远程写入、冲突归档与恢复共用校验和安全落盘策略，各操作保留自己的审计记录。 |
| `internal/backup` · 服务节点备份调度 | 运行/取消任务、查询快照与校验、恢复到获准的隔离位置。 | 仅 server 入口启用；命令按需执行，独立身份凭据、锁、缓存和审计。快照仓库存于同步拓扑之外。 |
| `src/deploy`、`src/scripts` · 安装与发版 | 按目标架构打包，生成可追溯的版本与校验记录，保护性升级、卸载。 | 源码、构建/部署配置和版本资产定义集中在 `src/`；只下载官方引擎产物到忽略目录。 |

Tauri 仅向有权限的本地窗口暴露必要指令，Syncthing REST 本身属于带认证的控制面。REST 官方提示接口可能演化，版本适配和契约回归统一放在引擎模块。 [Tauri Capabilities](https://v2.tauri.app/security/capabilities/) · [Syncthing REST 总览](https://docs.syncthing.net/dev/rest.html)。

### 6.2 模块协作约定

1. **状态先区分意图与事实。** 设备配对由“已登记 → 远端待接受 → 双方有效 → 空间已共享”推进。网络记录用户选择的策略、实际连接和采样时间。核验返回目标、范围、证据、时效和待处理项。主页、空间页和列表共享数据模型。
2. **配置写入由 Go 协调且可重试。** 解析当前引擎配置、用稳定 ID 合并修改、复读生效状态后记录审计。多步操作返回逐步结果。网络切换失败时能恢复上次有效监听和连接配置，用户同时看到实际路径与失败原因。 [ST Config REST](https://docs.syncthing.net/rest/config.html)。
3. **视图使用状态快照与增量订阅。** Go 按需读取配置、状态及明确订阅的引擎事件，生成产品状态；启动、游标间断、引擎重启后重新拉快照。Tauri 重开及 Web 重连时从 Go 快照恢复视图，历史缺口仍显示。 [ST Events REST](https://docs.syncthing.net/rest/events-get.html)。
4. **数据存储按用途隔离。** 同步根、引擎配置/索引、应用产品配置、日志目录、Tailnet 状态和独立备份各有生命周期。外部 NAS 指标接入只提供已选的状态动作，凭据留在其接入适配器；服务节点汇总失败不影响每台设备本地同步。

## 7. 阶段、开发工作量与维护成本

估算以 **Windows x64 桌面先闭环、Linux amd64 Docker 服务节点**为基线，复用当前 Mix 设计，包含基础测试和首轮集成验证。各阶段之间共用底座。跨平台发布档、三网环境准备、实际网络等待、基础设施账单和后续专项另估。

| 阶段 | 建议纳入 | 人日粗估 |
| --- | --- | ---: |
| M0 · 探路及冻结 | 锁版候选及接口契约、Windows 托管和 WebView 生命周期短测、双机 tsnet TCP 桥、网络及核验证据探路、验收与范围决策 | 6–10 |
| M1 · 原生同步闭环 | Sidecar、ST 进程和版本、设备/空间/模式/基础暂停、状态与错误、托盘/开目录/卸载保护、Windows 构建与回归 | 22–35 |
| M2 · 跨网与服务节点 | 官方浏览器授权及身份状态、TCP 桥与路径观测、基础网络策略、Docker/独立登录/授权只读 Web、诊断与基础 NAS 互通 | 30–48 |
| M3 · 体验与恢复 | 切换核验、冲突与受控恢复、聚合流水及配额、自动暂停、主动测速、独立冷备和恢复演练 | 35–55 |
| 基线合计 | 四阶段的可用主线 | **93–148** |
| 跨平台发布追加 | macOS Apple Silicon、Linux 桌面、对应签名与托盘/电源/安装卸载回归，外加常见 arm64 Docker 机型适配；具体支持列表以实测为准 | **18–32** |

按 AGENTS 使用 M0→M1→M2→M3。架构 v2.3 功能成本表把正式 tsnet、主动测速、完整流水等放在更早阶段，与同文档的里程碑表及 AGENTS 有差异。建议用上表作为三份材料的阶段对齐输入。Windows 起步的排序只是人日估算前提，macOS、Linux 仍属于项目交付目标。 [项目开发原则](../../AGENTS.md) · [架构 v2.3](../../wiki/技术架构方案v2.md) · [Tauri 系统依赖](https://v2.tauri.app/start/prerequisites/)。

单独估算的主要项目包括可靠自动回退（10–20 人日）、原生身份无损迁移（7–15 人日）、Web 远程轻编辑及高风险写入（8–16 人日）、格式级 PSD 差异（12–25 人日起）、全文/MCP（取决于文件类型、授权与部署）。这些范围关系到接口或安全承诺，待单独确认后再排期。运维投入主要来自引擎更新回归、桌面系统和签名发布、跨三网/NAS 回归，以及备份目标存储、出网、恢复演练和私有中继的持续维护。用户版与服务节点的基础职责应保持清晰，以减小每次升级的影响范围。

## 8. M0 优先验证与定稿问题

| 探路项 | 结果应包含 |
| --- | --- |
| 锁版本和端到端原生闭环 | 候选引擎的 OS/arch 发布资产及 SHA256、REST 端点与 Events 负载实测、配置变更重启条件、双端增删改、断网补齐、冲突、盘符/挂载缺失和与现有官方 ST/TS 的共存结果。 |
| tsnet 登录、TCP 桥、平台与三网 | 两台桌面独立入网、重启保留身份、设备待批准、授权过期、A↔B 两向桥接、双方发来的入站、并发建立连接、第三节点/原生 NAS、内网/跨 ISP 与 UDP 受限。记录建连时长、有效吞吐、丢包后重连、CPU/内存与观察证据；比较原生 TCP/QUIC、ST Relay、可获得的 TS Direct/DERP/Peer Relay。 |
| 仅 Tailnet 与候选回退 | 观察原生监听、发现、ST Relay 及对端主动连入；分别断开 Tailnet 和原生网络。仅 Tailnet 模式失去 Tailnet 后应停同步并给出原因；对混合模式记录真实路径及重连窗口，据此决定是否发布“优先/回退”。 |
| Eagle / Obsidian 核验 | 全扫与局部扫同时触发、目录增删改、待拉取、对端离线、活跃应用继续写入、对端收到索引但待写与冲突。用一份实际库样本区分空间完成度和子目录状态，统计快扫延迟及哪些条件能给出“可切换”。 |
| Windows 无黑框、托盘与卸载 | 启停/自动启动记录，关闭主窗口和重开多次的进程树、整组占用、渲染回收和同步连续性；异常退出、端口占用、更新回滚、目录交叠、应用配置清理后的同步文件保护。macOS、Linux 再按各自运行时验收。 |
| Docker 授权、备份恢复 | 容器重建保留身份；通过 LAN/Tailnet 访问；授权只读目录、预览、下载，越界及未授权请求被拒绝；Hub 离线后 A/B 保持同步；不同存储后端做整套隔离恢复和校验，统计恢复时间。 |

定稿前优先统一三项口径。第一，向导采用官方交互加入 Tailnet，再串联 Syncthing 配对与目录共享；受管 OAuth 发放作为显式选项。第二，路由与核验只展示有观测证据的结果，按节点/设备支持路由，先锁定单空间子目录关注的提示语和验收范围。第三，明确服务节点只读首版、冲突写入和独立恢复各自的权限及数据安全责任，并按 M1–M3 排期。
