# Folder 相关端点

来源：官方 REST 文档中 Folder Endpoints 部分

Folder 端点用于查询和操作单个共享文件夹的运行时状态。

## 主要端点

### GET /rest/folder/errors
返回指定文件夹的扫描或拉取错误列表。

参数：
- `folder`（必填）：文件夹 ID

支持分页（`page` / `perpage`）。

### GET /rest/folder/versions
返回文件夹中可恢复的历史版本列表。

参数：
- `folder`（必填）

### POST /rest/folder/versions
恢复指定文件的历史版本。

参数：
- `folder`（必填）

请求体示例：
```json
{
  "path/to/file": "2022-02-06T20:44:12+01:00",
  "another/file": "2022-02-06T20:44:20+01:00"
}
```

### 其他相关（Database 端点中常用）

- `GET /rest/db/status?folder=...`：文件夹同步状态
- `GET /rest/db/completion?folder=...&device=...`：完成度
- `POST /rest/db/scan?folder=...`：触发扫描
- `POST /rest/db/override?folder=...`：Send Only 模式下强制覆盖
- `POST /rest/db/revert?folder=...`：Receive Only 模式下撤销本地改动

---

*缓存日期：2026-12-01 | 对应官方文档版本随引擎锁定版本更新*
