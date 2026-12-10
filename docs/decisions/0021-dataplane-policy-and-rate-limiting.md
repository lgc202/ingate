# 0021 数据面策略边车 `ingate-policy` 与全链路限流配额

- 状态：已接受，待分期实施。
- 日期：2026-12-08。

## 背景

Ingate 数据面采用官方标准 `envoyproxy/envoy`（不魔改镜像），当前已存在 `ingate-ai-proxy`（通过私有 UDS 处理模型与 MCP 协议）与 `ingate-als`（通过私有 UDS 收集访问日志）。

为给普通 HTTP 路由（`HTTPRoute`）、模型路由（`ModelRoute`）、MCP 路由（`MCPRoute`）及调用方（`Consumer`）提供分布式限流与模型 Token 配额，需明确数据面组件边界、故障语义和演进上限，避免每新增一项策略能力就增加一个独立服务。

## 决定

1. **新增同 Pod 轻量边车 `ingate-policy`，数据面 Go 扩展进程永久封顶 2 个**：
   - **`ingate-ai-proxy`（保留原名，零 Redis 依赖）**：继续专职处理重正文、长流式连接的 AI 模型与 MCP 协议代理、上游明文凭据注入、用量提取，以及与协议正文强耦合的纯内存 AI/MCP 调用方鉴权与 MCP 工具白名单。
   - **`ingate-policy`（复用同一构建镜像，同 Pod 私有 UDS）**：作为**全数据面唯一连接 Redis 的进程**，统一承接全链路限流与配额执行（`HTTPRoute` 经标准 Envoy UDS gRPC `RateLimitService`；`ModelRoute` / `MCPRoute` 经独立内部 UDS gRPC），并作为未来 `HTTPRoute` 认证授权（Envoy `ext_authz`）的唯一落点，不再继续拆分新服务。
   - 将普通 HTTP 策略入口与持有上游明文 API Key 且处理大 JSON/长 SSE 的 `ingate-ai-proxy` 进程隔离，同时保护最小权限面与普通 HTTP 尾延迟。
2. **规则内联在拥有预算的资源上，不引入独立 Policy CRD**：
   - 延续 [统一上游服务与认证设计](../design/upstream-service-and-authentication.md) 的收敛原则，在 `HTTPRoute`、`ModelRoute`、`MCPRoute` 与 `Consumer` 的 `spec` 上内联统一结构的 `rateLimit` 配置，避免独立策略对象的选择器冲突与归属复杂性。
   - 限流规则由调用方（Envoy RDS descriptor 或 `ingate-ai-proxy` 类型化 RPC）随请求传入，`ingate-policy` 在一至三期保持无状态、零 ADS 订阅；未来若引入 HTTP `ext_authz`，须为其定义不含上游明文密钥的独立策略 ADS 资源类型。
3. **分级故障策略**：
   - 普通请求限流与首版 AI Token 软限额默认 **`FailOpen`**（决策端或 Redis 故障时放行保可用、记降级日志与指标），允许在路由上显式选择 **`FailClosed`**（返回 `503`，不沿用 Envoy 默认的 `500`）。
   - 受保护路由的鉴权（已有 AI/MCP 及未来 HTTP `ext_authz`）始终 **`FailClosed`**。
   - 确认超限统一返回 **`429`**，可确定重置时间时附带 **`Retry-After`**；三类协议分别使用普通 HTTP JSON、OpenAI `rate_limit_error` 和 MCP JSON-RPC 2.0 错误体。
4. **第一期 HTTP 请求限流使用 Redis GCRA**：
   - 通过 `github.com/go-redis/redis_rate/v10` 按规则执行 GCRA。配置额度同时作为每秒或每分钟的补充速率及允许的最大突发量。
   - 同一路由按声明顺序独立判定每条规则。任一拒绝则返回 `429`，已经通过的规则保留此次请求的扣减。多条规则拒绝时使用首条拒绝规则归因，并将最长正等待时间向上取整后返回给客户端。
   - Redis 键由路由身份和规则名确定。同一路由的键共用 Cluster hash tag，更新速率时沿用已有的 GCRA 时间状态。
5. **AI Token 首版采用软限额，并预留演进契约**：
   - 首版在发往上游前校验窗口累计值，响应后基于与日志解耦的 `UsageReader` 按准入窗口幂等回写上游实报 `usage`（对流式 Chat Completions 自动补全 `stream_options.include_usage=true`）。
   - 桶键基于稳定对象身份（`Consumer UID` / 路由名 + 规则名 + 窗口起点），调整阈值与轮换密钥均不清零已用量；回写携带唯一事件 ID 原子去重，预留未来平滑扩展硬预留（`reserved`）的能力。

详细契约与三期实施计划见 [全链路限流与 Token 配额设计](../design/rate-limiting-and-quota.md)。
