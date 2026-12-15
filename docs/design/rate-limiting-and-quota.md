# 全链路分布式限流与 Token 配额设计

> 关联决策：[ADR 0021：数据面策略边车 `ingate-policy-server` 与全链路限流配额](../decisions/0021-dataplane-policy-and-rate-limiting.md)

> 状态：第一期（HTTP RPS/RPM）、第二期（ModelRoute / MCPRoute / Consumer RPS/RPM）与第三期（Model / Consumer Token TPM/TPD 软限额与日配额）均已完成代码与单元测试落地；管理查询存储已统一为 PostgreSQL。

## 〇、Ingate 网关策略全景、生效范围与插件边界

为避免后续引入更多治理能力（限流、配额、鉴权、CORS、IP 黑白名单、超时重试等）时出现概念混淆，先统一全仓策略模型：

### 1. 请求执行顺序与 5 类内置策略

| 顺序 | 策略分类 | 典型能力 | 执行组件 |
| --- | --- | --- | --- |
| **1** | 入口安全与传输 | HTTPS/TLS、Origin 校验、XFF 信任链、未来 IP 黑白名单 / CORS | Envoy（公网入口） |
| **2** | 认证与授权（AuthN / AuthZ） | `ConsumerKey` 鉴权、模型名授权、MCP 工具授权 | AI/MCP 在 `ingate-ai-proxy`（纯内存）；未来 HTTP `ext_authz` 在 `ingate-policy-server` |
| **3** | 流量治理与配额 | RPS/RPM 限流、模型 TPM/TPD 配额 | **`ingate-policy-server` + Redis**（全数据面唯一 Redis 入口） |
| **4** | 路由与协议治理 | 路径/模型匹配、MCP 前缀与工具白名单、模型名覆盖、未来权重/重试/超时 | Envoy（HTTP） / `ingate-ai-proxy`（Model & MCP） |
| **5** | 上游出站安全 | 上游 TLS/SNI、上游认证注入（`UpstreamSecurityPolicy`） | Envoy 出口 + `ingate-ai-proxy` |

### 2. 四层生效范围与多层叠加语义

| 生效范围 | 资源对象 | 职责 | 多层同时命中时的语义 |
| --- | --- | --- | --- |
| **入口级** | `Gateway` / `Listener` | 整台网关或端口的全局基线（TLS、XFF 信任跳数等） | 全局基线 |
| **路由级** | `HTTPRoute` / `ModelRoute` / `MCPRoute` | 单条业务路由的流量保护、鉴权开关与暴露契约（三类路由对称挂在 `spec`） | 限流：**叠加（AND）**；超时/重试：**细粒度覆盖** |
| **调用方级** | `Consumer` | 调用方跨所有路由的个人总盘子（总 RPM / TPM / TPD、密钥管理） | 与路由限流 **叠加（AND，均须满足）** |
| **上游服务级** | `Backend` / `AIBackend` / `MCPBackend` | 单个上游连接契约（上游 TLS、上游认证） | 单点归属 |

### 3. 挂载位置 vs 计数分桶维度（正交解耦）

- **挂载在 `HTTPRoute` / `ModelRoute` / `MCPRoute`**：保护该路由入口；计数维度默认为 `Route`（整条路由总量），后续按需扩展 `ClientIP`（依赖入口可信跳数）和 `Consumer`（单路由按调用方分桶）。
- **挂载在 `Consumer`**：计数主体固定为该 `Consumer UID`，跨所有已鉴权路由共享总额度，轮换 `ConsumerKey` 自动延续同一额度。

### 4. 内置强类型策略 vs 外部插件

- **官方标准治理能力（限流、配额、鉴权、CORS、超时重试、上游认证）**：一律采用**强类型声明式字段/策略**，提供严格校验与专属控制台 UI，不引入松散 JSON 插件黑盒（延续 [ADR 0015](../decisions/0015-ai-proxy-package-layout.md)）。
- **用户自定义私有逻辑（私有验签、自定义内容风控等）**：未来按需通过标准 Envoy 原生扩展机制（Proxy-Wasm 或 `ext_proc` Webhook）接入，本阶段不预建空插件框架。

---

