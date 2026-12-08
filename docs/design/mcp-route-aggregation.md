# MCP 路由工具聚合与授权设计

## 背景与目标

客户端通过一个 MCP 网关入口访问 1 到 16 个 `MCPBackend`。每个引用必填同路由内唯一的 `toolPrefix`，工具统一以 `<toolPrefix>__<upstreamToolName>` 暴露。

1. 两个后端可以同时提供 `search`。例如 `github__search` 与 `docs__search` 分别指向各自的后端。
2. 从一个后端扩容到多个后端时，保留已有前缀即可保留客户端工具名和既有授权。
3. 每个后端引用可通过白名单限制对外可发现和可调用的工具。
4. 工具目录跳过失败或不可用的目标。全部目标不可用时返回 503，发出的目录请求全部失败时返回 502。
5. 授权使用对外工具名。调用日志记录实际命中的网络 Backend 和客户端使用的工具名。

---

## 一、Kubernetes API 与校验契约

### 1. `MCPBackendReference` 扩展

文件：`pkg/apis/gateway/mcproute.go`、`pkg/apis/gateway/v1alpha1/mcproute.go`

```go
// MCPBackendReference 引用同一 Namespace 内的 MCPBackend，并声明工具前缀与可选白名单。
type MCPBackendReference struct {
	// Name 是同一 Namespace 内 MCPBackend 的稳定名称。
	Name string `json:"name"`
	// ToolPrefix 将工具暴露为 <toolPrefix>__<upstreamToolName>，在同一路由内必填且唯一。
	ToolPrefix string `json:"toolPrefix"`
	// Tools 是可选的路由级上游工具白名单（填写上游原始工具名）；省略时暴露该后端的全部工具。
	// +listType=atomic
	Tools []string `json:"tools,omitempty"`
}
```

### 2. 后端引用校验

文件：`pkg/apis/gateway/validation/mcproute.go`

- `len(Spec.BackendRefs)`：允许 `1..16`。
- 同一 `MCPRoute` 内 `backendRefs[].name` 必须合法（DNS-1123 子域名）且**不能重复**。
- 每个 `toolPrefix` 必填且同路由内唯一，长度为 1 到 32，格式为 `^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`。首个 `__` 分隔前缀与上游名，后续的 `__` 保留在上游名中。
- `backendRef.Tools` 最多 128 项，同一引用内不可重复。每项为满足 `^[A-Za-z0-9_.-]{1,128}$` 的上游原名，拼接前缀和分隔符后总长度上限为 128。
- `MCPRouteGrant.Tools` 存储对外工具名，例如 `github__search`。每项允许 1 到 128 个字符，格式为 `^[A-Za-z0-9_.-]+$`。

升级前为已有路由补齐 `toolPrefix`，同步更新客户端工具调用和受限授权条目。控制面按新 protobuf 契约校验整批 AI 资源，空前缀会阻止该批发布。

---

## 二、控制面编译与 Delta ADS 契约

### 1. Data Plane Protobuf（`api/aidataplane/v1/resource.proto`）

扩展 `MCPRoute` 与 `MCPTarget`（保持单一 `Resource` 资源粒度 `mcp/<ns>/<name>`）：

