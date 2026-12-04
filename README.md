# SyncCat

以官方 **Syncthing（v2.0+）** 为同步底座、内嵌 **Tailscale（`tsnet`）** 增强跨网可达性的个人分布式文件同步工具。

- **桌面端（Windows / macOS / Linux）**：单应用一体化登录与使用，彻底隐藏 Syncthing 终端黑框，并与系统已有官方 Syncthing / Tailscale 零冲突共存；提供类似微力同步的独立窗口（概览、同步空间文件、状态查阅、配置）。
- **服务节点（HomeLab / NAS）**：提供 Docker 化无头部署与同套前端驱动的 Web 管理端，支持常驻数据枢纽、安全远程文件查阅与独立冷备；对无 Docker 的受限 NAS 保留原生 ST + TS 兼容备选路径。

## 让 AI 部署或更新服务节点

把 [SyncCat 项目链接](https://github.com/maxxie6418/SyncCat) 发给已获准操作目标服务器的 AI 即可。AI 应先读本节和 [Docker 部署说明](src/deploy/docker/README.md)，检查目标服务器是否已有 SyncCat，再选择首次部署或原地更新。仓库为私有，AI 需要仓库读取权限。缺少目标主机、访问权限或首次部署所需的激活码时，先向用户询问缺项。

**首次部署**

```text
请在当前已授权的服务器部署 SyncCat Docker 服务节点。
项目链接 https://github.com/maxxie6418/SyncCat
按仓库 README 和 Docker 部署说明使用最新正式版。先检查服务器上是否已有 SyncCat，已有实例就原地更新。首次部署缺少六位激活码时先问我，并通过部署端的私有配置提供。管理员账号和密码由我在网页设置。
完成后发给我 Web 管理地址、运行版本和容器健康状态。
```

**更新或重新部署**

```text
请按新规则原地更新服务器上的 SyncCat Docker 服务节点。
项目链接 https://github.com/maxxie6418/SyncCat
先核对当前版本、Compose 项目和部署来源，再使用最新正式版。仍引用旧 Docker 分支时，切到对应的发布标签，平台只支持分支时切到 main。即使版本相同，也按新来源重建一次。
沿用原 Compose 项目名、数据卷、挂载、私有配置和反向代理设置。完成后核对运行版本、容器健康状态和原节点 ID，并发给我 Web 管理地址。
```

---

## 项目目录骨架

> 根目录保持极简：业务代码与工程脚本统一收拢在 `src/`，纲领设计归入 `wiki/`，讨论与归档归入 `docs/`，任务规划归入 `todo/`。

```text
SyncCat/
├── README.md                  # 项目总览与目录骨架说明
├── .gitignore                 # 忽略构建产物、运行日志及下载的官方二进制缓存
│
├── wiki/                      # 【纲领性设计文档】定稿架构、UI规范、日志标准与版本锁说明
│
├── docs/                      # 【讨论方案与历史归档】过程讨论稿、调研评审及过期旧文档
│   ├── 讨论方案/
│   ├── 历史归档/
│   └── archive/               # 旧任务包归档
│
├── todo/                      # 【任务包与里程碑】同级并列存放，不在此处列举具体任务
│   ├── Mx-xxxx/               # 里程碑文件夹（如 M0-xxxx、M1-xxxx）
│   └── TP+序号-xxxx/          # 专项任务包文件夹（如 TP01-xxxx、TP02-xxxx）
│
├── releases/                  # 本地发行产物，按产品版本、目标架构和构建类型归档，由 Git 忽略
│
└── src/                       # 【全部代码归集目录】按端与职责划分模块
    ├── frontend/              # 共享前端（React + TypeScript，桌面端与 Web 端共用）
    ├── desktop/               # 桌面端外壳（Tauri 2 + Rust，托盘与窗口生命周期管理）
    ├── agent/                 # Go 核心管理服务（ST 静默托管、tsnet 组网、日志、文件与备份）
    ├── deploy/                # 容器化部署（Docker）与桌面安装包/卸载脚本
    └── scripts/               # 构建脚本与官方引擎版本锁定清单（syncthing.lock.json）
```

---

## 核心文档导航

- **纲领设计文档**：查看 [wiki/](wiki/)（存放定稿架构方案、UI 视觉规范、日志标准与决策原则）
- **讨论方案与归档**：查看 [docs/](docs/)（存放过程讨论稿、可行性评估与历史归档文档）
- **里程碑与任务包**：查看 [todo/](todo/)（按 `Mx-xxxx` 与 `TP+序号-xxxx` 并列组织）

---

## 官方引擎同步原则

本项目**不 Fork 也不将官方 Syncthing 源码/二进制直接提交进 Git 仓库**：
1. 在 `src/scripts/syncthing.lock.json` 中记录锁定的官方 Syncthing 版本号与各平台 SHA256 校验码；
2. 构建时通过脚本自动拉取校验并放入 `src/desktop/src-tauri/binaries/`（已由 `.gitignore` 忽略）；
3. Go 管理层通过稳定的 REST API / Events API 与官方引擎解耦对接，按需随发版升级锁定版本。