## 一、总体架构与组件职责

### 1. 数据面拓扑（同 Pod 边车 + 私有 UDS）

```text
HTTP 请求:   Client ─▶ Envoy (public) ──(UDS: policy.sock, 标准 RLS gRPC)──▶ ingate-policy-server ─▶ Redis
                           │
                           └─▶ HTTP Backend

Model/MCP:   Client ─▶ Envoy (public) ─(UDS: ingress.sock)─▶ ingate-ai-proxy ─(UDS: egress.sock)─▶ Envoy ─▶ 上游
                                                                  │
                                                                  └──(UDS: policy.sock, 内部 Policy gRPC)──▶ ingate-policy-server ─▶ Redis
```

- **`ingate-policy-server`**（`cmd/ingate-policy-server`，复用 `deploy/dev/dataplane.Dockerfile` 镜像）：
  - 全数据面**唯一持有 Redis 连接**的进程，在单一 UDS（`/run/ingate/policy.sock`）上同时注册标准 Envoy RLS gRPC 与内部 `policy.v1.RateLimitService` gRPC，内部通过各自独立的非阻塞并发预算隔离链路。
  - 不订阅 Controller ADS，作为无状态策略执行器运行，降低控制面耦合与双端配置漂移。
  - UDS 监听复用 [unixsocket.Listen](../../internal/pkg/unixsocket/listener.go)（内含进程独占锁），保证容器强杀重启后自动恢复残留 socket。
- **`ingate-ai-proxy`**：
  - 保持零 Redis 依赖与现有协议代理职责；继续在本地内存执行 `ConsumerKey` 鉴权、模型授权和 MCP 工具授权/白名单。
- **停机排空顺序**：
  - 摘除公网入站流量（Envoy 停收新连接，但保留 `egress.sock`） → 等待在途 AI/MCP 流完成并以独立短超时上下文提交末尾 `RecordTokens` → 停止 `ingate-ai-proxy` → 最后停止 `ingate-policy-server`（关闭 UDS 与 Redis）及 Envoy。

---

## 二、统一限流资源模型（内联契约）

延续内联原则，不新增独立 Policy CRD。各资源复用统一的 `RateLimitConfig` / `RateLimitRule` 结构（放在 `pkg/apis/gateway/ratelimit.go` 与 `pkg/apis/gateway/v1alpha1/ratelimit.go`）。

### 1. 共享 Go 类型

```go
// RateLimitFailureMode 定义限流服务或 Redis 故障时的降级策略。
type RateLimitFailureMode string

const (
	// RateLimitFailureModeFailOpen 故障时放行请求并记录降级日志与指标（默认）。
	RateLimitFailureModeFailOpen RateLimitFailureMode = "FailOpen"
	// RateLimitFailureModeFailClosed 故障时拒绝请求并返回 503。
	RateLimitFailureModeFailClosed RateLimitFailureMode = "FailClosed"
)

// RateLimitMetric 表示限流计量维度。
type RateLimitMetric string

const (
	RateLimitMetricRequests RateLimitMetric = "Requests"
	RateLimitMetricTokens   RateLimitMetric = "Tokens"
)

// RateLimitWindow 表示限流或配额的计量周期。
type RateLimitWindow string

const (
	RateLimitWindowSecond RateLimitWindow = "Second"
	RateLimitWindowMinute RateLimitWindow = "Minute"
	RateLimitWindowDay    RateLimitWindow = "Day" // UTC 自然日
)

// RouteRateLimitConfig 定义单条路由的限流策略。
type RouteRateLimitConfig struct {
	// FailureMode 省略时默认 FailOpen。
	FailureMode RateLimitFailureMode `json:"failureMode,omitempty"`
	// Rules 按声明顺序保存路由级限流规则（1..8 条，name 不可重复）。
	// +listType=atomic
	Rules []RateLimitRule `json:"rules"`
}

// ConsumerRateLimitConfig 定义调用方跨路由共享的限流与配额策略（二/三期启用）。
type ConsumerRateLimitConfig struct {
	// FailureMode 省略时默认 FailOpen。
	FailureMode RateLimitFailureMode `json:"failureMode,omitempty"`
	// +listType=atomic
	Rules []RateLimitRule `json:"rules"`
}

// RateLimitRule 表示单条限流或配额规则。
type RateLimitRule struct {
	// Name 是同一对象内稳定的规则标识（1..32 字符，^[a-z0-9]([a-z0-9-]*[a-z0-9])?$），
	// 用于构造 Redis 桶键，调整 Limit 时沿用同一个 Redis 键。
	Name string `json:"name"`
	// Metric 为 Requests 或 Tokens。
	Metric RateLimitMetric `json:"metric"`
	// Window 为 Second、Minute 或 Day。
	Window RateLimitWindow `json:"window"`
	// Limit 是每个周期的额度（必须 >= 1）。
	Limit int64 `json:"limit"`
}
```

