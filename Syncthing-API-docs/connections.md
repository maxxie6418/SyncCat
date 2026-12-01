# GET /rest/system/connections

来源：https://docs.syncthing.net/rest/system-connections-get.html

**注意**：返回格式在以下版本中有变化：0.13.0、0.14.14、1.2.0、1.19.0、1.23.0、1.25.0。

返回已配置设备列表及其元数据。

## 连接类型

- `tcp-client` / `tcp-server`
- `relay-client` / `relay-server`
- `quic-client` / `quic-server`

## 示例响应

```json
{
  "connections": {
    "DEVICE-ID-1": {
      "address": "",
      "at": "0001-01-01T00:00:00Z",
      "clientVersion": "",
      "connected": false,
      "inBytesTotal": 0,
      "isLocal": false,
      "outBytesTotal": 0,
      "paused": false,
      "startedAt": "0001-01-01T00:00:00Z",
      "type": ""
    },
    "DEVICE-ID-2": {
      "address": "127.0.0.1:22002",
      "at": "2015-11-07T17:29:47.691548971+01:00",
      "clientVersion": "v0.12.1",
      "connected": true,
      "inBytesTotal": 556,
      "isLocal": true,
      "outBytesTotal": 550,
      "paused": false,
      "startedAt": "2015-11-07T00:09:47Z",
      "type": "tcp-client"
    }
  },
  "total": {
    "at": "2015-11-07T17:29:47.691637262+01:00",
    "inBytesTotal": 1479,
    "outBytesTotal": 1318
  }
}
```

---

*缓存日期：2026-12-01 | 对应官方文档版本随引擎锁定版本更新*
