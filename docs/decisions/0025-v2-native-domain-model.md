# 0025 V2 原生领域模型与全栈契约收敛

## 状态

已接受（2026-12-19）

## 背景

在 [0024](0024-product-architecture-v2.md) 确立两个对称 Go 二进制（`ingate-control-plane`、`ingate-dataplane`）与 PostgreSQL 唯一配置真源后，仓库内仍残留一批沿袭自 Kubernetes Gateway API 与 V1 原型的结构性包袱及线上缺陷：

1. **配置与资源模型遗留**：资源元数据混用字符串 `resourceVersion`、嵌套 `k8s` 风格的 `ParentRef`/`BackendRef`/`BackendSecurityPolicy` 三步编排，且配置文件使用 Protobuf/protojson 解析而非纯 Go 结构体严格 YAML 校验。
2. **REST 契约不统一**：单对象响应包一层资源壳（如 `{ gateway: ... }`）、列表返回字段各异（`gateways`/`consumers`/`accessLogs`）、`pageToken` 与 `page/pageSize` 混用、枚举大小写不统一（`HTTP`/`OpenAI`/`FailOpen`/`PathPrefix`）、否定布尔值 `disabled` 与 `consumerName`/`backendRefs` 等命名割裂。
3. **11 项运行期与安全缺陷**：
   - `HTTPRoute` 配置的 `rateLimit` 未进入 `EdgeSnapshot` 与 `ext_proc` 执行链；
   - `ext_proc` 读取客户端可伪造的 HTTP 头 `x-ingate-namespace` 判定命名空间；
   - 账号封禁塞在 `AccountRule.BlockedPrincipals` 数组中，导致规则膨胀且无自动过期机制；
   - `xds` 快照发布未按 `instance_group` 分区缓存，无法按数据面分组独立灰度；
   - `AIResourceType`（含上游明文 API Key）默认允许非 mTLS 订阅；
   - `ModelPricing` 缺少 Prompt Caching 的 `cachedInputPerMillionMicros` 定价字段，计费链路未传递 `CachedInputTokens`；
   - Gateway 监听器通配主机名提示、上游自定义 CA / `insecureSkipVerify`、Anthropic `/v1/messages` Vite 开发代理、前端无意义投影轮询及新建后端三步编排等体验与契约问题。

由于 Ingate V2 定位为全新绿地产品，不背负任何 V1 历史兼容包袱，直接在 `/api/admin/v1` 上完成原生领域模型与全栈契约的一次性彻底收敛。

## 决策

### 1. 纯 Go 严格 YAML 配置与扁平原生资源模型

- 统一使用 `internal/pkg/conf.LoadYAMLFile`（`sigs.k8s.io/yaml` 转 JSON + `encoding/json` `DisallowUnknownFields`）解析控制面、数据面与 DB-less YAML，彻底移除面向配置的 Protobuf 序列化；Protobuf 仅保留在 `internal/pkg/rpc/proto` 供内部 gRPC / Delta ADS 线协议使用。
- 声明式资源模型收归控制面 `internal/controlplane/resource`（受 `depguard` 保护禁止数据面导入），控制面按共享持久化（`store/{configstore,opsstore,obsstore}`）与三个互斥角色域（`admin/{api,service,server/{middleware,handler}}`、`xds/{compiler,reconciler,server}`、`analyzer`）清晰隔离，跨平面极薄约定收口于 `internal/pkg/gateway`：
  - 扁平 `ResourceMeta`：`Cluster`、`Namespace`、`Name`、`DisplayName`、`Version`（单调递增 `int64` 乐观锁）、`CreatedAt`、`UpdatedAt`。
  - 统一 `Credential`（`type: api_key | tls | ca_bundle`），在 `configstore` 内以多版本 KEK 执行 AES-256-GCM 加密存储，列表与详情永不回传明文。
  - 自包含 `Backend`、`AIBackend` 与 `MCPBackend`：内联 `UpstreamTLS{sni, caCredential, insecureSkipVerify}` 与 `UpstreamAuth`（`AIBackend` 支持 `provider: openai | anthropic` 与 `basePath`，新建时支持 `inlineApiKey` 事务内自动创建关联凭据），彻底废弃独立 `BackendSecurityPolicy` 与前端三步编排。
  - 全链路统一枚举与命名：小写蛇形枚举（`http|https`、`openai|anthropic`、`prefix|exact`、`none|required`、`fail_open|fail_closed`、`requests|tokens`、`second|minute|day`）、正向布尔 `enabled`、`gatewayRefs`、`targets`、`models`、`consumer`。