### 2. 各资源适用矩阵与校验约束

| 资源 | 字段 | 允许的 Metric + Window | 交付阶段 |
| --- | --- | --- | --- |
| `HTTPRoute` | `spec.rateLimit` | `Requests` + `Second` / `Minute`（路由总量；`ClientIP` 待入口可信跳数就绪后扩展） | **第一期** |
| `ModelRoute` | `spec.rateLimit` | `Requests` + `Second` / `Minute`（二期）；`Tokens` + `Minute` / `Day`（三期） | **二 / 三期** |
| `MCPRoute` | `spec.rateLimit` | `Requests` + `Second` / `Minute` | **第二期** |
| `Consumer` | `spec.rateLimit` | `Requests` + `Second` / `Minute`（二期）；`Tokens` + `Minute` / `Day`（三期） | **二 / 三期** |

- 同一资源的 `rules` 最多 `8` 条，`name` 必须满足 `^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`（1..32 字符）且不能重复。
- 同一资源的 `rules` 中 `(metric, window)` 组合不可重复（避免同类同窗双扣）。
- `limit` 范围：`1` 至 `1_000_000_000_000`（`1e12`）。
- 同一资源的请求必须通过每条规则。任一规则超限时返回 `429`。如果有正的重试等待时间，`Retry-After` 取各拒绝规则中的最长等待时间，向上取整到秒。
- 仅修改 `limit` 时，已有 Redis 键中的 GCRA 时间状态延续。下一次请求用新速率计算，剩余额度随当前时间和新速率变化。

---

## 三、Redis 共享限流与 Token 计数引擎（`internal/policyserver/ratelimit`）

### 1. GCRA 与 Redis Cluster 键

第一期通过 `github.com/go-redis/redis_rate/v10` 调用 Redis GCRA，直接传入项目的 `redis.UniversalClient`。每条规则的 `Rate` 和 `Burst` 均为配置的 `Limit`，`Period` 为一秒或一分钟。比如每秒 10 次的规则允许空闲后突发 10 次，之后大约每 100ms 可恢复一次额度。Redis 提供当前时间，库按 GCRA 状态设置键的过期时间。极高阈值受 Redis 时钟和 GCRA 浮点精度限制。

业务键采用 `ingate:rl:v1:{r:<namespace>:http_route:<routeName>}:<ruleName>`，库加上 `rate:` 前缀。同一路由的规则共用一个 hash tag。此前固定窗口键会按其 TTL 自然过期，新键按首次请求初始化。

### 2. 同一路由有多条规则时的扣减

引擎先校验整组输入，再按声明顺序调用 `AllowN`。每条规则分别读写自身的 Redis 键。若每秒规则拒绝、每分钟规则通过，每分钟规则仍计入这次请求。首条拒绝规则用于归因，客户端等待时间取所有拒绝规则的最大正值。

Redis 操作失败时停止后续判定，已完成的扣减会保留。写入后丢失响应时，Redis 客户端或 Cluster 的重试可能重复扣减，此流程没有请求级去重。

---

## 四、第一期详细契约：HTTP 分布式限流闭环

第一期目标：完整交付 **`HTTPRoute` 分布式 RPS/RPM 限流**（API → Controller/Envoy xDS → `ingate-policy` UDS RLS → Redis → ALS 429 归因 → MySQL/Admin API/Console → 全栈双副本 E2E）。

### 1. Envoy v1.39.1 编译契约（`internal/controllermanager/dataplane/envoy/`）

