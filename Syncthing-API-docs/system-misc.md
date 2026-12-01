# 其他常用 System 端点

来源：官方 REST 文档

## GET /rest/system/version
返回当前 Syncthing 版本信息。

```json
{
  "arch": "amd64",
  "longVersion": "syncthing v2.x.x ...",
  "os": "windows",
  "version": "v2.x.x"
}
```

## GET /rest/system/paths
返回内部使用的路径（配置、数据库、证书等）。

（Added in 1.21.0）

主要字段：`baseDir-config`、`baseDir-data`、`config`、`database`、`certFile`、`keyFile` 等。

## GET /rest/system/browse
返回匹配路径的目录列表（用于选择本地目录）。

参数：可选 `current`（路径，支持通配符）。

## POST /rest/system/pause 与 POST /rest/system/resume
暂停或恢复设备。

参数：可选 `device`（设备 ID，省略则操作全部）。

## POST /rest/system/restart
重启 Syncthing。

## POST /rest/system/shutdown
关闭 Syncthing（不自动重启）。

## GET /rest/system/ping
简单心跳检测。

---

*缓存日期：2026-12-01 | 对应官方文档版本随引擎锁定版本更新*
