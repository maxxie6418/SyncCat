# GET /rest/system/status

来源：https://docs.syncthing.net/rest/system-status-get.html

返回当前系统状态与资源使用情况。

**注意**：`cpuPercent` 已废弃，始终返回 0。

## 主要字段

- `myID`：本地设备 ID
- `uptime`：运行时长（秒）
- `goroutines`：当前 goroutine 数量
- `alloc` / `sys`：内存分配情况
- `discoveryEnabled`：是否启用发现
- `discoveryStatus`：各发现方法状态（`error` 为 null 表示正常）
- `connectionServiceStatus`：监听服务状态
- `lastDialStatus`：最近拨号尝试结果
- `startTime`：启动时间
- `pathSeparator` / `tilde`：路径相关

## 版本变化说明

- **1.2.0**：新增 `lastDialStatus`；`connectionServiceStatus` 成功时也包含 `"error": null`。
- **1.18.0**：`discoveryStatus` 列出所有配置的发现方法（不仅失败项），废弃旧的 `discoveryErrors` 与 `discoveryMethods` 语义。

---

*缓存日期：2026-12-01 | 对应官方文档版本随引擎锁定版本更新*
