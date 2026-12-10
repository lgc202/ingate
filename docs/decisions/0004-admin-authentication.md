# 0004：Admin API 的首版认证边界

- 状态：已接受（实现细节仍需逐项评审）
- 日期：2026-09-25

## 背景

Admin API 使用自身的 API Server 凭据创建 Gateway。引入本方案前，`CreateGateway` 没有调用方认证，因此启动配置只接受本机回环地址。回环监听限制了网络暴露范围，但不能证明本机调用者的身份，也不能作为正式部署的认证方案。

GoCanon 的 User Account 示例已经实现注册、登录和 Redis Session；Ingate 是网关管理产品，首个管理员的创建流程不能直接照搬公开注册接口。

## 已确认的产品边界

- 首版使用内建管理员账户，不要求部署外部 OIDC 服务。
- 首版先服务 CLI 和 API 客户端，通过 `Authorization: Bearer <session_token>` 传递登录态。
- HTTP 和 gRPC 都是公开 Admin API；gRPC 不因传输协议不同而绕过认证。
- 组件继续命名为 `ingate-admin-api`，HTTP 路径统一使用 `/api/admin/v1` 前缀；`/v1/gateways` 等旧路径不保留。gRPC 方法名仍由 `admin.v1` 协议包确定。
- 首次启动时创建 `admin` 管理员。可通过 `INGATE_INITIAL_ADMIN_PASSWORD` 指定初始密码，未设置时使用开发默认值 `admin`。已有账户的密码保持不变。

## 本决策建议的第一条实现链路

数据库迁移由 `ingate-admin-api migrate` 显式执行。服务正常启动时，如果数据库尚无初始管理员，则创建 ID 为 1 的 `admin` 账户，将初始密码的 bcrypt 哈希写入 MySQL；公开 API 不提供匿名 `Register`。已有账户不覆盖；并发启动由数据库唯一约束保证只有一个实例创建成功。

管理员账户及密码哈希保存在 MySQL。密码哈希由成熟密码库生成和校验，不自定义摘要算法。Redis 保存多实例 Admin API 共享的不透明 Session：登录成功后生成随机 Token，只向调用方返回一次；Redis 使用 Token 摘要定位 Session，并设置固定的绝对有效期。原始密码、哈希和 Token 不进入日志、Trace 或指标。

首个公开协议包括 `Login`、`Logout`、`GetCurrentAccount` 和 `ChangePassword`。只有 `Login` 被显式列为匿名操作。`CreateGateway` 等现有及后续管理操作默认要求有效 Session。修改密码需要当前 Session 和当前密码；密码哈希与 `session_version` 在同一条 MySQL 更新语句中修改。认证从 Redis 读取账户版本，缓存缺失时在 MySQL 账户行锁内回填，缓存有效期是一分钟。改密在持有同一个行锁时先删除缓存再提交 MySQL 更新，Redis 删除失败则回滚改密。改密成功后旧 Session 无法通过认证。认证中间件区分「Session 不存在或过期」与「认证依赖无法裁决」，后者不得伪装成未登录。`Logout` 删除当前 Session；已通过认证并进入 Handler 的并发请求不因此回滚。

公开协议位于 `api/admin/v1/account.proto`：`AccountService` 不提供匿名注册或管理员创建方法。账户、Session、Handler 与认证中间件已接入 HTTP 和 gRPC。

部署时应由受控配置向 Admin API 进程注入初始密码。开发默认口令只用于本机；服务仍提供主动修改密码接口。

第一版只有自动创建的管理员，不提供公开的新增账户、角色或授权管理接口。因此认证通过即可执行当前管理操作；增加第二类用户之前，必须先定义授权规则。会话认证与业务 Handler 分离，Handler 接收已认证的账户身份，Service 不从 Context Value 隐式读取身份。

## 部署与客户端约束

包含密码或 Bearer Token 的请求必须通过 TLS 保护。接入 TLS 和登录限流之前，保留现有的回环监听限制；不能只因有了 `Login` 就允许监听所有网卡。登录响应设置 `Cache-Control: no-store`。

首版 Bearer Session 面向 CLI/API 客户端，不要求浏览器 JavaScript 保存 Token。浏览器控制台接入时，应另行确定 BFF，或使用 `HttpOnly`、`Secure`、`SameSite` Cookie 并处理 CSRF；不得把 Session Token 放入 `localStorage` 或 `sessionStorage`。外部自动化客户端需要 PAT 或委托凭据时，再定义签发、权限范围、到期和撤销；不把人工 Session 当作长期机器凭据。内部服务则使用独立的工作负载身份，不走公开 Session 白名单。这些后续凭据不在首版实现范围内。

## 尚待评审的实现细节

账户表、迁移入口、初始管理员、登录态及密码修改已开始实现；以下仍需逐项评审并落地：

1. 新密码策略、登录失败限流及固定默认口令的部署安全边界。
2. Redis 故障转移下的 Session 撤销语义。
3. TLS 在进程内还是可信入口终止，以及 Admin API 如何识别直接调用方地址。

2026-10-29 接通浏览器直接访问 Admin API：HTTP 请求以 `X-Ingate-Browser: 1` 选择 Cookie
传输，复用原有 Redis Session；登录响应隐藏 Token，Cookie 固定 HttpOnly、Secure、
SameSite=Strict，无 Domain，Path 为 `/api/admin/v1`。登出及改密成功删除 Cookie。
无该头的 CLI 与 gRPC 保留原 Bearer 行为；Cookie 与 Bearer 同时出现会被拒绝。

HTTP Filter 在正文解码前检查 Cookie 请求的重复凭据，并复用 Go 标准库
`http.CrossOriginProtection` 检查 Fetch Metadata；写操作必须同时
具备自定义头和同源 Origin；不开放 CORS。校验不信任 X-Forwarded-*，代理必须保留公开
Host。HTTP Origin 仅允许 loopback 开发地址，外部部署必须 HTTPS；不关闭 Secure。
依据 OWASP 的自定义头与 Origin 防护方式，不另造 CSRF Token 协议。

本地 MySQL/Redis 联合启动、浏览器登录/刷新/退出与跨源拒绝已验证；不等于完整安全验收。
登录限流、外部 TLS 终止和生产工作负载权限仍未完成，回环监听不能视为生产就绪。

## 依据

- GoCanon `0031-user-account-authentication.md` 提供技术参考，但其匿名注册用例不适用于 Ingate。
- [OWASP Session Management Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)说明随机 Session ID、Cookie 属性与浏览器存储风险。
- [OWASP REST Security Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/REST_Security_Cheat_Sheet.html)说明 API 凭据的传输保护。
- [MITRE CWE-1392](https://cwe.mitre.org/data/definitions/1392.html)说明固定默认凭据的固有风险；取消强制改密会让这个风险持续存在，直到管理员主动修改密码。
