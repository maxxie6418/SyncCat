# Event API

来源：https://docs.syncthing.net/dev/events.html

Syncthing 提供长轮询接口，用于向 GUI 或外部进程暴露核心事件。

接收事件：`GET /rest/events`

## Event Structure

```json
{
    "id": 2,
    "globalID": 3,
    "type": "DeviceConnected",
    "time": "2014-07-13T21:04:33.687836696+02:00",
    "data": {
        "addr": "172.16.32.25:22000",
        "id": "NFGKEKE-7Z6RTH7-I3PRZXS-DEJF3UJ-FRWJBFO-VBBTDND-4SGNGVZ-QUQHJAG"
    }
}
```

### 字段说明
- **id**：本地事件唯一 ID，从 1 开始递增。
- **globalID**：全局 ID（可能跨多个来源）。
- **time**：事件生成时间。
- **type**：事件类型。
- **data**：事件附加数据（可为 null）。

## 常见 Event Types

- DeviceConnected / DeviceDisconnected
- DeviceDiscovered
- DevicePaused / DeviceResumed
- FolderCompletion
- FolderErrors
- FolderSummary
- ItemFinished / ItemStarted
- LocalChangeDetected / RemoteChangeDetected
- StateChanged
- Starting / StartupComplete
- ConfigSaved
- PendingDevicesChanged / PendingFoldersChanged
- DownloadProgress
- Failure

（完整列表见官方文档）

---

*缓存日期：2026-12-01 | 对应官方文档版本随引擎锁定版本更新*
