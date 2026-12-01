# SyncCat 架构可行性评估

评估日期 2026-12-01。依据《分布式文件同步工具 · 技术架构讨论稿》和官方文档，覆盖双电脑使用与 NAS / HomeLab 原生互通。跨设备运行和三网性能待实测。

**两种场景在架构上都可行。** 建议把「双电脑从 SyncCat 完成入网和同步设置」与「原生节点可以接入并接管同步」写成首版验收条件。原稿第 4 节采用原生 Syncthing 独立进程、第 5 节将 Tailscale 作为可选网络、第 7 节允许常驻节点独立运行，这三个设计可以支撑目标。

## 1. 双电脑统一登录和操作

| 用户动作 | 首版实现 |
| --- | --- |
| 两台电脑各打开 SyncCat | 首先检测并复用已安装的 Tailscale。Windows 缺少组件时，由 SyncCat 从官方渠道引导安装签名 MSI，并在获得系统授权后继续。复用时尊重现有 Tailnet、DNS 和路由设置。 |
| 把两台电脑加入网络 | 已连接目标 Tailnet 的设备直接复用当前会话。新设备各从 SyncCat 发起一次 Tailscale 官方授权，浏览器完成后在 SyncCat 继续。两台电脑可以使用同一个 Tailscale 账号。 |
| 选择同步对象与目录 | 每台电脑生成独立 Syncthing Device ID。在 SyncCat 内通过配对码交换并确认 Device ID，再由发起方共享目录、接收方确认本地路径。由 SyncCat 写入本机 Syncthing 的设备和目录配置。 |
| 日常查看进度 | SyncCat 显示同步状态。Syncthing 独立运行，关闭桌面界面后继续同步。需要在 Windows 登录前运行时，单独验收两套后台组件及目录访问权限。 |

