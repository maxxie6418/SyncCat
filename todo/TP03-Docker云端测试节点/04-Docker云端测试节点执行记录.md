# Docker 云端测试节点执行记录

**2026-12-04 · 本机隔离预验通过，目标云服务器待验**。[首包定稿](02-Docker云端测试节点定稿.md) · [开发规划](03-Docker云端测试节点开发规划.md)

| 步骤 | 对应需求 | 状态 |
| --- | --- | --- |
| S1 · 实现 Linux 常驻入口和容器内管理 | R1、R2 | 完成 |
| S2 · 构建镜像与离线包，编写部署文档 | R1、R3、R4 | 完成 |
| S3 · 验证原生实传、身份与文件持久化 | R2、R3、R4 | 执行中，隔离通过，目标云端待验 |

## 问题、风险与外部依赖

- 沿用仓库锁定的 Syncthing v2.1.7 和 Go 1.27.4。容器运行需要 Linux x64 Docker Engine 与 Compose v2。
- 云端实测需要可达的服务器、Windows 客户端和独立测试空间。
- Windows 生成的校验清单最初含 CRLF，已改为固定 LF 并重新构建、校验离线包。

## 验收核对

| 判据 | 本机预验与待核项 |
| --- | --- |
| V1 · Compose 与运行隔离 | Linux amd64 容器健康，版本为 SyncCat `0.5.0-alpha.5` 和 Syncthing `v2.1.7`。容器 UID 为 10001，管理 socket 权限为 0600，只映射原生 TCP/UDP 端口。验证拒绝越界目录和指向状态卷的软链接。 |
| V2 · 配对与实传 | 用 Windows 便携候选 `v0.5.0-alpha.4` 的桌面 Go 后台和 Linux 容器完成实际配对、接受邀请及原生 TCP 双向落盘。Windows 发往容器的 SHA-256 为 `713ceae9e9653e449269ddf668672c5c86c45330a60feadd5abd3251db1bb8b6`；容器发往 Windows 的 SHA-256 为 `7026199d6637476514bfc0f1e5381048ad75da47883294fb30770bdac18283de`。隔离联调显式指定回环映射，目标云环境的发现、桌面界面操作和 QUIC 实传待验。 |
| V3 · 持久化与错峰交换 | 强制重建容器后 Device ID、空间共享和两份文件的 SHA-256 一致。A 后台退出后，B 从云端副本接收两份相同文件。再停止 Docker 节点，已互配的 A、B 继续原生互传。A、B 是同一 Windows 主机的独立后台实例。 |
| V4 · 离线包与维护 | 在独立目录解包并逐项通过 SHA-256 校验，导入镜像，用包内 Compose 启动并创建空间。执行 `down` 和 `up` 后，设备和空间标识保持一致。不同候选版本之间的升级待下一版验证。 |

Windows 下使用锁定版真实引擎的 `go test -count=1 ./...` 和 `go vet ./...` 通过。镜像内含官方 Syncthing MPL-2.0 声明和归档 SHA-256。

## 交付记录

- 镜像标签 `synccat:v0.5.0-alpha.5`，Linux x64。
- 离线包 `SyncCat-v0.5.0-alpha.5-linux-amd64-docker.tar.gz`，SHA-256 `8fafa01dd60156c1d5e85598728a271d228a1692b2da853900f6559132437398`。
- 源码、构建入口与升级操作见[部署说明](../../src/deploy/docker/README.md)。