当 Controller 启用 `--policy-rls-socket`（例如 `/run/ingate/policy-rls.sock`）时：

1. **新增内部静态 UDS Cluster**：`internal/policy-rls`
   - 类型：`STATIC` + `pipe: { path: <policy-rls-socket> }`
   - 协议：HTTP/2（`TypedExtensionProtocolOptions` 启用 `ExplicitHttpConfig.Http2ProtocolOptions`），`connect_timeout: 1s`。
2. **在公网 HCM `HttpFilters` 中（`router` 之前）挂载两套标准 `envoy.filters.http.ratelimit` Filter**，利用 `stage` 天然隔离 `FailOpen` 与 `FailClosed`，确保每条路由最多触发 **1 次** RLS RPC：
   - Filter A：`name: "ingate.filters.http.ratelimit.fail_open"`
     - `domain: "ingate"`，`stage: 0`
     - `failure_mode_deny: false`
     - `timeout: 50ms`（低于用户体感、避免 Redis 故障拖慢 HTTP）
     - `rate_limit_service: { transport_api_version: V3, grpc_service: { envoy_grpc: { cluster_name: "internal/policy-rls" } } }`
   - Filter B：`name: "ingate.filters.http.ratelimit.fail_closed"`
     - `domain: "ingate"`，`stage: 1`
     - `failure_mode_deny: true`
     - `status_on_error: { code: ServiceUnavailable }`（严格返回 `503`，不沿用 Envoy 默认 `500`）
     - `timeout: 100ms`
     - 同上 `rate_limit_service`。
   - **未配置 `spec.rateLimit` 的 `HTTPRoute` 以及所有 `ModelRoute`/`MCPRoute` 入口路由**：不生成 `RouteAction.rate_limits`，两个 Filter 均跳过（零开销、零 RPC）。
   - **内部 AI 出口 Listener（`egress.sock`）**：不挂载任何限流 Filter。
3. **为启用 `spec.rateLimit` 的 `HTTPRoute` 生成 `RouteAction.rate_limits`**：
   - `stage`：`0`（`FailOpen`）或 `1`（`FailClosed`）。
   - 对每条 `rule`，添加一组固定的 `GenericKey` actions：
     - `v = "1"`
     - `scope = "http_route"`
     - `ns = <route.Namespace>`
     - `route = <route.Name>`
     - `rule = <rule.Name>`
     - `unit = "second" | "minute"`
     - `limit = "<rule.Limit>"`
   - Envoy 会自动把同 `stage` 下的全部 `RouteAction.rate_limits` 合并为 **1 次 `ShouldRateLimit` gRPC 调用**。
   - 从使用 `rev` 的旧版本升级时，先让 Envoy 接收新版 RDS，再升级 Policy。新版 Policy 要求恰好七个字段。

### 2. `ingate-policy` 服务契约（`cmd/ingate-policy` & `internal/policy/`）

- **启动配置（`internal/policy/conf/conf.proto`）**：
  - `server.rls_socket`（必填，绝对路径，使用 `unixsocket.Listen`）
  - `server.max_concurrent_rls`（默认 256，超出时快速返回 `ResourceExhausted` 交由 Envoy 按路由 `failureMode` 处置）
  - `server.shutdown_timeout`（必填 > 0）
  - `redis`（复用项目标准 `internal/pkg/redis` 配置结构与短超时，如 `read_timeout` / `write_timeout` <= 40ms）
  - `log`（复用项目标准 `slog` 配置）
