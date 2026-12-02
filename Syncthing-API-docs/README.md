# 官方 Syncthing API 文档离线缓存

本目录用于离线缓存 Syncthing 官方 REST API、Events API 等核心文档，便于开发、查阅与 AI Agent 参考。

## 缓存原则

- **仅缓存核心内容**：优先覆盖高频使用的端点说明，不做全站镜像。
- **版本对应**：缓存内容与 `src/scripts/syncthing.lock.json` 中锁定的官方引擎版本对应。
- **按需增量**：开发过程中发现需要频繁查阅的端点时，再补充对应文档。
- **格式优先 Markdown**：便于阅读、diff 与 AI 参考；必要时可保留原始 HTML。

## 当前缓存对应版本

- 工程当前使用的官方版本与各平台校验值见[引擎锁](../src/scripts/syncthing.lock.json)。
- 这些端点摘要于 2026-12-01 收集。单机代码使用的接口以锁定版本的[集成测试](../src/agent/internal/syncthing/manager_test.go)为准，其余条目仍需逐项核对。

## 已缓存清单

| 文件 | 对应官方源地址 | 状态 | 备注 |
|------|----------------|------|------|
| `rest.md` | https://docs.syncthing.net/dev/rest.html | 已缓存 | REST API 总览与认证 |
| `events.md` | https://docs.syncthing.net/dev/events.html | 已缓存 | Events API |
| `config.md` | https://docs.syncthing.net/rest/config.html | 已缓存 | Config 端点（设备、文件夹等） |
| `connections.md` | https://docs.syncthing.net/rest/system-connections-get.html | 已缓存 | 连接状态与类型 |
| `system-status.md` | https://docs.syncthing.net/rest/system-status-get.html | 已缓存 | 系统状态 |
| `folder.md` | （相关 Folder 端点） | 已缓存 | 文件夹错误、版本恢复等 |
| `database.md` | （Database 端点） | 已缓存 | 状态、扫描、完成度、忽略规则等 |
| `system-misc.md` | （System 杂项） | 已缓存 | version、paths、browse、pause/resume 等 |
| `cluster.md` | （Cluster 端点） | 已缓存 | Pending devices / folders |

## 更新方式

1. 升级 `src/scripts/syncthing.lock.json` 中的官方版本时，同步检查并更新本目录下对应文档。
2. 在 `CHANGELOG.md` 中记录“随引擎版本更新 API 文档缓存”。
3. 初期可手动转换为 Markdown；后续可在 `src/scripts/` 增加轻量脚本自动拉取与转换。

## 注意事项

- 官方文档可能随版本变化，缓存仅作当前锁定版本的参考。
- 调用前请以实际运行的 Syncthing 版本行为为准。
- 如需补充其他端点文档，直接在本目录添加并更新上表即可。
