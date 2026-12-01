# Config Endpoints

来源：https://docs.syncthing.net/rest/config.html

（Added in version 1.12.0）

这些端点用于细粒度访问和修改配置。提交的配置格式必须与 GET 返回的格式一致。修改成功后立即生效（需要重启的除外）。

可通过 `GET /rest/config/restart-required` 检查是否需要重启。

支持 `PATCH` 的端点会将提供的 JSON 对象覆盖到现有配置上（子对象为替换而非合并）。

## 主要端点

### /rest/config
- `GET`：返回完整配置
- `PUT`：替换完整配置

### /rest/config/restart-required
- `GET`：返回当前配置是否需要重启才能生效

### /rest/config/folders 与 /rest/config/devices
- `GET`：返回所有文件夹/设备数组
- `PUT`：接收数组（已存在则替换，不存在则新增）
- `POST`：接收单个对象（同上）

### /rest/config/folders/*id* 与 /rest/config/devices/*id*
- `GET`：返回指定 ID 的配置
- `PUT`：替换整个对象
- `PATCH`：部分替换
- `DELETE`：删除

### /rest/config/defaults/folder 与 /rest/config/defaults/device
- `GET`：返回默认模板（只需填充唯一 ID）
- `PUT` / `PATCH`：修改默认值

### /rest/config/options、/rest/config/gui 等
- `GET` / `PUT` / `PATCH`：操作对应对象

**注意**：`gui.password` 支持直接传入 bcrypt 哈希或明文（明文会自动哈希）。

---

*缓存日期：2026-12-01 | 对应官方文档版本随引擎锁定版本更新*