```protobuf
message MCPRoute {
  reserved 4, 5, 7;
  reserved "target", "unavailable", "allowed_consumers";

  option (buf.validate.message).cel = {
    id: "mcp_route.grants_require_auth"
    message: "grants require authentication"
    expression: "size(this.grants) == 0 || this.require_consumer_auth"
  };
  repeated EntryReference entry_refs = 1 [(buf.validate.field).repeated.min_items = 1];
  Origin origin = 2 [(buf.validate.field).required = true];
  string path = 3 [(buf.validate.field).string = {min_len: 1, max_len: 1024, prefix: "/"}];
  bool require_consumer_auth = 6;
  repeated MCPRouteGrant grants = 8 [(buf.validate.field).repeated.max_items = 128];
  // targets 按 MCPRoute.spec.backendRefs 声明顺序保留，每个目标独立标记可用性。
  repeated MCPTarget targets = 9 [(buf.validate.field).repeated = {min_items: 1, max_items: 16}];
}

message MCPTarget {
  // tool_prefix 是该目标在路由内唯一的工具前缀。
  string tool_prefix = 7 [(buf.validate.field).string = {
    min_len: 1
    max_len: 32
    pattern: "^[a-z0-9]([a-z0-9-]*[a-z0-9])?$"
  }];
  // allowed_tools 为路由级上游工具白名单；为空表示不限制。
  repeated string allowed_tools = 8 [(buf.validate.field).repeated = {
    max_items: 128
    unique: true
    items: {string: {min_len: 1, max_len: 128, pattern: "^[A-Za-z0-9_.-]+$"}}
  }];
  // resolution 区分已解析出口与不可用占位，保证单个后端故障不影响同路由其他后端。
  oneof resolution {
    option (buf.validate.oneof).required = true;
    MCPTargetEndpoint endpoint = 9;
    google.protobuf.Empty unavailable = 10;
  }
}

message MCPTargetEndpoint {
  option (buf.validate.message).cel = {
    id: "mcptargetendpoint.authentication_header"
    message: "authentication_header must be set exactly when authentication_ref is set"
    expression: "(this.authentication_ref != '') == (this.authentication_header != '')"
  };
  option (buf.validate.message).cel = {
    id: "mcptargetendpoint.authentication_prefix"
    message: "authentication_prefix requires authentication_ref"
    expression: "this.authentication_ref != '' || this.authentication_prefix == ''"
  };

  string network_backend_name = 1 [(buf.validate.field).string.min_len = 1];
  string backend_path = 2 [(buf.validate.field).string = {min_len: 1, max_len: 1024, prefix: "/"}];
  string target_name = 3 [(buf.validate.field).string.min_len = 1];
  string authentication_ref = 4 [(buf.validate.field).string.pattern = "^(authentication/[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?/[a-z0-9]([a-z0-9-]*[a-z0-9])?(\\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*)?$"];
  string authentication_header = 5 [(buf.validate.field).string.max_len = 128];
  string authentication_prefix = 6 [(buf.validate.field).string.max_len = 64];
}
```

### 2. Controller 编译与状态回写

- **Envoy 编译（`internal/controllermanager/controller/gateway/mcproute.go`）**：
  - 遍历 `route.refs` 中所有已解析的 `MCPBackend`，逐个调用 `c.bindNetworkBackend(binding.backend.networkKey)` 注册 Envoy 内部 AI 出口路由与 Cluster；入口侧仍只生成 1 条匹配 `route.Path` 指向 `ai-proxy` UDS 的路由。
  - 单个 `MCPBackend` 缺失、网络 `Backend` 缺失或凭据无效时，仅将该目标编译为 `MCPTarget.Unavailable`，不影响同一 `MCPRoute` 中其他健康目标。
- **Delta ADS 转换（`ai_resources.go` / `ai_resource_translation.go`）**：
  - `aiResourceSource` 保存 `mcpTargets []*aidataplanev1.MCPTarget`，为每个健康目标登记其 `Authentication` 资源；`same()` 按顺序逐项比对所有目标，确保增量推送精确最小化。
- **`MCPRouteStatus`**：
  - 所有 `backendRefs` 均解析正常时 `ResolvedRefs = True`；任一 `backendRef` 缺失或不可用时 `ResolvedRefs = False`（并在 `Message` 中指出首个异常 `MCPBackend` 名称及原因），但不中断其他健康后端的转发。

---

## 三、AI Proxy 数据面运行时设计

### 1. 配置索引与多凭据热更新（`internal/aiproxy/pkg/aiconfig/`）

- `resourceAuthenticationRefs(message)` 返回切片（去重），使 `byAuthentication` 能为一条 `MCPRoute` 登记其全部目标引用的所有 `Authentication` 资源。
  - 当其中任意一个 `Secret` 被轮转或删除时，只重建受影响入口视图；缺失凭据的那个 `MCPTarget` 自动标记为 `unavailable`（Fail-Closed），同路由其他目标保持在线。
- `aiconfig.ResolveMCP` 返回 `MCPRouteView`（包含 `RouteName`、`ConsumerName`、`grant`、有序 `Targets []MCPTarget` 及 `byPrefix map[string]int` 索引）。

### 2. 协议处理（`internal/aiproxy/pkg/mcpprotocol/` & `internal/aiproxy/service/mcpproxy/`）

请求先完成路由准入检查。缺少有效 ConsumerKey 返回 401，有效密钥对应的调用方未获路由授权时返回 403。