### 2. 统一 Admin REST 契约（`/api/admin/v1`）

- 单对象读写直接返回扁平 JSON 对象；`DELETE` 与无载荷动作统一返回 `204 No Content`。
- 配置与运维列表统一使用页码分页信封 `{ items, total, page, pageSize }` 与查询参数 `page`、`pageSize`、`q`、`gateway`、`backend`、`consumer`、`type`。
- 高基数请求日志 `/access-logs` 保持游标分页 `{ items, nextCursor }` 与参数 `cursor`；统计、耗时与 Token 计数直接返回 JSON 数值。
- 资源路径规范化：模型定价使用复数 `/model-pricings`，修改密码使用 `/accounts/me/password`，账号封禁拆为独立 `BlockedAccount` 资源与 `/account-profiles/:principal/{block,unblock}`。

### 3. 数据面执行闭环与安全加固

- **HTTPRoute 限流闭环**：xDS 编译器将带 `rateLimit` 的 `HTTPRoute` 编译为 `EdgeSnapshot.HTTPRoutePolicies` 并在路由级挂接 `ext_proc`，由 `ext_proc` 调用策略引擎以 `LIMIT_SCOPE_HTTP_ROUTE` 执行并返回 `429`。
- **可信路由元数据注入**：Envoy 按路由向 `ext_proc` 的 gRPC `initial_metadata` 注入不可被客户端 HTTP 头伪造的 `x-ingate-internal-namespace` 与 `x-ingate-internal-route`，`ext_proc` 严格只读取 gRPC incoming metadata。
- **独立封禁表与自动过期**：新增 `blocked_accounts` 表与 `EdgeSnapshot.BlockedAccounts`，`ext_proc` 在入口校验 `IsAccountBlocked`（自动忽略已过期条目）并拒绝 `403`。
- **`instance_group` 分区 xDS 缓存**：xDS `Publisher` 按 `instance_group` 维护独立快照视图，数据面 `snapshot.Dial` 将 `InstanceGroup` 写入 Envoy `Node.Metadata["instance_group"]`。
- **`AIResourceType` 默认强制 mTLS**：控制面 xDS 服务对 `AIResourceType` 订阅默认校验客户端 mTLS 证书身份，仅当显式配置 `xds.allowInsecureAI: true`（如本地单机开发）时才放行明文订阅。
- **Prompt Caching 计费闭环**：`ModelPricing` 增加 `cachedInputPerMillionMicros`，`ai` 推理代理提取缓存命中输入 Token 并沿 `PolicyBridge` 传至 `edge` `BudgetTracker` 参与微美元扣费与预算告警。

### 4. Web Console 契约对齐

- 移除 V1 投影同步轮询（`useProjectionSync`）、后端三步保存 Saga（`useSaveUpstreamService`）与前端客户端全量引用扫描（`useCredentialServiceRefs`）。
- Vite 开发代理补充 Anthropic `/v1/messages` 转发路径，所有列表、表单、详情、安全治理、FinOps 与可观测页面及 98 项 Vitest 单元测试全面切换至 V2 契约。

## 替代与演进的既有决策

本决策正式替代以下 V1 历史 ADR（保留文档作为演进脉络参考，不再作为当前实现契约）：

- [0001](0001-gateway-first-slice.md)、[0002](0002-shared-data-plane-controller.md)、[0003](0003-generated-clients.md)、[0005](0005-admin-resource-management.md)
- [0011](0011-http-resource-contract.md)、[0012](0012-resource-names-and-query-schema.md)、[0013](0013-namespaced-resources.md)、[0014](0014-upstream-core-resources.md)
- [0015](0015-ai-proxy-package-layout.md)、[0018](0018-upstream-api-key.md)、[0021](0021-dataplane-policy-and-rate-limiting.md)

## 后果

- 控制面、数据面、数据库 Schema、xDS 协议与 Web Console 之间不再存在 V1/V2 适配胶水，单机与集群共享同一套原生模型。
- 所有 `deploy/standalone/*.yaml` 与集成测试必须遵循严格 YAML 字段校验；本地非 mTLS 开发环境须在 `control-plane.yaml` 显式开启 `xds.allowInsecureAI: true`。