- **RLS 执行逻辑**：
  1. 校验 `req.Domain == "ingate"`，限制 `len(req.Descriptors) <= 8`；解析每条 descriptor 的 `v == "1"`、`scope == "http_route"`、`ns`、`route`、`rule`、`unit`、`limit`（拒绝未知版本、重复键、非法字符或越界值，返回 `InvalidArgument` 并记告警日志）。
  2. 调用 `internal/pkg/ratelimit.Engine.AllowRequests`，按声明顺序逐条执行 GCRA。
  3. **放行（`OK`）**：返回 `OverallCode: OK` 与各 descriptor 状态 `OK`。
  4. **超限（`OVER_LIMIT`）**：
     - `OverallCode: OVER_LIMIT`
     - `ResponseHeadersToAdd`：写入 `content-type: application/json`。存在正等待时间时写入 `retry-after`，最小值为 1 秒。
     - `RawBody`：`{"code":"RATE_LIMIT_EXCEEDED","message":"too many requests"}`
     - `DynamicMetadata`：`ingate.ratelimit` 命名空间下写入 `decision="over_limit"`、`rule="<hitRuleName>"`、`route="<ns>/<routeName>"`（供 ALS 提取归因）。
  5. **Redis 错误**：记录错误类别及路由，省略底层错误内容，返回 gRPC `Unavailable`（由 Envoy 根据路由所在 `stage` 决定 `FailOpen` 放行或 `FailClosed` 返回 `503`）。

### 3. ALS 访问日志 429 归因（`internal/als/` & `internal/controllermanager/dataplane/envoy/filters.go`）

- 现有 ALS 已采集 Envoy `ResponseCodeDetails`：
  - `request_rate_limited` → 明确为**网关限流 429**（与上游业务返回的 `429` 天然区分）；
  - `rate_limiter_error` → 明确为**严格模式限流服务故障 503**。
- Envoy 将 `ingate.ratelimit` 动态元数据透传给 ALS。仅当 `response_detail` 为 `request_rate_limited` 时，ALS 从元数据提取规则名并填入 `rate_limit_rule`，该字段随 Kafka 事件写入 ClickHouse，并由 Admin API 返回。
- ClickHouse 表结构维护在 [internal/pkg/db/clickhouse/migrations/00001_create_access_logs.sql](../../internal/pkg/db/clickhouse/migrations/00001_create_access_logs.sql)，由 `ingate-sink-worker migrate` 统一建表。

### 4. PostgreSQL 投影、Admin API 与控制台

- **PostgreSQL 迁移（`internal/pkg/db/postgres/migrations/00002_create_gateway_resources.sql`）**：
  - `httproutes`、`modelroutes`、`mcproutes` 与 `consumers` 表均通过 `rate_limit JSONB NULL` 存储限流与配额投影。
- **Admin API（`api/admin/v1/ratelimit.proto`）**：
  - 共享 `RateLimitFailureMode`、`RateLimitMetric`、`RateLimitWindow`、`RateLimitRule`、`RateLimitConfig` proto 定义与 `protovalidate` 校验；
  - `HTTPRoute`、`ModelRoute`、`MCPRoute` 与 `Consumer` 均支持可选字段 `rate_limit`。
- **控制台 UI（`web/console`）**：
  - `HTTPRoute`、`ModelRoute`、`MCPRoute` 与 `Consumer` 编辑页统一采用简化 `RateLimitFields` 表单（按维度直接填写 RPS / RPM / TPM / TPD，无需手填规则名与排序，自动生成稳定规则名）；
  - 列表单元格与详情抽屉清晰展示当前生效的限流规则及故障策略。

### 5. 本地开发环境接线（`deploy/dev/` & `scripts/dev/`）

- `deploy/dev/dataplane.Dockerfile` 同步编译 `ingate-policy-server` 二进制；
- `deploy/dev/compose.yaml` 新增同数据面网络的 `policy-server` 容器（挂载 `/run/ingate`、连 `redis`、依赖健康检查 `test -S /run/ingate/policy.sock`）；
- `scripts/dev/` 启动 `controller-manager` 时传入 `--policy-socket /run/ingate/policy.sock`，AI Proxy 同步连接同一 UDS。

---

## 五、二期与三期演进契约（预留设计，零返工）

### 第二期：ModelRoute / MCPRoute / Consumer 请求限流（RPS / RPM）

1. **资源扩展**：
   - `ModelRoute.spec.rateLimit`、`MCPRoute.spec.rateLimit`、`Consumer.spec.rateLimit` 复用同一 `RateLimitRule` 结构；
   - `internal/pkg/rpc/proto/aidataplane/v1/resource.proto`：
     - `ConsumerKey` 补充 `consumer_uid`（删除重建同名 Consumer 获得全新配额桶）；
     - 新增 `ConsumerRateLimit`（按 `consumer_uid` 索引）并在 `ModelRule`/`MCPRoute` 上携带路由限流规则。
