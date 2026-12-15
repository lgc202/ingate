# 0023 Admin API 迁移至 Gin 与内部 RPC Proto 归位

## 状态

已接受（2026-12-15）

## 背景

Ingate 是单仓自包含项目，没有外部仓库直接导入本仓库的内部 Protobuf 定义：

1. 顶层 `api/` 目录此前同时存放了 Admin API 的 HTTP/gRPC proto（`api/admin/v1/`）、跨组件内部 RPC proto（`api/{aidataplane,als,policy}/v1/`）以及 Kubernetes API 规则豁免清单。
2. `ingate-admin-api` 此前是全仓最后一个依赖 `go-kratos/kratos/v3` 和 `protoc-gen-go-http` 的组件；为了面向同仓 React 控制台提供标准 JSON CRUD 接口，需要维护一套 `.proto`、三套生成代码（`.pb.go`、`_grpc.pb.go`、`_http.pb.go`）、`buf.gen.console.yaml` 和前端 `protoc-gen-es` 产物，开发与维护样板过重。

## 决策

1. **内部跨组件 RPC 协议迁入 `internal/pkg/rpc/{proto,gen}`**：
   - 将 `aidataplane/v1`、`als/v1`、`policy/v1` 的 `.proto` 源文件移至 `internal/pkg/rpc/proto/`，生成的 Go/gRPC 代码统一输出到纯生成目录 `internal/pkg/rpc/gen/`（每次 `make generate-proto` 先清理再全量重生成）。
   - 手写共享常量（如 `ResourceType`、`SharedDataPlaneCluster`）移至 `internal/pkg/aidataplane/`，保证 `internal/pkg/rpc/gen/` 不混入手写代码。
   - `api/api-rules/violation_exceptions.list` 移至 `scripts/api-rules/`，彻底移除顶层 `api/` 目录。

2. **Admin API 移除 Kratos 与 Protobuf 传输层，采用标准库 `net/http.Server` + `gin-gonic/gin`**：
   - 抽取跨组件共享的 `internal/pkg/server/`（统一 `Server` 接口 `Run(ctx) error`、`Run(ctx, ...Server)` 并发编排、`HTTPServer`、`GRPCServer` 与 `GRPCRecoveryOptions`），供 `adminapi`、`aiproxy`、`policyserver`、`als` 复用有界优雅停机与监听生命周期。
   - `internal/adminapi/server/` 专职装配 Admin API 自己的传输层服务（当前为 `http.go` + `router.go`，后续新增 gRPC 同包补 `grpc.go` 并纳入 `server.Run(ctx, httpSrv, grpcSrv)`）；`internal/adminapi/app.go` 仅负责配置加载、基础依赖初始化与启动装配。
   - `internal/pkg/errorsx/` 统一提供无框架依赖的结构化业务错误模型 `{code, reason, message, metadata}`（对外 `message` 一律使用客观英文，同时实现 gRPC `GRPCStatus()` 并附带标准 `errdetails.ErrorInfo`）、通用错误码（`ErrInvalidArgument` / `ErrNotFound` / `ErrAlreadyExists` / `ErrConflict` / `ErrInternal` 等）、`WithMessage`/`WithMetadata`/`WithCause` 副本构造与 `FromError` 降级映射；`internal/adminapi/store/` 独立维护底层存储哨兵错误；`internal/adminapi/errno/` 仅保留 Admin API 专属业务错误码；控制台前端在 `web/console/src/api/client.ts` 按 `reason` 与 `metadata.resource` 集中映射中文 UI 提示文案。
   - 通用 Gin 基础设施按 `onexstack` 风格拆为 `internal/pkg/ginx/core/`（`HandleJSONRequest` / `HandleQueryRequest` / `HandleUriRequest` / `HandleEmptyJSONRequest` / `WriteResponse`）与 `internal/pkg/ginx/middleware/`（复用 `samber/slog-gin`、Gin `CustomRecoveryWithWriter`、标准库 `context.WithTimeout`、`http.MaxBytesReader` 与 `RequireJSON`）。
   - 保持浅层 `server/` + `middleware/` + `api/` + `handler/` 分层：`server/` 负责 HTTP/未来 gRPC 服务实例创建、生命周期管理与路由挂载；`middleware/` 只承载 Admin API 业务中间件（标准库 `http.NewCrossOriginProtection` CSRF 防护、Bearer/Cookie 会话鉴权与 Namespace 校验）；`api/` 集中定义对外 HTTP Request/Response 强类型 DTO（直接复用/内嵌 `pkg/apis/gateway/v1alpha1` Spec，无框架依赖）；`handler/` 各资源处理器通过 `RegisterRoutes` 自注册路由并使用强类型 `ginx/core` 泛型辅助（不拼装 `gin.H` 临时 map），不再维护重复的镜像结构体与枚举转换层。
   - 上游探测接口采用标准 REST 子路径 `POST /namespaces/:namespace/ai-backends/:name/discover-models` 与 `POST /namespaces/:namespace/mcp-backends/:name/discover-tools`；其余路径、状态码、错误码与 64 位整数字符串化契约保持兼容。
   - 未来若需为 Admin API 新增 gRPC 入口，在 `server/` 与 `handler/` 之上复用无框架依赖的 `service/`、`store/` 与 `errno/`。

3. **控制台移除 ProtoJSON 生成链**：
   - 删除 `buf.gen.console.yaml`、`web/console/src/api/generated/` 及 `@bufbuild/protobuf`、`@bufbuild/protoc-gen-es` 依赖；前端直接使用 `Accept: application/json` 并在 `src/api/` 与 `src/domain/` 维护简洁的 TypeScript 接口类型。

## 后果

- 仓库彻底移除 `github.com/go-kratos/kratos/v3`、`protoc-gen-go-http` 与顶层 `api/` 目录；`buf.yaml` 不再依赖 `googleapis`。
- 内部组件间通信（`aidataplane` / `als` / `policy`）与各组件启动配置（`internal/*/conf/conf.proto`）继续使用 Protobuf 与 `buf lint`。
- Admin API 路由、校验与类型定义集中在 Go 代码本身，减少跨 proto/生成代码/适配层的重复样板；前端类型随接口演进在同仓直接同步修改。
