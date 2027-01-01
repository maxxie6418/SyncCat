# Cloudflare 授权配置

本机管理员在「设备管理 → 本机 → Cloudflare Tunnel」中保存设置。Client ID 和可选的授权域名写入节点自己的状态目录，只有通过管理员验证的管理页面才显示设置。切换为服务节点后无需先创建空间。将域名清空并保存即可恢复直连。

## 选择回调方式

| 环境 | 在 Cloudflare OAuth 客户端登记的回调 URL |
| --- | --- |
| Windows | `http://127.0.0.1:53684/api/sharing/cloudflare/callback` |
| 本机 Docker | `http://127.0.0.1:17680/api/sharing/cloudflare/callback`，端口随实际入口调整 |
| 远程 Docker 直连 | 管理页 HTTPS 源加 `/api/sharing/cloudflare/callback` |
| 远程 Docker 统一授权 | 授权站 HTTPS 源加 `/cloudflare/callback` |

1. 在 Cloudflare 账户的「OAuth 客户端」新建或编辑应用。使用 Code、Authorization Code、None (PKCE)，只选择 `zone.read`、`dns.read`、`dns.write`、`argotunnel.read` 和 `argotunnel.write`。私有应用只允许所属账户成员授权。
2. 填写应用的 Client ID。使用直连时授权域名留空。使用统一授权时填写部署好的独立授权站域名，如 `auth.example.org`，不要填写节点管理地址、空间域名、端口或路径。保存后核对页面显示的回调地址并在应用中登记。同一应用可以保留多个精确回调地址。
3. 点击「登录 Cloudflare」，允许弹窗，在原浏览器中完成授权。登录后再选择账户、确认创建节点隧道。各空间在共享设置中分配主机名。登录本身不会添加 DNS 记录。

## 部署统一授权站

仅远程 HTTPS 管理页使用此站。授权站会处理短期授权码，请只使用自己控制的站点。

1. 在 Cloudflare Workers 新建独立的模块 Worker，使用 [worker.mjs](worker.mjs) 原文件作为入口，不要压缩或转译内嵌浏览器函数。绑定独立自定义域名并确认 HTTPS 证书有效。关闭请求日志、跟踪分析和缓存，不记录回调查询参数。
2. 在 Worker 的设置中配置以下变量并部署。不要把实际值提交到 Git。

| 变量 | 填写内容 |
| --- | --- |
| `BRIDGE_ORIGIN` | 授权站的 HTTPS 源，如 `https://auth.example.org`，无末尾斜杠 |
| `CLIENT_ID` | 与各节点页面填写的一致。不要填 Client Secret 或 API Token |
| `TRUSTED_ORIGINS` | 以英文逗号分隔的管理源，如 `https://nas.example.org,https://home.example.org:8443`，空值拒绝所有来源 |

3. 节点的私有部署环境中，将 `SYNCCAT_WEB_ORIGIN` 设为浏览器实际使用的 HTTPS 管理源。反向代理应保留 Host，传递 HTTPS 协议，不记录授权参数、Cookie 或请求体。无需对公网开放 NAS 管理端口。
4. 首选精确管理源。只有完全受控的节点专属子域可用 `https://*.nodes.example.org`，仅匹配一层子域，非默认端口须写明。不要允许用户生成内容、外部分享站点或可由他人接管的子域。新增匹配节点无需修改 OAuth 回调列表。
5. 授权站和节点校验来源、弹窗、会话、一次性状态与时限。PKCE 验证器留在节点，节点自行交换令牌。若提示拒绝，请核对两个 Client ID、实际管理源、可信来源以及代理响应头是否允许授权弹窗与发起页面通信。直接访问回调页没有对应的授权会话，不能用于验证登录。

[Cloudflare 应用登记说明](https://developers.cloudflare.com/fundamentals/oauth/create-an-oauth-client/)
