# 分布式文件同步的协议与传输 · 资源清单

## Knowledge（知识来源）

- [Syncthing: Understanding Synchronization](https://docs.syncthing.net/users/syncing.html)
  官方对同步机制的权威解释：块（128 KiB–16 MiB）、SHA256 块哈希、扫描与 watcher 延迟、全局模型、冲突副本命名、临时文件规则。
  用法：讲"增量同步为什么成立""文件为什么会变成 sync-conflict 副本""为什么本地看到临时文件"。本课程第 1–3 课主要依据。
- [Syncthing: Block Exchange Protocol v1（协议规范）](https://docs.syncthing.net/specs/bep-v1.html)
  BEP 权威规范：协议栈分层（TLS 1.3 + 可靠传输之上跑 BEP）、消息类型（ClusterConfig/Index/IndexUpdate/Request/Response/DownloadProgress/Ping）、
  版本向量（Vector）、增量索引（Index ID + sequence）、共享模式（发送/接收/双向）。
  用法：讲"一次连接上双方到底交换了什么""冲突与新旧版本如何判定"。第 2 课与速查表的硬依据。
- [Syncthing: Relaying](https://docs.syncthing.net/users/relaying.html)
  中继的官方语义：仅在直连失败时使用；中继只转发已加密数据（端到端加密不被破坏）；
  中继方能看到你的 IP、设备 ID 与流量大小；会周期性重试直连。
  用法：讲 ST Relay 与"自己转发"的区别，以及为什么它不是安全风险但仍是隐私暴露面。
- [Syncthing: Discovery Server](https://docs.syncthing.net/users/stdiscosrv.html)
  发现服务器的职责边界：只负责"帮忙找到对方"，默认使用官方公共集群（`default`），也可自建。
  用法：讲"发现 ≠ 传输"，控制面与数据面的分离。
- [Tailscale: What is Tailscale?](https://tailscale.com/docs/concepts/what-is-tailscale)
  官方对原理的说明：基于 WireGuard 的点对点加密连接，组成 tailnet 网状网络；
  跨 NAT 与防火墙无需端口映射；尽量去中心化以获得更高吞吐与更低延迟。
  用法：讲"虚拟专网到底做了什么"。第 4 课依据。
- [Tailscale: tsnet](https://tailscale.com/docs/features/tsnet)
  用户态嵌入 Tailscale 的官方说明：`tsnet` 使用用户态 TCP/IP 栈；`Server.Start()` 会产生授权登录 URL；
  `Listen`/`Dial` 暴露普通 net 接口；同一台机器可运行多个身份与不同 ACL。
  用法：讲 SyncCat 选 `tsnet`（免管理员权限、与系统官方 Tailscale 零冲突）的官方依据。
- [项目内文档：wiki/技术架构方案v2.md](file:///F:/Git/SyncCat/wiki/%E6%8A%80%E6%9C%AF%E6%9E%B6%E6%9E%84%E6%96%B9%E6%A1%88v2.md)
  SyncCat 自己的定稿架构：Go Agent 静默托管 ST、内嵌 tsnet、NetworkProvider 解耦、三种手动网络模式、双层日志。
  用法：所有"落到 SyncCat"的落点。
- [项目内文档：docs/讨论方案/p2p-sync-architecture-discussion.md](file:///F:/Git/SyncCat/docs/%E8%AE%A8%E8%AE%BA%E6%96%B9%E6%A1%88/p2p-sync-architecture-discussion.md)
  架构讨论稿：能力边界表、双网络连接策略、测试计划。用于回溯"为什么这样选"。

## Wisdom（社区与实践）

- [Syncthing 社区论坛](https://forum.syncthing.net/)
  官方社区。查具体故障现象（NAT 类型、relay 频繁、冲突副本）的实战经验。
- [Tailscale 官方博客：How NAT Traversal Works](https://tailscale.com/blog/how-nat-traversal-works)
  讲清 UDP 打洞、端口预测与中继兜底的关系。用于理解"Tailscale Direct"标签意味着什么。
- [WireGuard 协议原理](https://www.wireguard.com/protocol/)
  一手协议说明。需要深挖 Tailscale 数据面时读。

## Gaps（尚缺可信资料的部分）

- **中国三网（电信/联通/移动）之间的 NAT 类型分布与打洞成功率**：没有权威公开数据，
  必须靠 SyncCat 自己的 TP04 三网压测产出。这也是 TP04 存在的理由。
- **Tailscale DERP 在中国大陆的可用性与延迟分布**：官方仅公布节点列表，未见延迟实测，
  需自建/实测对比，否则"仅 Tailscale 模式"的风险无法量化。
- **Syncthing v2.x 的 QUIC 实测表现（vs TCP）**：官方文档描述能力，未见跨运营商实测，
  属于 TP04 指标范围。
