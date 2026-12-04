# SyncCat Docker 云端测试版

首包运行在 Linux x86_64，使用 Docker Engine 与 Docker Compose v2。它作为一台 SyncCat 设备参与 Syncthing 原生同步，可保存常驻副本并在设备错峰上线时交换文件。使用可运行 Docker 的账号通过 SSH 登录宿主机，再用 Compose 命令管理节点。

## 部署离线包

将 `SyncCat-v*-linux-amd64-docker.tar.gz` 上传到 Linux 服务器，在专用部署目录中解包。以下以首个候选包为例。

```bash
tar -xzf SyncCat-v0.5.0-alpha.5-linux-amd64-docker.tar.gz
sha256sum -c SHA256SUMS
docker image load -i image.tar
docker compose -p synccat up -d --wait
docker compose -p synccat exec -T synccat synccat-server ctl status
```

`status` 的 `engineState` 应为 `ready`，同时显示 SyncCat 版本、引擎版本、Device ID、设备、空间与待处理邀请。启动失败时执行 `docker compose -p synccat logs --tail=100 synccat`。离线包已附带镜像和所需的 `.env`。[Docker 镜像载入说明](https://docs.docker.com/reference/cli/docker/image/load/)

默认发布 `22001/tcp` 和 `22001/udp`，对应原生 TCP 和 QUIC 数据传输。在云安全组和主机防火墙允许所需来源访问这两个端口，并允许节点出站连接 Syncthing 的全局发现和中继。端口冲突时可在 `.env` 设置 `SYNCCAT_SYNC_PORT`，Compose 会同步修改监听与映射。需要绑定指定宿主机网卡时设置 `SYNCCAT_BIND_ADDRESS`。Syncthing 控制接口监听容器内的回环地址，SyncCat 管理命令使用非公开 Unix socket。[Syncthing 防火墙说明](https://docs.syncthing.net/users/firewall.html)

## 与 Windows 配对和共享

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

全部命令见 `docker compose -p synccat exec -T synccat synccat-server ctl --help`。

## 数据、停机和升级

| 命名卷 | 内容 |
| --- | --- |
| `synccat_node-state` | 节点证书与身份、SyncCat 状态、引擎配置与索引。迁移服务器时随文件卷一起迁移。 |
| `synccat_space-data` | 真实同步文件。接受邀请时提供的目录名对应容器内 `/spaces` 下的目录。 |

日常停机用 `docker compose -p synccat stop`。`down` 会移除容器和项目网络；加上 `-v` 会同时删除这两个卷。

升级前记录 `status` 中的 Device ID 和一份既有测试文件的哈希，停机后保存两个卷的副本。把新包解到独立目录，校验并载入镜像，把旧部署的端口和绑定地址设置带入新 `.env`。在新目录执行 `docker compose -p synccat up -d --wait`，再核对 Device ID 和文件哈希。固定的 Compose 项目名 `synccat` 让新容器复用原卷；候选阶段如需回滚，使用升级前一并保存的镜像与数据卷副本。[Compose 重建说明](https://docs.docker.com/reference/cli/docker/compose/up/) · [Compose 命名卷](https://docs.docker.com/reference/compose-file/volumes/)

## 代码和镜像管理

Docker 节点入口在 `src/agent/cmd/synccat-server/`，桌面与 Docker 共用 `src/agent/internal/syncthing/` 的配对、分享、空间及引擎托管。镜像和 Compose 配置在 `src/deploy/docker/`，打包入口为 `src/scripts/build-docker.ps1`。项目使用同一套 Go 业务代码和产品版本，独立运行各自的入口和状态目录。

在仓库根目录执行以下命令，PowerShell 7 与 Docker 构建器会生成可上传的离线包。只构建镜像时可加 `-ImageOnly`。

```powershell
pwsh -File src/scripts/build-docker.ps1
```

镜像和离线包使用 `src/VERSION` 中的 SyncCat 版本，引擎构建按 `src/scripts/syncthing.lock.json` 校验官方归档的 SHA-256 并保留 MPL-2.0 声明。源码、版本文件、引擎锁和部署配置纳入 Git，产物留在 Git 忽略的 `releases/v<版本>/linux-amd64/docker/`。交付记录可用固定镜像标签和离线包 SHA-256 追溯。