- **`server/discover`**：网关直接生成 MCP `2026-07-28` 发现响应。结果包含 `resultType: "complete"`、`supportedVersions: ["2026-07-28"]`、`capabilities: { "tools": {} }`、`cacheScope: "private"` 和 `ttlMs: 0`。`_meta["io.modelcontextprotocol/serverInfo"]` 的 `name` 为路由标识，`version` 为 AI Proxy 构建版本。响应带 `Cache-Control: private, no-store`。
- **`ping`**：网关本地直接返回 `{ "jsonrpc": "2.0", "id": <req.id>, "result": {} }`。
- **`tools/list`**：
  - 若客户端传入 `params.cursor`：因聚合列表已由网关统一拉齐，非空游标返回 `-32602`（首版不暴露跨上游分页游标）。
  - 并发扇出（Fan-out）至所有可用目标（各自通过 Envoy UDS 出口、使用各自 `BackendPath` / `TargetName` / `Authentication`），每个目标自动跟进上游 `nextCursor` 直至拉完（单目标保护上限：最多 10 页、单页 1 MiB、单目标最多 512 个工具；支持上游返回 `application/json` 或 `text/event-stream`）。
  - 单个目标处理顺序：按 `backendRef.Tools` 白名单过滤上游原名 → 后端内同名去重（保留首个并记 warn 日志）→ 拼前缀 `<toolPrefix>__<upstreamName>`（超 128 字符跳过并记 warn）→ 按 `MCPRouteGrant.Tools` 过滤。
  - 按 `Spec.BackendRefs` 声明顺序合并结果，保证返回顺序确定稳定。
  - **容错策略**：跳过不可用、网络失败、非 200 或返回畸形/JSON-RPC 错误的目标并记录日志；只要有至少 1 个目标成功即返回 `200 OK`（结果包含 `resultType: "complete"`、`cacheScope: "private"`、`ttlMs: 0` 与 `tools` 数组）；若所有目标均不可用返回 `503 Service Unavailable`，若全部上游请求失败返回 `502 Bad Gateway`。
- **`tools/call`**：
  - 先检查调用方工具权限（按暴露工具名匹配 `MCPRouteGrant.Tools`），无权返回 `403`。
  - `prefix, upstreamTool, ok := strings.Cut(message.Name, "__")`；若无 `__` 或 `prefix` 未注册，返回 JSON-RPC `-32602`（`unknown MCP tool`）。
  - 校验目标路由级白名单 `target.AllowsUpstreamTool(upstreamTool)`，不在白名单内返回 JSON-RPC `-32602`（`unknown MCP tool`）。
  - 若该目标为 `unavailable`（后端或凭据失效），返回 `503 Service Unavailable`（Fail-Closed）。
  - **请求改写**：将 JSON-RPC Body 中的 `params.name` 替换为 `upstreamTool`（保持 `id`、`params.arguments`、`params._meta` 等其余字段原样不变），并**同步改写出站 HTTP 头 `Mcp-Name`**（满足 MCP 2026-07-28 镜像头一致性要求），删除旧 `Content-Length`。
  - 注入目标的 `X-Ingate-Ai-Target` 和上游认证头，经 Envoy 转发并将上游响应（JSON 或 SSE）流式透传回客户端。
  - 访问日志 `ResolvedRoute` 记录：`RouteName`、`ConsumerName`、`BackendName = target.NetworkBackendName`（精确到实际命中的后端）、`MCPMethod = "tools/call"`、`MCPName = message.Name`（对外暴露工具名）。
- **其他未支持方法**（如 `resources/*`、`prompts/*`）：返回 JSON-RPC `-32601`。

---

## 四、MySQL 投影、Admin API 与控制台

### 1. MySQL 投影（`internal/adminapi/migration/00002_create_gateway_resources.sql`）

- `mcproutes` 表在建表基线中使用有序 JSON 数组保存后端引用：
  ```sql
  backend_refs JSON NOT NULL COMMENT 'MCP 服务引用配置'
  ```