2. **内部 UDS RPC（`internal/pkg/rpc/proto/policy/v1/ratelimit.proto`，监听 `/run/ingate/policy-ai.sock`）**：
   - `CheckLimits(CheckLimitsRequest) returns (CheckLimitsReply)`：接收已解析的路由与 Consumer 规则及请求 ID，在 `ingate-policy` 内使用独立并发池和独立 Redis 连接池执行，与 HTTP RLS 互不挤占。
3. **各协议计数与 `429` 错误体规范**：
   - `ModelRoute`：鉴权与参数校验后、出站前计 1 次 RPM；超限返回 HTTP `429` + `Retry-After` + OpenAI 标准 `{"error":{"message":"...","type":"rate_limit_error","param":null,"code":"rate_limit_exceeded"}}`（修复现有 `encodeModelError` 将所有 4xx 归为 `invalid_request_error` 的行为）；详情日志记 `RATE_LIMIT_EXCEEDED`。
   - `MCPRoute`：方法解析与工具授权后、转发前计 1 次 RPM（一次聚合 `tools/list` 入口计 1 次）；超限返回 HTTP `429` + `Retry-After` + JSON-RPC 2.0 错误（保留原始请求 `id`，自定义错误码 `-32010`）。

### 第三期：模型 Token 软限额与日配额（TPM / TPD）

1. **用量解耦与流式自动注入**：
   - 将 `UsageReader` 挂载条件从 ALS/debug 日志解耦，启用 Token 限额的请求始终采集用量（ALS 复用同一结果）；
   - 对开启 Token 限额的流式 Chat Completions 请求，在出站翻译阶段自动补全 `stream_options.include_usage = true`（若客户端未要求用量，转发前移除因网关注入新增的尾块，保持客户端透明）；上游不返回 `usage` 时显式记录 `usage_unknown`，不记为 0。
2. **事前查额 + 事后幂等回写**：
   - 准入前调用 `CheckLimits` 检查当前窗口 `used >= limit` 并钉住窗口起点（UTC 分钟 / UTC 自然日）；
   - 响应流结束后用独立短超时上下文调用 `RecordTokens(event_id, bucket, window_start, total_tokens)`，Redis Lua 原子校验 `dedup:<event_id>` 并 `INCRBY`，防超时重试多扣；跨午夜长流归属准入日；
   - 桶结构保持 `used` 语义，未来若需严格防并发穿仓的硬预算，可平滑扩展 `reserved` 字段与预留记录。

---

## 六、第一期实施拆分与验收标准

| 阶段 | 范围 | 核心验收点 |
| --- | --- | --- |
| **1A** | K8s API（`ratelimit.go` + `HTTPRoute`）、校验、代码生成、API Server 测试、`admin/v1` Proto | 非法规则名/重复窗口/越界阈值/非法 `failureMode` 均被拒；API Server etcd 集成测试通过 |
| **1B** | 共享 `internal/pkg/ratelimit`（redis_rate GCRA + Cluster hash tag）+ `cmd/ingate-policy`（UDS RLS + `Listen` + 并发上限） | 单测与真实 Redis 集成测试验证规则独立扣减、首条拒绝归因、等待时间取整及 Redis 故障返回 `Unavailable` |
| **1C** | Controller Envoy 双 filter（`stage 0` FailOpen / `stage 1` FailClosed）+ ALS 429 规则归因 + `deploy/dev` 接线 | Envoy 配置生成单测验证未限流路由 0 RPC、单路由仅命中 1 个 stage、FailClosed 故障返回 `503` |
| **1D** | MySQL `httproutes.rate_limit` 投影、Admin API 全链路与控制台 `HTTPRoute` 限流表单/列表/详情 | 前后端单测、构建通过 |
| **1E** | 全量静态检查 + 真实全栈 E2E（含双 Envoy/Policy 共享 Redis 分布式验收、阈值热更新不清零、Redis 停机 FailOpen/FailClosed 实测、ALS 429 与上游 429 区分） | 全量检查与 E2E 全部通过并清理临时环境 |
