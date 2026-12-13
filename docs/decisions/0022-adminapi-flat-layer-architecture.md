# Admin API 扁平分层架构收口

- 日期：2026-12-12
- 状态：已实现，待用户最终评审提交

## 背景

在 [0016](0016-gocanon-template-alignment.md) 对齐 GoCanon Kratos 模板后，`internal/adminapi/` 演进出了 18 个以上的细碎包（`service/*` 9 个子包、`repository/{apiserver,mysql,redis,mcp,upstreamhttp}`、`middleware/`、`errno/`、`handler/`、`server/`），带来了 5 类工程负担：

1. **模型归属倒置**：`Resource`/`Page`/`Account`/`Credential`/`ConsumerKey`/`Namespace` 全部定义在存储层 `repository/`，业务层被迫编写 9 处 `type X = repository.Y` 别名向 `handler/` 倒手。
2. **三层等价错误重复翻译**：底层错误先译为 `repository.Err*`，再经 `service/resource.Translate` 译为完全等价的 `resource.Err*`，最后在 `handler/` 译为公开 Kratos 错误。
3. **单文件薄壳与跨包循环风险**：`middleware/` 只剩 1 个 68 行文件；`repository/{apiserver,mysql,redis}` 均为单文件子包并外包一层透传壳；8 个 CRD Repository 重复实现相同的 5 个 CRUD 转发方法；9 个 `service/*` 子包在未来加入跨资源删除引用检查时容易引入循环依赖。
4. **双份装配重复**：运行组合根与 `server_test` 各自复制了一份 13 个资源的全量装配逻辑。
5. **出站探测与 gRPC 兜底缺口**：OpenAI/MCP 上游探测混在持久化包中；gRPC 入口缺少与 HTTP `encodeHTTPError` 对称的未知错误兜底清洗。

## 决策

保留所有真实工程与安全不变量（严格单向依赖、唯一请求日志所有者、HTTP/gRPC 统一未知错误兜底、业务层零框架/驱动依赖、上游发现隔离），对 GoCanon Kratos 模板中仅面向细碎包拆分的条款（如 `KRATOS-007/008/012`）做如下产品级简化，将 `internal/adminapi/` 收口为 **8 个手写包**（另含 `conf/` 与 `migration/`）：

```text
adminapi (app.go)
  └──► server ──► handler ──► service ──► store
         │          │           │           │
         │          │           ├──► discovery
         └──────────┴───────────┴───────────┴──► types / errno (零内部依赖叶子包)
```

- **`types/`**：零第三方依赖叶子包，按主题分文件（`resource.go`、`account.go`、`security.go`）唯一定义跨层共享实体与查询分页类型，避开与 AI 大模型 `model` 命名冲突，消灭类型别名倒手。
- **`errno/`**：统一错误中心，集中维护 5 个通用哨兵错误（`ErrInvalid`、`ErrAlreadyExists`、`ErrNotFound`、`ErrConflict`、`ErrUnavailable`）、对外业务错误码与 `Resource.From(err)` 单跳映射，消灭三层重复翻译。
- **`store/`**：扁平单包按 1 资源 1 文件封装 API Server、MySQL、Redis、ClickHouse（数据库表结构体、K8s Secret 与 OwnerReference 构造全部私有）；各资源采用直白具体类型与显式读写方法（不使用闭包虚表或高阶回调），共用错误翻译与元数据转换辅助函数，并通过 `store.NewSet` 统一装配。
- **`discovery/`**：纯无状态出站 HTTP/TLS、OpenAI `/models` 与 MCP `tools/list` 上游发现客户端，与持久化彻底隔离。
- **`service/`**：扁平单包承载全部业务规则（含 `service.NewSet`、无回调的轻量化 `CRUD[S, F]` 与清晰直白的 AI/MCP 摘要聚合和发现流程），直接调用具体 `*store`（不为单一实现造假接口），零 Kratos/Protobuf/数据库驱动依赖。
- **`handler/`**：专注协议适配层，包含 13 个包私有资源处理器、`convert.go` 与统一入口 `handler.Register(httpServer, grpcServer, services)`，不暴露 13 份样板构造函数，且与 `store`/`discovery` 物理隔离。
- **`server/`**：专注传输基础设施层，仅包含 `server.go`、`middleware.go`（含 `sanitizeErrors`、`requireSession`、`validateRequests`）、`codec.go` 与 `browser.go` 四个核心文件。

上述边界全部写入 [`.golangci.yml`](../../.golangci.yml) 的 7 条 `depguard` 规则强制检查。

## 约束与影响

- 对外 HTTP/gRPC 路径、ProtoJSON 契约、公开错误码、浏览器 Cookie/CSRF 契约与认证安全语义 100% 保持不变。
- `internal/adminapi/` 调用链收敛为 `server → handler → service → store / discovery`；后续仅当出现具备独立生命周期的大型子域（例如多文件运维编排引擎）时，才在 `service/` 下按子域拆出子包。
