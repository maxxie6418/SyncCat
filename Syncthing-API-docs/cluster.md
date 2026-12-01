# Cluster Endpoints

来源：官方 REST 文档

涉及网状网络结构中的待处理设备与文件夹。

## Pending Devices

### GET /rest/cluster/pending/devices
返回尝试连接但尚未被添加的远程设备列表。

### DELETE /rest/cluster/pending/devices
删除指定待处理设备记录。

参数：`device`（设备 ID）。

## Pending Folders

### GET /rest/cluster/pending/folders
返回待确认的文件夹共享请求。

### DELETE /rest/cluster/pending/folders
删除指定待处理文件夹记录。

参数：`device` 与 `folder`。

---

*缓存日期：2026-12-01 | 对应官方文档版本随引擎锁定版本更新*
