# 服务节点与 Tunnel 执行记录

2027-01-01 · [定稿 1.0](02-服务节点与Tunnel定稿.md) · [开发规划 1.0](03-服务节点与Tunnel开发规划.md) · 用户同意按定稿新建分支开发，并授权按整体需求与既有逻辑处理实施选择。分支 `codex/service-node-tunnel` 从 `dev` 的 `88482cd` 创建。

## 步骤基准与状态

| 编号 | 工作 | 需求 | 状态 | 备注 |
| --- | --- | --- | --- | --- |
| S1 | 核对运行环境、授权流程、目标客户端与隔离样例 | R9–R13、R15–R18 | 执行中 | 依赖、流程和隔离样例已准备。实机联调待验 |
| S2 | 托管节点、空间授权、管理复验、身份和目录隔离 | R1–R3、R6 | 执行中 | 双端管理、身份复核、待送达与撤销已编码 |
| S3 | 独立外部入口、自动配置、手动接入、运行与检查 | R15–R18 | 执行中 | OAuth、创建与恢复、手动接入及镜像清单已编码 |
| S4 | AI 接入、动态目录、配额、回收与跨设备回传 | R7–R14 | 执行中 | MCP、HTTP、飞牛版本库及桌面文件回传已编码 |
| S5 | 普通分享、浏览下载、共享配置与双端交互 | R1–R6 | 执行中 | 双端共享页、访客界面与目录身份检查已编码 |
| S6 | 构建、恢复、日志、回归与验收交接 | R1–R20 | 执行中 | 恢复保护、审计、用例和[接手步骤](#windows-接手)已写。按用户安排推迟构建、打包和测试 |

## 问题

- S1、S6 · 待验证。本机为 Apple Silicon macOS，未预装 Docker 或 Go。暂停前曾在仓库忽略目录准备 Go 1.27.4，运行了改动前的 Go 基线。恢复开发后按用户安排未编译、未打包、未运行任何测试。当前无可验收的安装包，V1–V20 均待下一次执行。
- S1、S3 · 待联调。首次自动接入需要可用的 Cloudflare OAuth 客户端 ID、已登记的回调和获准使用的测试子域名。尚未申请应用、登录账户、配置 DNS、启动或部署隧道。
- S1、S4 · 待联调。需核对 Codex、DSH 各自的远程 MCP、Bearer 或 HTTP 支持，手机 Codex Cloud 单列。不能用模拟响应推定任一实际客户端已可用。
- S2、S4 · 已补源码，待验。目录到达早于索引时先记录首个目录身份。管理员重新绑定恢复的空间后更换 AI 区标识，旧清单不能把本机改稿传给新的 AI 区，清空回收站也要核对确认时的条目集合。

## 风险

- S2、S4 · 设备配对不授予管理权限。设备数据与管理通信需要校验双方身份及当前空间成员关系，AI 区不改变普通区同步方向，离线冲突不得抹掉用户改稿。
- S3、S6 · 公网只连独立监听。第三方授权、域名变更和生产部署保留给管理员，测试不接入用户原隧道或生产数据。

- S2、S4 · 设备通道使用应用内 Tailscale，局域网备选需私网映射。仅有 Syncthing 中继时，设备仍可普通同步，私有共享操作等通道恢复。桌面工作副本依赖受管标记、忽略规则和支持硬链接的文件系统，先在 NTFS 测试。
- S3 · 手动运行令牌无法列举该账户其他路由。核对专用隧道和未匹配 404，禁止将原有综合隧道直接交给共享连接程序。外部探测只覆盖选定域名。
- S4、S6 · AI 文件、回收站和配置在飞牛私有状态卷。普通区冷备不含 AI 文件，归档需要一起保护状态卷。Linux 目录和数据库身份依赖文件系统可提供创建时间。保留原标识的快照原地回滚无法自动识别，旧备份必须在隔离网络和新卷恢复并先撤销旧隧道令牌。

## 外部引入

- S1 · 在隔离目录使用项目锁定的官方 Syncthing v2.1.7 和 Go 1.27.4。二进制不提交到版本库。

- S3 · [cloudflared 2026.12.2](https://github.com/cloudflare/cloudflared/releases/tag/2026.12.2)，Linux amd64，按需连接专用受管隧道。[锁定清单](../../../src/scripts/cloudflared.lock.json)固定上游文件及 SHA-256，Dockerfile 在下载后验证，并附 [Apache-2.0 许可](../../../src/scripts/licenses/cloudflared-2026.12.2.txt)。未提交连接程序二进制。
- S3、S4 · [Cloudflare OAuth 授权码与 PKCE](https://developers.cloudflare.com/fundamentals/oauth/integrate-with-cloudflare/)、Tunnel 与 DNS API，供管理员在确认后创建入口。AI 接入采用 [MCP Streamable HTTP](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports) 和受限文件接口。复用工程已有依赖和测试框架。

## 验收核对

以下为下一轮执行清单。截至 2027-01-01 完成本次源码移交时，所有行的实际观察与运行证据均为空。原因是用户要求测试、构建和打包留到 Windows 阶段。第三列给出的用例和复验方法仅用于定位，执行后按[规划的验收方案](03-服务节点与Tunnel开发规划.md#验收方案)另填环境、实际结果、脱敏证据及结论。

| 判据 | 环境 | 复验入口和重点 | 结论 |
| --- | --- | --- | --- |
| V1 | 新装及升级的隔离节点、两台电脑 | 两类开关四种组合、停 Tunnel、飞牛离线后普通 P2P 及原冷备 | 待验 |
| V2 | Windows A、B 和 Web | `sharing_test.go`、`sharing.browser.mjs`。逐端复验、切换空间、离线锁定、重启后待撤销 | 待验 |
| V3 | 两个空间、密文副本、隐藏 Web 文件 | `service_test.go`、`external_sharing_test.go`。跨区凭证、路径链接、内部目录和公网管理路径 | 待验 |
| V4 | 独立访客浏览器 | 指定一个目录，拒绝单文件，密码和默认期限，文本与图片预览及下载 | 待验 |
| V5 | 两个引擎和飞牛 | `TestSharingEnginePeers`、`TestSharingWaitingLinkSessionAndRevocation`。先发链接、后到达，关机后原链接可取 | 待验 |
| V6 | 访客旧会话和离线桌面 | 验到期、重试、撤销、更换目录、同名重建和等待索引期间替换 | 待验 |
| V7 | 两个独立客户端 | `ai_test.go`。邀请预览、绑定一次、单独撤销、关闭和重开总权限 | 待验 |
| V8 | 授权目录、子目录与未授权对照 | 无授权、动态新增、只读原件、复制、单独关 AI 区、撤权保留成果 | 待验 |
| V9 | Windows NTFS、飞牛、两端引擎 | `sharing_integration_test.go`、`mirror_test.go`。资源管理器编辑与删除，普通区双向、只接收和只发送逐项核对 | 待验 |
| V10 | 两份工作副本 | 离线改稿、迟到删除、版本冲突、拒收、失去回执、重启和重绑 | 待验 |
| V11 | 真实 Codex、DSH、手机 Codex Cloud | 电脑跨客户端读写续改。再关两台电脑，只留飞牛，手机换会话取回。按客户端分别结论 | 待验 |
| V12 | 隔离的 100 MB AI 区 | 已用 95 MB 时并发两份 4 MB，至多一份成功。检查未完成文件和计量 | 待验 |
| V13 | 已超额的 AI 区 | 调低额度，缩小保存、复制、恢复均拒绝，读和删除可用。释放容量后重试 | 待验 |
| V14 | 飞牛回收站、两台电脑 | 人和 AI 删除，30 天边界，恢复冲突和额度，清空前新增条目 | 待验 |
| V15 | 模拟服务、真实浏览器回调 | `manager_test.go`。桌面与 Web 发起授权、拒绝、超时、确认前取消，远端无写入 | 待验 |
| V16 | 独立测试子域名 | DNS 已占用、部分创建、再次授权续作。比对变更前后专用隧道、路由和 DNS | 待验 |
| V17 | 已有专用测试隧道 | 手动运行凭据无效、域名不匹配、路由缺失和正常接入，不改提供方配置 | 待验 |
| V18 | Docker 与外部 HTTPS | 通道重连、本机标识、MCP 未认证 401、未知和管理路由 404、停单空间 | 待验 |
| V19 | 原卷同机重启、新卷隔离还原 | `TestSharingReopenAndIsolatedRecovery`、`TestSharingMirrorRequiresReviewAfterRebind`。验证旧授权不复活、设备改稿留存 | 待验 |
| V20 | 管理页、设备、日志与诊断归档 | `TestSharingAuditRetentionAndSpaceScope`。核对按空间的成功与拒绝事件、敏感值缺失、时间和条数上限 | 待验 |

## 追加式备注

- 2027-01-01 · 用户要求沿用现有界面风格。空间设置和节点入口分开呈现，保留已有设备邀请工作流。只在分支开发，无正式发布与生产部署。

### 2027-01-01 · 暂停，下一次在 Windows 接手

- 用户要求暂停，保留分支开发现场。未合并、未发布、未创建云端资源或部署。分支起点为 `88482cd`。原始总稿的 Markdown 和 HTML 仍是 Mac 上的本地资料，已确认范围以本目录的定稿与规划为准。
- S1 仅完成 Mac 改动前的 Go 测试和依赖核对。Go 1.27.4、Syncthing v2.1.7 的 Mac 测试工具在忽略目录，Windows 使用项目脚本准备对应版本。cloudflared 2026.12.2 Linux amd64 仅核对官方附件摘要和许可，未引入构建。
- S2、S4 有未接线的 Go 草稿，见 `src/agent/internal/sharing`。涉及目录身份、授权策略、AI 工具、私有文件版本、配额及回收。尚未格式化或编译，访客会话类型 `visitor`、`attempt` 与 `expire` 尚未实现。改动前测试结果不代表当前可构建。
- 继续时先处理上述缺口，补齐访问及撤销测试，复核同名目录重建、超额和离线冲突。随后按规划接入服务节点、桌面通道、Tunnel、MCP 与双端 UI。当前无可验收版本，V1–V20 均待验证。

### 2027-01-01 · 恢复跨平台开发

- 用户新指示覆盖前面的暂停安排。先完成不依赖 Windows 的代码、界面和用例，构建、打包及全部测试留到下一次。当前工作只做源码审阅和格式整理，不计为验收结果。

### 2027-01-01 · 源码移交

- `8f7770e` 包含 [Go 共享服务](../../../src/agent/internal/sharing/)、[Tunnel](../../../src/agent/internal/tunnel/)、[双端管理与私有设备通道](../../../src/agent/internal/webadmin/sharing.go)、镜像清单、模拟用例和隔离引擎用例。暂停时的访客类型和接线缺口已补齐。
- `0a912f9` 包含 [React 共享页](../../../src/frontend/src/sharing/)、Tauri 入口、状态与浏览器用例。入口位于「同步空间 → 空间详情 → 共享设置」，原有邀请加入同步入口保持独立。AI 区使用应用内独立文件夹图标。
- 普通分享配置为每空间一个普通目录，密码必填。离线新建的密码只在桌面当前进程内等待，最多 10 分钟。撤销意图可以在重启后保留，重新验证后再交付。托管节点未确认前不显示已生效。
- 设备通道复用配对证书，私有文件操作另核对当前成员、工作区身份和文件版本。飞牛保管 AI 有效版本和回收站。桌面使用 `<空间>\.syncCat\AI 区` 作为完整本地工作副本。独立回传不改变普通区同步方向，普通外链不包含 AI 区。
- 普通区动态只读授权、AI 区读写与 AI 外部访问分开控制。客户端可以分别撤销，多个客户端使用相同空间权限。默认每空间 100 MB，超额禁写，回收站保留 30 天且不计额度。
- 已完成源码审阅和格式整理。本轮调整了既有回归步骤以包含新增用例，未触发远端流水线。没有推送、合并、改版本、发版或部署。近期不做 SyncCat 移动端和原目录按需下载。

### GitHub 交接前复核

- 共享监听协程退出时立即取消对应上下文。Go 1.27.4 的 `go vet ./...` 已通过 macOS arm64、Windows amd64、Linux amd64 静态检查。后两项在 Mac 上指定目标平台执行。
- 前端 `tsc --noEmit`、新增两个共享用例脚本的语法检查和 `git diff --check` 通过。缓存的 cloudflared Linux amd64 文件与仓库许可证的 SHA-256 均匹配锁定清单。
- 本轮未运行自动化测试、构建或打包。V1–V20 仍待验。功能分支推送不触发仅面向 dev 和 main 的双端工作流。

### Windows 接手

#### 1. 从 GitHub 取回开发分支

在 Windows 已有的 SyncCat 仓库根目录执行。用独立工作树隔离同版本构建产物，保留原工作区。旧的 Mac 交接包缺少最后一轮修订，以远端分支为准。

```powershell
git status --short --branch
git fetch origin codex/service-node-tunnel
git worktree add --detach ..\SyncCat-TP03 FETCH_HEAD
Set-Location ..\SyncCat-TP03
git log -1 --oneline
```

如果目标目录已存在，请改用新的空目录。该工作树适合部署测试，若要继续开发，先从当前提交创建工作分支。先读[任务包入口](../README.md)、定稿、规划和本记录。

#### 2. 下一轮执行回归与打包

使用项目指定 Go 工具链、当前工作流使用的 Node 22、Chrome、Windows x64 MSVC / Rust、PowerShell 7 和可构建 Linux amd64 的独立 Docker 环境。以下命令均未在本次开发中执行。任一步失败先排查，记录首次报错和修复后的复验结果。

```powershell
Push-Location src/agent
go test -count=1 ./...
Pop-Location
./src/scripts/test-engine.ps1

Push-Location src/frontend
npm ci --no-audit --no-fund
npm test
npm run build
npm run build:web
node tests/drafts.browser.mjs
node tests/invites.browser.mjs
node tests/sharing.browser.mjs
node tests/updates.browser.mjs
Pop-Location
```

`test-engine.ps1` 已列入 `TestSharingEnginePeers`，使用官方引擎和回环套接字，模拟私网地址。该用例不覆盖真实局域网映射、Tailscale ACL、资源管理器和第三方服务。浏览器用例使用本地构建与模拟接口。Linux 也需复验 Go 与引擎用例，特别核对目录创建时间、硬链接和隔离恢复。

确认使用独立工作树及测试 Docker 上下文后，在仓库根执行以下打包命令。保留当前产品版本。Docker 脚本会使用同版本镜像标签，避免在生产或正式构建环境中执行。

```powershell
./src/scripts/build-desktop.ps1 -WindowsBundles
./src/scripts/build-docker.ps1 -ReleaseRoot (Join-Path $PWD 'releases-tp03')
```

#### 3. 隔离实机验收

1. 依[部署说明](../../../src/deploy/docker/README.md#空间外链与-ai-协作)准备单独的状态卷、同步卷和测试空间。代部署新 Docker 节点缺少激活码时先由用户指定六位数字，管理员账号和密码由用户在网页设置。勿复用生产隧道、私有配置或真实文件。
2. 先按[桌面说明](../../../src/desktop/README.md#空间共享与-ai-区)核对设备通道、两台电脑、资源管理器和飞牛。验证普通区只接收、离线改稿与删除、容量和回收。备份还原应先断开外网并使用新卷。
3. 有获准使用的测试域名和已登记的 OAuth 客户端后，再验证授权回调、DNS 冲突、安全重试及已有专用隧道。最后逐个验证真实客户端，手机端只测 Codex Cloud。将实际证据回填至 V1–V20，未取得条件的项目继续标明原因。