- 投影结构体 `mysql.MCPRouteBackendRef{ Name, ToolPrefix, Tools }` 保留声明顺序。
- `ListMCPRoutes(backend_name=...)` 改为与 `gateway_name` 一致的 JSON 查询条件：`JSON_CONTAINS(backend_refs, JSON_OBJECT('name', ?))`，确保在「MCP 服务」详情抽屉中能准确反查所有引用了该服务的路由。
- 按[资源命名与查询模型基线决策](../decisions/0012-resource-names-and-query-schema.md)更新建表基线。已执行旧版基线的环境需要单独重建 MySQL 投影库，再由 Controller 从 API Server 回填。

### 2. Admin API（`api/admin/v1/mcproute.proto`）

- `CreateMCPRouteRequest.backend_refs` 与 `UpdateMCPRouteRequest.backend_refs` 的上限从 `max_items: 1` 放宽为 `min_items: 1, max_items: 16`。
- `MCPBackendReference` 新增：
  ```protobuf
  message MCPBackendReference {
    reserved 2;
    reserved "path";

    string name = 1 [...];
    // tool_prefix 是该后端引用必填的工具前缀。
    string tool_prefix = 3 [(buf.validate.field).string = {
      min_len: 1
      max_len: 32
      pattern: "^[a-z0-9]([a-z0-9-]*[a-z0-9])?$"
    }];
    // tools 是可选的路由级上游工具白名单（上游原始工具名），省略表示暴露全部工具。
    repeated string tools = 4 [(buf.validate.field).repeated = {
      max_items: 128
      unique: true
      items: {string: {min_len: 1, max_len: 128, pattern: "^[A-Za-z0-9_.-]+$"}}
    }];
  }
  ```

### 3. 控制台 UI（`web/console`）

- **MCP 路由表单（`MCPRouteFields.tsx`）**：
  - 支持添加 / 删除多个关联 MCP 服务（1~16 个）。
  - 每个服务都需要填写唯一的工具前缀，界面实时预览对外名称，例如 `github__<工具名>`。
  - 每个关联服务行内提供可选的「工具白名单」配置：可点击「发现工具」调用现有 `discoverMCPBackendTools` 拉取该服务工具列表并勾选要暴露的工具，也支持手填或留空（留空=暴露全部）。
- **MCP 路由列表与详情抽屉（`ResourceCells.tsx` / `ResourceDetailDrawer.tsx`）**：
  - 列表展示关联的 MCP 服务及其工具前缀。
  - 详情抽屉清晰展示每个关联 `MCPBackend` 的名称、工具前缀及路由级白名单。
- **调用方工具权限（`MCPRouteAccess.tsx`）**：
  - 自动遍历路由的所有 `backendRefs`：若某后端配置了路由白名单则直接采用其白名单，否则调用 `discoverMCPBackendTools` 拉取目录；按前缀组装为暴露工具名（`<toolPrefix>__<tool>`）汇总进 `MCPToolPicker`，单个后端发现失败时局部提示不阻塞其余后端勾选。
- **路由调试（`MCPRouteTest.tsx`）**：
  - 复用现有经网关真实入口的 `tools/list` / `tools/call` 调试链路，天然支持聚合工具列表展示与带前缀工具试运行。

---

## 五、分阶段实施计划

| 阶段 | 范围 | 核心产出 |
| --- | --- | --- |
| **Phase 1** | K8s API、校验、代码生成、Data Plane & Admin Proto | `MCPBackendReference`（`ToolPrefix`/`Tools`）、静态防冲突校验、`aidataplanev1` & `adminv1` proto 更新与重生成 |
| **Phase 2** | Controller、Delta ADS 与 AI Proxy 数据面 | 多目标编译与 `ResolvedRefs` 状态、多 `Authentication` 索引、并发 `tools/list` 聚合/容错、O(1) `tools/call` 改写 Body + `Mcp-Name`、路由级白名单过滤 |
| **Phase 3** | MySQL 投影与 Admin API | `mcproutes.backend_refs` JSON 列迁移、`JSON_CONTAINS` 反查、Handler/Service/Repo 全链路单测与集成测试 |
| **Phase 4** | 控制台 UI | 多 MCP 服务表单、工具前缀与白名单选择器、权限勾选聚合、列表与详情展示及前端单测/构建 |
| **Phase 5** | 全量验证与真机全链路 E2E | Go/Proto/Web 全量静态检查与单测 + 启动完整本地栈验证：双上游同名工具聚合防冲突、路由级白名单拦截、单上游宕机/凭据失效降级、消费者授权与访问日志精确落库 |
