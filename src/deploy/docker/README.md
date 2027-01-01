# SyncCat Docker 节点

SyncCat Docker 版可作为常驻服务节点部署到 Linux x86_64 服务器、HomeLab 或支持 Docker 的 NAS。每个节点可独立与桌面端或其他 Docker 节点配对，保存共享空间的完整文件。使用 Docker Engine 与 Compose v2，通过宿主机 SSH 管理。

## 节点身份

本分支首次启动默认为普通节点。激活和登录 Web 管理端不会改变身份。进入「系统设置 → 通用 → 节点身份」，阅读注意事项、勾选确认并等待 3 秒，点击目标按钮。重新启动沿用最后一次成功选择。

服务节点无需先建空间，即可在「设备管理 → 本机 → Cloudflare Tunnel」验证管理员并登录配置。随后到「同步空间 → 空间详情 → 共享设置 → 域名」为相应空间分配域名。切换本身不会开放公网。切回普通会停止本机托管并作废旧链接及 AI 授权，保留同步、文件、备份和管理员账号。节点身份由私有状态卷保存，重建容器请沿用原项目和数据卷。

## 从 GitHub 仓库部署

从 v0.6.0 起，Windows 和 Docker 从 GitHub 的 `main` 分支共同发版。Docker 源码部署使用 `src/deploy/docker/compose.source.yaml`。服务器需要 Linux x86_64、Docker Engine、Compose v2，并能访问仓库、镜像和构建依赖的下载服务。[发版源码](https://github.com/maxxie6418/SyncCat/tree/main)

```bash
git clone --branch main --single-branch https://github.com/maxxie6418/SyncCat.git
cd SyncCat
export SYNCCAT_VERSION="$(tr -d '\r\n' < src/VERSION)"
bash src/deploy/docker/deploy.sh --source
docker compose -p synccat -f src/deploy/docker/compose.source.yaml ps
```

生产环境可将上面命令里的 `main` 替换为 [GitHub 已发布的正式版本标签](https://github.com/maxxie6418/SyncCat/releases)，例如 `v0.6.0`。部署平台只支持分支时选择 `main`，并核对该分支的 `src/VERSION` 已有对应正式 Release。配置 Compose 文件路径 `src/deploy/docker/compose.source.yaml`，将 `SYNCCAT_VERSION` 设置为所选 Git 引用中 `src/VERSION` 的值。未配置管理员的节点还需在平台私有部署配置中设置 `SYNCCAT_ACTIVATION_CODE`，值为自己选定的六位数字，保留前导零。这个入口用仓库中的 Dockerfile 构建镜像，并复用同项目的状态卷和文件卷。后续使用本文命令时，在 `docker compose -p synccat` 后加 `-f src/deploy/docker/compose.source.yaml`，并保持 `SYNCCAT_VERSION` 已设置。使用预构建镜像时，按下节部署离线包。[Compose 构建规范](https://docs.docker.com/reference/compose-file/build/)

旧部署若仍引用 `codex/docker-service-node`，在部署平台把 Git 来源改为正式发布标签或 `main`，然后复用原 Compose 项目名、数据卷、挂载、端口、私有配置和反向代理。即使版本相同，也用新来源重新构建并启动。核对容器健康、运行版本和节点 ID，已有管理员继续用原账号登录。代部署 AI 可直接使用仓库首页的[部署和更新提示词](../../../README.md#让-ai-部署或更新服务节点)。

## 部署离线包

从对应的 GitHub Release 下载与 Windows 同版本的 Docker 离线包。首次部署在部署目录解包，会自动创建独立的状态卷和文件卷。升级已有节点时，在临时目录解包并校验、导入镜像后，将部署目录的 `SYNCCAT_VERSION` 改为新版本，再使用原 Compose 项目启动。保留原来的 `.env` 和挂载配置。[SyncCat Releases](https://github.com/maxxie6418/SyncCat/releases)

### 接入网页更新

在「系统设置 → 引擎与运行 → 应用更新」点「检查更新」。已登录即可检查，包括尚未接入宿主机更新器的节点。自 v0.8.1 起，未配置凭据的正式版直接读取公开的签名清单，按确认的版本下载，无需 GitHub 令牌。短时间重复检查可复用已验证的结果。勾选「跳过缓存」可主动刷新，遇到限流需等到提示的时间再试。

需要访问私有发布时，在「更新凭据」粘贴对 SyncCat 仓库拥有 Contents 只读权限的 GitHub 细粒度令牌。网页验证签名发布清单后，将令牌保存在当前节点的私有状态卷。配置凭据后使用 GitHub API，可从同一窗口更换或清除凭据。

安装更新需要接入 Linux amd64 宿主机更新器。Docker 发布包自 `v0.7.1` 起提供更新器与 `compose.update.yaml`。接入时保留原 Compose 项目名、主文件、`.env`、端口与数据卷。更新器只更新这个项目的 SyncCat 服务，网页仅连接一个按项目配置的本地套接字。

#### 自动接入

Linux x86_64 宿主机需提供 systemd、Docker Compose v2、Python 3.8+ 和 curl。确认正式包来源及校验值后操作。部署目录和 Compose 文件只允许可信管理员修改。首次部署请在正式包目录填写私有 `.env`，导入镜像后使用 `sudo bash ./deploy.sh --with-updater`，按提示输入六位激活码。

已有节点在**独立目录**解压含安装脚本的正式离线包，保留原部署目录，执行以下命令。补装默认沿用当前镜像，不升级服务版本。

```bash
sudo python3 ./install-updater.py
```

同机有多个节点时加 `--project 原项目名`。脚本支持原目录内使用 `.env` 和标准 Compose 文件的项目，支持叠加 `compose.nas.yaml`。配置哈希、镜像或数据挂载不匹配时停止。同步空闲后将短暂重启原服务，复核设备 ID、版本和引擎。失败时尝试恢复原配置与容器。不要同时操作 Compose 或升级。需要同时升级时，先校验正式包并导入其中的镜像，再加 `--version 版本号`（不含 v）。

默认项目可用 `sudo systemctl status synccat-updater-synccat.service` 查看服务。接入后使用原部署的 `.env` 和包含 `compose.update.yaml` 的完整配置。网页刷新状态后应显示已接入，发现更高版本后可安装。未使用 systemd、有自定义配置或已经手工接入时，参照[手动接入](#手动接入)维护。

#### 升级已有宿主机更新器

**容器和宿主机更新器需要分别升级。** 单独更新镜像会保留原更新器。已接入的项目再次运行 `install-updater.py` 只检查接入状态。要使用离线导入和按指定版本安装，请将两端都升级至 v0.8.1 或更高版本。旧容器没有离线导入页面，首次过渡可按上文离线包步骤更新镜像。新版网页会提示旧宿主机更新器的限制，旧更新器安装时可能重新选择最新版本。

在独立目录下载并核对正式 Docker 离线包的来源和 SHA-256，再解压。进入新解压目录，核对包内文件。以下命令适用于用自动接入脚本安装的默认项目。多项目时将 `synccat` 改成原项目名。先核对服务路径和任务状态，确认没有正在检查、下载、等待或安装的更新。

```bash
project=synccat
unit="synccat-updater-$project.service"
binary="/var/lib/synccat-updater/updater-$project"
socket="/var/lib/synccat-updater/$project/host.sock"
sha256sum -c SHA256SUMS
sudo systemctl show "$unit" --property=ExecStart
sudo curl -fsS --unix-socket "$socket" http://localhost/status
```

确认校验通过、`ExecStart` 使用上面的 `binary` 且任务空闲后，在同一个终端执行。以下过程仅替换并重启该项目更新器，保留 Compose 项目、服务配置、套接字目录与所有数据卷。

```bash
(
  set -e
  backup="$(sudo mktemp "$binary.bak.XXXXXXXX")"
  sudo cp -p "$binary" "$backup"
  printf '更新器备份 %s\n' "$backup"
  sudo install -m 0755 ./synccat-updater "$binary.new"
  sudo mv -f "$binary.new" "$binary"
  sudo systemctl restart "$unit"
)
sudo curl -fsS --unix-socket "$socket" http://localhost/status
```

服务启动后，状态中的 `offlineImport` 和 `pinnedUpdate` 应均为 `true`。若服务未能启动，检查该服务的日志，按上面的替换步骤将备份文件放回原位置并重启同一服务。手工接入的项目请按实际启动路径和原参数替换并重启更新器。无需重新部署容器或修改卷挂载。

#### 从 Web 离线导入

NAS 无法连接 GitHub 附件服务或遇到证书错误时，可在能访问 GitHub 的电脑上下载同一[正式版本](https://github.com/maxxie6418/SyncCat/releases)的 `synccat-update.json` 和 `SyncCat-v版本号-linux-amd64-docker.tar.gz`。保留原文件名和压缩格式。选择高于当前容器的正式版本。

在「应用更新」点「离线导入」，选择上述两个文件，输入管理员密码，点「上传并安装」。签名清单上限为 32 KiB，离线包上限为 256 MiB。宿主机需有足够的暂存和镜像存储空间。使用反向代理时，确认上传限制能容纳这两个文件及表单开销。宿主机接收时限为 10 分钟。

宿主机通过专属本地套接字接收文件，独立核对签名、版本、包名、字节数和 SHA-256，验证后等待同步空闲，再沿用原项目重建服务。容器无需访问 Docker 控制套接字。页面可能短暂断开，重连后核对版本、设备 ID 和引擎状态。

#### 手动接入

1. 校验正式离线包，将其中的 `synccat-updater` 用 `install -m 0755` 放到宿主机，例如 `/usr/local/bin/synccat-updater`。把 `compose.update.yaml` 放在现有 Compose 主文件旁。已有源码部署继续用其 `compose.source.yaml`。已有多个 Compose 文件时，按原部署顺序为每个文件提供一个 `--compose` 参数。
2. 在原部署的 `.env` 填写 `SYNCCAT_UPDATE_SOCKET_DIR=/var/lib/synccat-updater/synccat`。为每个项目分配独立目录。先创建父目录，保持末级目录由更新器创建并设置权限。既有更新器进程的 `SYNCCAT_UPDATE_GITHUB_TOKEN` 仍可作为安装时的备用凭据，用 systemd 管理时可放在仅宿主机管理员可读的 `EnvironmentFile`。
3. 对正在运行的 `v0.7.0` 节点，确认同步空闲后用下方命令加 `--bootstrap` 执行首次升级。首次接入与日常更新共用 Release 验签，首次接入完成后，以同一命令去掉 `--bootstrap` 常驻运行。对已经运行 `v0.7.1` 或更新版本的节点，启动常驻更新器后，用原 Compose 主文件和 `compose.update.yaml` 一起重建一次服务，以挂载本地套接字。

```bash
/usr/local/bin/synccat-updater docker-host --project synccat \
  --compose /opt/synccat/compose.yaml --env-file /opt/synccat/.env \
  --socket-dir /var/lib/synccat-updater/synccat
```

接入后在「系统设置 → 引擎与运行 → 应用更新」点击「检查更新」。已登录的管理员可以直接查看是否存在可用的签名版本。发现新版后点击「安装更新」，验证管理员密码后由宿主机下载、验证包签名和 SHA-256、等待同步空闲，再使用原 Compose 项目和数据卷重建并核对健康状态及设备 ID。健康检查失败时会尝试使用原镜像和配置回退。

要用网页保存的凭据安装更新，请同时升级容器与宿主机更新器，并重启更新器一次。后续更换令牌只需通过网页操作。继续使用宿主机环境变量的现有部署可沿用原凭据。手动管理此项目时，沿用原 Compose 配置和 `compose.update.yaml`。

```bash
tar -xzf SyncCat-v0.6.0-linux-amd64-docker.tar.gz
sha256sum -c SHA256SUMS
docker image load -i image.tar
```

在各台服务器的 `.env` 设置易识别的 `SYNCCAT_NODE_NAME`，例如 `synccat-storage-01`。启动后记录 `status` 返回的 `deviceName` 与 `deviceId`。不同宿主机均可使用 Compose 项目名 `synccat`。同一宿主机部署多个节点时，每个节点使用独立部署目录和端口，运行脚本前通过 `COMPOSE_PROJECT_NAME` 指定对应项目名，并替换下文所有 `-p synccat` 参数。[Compose 主机名设置](https://docs.docker.com/reference/compose-file/services/#hostname)

```bash
bash deploy.sh
docker compose -p synccat exec -T synccat synccat-server ctl status
```

`status` 的 `engineState` 应为 `ready`，同时显示 SyncCat 版本、引擎版本、Device ID、设备、空间与待处理邀请。启动失败时执行 `docker compose -p synccat logs --tail=100 synccat`。离线包已附带镜像和所需的 `.env`。[Docker 镜像载入说明](https://docs.docker.com/reference/cli/docker/image/load/)

默认发布 `22001/tcp` 和 `22001/udp`，对应原生 TCP 和 QUIC。按目标部署网络配置上游防火墙和 Docker 发布端口的访问范围；使用全局发现或公共中继时放行相关出站连接。可在 `.env` 设置 `SYNCCAT_SYNC_PORT` 和 `SYNCCAT_BIND_ADDRESS`。Syncthing 控制接口留在容器回环地址，SyncCat 管理命令使用 Unix socket。[Syncthing 防火墙说明](https://docs.syncthing.net/users/firewall.html) · [Docker 发布端口与防火墙](https://docs.docker.com/engine/network/packet-filtering-firewalls/)

## Web 管理端首次登录

首次部署前，在运行 `deploy.sh` 的目录下把自己选定的六位数字写入私有 `.env` 的 `SYNCCAT_ACTIVATION_CODE`。如果留空，交互式部署会要求输入，终端隐藏输入内容。如果容器在管理员设置前被重新创建，重新提供该激活码即可。代部署工具遇到新节点缺少激活码时，先向部署发起人询问，再经部署平台的私有配置或 `.env` 提供。管理员账号和密码由用户在网页设置。

配置了 HTTPS 管理域名时，直接打开该域名。Web 默认也发布在宿主机 `127.0.0.1:17680`。仅使用本地入口时，可在管理端电脑打开 SSH 转发，再访问 `http://127.0.0.1:17680`。

```bash
ssh -N -L 17680:127.0.0.1:17680 USER@SERVER
```

首次打开网页时，输入激活码、管理员账号和新密码。密码至少 8 位，同时包含英文字母和数字。保存后直接进入总概览，激活码立即失效，后续使用账号和密码登录。5 分钟内累计输错激活码或登录凭据 3 次会锁定 10 分钟，锁定随状态卷保存。已配置管理员的节点升级时沿用现有账号和密码。每台服务器单独完成初始化。需要修改宿主机 Web 端口时在 `.env` 设置 `SYNCCAT_WEB_PORT`。同一宿主机的多个节点各自使用独立 Web 端口。

管理页面 10 分钟无操作后需重新登录，页面后台刷新不会续期。管理员的新登录会使之前的设备或浏览器会话失效。单次会话最长 8 小时。

配置宿主机 HTTPS 反向代理时，将相应的 HTTPS 源地址填入 `SYNCCAT_WEB_ORIGIN`，例如 `https://sync.example.com`。代理指向本机 Web 端口，保留访问域名的 `Host`，并以实际协议覆盖 `X-Forwarded-Proto`。按部署网络限制 Web 端口的外部访问，尤其在较旧的 Docker Engine 上。[Docker 端口发布](https://docs.docker.com/engine/network/port-publishing/)

## HomeLab Web 管理界面

在网页中打开「设备管理」配对，在「同步空间」创建目录或接收分享。输入服务器上的目录名，默认在同步文件卷中创建。配置 [NAS 同步目录](#选择-nas-同步目录)后，可在新建、接收分享和通过链接加入时选择存储位置。总概览、网络状态和活动日志使用当前节点的同步状态及持久化观测。诊断记录可以导出为脱敏 JSONL，文件活动可按筛选导出 CSV。「活动日志 → 登录记录」显示首次激活与管理员登录的时间、入口和结果，最多保留最近 30 天的 3000 条。

在空间详情中选择「邀请链接」，设置方式、同步模式和 4 位数字识别码。点击「生成并复制」只复制链接，识别码请自行告知对方。接收方登录自己的管理端，选择「同步空间 → 通过链接加入」，填写链接与识别码，核对来源设备、空间和完整目录后确认。仅可选择获授权的空间数据卷或已启用的 NAS 目录。已知接收方管理地址时，仍可生成直达该节点的链接。

Docker 可用[三种邀请方式](../../desktop/README.md#邀请链接)，也保留「已配置的 HTTPS 入口」。本地网络要求 `SYNCCAT_WEB_ORIGIN` 使用可达的局域网地址和有效 HTTPS 证书。已有 HTTPS 入口要求接收方能够访问配置的域名。反向代理须放行 `/api/invite/v1/`，其余管理接口仍需登录。Syncthing 和 Tailscale 邀请不依赖该域名。Syncthing 邀请会在本机临时启动隔离实例，使用已有的引擎发现和中继设置，无需额外部署服务节点。

每条链接仅供一台设备成功加入。生成后 2 小时到期，累计输错 5 次即作废。可撤销同一空间的全部未用链接。邀请保存在发送方进程中，重启容器后需要重新生成。仅接收模式由接收端执行。

更改发现或中继配置后请重新生成 Syncthing 邀请。全局发现关闭时，成功加入后仍需核对正式同步连接。若双方无法发现彼此，可在「设备管理 → 管理策略 → 收发限速与固定地址」添加对端可达的同步地址。

「内容浏览」只访问已配置同步空间，默认可浏览、预览文本及常见图片、下载。在「网页访问权限」选择允许写入或关闭该空间的网页文件访问。文本编辑、单文件上传、恢复和冲突处置需要复验管理员密码。文件写入按版本检查，覆盖前留存原文件。「恢复管理」可以查阅 Web 归档和使用默认目录的 Syncthing 历史版本，也可以为一个空间开启简单版本留存。

## 空间外链与 AI 协作

本节对应服务节点与 Tunnel 开发分支。功能初始关闭，接入外部服务前先在隔离空间验证。原生设备同步和设备邀请沿用原有入口。普通分享与 AI 分开授权，停用公网入口不会删除空间文件。

### 选择管理入口和设备通道

登录飞牛 Web，打开「同步空间 → 选择空间 → 共享设置」。桌面端在相同位置选择托管这个空间的飞牛，按完整 Device ID 核对设备。复验管理员后可修改权限，桌面复验只对本次应用运行、当前设备和空间生效，时长 5 分钟。纯密文副本不能参与明文共享。请为 Web 管理保留本地端口或原有 HTTPS 管理域名。

网页文件访问设为隐藏时，网页不显示 AI 文件清单和回收站，也不能通过网页选择新的对外目录。管理员仍可检查和撤销已有授权。隐藏网页文件不会自动停用普通分享和 AI 访问，请按需在各自的设置中撤销。

| 用途 | 通道 | 配置 |
| --- | --- | --- |
| 电脑和飞牛之间的共享管理、AI 文件回传 | 应用内 Tailscale TCP `22003`，双向 TLS | 优先使用双方已绑定的节点身份。按需在私有网络策略中允许这个端口，不在宿主机发布。 |
| 可选局域网直连 | NAS 私网 IPv4 TCP `17682`，双向 TLS | 仅在没有应用内节点绑定、已观察到同一设备的原生 TCP 或 QUIC 私网连接时使用。默认关闭。 |
| 访客与 AI 请求 | 容器回环 `127.0.0.1:17681` | 仅供专用 cloudflared 连接。此端口与健康检查端口 `17683` 均不发布。 |
| 桌面授权回调 | 发起电脑 `127.0.0.1:53684` | 授权时短时监听，完成或超时后关闭。无需给飞牛管理后台添加公网路由。 |

只走局域网时，在部署端私有 `.env` 写入 `SYNCCAT_SHARING_LAN=1`，在原 Compose 项目的 `ports` 下增加一条如 `"192.168.1.20:17682:17682/tcp"` 的映射，改成飞牛实际私网地址。防火墙只允许可信局域网，禁止路由器公网转发。沿用原项目、卷和私有配置。只有原生中继可达时，普通区仍可同步，共享管理和 AI 回传需等私网通道恢复。

### 自动配置 Cloudflare Tunnel

1. 准备 Cloudflare 已托管的有效域名和一个空闲子域。使用专用的共享域名，与 `SYNCCAT_WEB_ORIGIN` 分开。节点需可出站访问 Cloudflare API 和隧道网络。
2. 打开「设备管理 → 本机 → Cloudflare Tunnel」，点击「验证管理员并配置」，点击「登录 Cloudflare」并在浏览器中授权。首次登录前在「首次配置 Cloudflare」中填写 OAuth 客户端 ID，点击「保存授权设置」。后续在「授权设置」修改，或选择手动接入。保留旧 Docker 私有环境变量 `SYNCCAT_CLOUDFLARE_CLIENT_ID` 作为未填写时的后备值。要完全清除预设，请同时移除该变量并重建容器。私有应用仅供所属账户成员授权。应用登记采用授权码和 PKCE，按页面复制回调地址，使用 `zone.read`、`dns.read`、`dns.write`、`argotunnel.read`、`argotunnel.write`。不要把私有密钥或账户 API Token 填进 Client ID。[登记应用](https://developers.cloudflare.com/fundamentals/oauth/create-an-oauth-client/) · [授权流程](https://developers.cloudflare.com/fundamentals/oauth/integrate-with-cloudflare/)
3. Windows 端的回调为 `http://127.0.0.1:53684/api/sharing/cloudflare/callback`。远程 HTTPS Web 如需统一回调，填写自己控制的「授权域名」（如 `auth.example.org`），保存后登记 `https://auth.example.org/cloudflare/callback`，按[回调站部署说明](../oauth/README.md)配置可信来源。域名留空时 Web 使用实际受信的管理源加 `/api/sharing/cloudflare/callback`。本地 SSH 转发时可使用 `http://127.0.0.1:17680/api/sharing/cloudflare/callback`。回调必须和登记值一致。通过反向代理使用 Web 时，请排除回调查询串、Cookie 和 Authorization 请求头的访问日志。
4. 登录 Cloudflare，通过已授权区域选择账户，确认「创建并连接」。此时只创建专用隧道。已有空间或新建空间均可随后在「共享设置 → 域名」选择本机托管、验证管理员并分配子域名。确认分配时检查 DNS，补充专用路由、404 兜底及代理 CNAME。每个空间一个主机名，同一节点不允许重复分配。解除分配立即关闭对应入口，云端路由和 DNS 由管理员自行清理。
5. 配置中断后按页面列出的进度继续原账户的隧道配置。清除进度只移除本机记录，Cloudflare 上已创建的资源需要管理员自行核对。短时管理授权只留在内存，最长 10 分钟。正常运行只需要该隧道的运行令牌。

### 手动接入与检查

已有专用受管隧道时，在「设备管理 → 本机」的 Cloudflare 接入卡片中选择「手动接入」，填写 Tunnel 运行令牌并确认。无需指定固定域名。随后在 Cloudflare 为各空间配置独立主机名，指向 http://127.0.0.1:17681 并保留兜底 404。再在各空间的「共享设置 → 域名」填写对应主机名。手动分配不修改云端资源。

- 「隧道连接」查看连接程序的就绪状态。空间公网入口检查用本次运行的随机标识核对域名是否到达这台飞牛。隔离探测检查未认证 `/mcp` 返回 401，管理探测路径返回 404。检查失败时分别核对运行令牌、DNS、路由和代理头。该检查只覆盖所选域名的探测路径，其他域名及 Cloudflare 侧配置仍需在控制台核对。
- 「停用隧道」影响此节点的全部外链和 AI 接口。只想撤销一个目录或应用时，请在对应空间操作。重新启用隧道后，仍在有效期内且未撤销的授权可继续使用。
- 镜像按 `src/scripts/cloudflared.lock.json` 获取官方 Linux amd64 连接程序并核对 SHA-256。许可证在镜像内 `/usr/share/licenses/cloudflared/LICENSE`。运行凭据以私有文件传入，避免出现在命令行和诊断输出。

### 分享文件与接入 AI

- 在「普通分享」选择一个普通区目录，设置必填密码，默认 7 天，可改天数或长期有效。网址和密码建议分开发送。访客通过密码后才能看到等待状态或目录内容。只允许浏览、预览支持的文本和图片、下载文件。更换目录、撤销或到期会使旧会话失效。外链不包含 AI 区、隐藏目录、加密笔记、历史、冷备和回收站。
- 在「AI 协作」打开本空间的外部 AI 访问，按需添加动态只读目录。子目录及后来同步的文件同样可读。单独开启 AI 区，允许写入、复制已授权文件和删除成果。普通区始终禁止 AI 写入。需要把成果放回普通区时由人操作。
- 每个客户端新建一次绑定邀请。在对应设备打开 `https://共享域名/bind`，输入 15 分钟内有效的一次性邀请码，保存成功后仅显示一次的应用凭据。GET 预览不消耗邀请。自动化客户端可向 `POST /ai/v1/bind` 提交 JSON 字段 `invitation`，从返回值 `token` 取凭据。应用凭据只保存在该客户端私有存储，禁止写进对话、链接、同步目录或日志。
- 支持 Streamable HTTP 与 Bearer 的客户端可连接 `https://共享域名/mcp`。使用 `synccat_list`、`synccat_read`、`synccat_write`、`synccat_copy`、`synccat_delete`。`area=files` 是已授权的普通区，`area=ai` 是本空间的 AI 区。路径使用正斜杠，列出根目录时省略 `path`。复制使用 `area=files`、`path` 和 AI 区内的 `to`。文本读写每次最多 1 MiB，覆盖与删除要提供目标文件当前的 `version`。
- 二进制文件使用 `/ai/v1/file`，请求头携带 `Authorization: Bearer <应用凭据>`，查询参数为 `area`、`path` 和可选的 `version`。GET 读取授权文件，PUT 仅向 AI 区上传并携带准确的 Content-Length，DELETE 仅将指定版本移入回收站。版本不符返回 409，容量不足返回 507。
- 每个客户端凭据可单独撤销，空间内目录和 AI 区权限统一。关闭外部 AI 访问时，原有 AI 文件与设备本地副本保留，已绑定设备仍可进行人工协作。仅关闭 AI 区的 AI 读写时，已授权普通区仍可只读。撤销来源目录不会删除已复制的文件。

支持该配置格式的 Codex 可在用户私有 `config.toml` 登记服务，将示例域名换成实际地址。通过客户端进程环境提供对应变量的值，每个客户端使用自己的凭据。[Codex MCP 配置](https://developers.openai.com/codex/mcp/)

```toml
[mcp_servers.synccat]
url = "https://share.example.org/mcp"
bearer_token_env_var = "SYNCCAT_MCP_TOKEN"
```

Codex、DSH 和手机 Codex Cloud 的实际可用范围分别以真机读写和跨会话取回为准。无法配置远程 MCP 或 Bearer 的客户端需要单独记录兼容性。

### 容量、回收与恢复

AI 区按飞牛当前有效文件合计，默认每空间 100 MB，1 MB 为 1,000,000 字节。管理员可调整。调低后若已超额，连缩小覆盖、复制和恢复也会被拒绝。删除释放额度，回收站保留 30 天，由管理员恢复或清理。同名冲突或超额时恢复不会覆盖有效文件。清空确认期间如果回收站内容发生变化，请刷新后重新核对。

`node-state` 卷内的 `sharing/` 保存权限、AI 文件、回收站、脱敏访问记录和私有隧道状态。对外访问记录最多保留 30 天和最近 10,000 条固定字段事件，页面显示本空间最近 30 条。普通区 Restic 冷备不含 AI 区。备份 AI 成果时，按下文停机并一同保护状态卷，避免只备份同步目录。状态卷归档包含凭据和文件正文，应限制访问。

正常重启沿用原卷。隔离恢复使用新的空卷和独立环境，禁止将旧备份原地覆盖在线节点。检测到状态目录或数据库文件身份变化时，旧授权和隧道配置会停用。先核实空间身份和归档来源，经管理员确认重新绑定，再按需开启 AI 区、重建外链、绑定客户端和配置隧道。重新绑定后的 AI 区有新的身份。原有设备会先保护本机文件，按[桌面端的恢复说明](../../desktop/README.md#回传遇到问题)核对后再接收。保留原目录与数据库文件身份的原地回滚、整盘快照还原不能仅靠这些标识识别，恢复前应先在 Cloudflare 撤销旧运行令牌并隔离外部网络。

## 选择 NAS 同步目录

在宿主机预先建好专用目录，为容器运行用户（UID 和 GID 均为 `10001`）授予创建、读取和修改子目录及文件的权限。使用飞牛等 NAS 的原生 ACL 时，按容器实际读写结果核对授权。将目录的绝对路径写入部署目录的私有 `.env`，例如 `SYNCCAT_NAS_SPACE_DIR=/vol1/1000/Sync/syncCat`。

首次部署可用 `bash deploy.sh`，脚本会根据 `SYNCCAT_NAS_SPACE_DIR` 加入离线包的 `compose.nas.yaml`。已有部署沿用原项目名和主 Compose 文件，加入同一个覆盖文件后重建。以下示例使用离线包部署的项目名和主文件。

```bash
docker compose -p synccat -f compose.yaml -f compose.nas.yaml up -d --wait
docker compose -p synccat -f compose.yaml -f compose.nas.yaml exec -T synccat test -w /nas-spaces
```

新建、接收分享和通过链接加入时，在「NAS 目录」中逐级浏览或新建文件夹，再点击「选择此目录」。例如授权根为 /vol1/1000/Sync，进入「工作资料」后新建「项目」，选中后的完整路径为 /vol1/1000/Sync/工作资料/项目。根目录本身、符号链接、隐藏目录与已有空间内部不可选。新建文件夹立即生效，取消配置不会删除它。

空间详情可复制完整路径。点击路径在 Web 中打开受空间权限约束的内容浏览，在 Windows 中打开资源管理器。Docker 部署请同步升级 Compose 配置，保留原私有设置和挂载。新版 compose.nas.yaml 自动将挂载来源传给服务用于显示。deploy.sh 会读取默认命名卷的真实挂载点。手动部署、后续直接执行 Compose 或使用宿主机更新器时，可将下列命令输出写入私有 .env 的 SYNCCAT_VOLUME_HOST_ROOT（替换项目名，迁移后重新核对）。未提供宿主机映射时仅显示容器完整路径和卷标识。容器不需要 Docker 套接字。

    docker volume inspect --format '{{.Mountpoint}}' synccat_space-data

之后手动管理和接入宿主机更新器时都带上同一覆盖文件。配置更新器时把 `--compose /opt/synccat/compose.nas.yaml` 放在主文件之后，并保留已有的更新器覆盖文件。原卷中的空间继续使用各自的原路径。

执行卷级备份时，默认同步卷与 NAS 挂载分别归档。备份与恢复 NAS 目录时，沿用宿主机路径、容器内的 `/nas-spaces` 挂载及读写权限。

## 独立冷备

本分支镜像的 WebDAV 冷备使用[锁定版本的 rclone](../../scripts/rclone.lock.json)。升级沿用原凭据文件。请填写最终 HTTPS 目录，避免依赖跨主机或跨端口跳转传递认证信息。自建镜像若更换 rclone 版本，WebDAV 任务会在发送凭据前停止。桌面端的网盘账号与本节的服务端备份计划分开保存。

服务节点使用 Restic 创建加密快照。独立备份卷挂载到 `/backups`。如果备份需要抵御宿主磁盘损坏，用单独的物理存储替代默认命名卷。恢复任务写入 `/backups/restore-*` 隔离目录并校验快照中的文件。

将凭据目录以只读方式挂载到 `/run/synccat-backup-secrets`，文件仅供容器运行用户（UID 10001）访问。在目录中以 `<凭据名>.json` 保存 Restic `password`。S3 仓库同时提供 `accessKeyId`、`secretAccessKey` 和可选的 `region`。WebDAV 需要 `webdavUser` 和 `webdavPassword`。部署工具可以挂载凭据文件，网页只填写凭据名。

在「容灾与备份」选择来源空间、目标、周期及快照保留数。独立磁盘填写备份卷中的仓库目录名。S3 填入包含桶及可选前缀的 HTTPS 地址，WebDAV 填入用于此仓库的 HTTPS 目录。保存后可立即运行、验证仓库、选择快照和恢复。备份仓库需要具备与其保留设置相符的读写权限。 [Restic 仓库配置规范](https://restic.readthedocs.io/en/stable/030_preparing_a_new_repo.html)

计划保存后，更换来源、仓库或凭据名需要新建计划。旧计划仍可用于恢复旧快照。排查时可在容器内执行 `synccat-server ctl health-detail`，只读查看 Web、活动记录、诊断采集、计划调度和可用的备份状态。`ctl health` 继续检查同步引擎和原生端口。

显式将 `--web-listen` 留空时，节点不启动活动记录、诊断采集和备份调度。已配置 Web 但监听失败时，其他可用的后台任务仍独立运行。

## 与 Windows 配对和共享

使用内嵌 Tailnet 时，从「设备管理 → 本机资料」启用并授权此服务节点。已配对的新版 SyncCat 节点在同一 Tailnet 内核对身份后自动关联，可以在「管理策略」中查看、手动绑定或解除关联。使用 Tailnet 传输文件还需选择「Tailnet 通道」。原生 TCP 和 QUIC 继续沿用现有 Compose 端口。授权和切换需要管理员复验，Tailnet 状态保存在当前节点的状态卷。

自动关联和定期更新设备名称使用应用内 Tailnet TCP 22001，文件同步桥使用 TCP 22000。两端的 Tailnet 访问策略需允许相应连接。无需额外映射宿主机端口。仅登录宿主机的 Tailscale 不会代替 SyncCat 授权。备注只保存在当前服务节点，清空后恢复最近收到的对端名称。

本分支的 Web 管理端可在「同步空间 → 分享 → 邀请新设备」定向邀请同账号的应用节点。接收端在「设备管理 → 设备请求」核对设备 ID，分别确认配对和空间，再选择已授权存储中的空目录。发给已配对设备时仍可使用原有分享入口。

已配对且绑定的设备可在「管理策略 → 主动测速」请求内嵌 Tailnet 测速。对端需单独同意，每方向最多 10 秒或 64 MiB。Docker 不提供物理局域网测速。两类请求共用内嵌 Tailnet TCP 22002，只需允许相应的组网访问，无需增加 Compose 端口映射。旧版或端口不可用时仍可用普通邀请链接和同步流量记录。[操作和限制](../../desktop/README.md#授权测速)

1. 在服务节点开放配对窗口，用 `status` 查阅容器的 `deviceId`。

   ```bash
   docker compose -p synccat exec -T synccat synccat-server ctl pairing open
   docker compose -p synccat exec -T synccat synccat-server ctl status
   ```

2. 在 Windows 的「设备管理」复制本机 Device ID，再手动填入容器的 Device ID。服务端 `status` 的 `pendingDevices` 出现请求后，将其中的 `id` 与 Windows 本机 ID 对照并确认。已有设备可继续同步，配对窗口也可用 `pairing close` 提前关闭。

   ```bash
   docker compose -p synccat exec -T synccat synccat-server ctl device confirm WINDOWS_DEVICE_ID
   ```

3. 从 Windows 选一个专用测试目录并分享给服务节点。服务端 `status` 的 `invitations` 出现后，用该条邀请的 `folderId` 和 `deviceId` 替换命令中的占位值。最后一个参数是云端目录名，命令会在文件卷中创建对应目录。首轮接收需要空目录。

   ```bash
   docker compose -p synccat exec -T synccat synccat-server ctl space accept FOLDER_ID WINDOWS_DEVICE_ID sync-test
   ```

4. 测试错峰收发时，先按第 1、2 步把 B 与服务器配对，再从 B 的系统托盘退出 SyncCat。在 A 的测试目录新建 `handoff.txt`，用 `Get-FileHash .\handoff.txt` 记录哈希。云端核对相同哈希后，从 A 的系统托盘退出 SyncCat，并在云端状态中确认 A 已离线。由云端把同一个空间分享给 B，启动 B 接受邀请，再用相同命令核对哈希。

   ```bash
   docker compose -p synccat exec -T synccat sha256sum /spaces/sync-test/handoff.txt
   docker compose -p synccat exec -T synccat synccat-server ctl space share FOLDER_ID WINDOWS_B_DEVICE_ID
   ```

设备发现需要等待网络收敛。若待确认设备迟迟未出现，检查两端 Device ID、配对窗口和云端端口。若桌面有可达的固定同步地址，可在 Windows 打开配对窗口，分别执行以下命令，再到 Windows 确认服务节点。

```bash
docker compose -p synccat exec -T synccat synccat-server ctl device add WINDOWS_DEVICE_ID
docker compose -p synccat exec -T synccat synccat-server ctl device address WINDOWS_DEVICE_ID tcp://HOST:PORT
```

修改固定地址前，请先在设备策略中切回原生通道。容器内可用 `synccat-server ctl device pause DEVICE_ID` 暂停指定设备，用 `synccat-server ctl device resume DEVICE_ID` 恢复。

全部命令见 `docker compose -p synccat exec -T synccat synccat-server ctl --help`。

## Docker 节点之间的配对

在两台服务器上分别定义便捷命令 `ctl`。下文用 A、B 表示两个独立的服务节点。

```bash
ctl() { docker compose -p synccat exec -T synccat synccat-server ctl "$@"; }
ctl status
```

先在 B 执行 `ctl pairing open`。在 A 执行 `ctl device add B_DEVICE_ID`。如果 B 有 A 可达的固定地址，在 A 执行 `ctl device address B_DEVICE_ID tcp://B_HOST:22001`，自定义端口时填写实际值。B 的 `status` 出现 A 的请求后，执行 `ctl device confirm A_DEVICE_ID`。

等两端的 `ctl status` 都显示对方已连接。在 A 执行 `ctl space add shared` 并记录返回的 `spaceId`，再执行 `ctl space share FOLDER_ID B_DEVICE_ID`。待 B 收到邀请，在 B 执行 `ctl space accept FOLDER_ID A_DEVICE_ID shared`。用以下命令在 A 写入测试文件，分别在 A、B 核对哈希。反向测试时在 B 写入另一个文件并在 A 核对。

```bash
docker compose -p synccat exec -T synccat sh -c 'printf "%s\n" "Synced from A" > /spaces/shared/from-a.txt'
docker compose -p synccat exec -T synccat sha256sum /spaces/shared/from-a.txt
```

## 数据、停机和升级

| 命名卷 | 内容 |
| --- | --- |
| `synccat_node-state` | 节点证书与身份、SyncCat 状态、引擎配置与索引、Web 密码哈希和锁定状态、AI 区文件与回收站、共享授权和私有隧道配置。迁移服务器时随文件卷一起迁移。 |
| `synccat_space-data` | 真实同步文件。接受邀请时提供的目录名对应容器内 `/spaces` 下的目录。 |
| `synccat_backup-data` | 独立冷备仓库与隔离恢复目录。节点迁移时按需单独备份或迁移。 |

日常停机用 `docker compose -p synccat stop`。`down` 会移除容器和项目网络；加上 `-v` 会同时删除项目的命名卷。

升级前记录 `status` 中的 Device ID、空间列表和一份既有文件的哈希，停机后保存两个卷的副本。把新包解到独立目录，校验并载入镜像，把旧部署的节点名、端口、绑定地址和 Web 代理源带入新 `.env`。用原 Compose 项目名运行 `docker compose -p synccat up -d --wait`，再核对 Device ID、空间和文件哈希。需要回滚时，停止已升级的项目，保留它的数据卷。用旧版本镜像和升级前的卷副本，按下一节操作恢复至新 Compose 项目的一对空卷。核对身份与文件后，由恢复出的节点继续服务。[Compose 重建说明](https://docs.docker.com/reference/cli/docker/compose/up/) · [Compose 命名卷](https://docs.docker.com/reference/compose-file/volumes/)

## 将已有节点迁移到另一台服务器

在旧服务器停止节点后，将两个卷导出到权限受限的目录。状态归档包含节点私钥。以下命令在部署目录执行，输出目录会由最后一条命令显示。

```bash
(
  set -e
  umask 077
  backup_dir="$(mktemp -d "$PWD/synccat-snapshot.XXXXXXXX")"
  docker compose -p synccat stop
  docker compose -p synccat run --rm --no-deps -T --entrypoint tar synccat -C /var/lib/synccat -cf - . > "$backup_dir/node-state.tar"
  docker compose -p synccat run --rm --no-deps -T --entrypoint tar synccat -C /spaces -cf - . > "$backup_dir/space-data.tar"
  (cd "$backup_dir" && sha256sum node-state.tar space-data.tar > SHA256SUMS)
  printf '%s\n' "$backup_dir"
)
```

在新服务器解包并载入旧节点所用的同一版本镜像，准备好 `.env` 和 Compose，待两份归档恢复后再首次启动服务。把导出的目录安全传输到目标端，在部署目录执行以下命令，将 `SNAPSHOT_DIR` 替换为归档目录。命令先验证目标两份卷均为空。若解包中途失败，使用一对新的空卷重试。旧节点在迁移过程保持停机。

```bash
(
  set -e
  snapshot_dir="SNAPSHOT_DIR"
  (cd "$snapshot_dir" && sha256sum -c SHA256SUMS)
  docker compose -p synccat run --rm --no-deps -T --entrypoint sh synccat -ec \
    'test -z "$(ls -A /var/lib/synccat)" && test -z "$(ls -A /spaces)"'
  docker compose -p synccat run --rm --no-deps -T --entrypoint sh synccat -ec \
    'test -z "$(ls -A /var/lib/synccat)" && tar -C /var/lib/synccat -xf -' < "$snapshot_dir/node-state.tar"
  docker compose -p synccat run --rm --no-deps -T --entrypoint sh synccat -ec \
    'test -z "$(ls -A /spaces)" && tar -C /spaces -xf -' < "$snapshot_dir/space-data.tar"
  docker compose -p synccat up -d --wait
)
```

核对原 Device ID、共享空间和代表性文件的 SHA-256。如果对端配置了固定地址，随目标服务器地址更新。新建独立同步节点时，从空卷启动以生成自己的 Device ID。此处的停机卷归档用于迁移和版本回滚。[Docker 卷备份与迁移](https://docs.docker.com/engine/storage/volumes/#back-up-restore-or-migrate-data-volumes)

## 代码和镜像管理

Docker 节点入口在 `src/agent/cmd/synccat-server/`，桌面与 Docker 共用 `src/agent/internal/syncthing/` 的配对、分享、空间及引擎托管。镜像和 Compose 配置在 `src/deploy/docker/`，打包入口为 `src/scripts/build-docker.ps1`。项目使用同一套 Go 业务代码和产品版本，独立运行各自的入口和状态目录。

在仓库根目录执行以下命令，PowerShell 7 与 Docker 构建器会生成可上传的离线包。只构建镜像时可加 `-ImageOnly`。

```powershell
pwsh -File src/scripts/build-docker.ps1
```

镜像和离线包使用 `src/VERSION` 中的 SyncCat 版本，引擎构建按 `src/scripts/syncthing.lock.json` 校验官方归档的 SHA-256 并保留 MPL-2.0 声明。源码、版本文件、引擎锁和部署配置纳入 Git，产物留在 Git 忽略的 `releases/v<版本>/linux-amd64/docker/`。交付记录可用固定镜像标签和离线包 SHA-256 追溯。
