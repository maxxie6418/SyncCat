# REST API

来源：https://docs.syncthing.net/dev/rest.html

Syncthing 在 GUI 端口上暴露 REST 接口。该接口被 GUI 自身使用，也可以被其他进程用来控制 Syncthing。输入输出多数为 JSON 格式。**接口可能发生变化**。

## API Key

使用 REST API 必须设置并使用 API Key。API Key 可在 GUI 中生成，或在配置文件的 `configuration/gui/apikey` 元素中设置。

请求头中设置：
- `X-API-Key: <key>`
- 或 `Authorization: Bearer <key>`

示例：
```bash
curl -X POST -H "X-API-Key: abc123" http://localhost:8384/rest/...
curl -X POST -H "Authorization: Bearer abc123" http://localhost:8384/rest/...
```

使用 HTTPS（自签名证书）时需加 `-k`。

**例外**：`/rest/noauth` 端点无需 API Key。

## Result Pagination

部分 GET 端点支持可选参数 `page` 和 `perpage`。
- 默认 `perpage` 为 65536
- 响应中会返回实际使用的分页参数

## 端点分类

### System Endpoints
- GET /rest/system/browse
- GET /rest/system/connections
- GET /rest/system/discovery
- GET /rest/system/error
- GET /rest/system/log
- GET /rest/system/paths
- GET /rest/system/ping
- GET /rest/system/status
- GET /rest/system/version
- POST /rest/system/pause
- POST /rest/system/restart
- POST /rest/system/resume
- POST /rest/system/shutdown
- ...（详见官方文档）

### Config Endpoints
- /rest/config/...

### Cluster Endpoints
- GET/DELETE /rest/cluster/pending/devices
- GET/DELETE /rest/cluster/pending/folders

### Folder Endpoints
- GET /rest/folder/errors
- GET /rest/folder/versions
- POST /rest/folder/versions

### Database Endpoints
- GET /rest/db/browse
- GET /rest/db/completion
- GET /rest/db/file
- GET /rest/db/status
- POST /rest/db/scan
- ...

### Event Endpoints
（见 events.md）

### Noauth Endpoints
- GET /rest/noauth/health

---

*缓存日期：2026-12-01 | 对应官方文档版本随引擎锁定版本更新*
