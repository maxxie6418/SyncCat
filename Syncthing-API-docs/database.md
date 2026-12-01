# Database Endpoints

来源：https://docs.syncthing.net/dev/rest.html 及各具体端点页面

Database 端点用于查询文件状态、触发扫描、查看需要同步的内容等，属于高频使用的基础接口。

## 主要端点

### GET /rest/db/status
返回指定文件夹的当前状态。

参数：`folder`（必填，文件夹 ID）

主要字段：
- `global*`：集群最新版本数据
- `inSync*`：本地与集群最新版本一致的数据
- `local*`：本地存在的数据（不论是否最新）
- `need*`：需要同步才能追平的数据
- `receiveOnlyChanged*`：Receive Only 模式下本地改动但未上传的数据
- `state`：当前状态（如 idle、scanning、syncing 等）
- `sequence`：文件夹序列号
- `pullErrors`：上次同步失败的文件数

**注意**：此调用较重，会增加 CPU 与内存占用，请节制使用。

### GET /rest/db/completion
返回完成度信息。

参数：`folder`（必填），可选 `device`。

### GET /rest/db/file
返回单个文件的详细信息（包含版本与可用性）。

参数：`folder`、`file`（相对路径，需 URL 编码）。

### GET /rest/db/browse
返回全局模型的目录树。

参数：`folder`（必填），可选 `levels`、`prefix`。

**注意**：较重调用，请节制使用。

### GET /rest/db/need 与 GET /rest/db/remoteneed
返回本地或远程需要同步的文件列表。

参数：`folder`，可选分页参数。

### POST /rest/db/scan
立即触发扫描。

参数（均可选）：
- `folder`：指定文件夹（空则扫描全部）
- `sub`：仅扫描指定子路径
- `next`：延迟下次自动扫描的秒数

### POST /rest/db/override
Send Only 模式下强制用本地状态覆盖集群。

参数：`folder`。

### POST /rest/db/revert
Receive Only 模式下撤销本地改动。

参数：`folder`。

### GET /rest/db/ignores 与 POST /rest/db/ignores
读取或设置文件夹的忽略规则。

参数：`folder`。

POST 请求体为包含 `ignore` 数组的对象（每行一条规则）。

### 其他
- `GET /rest/db/localchanged`：本地最近改动
- `POST /rest/db/prio`：调整优先级

---

*缓存日期：2026-12-01 | 对应官方文档版本随引擎锁定版本更新*