推荐的产品承诺是**每台电脑只从 SyncCat 操作，首次按需完成 Tailscale 官方授权，文件共享在 SyncCat 内确认**。SyncCat 沿用 Tailscale 账号，Syncthing 采用设备身份。两个设备即使用同一账号进入同一 Tailnet，也仍须建立 Syncthing 信任和目录共享。Tailnet 启用设备审批时，入网可能还需要管理员批准。Linux 与 macOS 分别验证安装、权限和后台运行。 [Tailscale 安装与登录](https://tailscale.com/docs/install/windows/msi) · [无人值守运行](https://tailscale.com/docs/how-to/run-unattended) · [设备审批](https://tailscale.com/docs/features/access-control/device-management/device-approval) · [Syncthing 配对](https://docs.syncthing.net/intro/getting-started.html) · [Syncthing 配置 API](https://docs.syncthing.net/rest/config) · [Syncthing 自启动](https://docs.syncthing.net/users/autostart.html) · [macOS 系统扩展授权](https://tailscale.com/docs/concepts/macos-sysext)

若产品日后要求「第一台完成授权后，第二台自动入网并继承同步任务」，需另行设计逐设备注册、受信设备识别和任务分发。Tailscale 提供预授权密钥与单 Tailnet 内的 OAuth 设备预配，适合管理员控制的场景。`tsnet` 提供应用级网络身份，独立运行的 Syncthing 需要额外的网络适配。首版使用现有系统 Tailscale 与官方安装引导即可覆盖统一操作。 [Tailscale 预授权密钥](https://tailscale.com/docs/features/access-control/auth-keys) · [OAuth 设备预配](https://tailscale.com/docs/features/oauth-apps/device-provisioning) · [tsnet](https://tailscale.com/docs/features/tsnet)

## 2. NAS / HomeLab 原生互通

1. NAS 安装可用的 Syncthing 原生包或容器。在 SyncCat 选择添加原生设备，用双方 Device ID 配对。在任一端发起共享，由另一端接受同一 Folder ID 并指定本地路径。SyncCat 端可以使用自带的官方 Syncthing 引擎。 [Syncthing 配对](https://docs.syncthing.net/intro/getting-started.html) · [Syncthing 配置](https://docs.syncthing.net/users/config.html)
2. 支持 Syncthing 原生连接时，NAS 可以只运行 Syncthing。需要 Tailscale 时，两端加入同一 Tailnet，允许同步访问，在至少一端配置对端的 `tcp://<Tailnet-IP>:22000`。`22000/TCP` 是默认同步端口，一端成功发起连接后，同一连接可双向传数据。NAS 原生管理界面用于设置 NAS 本地路径和权限，SyncCat 可呈现本机观测到的 NAS 连接与同步状态。 [Syncthing 防火墙与端口](https://docs.syncthing.net/users/firewall.html) · [连接状态 API](https://docs.syncthing.net/rest/system-connections-get.html) · [Tailscale 访问控制](https://tailscale.com/docs/features/access-control)
3. 将群晖 DSM 7 的入站与出站分别验收。官方套件默认允许其他 Tailnet 节点连接 NAS，NAS 上其他应用主动访问 Tailnet 需要启用 TUN。电脑主动连接 NAS 时，需验证 NAS 上的 Syncthing 监听端口确实可达。飞牛 / HomeLab 用容器时，验证宿主接入、端口映射或共享网络以及目录挂载权限。Tailscale 容器默认采用用户态网络，相邻 Syncthing 容器取得 Tailnet 连通性需要单独配置。 [群晖出站说明](https://tailscale.com/docs/integrations/synology#enable-outbound-connections) · [Tailscale 容器参数](https://tailscale.com/docs/features/containers/docker/docker-params) · [Syncthing 容器说明](https://github.com/syncthing/syncthing/blob/main/README-Docker.md)
4. 仅由电脑编辑的目录，NAS 可设为「仅接收」并继续向其他设备分发收到的版本。有 NAS 本地编辑需求的目录，用「发送与接收」。原生节点可以首发承担常驻副本，Web 文件访问、集中管理及独立备份按需实现。 [Syncthing 目录模式](https://docs.syncthing.net/users/foldertypes.html)

## 3. 建议修订原稿的设计和验收

| 原稿章节 | 建议修订 |
| --- | --- |
| §5.2、§10、§12 集成路线 | 把 Windows 的「检测已有 Tailscale、缺失时引导安装、发起官方授权」纳入桌面首版，同期完成原生设备入口。后续按平台评估重新打包与 `tsnet`。 |
| §5.3、§6 双网络策略 | 首版提供「原生同步」「添加 Tailscale 路径」。`tcp://<Tailnet-IP>:22000, dynamic` 提供多个候选地址，Tailscale 优先级需另行实现，回退依赖实际可达的原生路径。用 Syncthing 连接地址和 Tailscale 路径状态区分原生 TCP/QUIC/Relay 与 Tailnet 直连、DERP、Peer Relay。严格限定 Tailnet 时，另行约束入站、出站、发现及中继并验收。 |
| §7、§10 常驻节点 | 首版将原生 NAS / HomeLab 视为标准同步节点。A、B 可经 NAS 异步交接时，A 的新版本必须先到 NAS。NAS 离线时 A、B 要继续同步，须已互相配对、共享该目录并具备可达路径。 |
| §2.2、§4.1、§11 原生接管 | 本地 Syncthing 配置与身份随原始数据保留，包含 `config.xml`、`cert.pem`、`key.pem`，按兼容版本保留索引目录。接管时先停止受 SyncCat 管理的实例，再用原生实例打开原配置目录并核对 Device ID 和任务。Syncthing 管理 API 保持本机访问，NAS 同步走数据端口。 |

依据见 [Syncthing 地址和配置文件](https://docs.syncthing.net/users/config.html) · [Syncthing 地址限制](https://docs.syncthing.net/advanced/device-allowednetworks.html) · [Tailscale 连接类型](https://tailscale.com/docs/reference/connection-types) · [Syncthing REST API](https://docs.syncthing.net/dev/rest.html)。

首版验收按以下顺序进行。

1. **双电脑首次配置。** 一台干净 Windows 与一台已有 Tailscale 的 Windows 都从 SyncCat 发起，完成入网、配对和目录授权。验证关闭界面、重启、重新登录后，原任务和设备身份仍可用。
2. **双电脑加原生 NAS。** 用实际飞牛或群晖测试原生模式和 Tailnet 模式。B 离线时将 A 的更新同步到 NAS，再关掉 A，由随后上线的 B 从 NAS 取得完整更新。NAS 离线后验证已直接配对的 A、B 可以同步。双向检查新增、重命名、删除与内容校验，并记录实际连接路径。
3. **回退和原生接管。** 在已验证原生路径可达的网络中停用 Tailscale，确认 Syncthing 恢复同步。再用原生 Syncthing 接管一台电脑，验证原 Device ID、Folder ID 和双向同步可继续使用。最后保留原稿的三网与 Eagle / Obsidian 实测，单独确认速度、稳定性和资源库切换行为。
