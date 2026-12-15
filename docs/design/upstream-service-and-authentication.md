# 统一上游服务抽象与上游认证设计（`AIBackend` / `MCPBackend`）

## 背景与目标

早期 Ingate 的上游服务与上游凭据存在明显不对称：

- 模型链路采用三层结构：`ModelRoute → AIBackend → Backend`，上游认证通过独立资源 `BackendSecurityPolicy` 附着在 `AIBackend` 上；控制台为了降低心智负担，又在模型服务编辑器中隐藏并代管 `BackendSecurityPolicy`，增加了多资源串联保存与冲突状态复杂度。
- MCP 链路采用两层结构：`MCPRoute → Backend`，上游 MCP 路径内联在路由上，缺少独立的 MCP 服务抽象，无法按 MCP Server 维度复用路径、上游认证与工具发现能力。

由于项目处于早期阶段、无历史兼容包袱，本次重构一次性统一为**对称的三层资源模型**，并彻底移除冗余的独立 `BackendSecurityPolicy` 资源：

```text
入口层:  Gateway (HTTP / HTTPS + TLS Secret)
            ▲
路由层:  HTTPRoute  ──▶ Backend（纯网络层：Endpoints + TLS）
         ModelRoute ──▶ AIBackend（模型服务）──▶ Backend
         MCPRoute   ──▶ MCPBackend（MCP 服务）──▶ Backend
                            │          │
凭据层:                     └────┬─────┘
                                 ▼ (inline spec.securityPolicy.apiKey.secretRef)
                          core/v1 Secret (gateway.ingate.io/credential-type=api-key)
         Consumer + ConsumerKey ──▶ 下游调用方鉴权（ModelRoute / MCPRoute）
```

### 核心设计目标

1. **服务层与路由层职责彻底清晰**：
   - `Backend`：纯网络后端（端点、权重、传输层 TLS），不承载应用协议与业务凭据。
   - `AIBackend`（模型服务）：承载网络后端引用、模型 API 协议/前缀、上游认证策略与模型发现（`:discoverModels`）。
   - `MCPBackend`（MCP 服务）：承载网络后端引用、上游 MCP 路径、上游认证策略与工具发现（`:discoverTools`）。
   - `ModelRoute` / `MCPRoute`：只管网关入口挂载、路由匹配与下游调用方鉴权/授权，直接引用 `AIBackend` / `MCPBackend`，天然支持同一上游服务被多条路由复用，MCPRoute 可聚合多个服务的工具。
2. **统一且可扩展的上游认证契约（`UpstreamSecurityPolicy`）**：
   - `AIBackend` 与 `MCPBackend` 共用同一套内联 `securityPolicy` 结构（`type: APIKey` + `apiKey: { secretRef, header, prefix }`），同时支持默认 `Authorization: Bearer` 与自定义请求头/前缀，并预留 `OAuth2` 等未来认证类型的同级扩展位。
   - 取消独立 `BackendSecurityPolicy` 对象后，不再存在多策略附着冲突（`Conflicted`），凭据解析状态直接由 Controller 写入 `AIBackend.status.conditions` 与 `MCPBackend.status.conditions`。
3. **凭据隔离、热更新与失败关闭（Fail-Closed）**：
   - 明文密钥仅存于同 Namespace 的 `core/v1 Secret`（`data["apiKey"]`），不进入资源 Spec、MySQL 投影、管理接口响应或日志。
   - 控制面复用受保护 mTLS Delta ADS 的独立 `aidataplane.v1.Authentication` 资源（`authentication/<ns>/<secretName>`），AI Proxy 通过 `byAuthentication` 索引在凭据轮转时自动热更新，在凭据缺失/无效/被删除时严格拒绝转发（HTTP 503），绝不降级为匿名请求。

---

## 一、Kubernetes API 契约（`pkg/apis/gateway` & `v1alpha1`）

### 1. 共享上游认证类型（`security.go`）

```go
// UpstreamSecurityPolicy 声明模型服务或 MCP 服务访问上游时的认证方式与凭据引用。
type UpstreamSecurityPolicy struct {
	Type UpstreamSecurityPolicyType `json:"type"`
	// APIKey 在 Type 为 APIKey 时必填，读取同 Namespace Secret 的 apiKey 字段。
	APIKey *UpstreamAPIKeyAuth `json:"apiKey,omitempty"`
}

type UpstreamSecurityPolicyType string

const (
	UpstreamSecurityPolicyTypeAPIKey UpstreamSecurityPolicyType = "APIKey"
)

type UpstreamAPIKeyAuth struct {
	SecretRef LocalSecretReference `json:"secretRef"`
	// Header 是注入凭据的 HTTP 请求头名；省略时默认 Authorization。
	Header string `json:"header,omitempty"`
	// Prefix 是凭据前缀；省略时 Authorization 默认 "Bearer "，其余请求头默认空串。
	Prefix *string `json:"prefix,omitempty"`
}

type LocalSecretReference struct {
	Name string `json:"name"`
}
```

### 2. `AIBackend`（`aibackend.go`）

- `AIBackendSpec` 新增可选字段 `SecurityPolicy *UpstreamSecurityPolicy \`json:"securityPolicy,omitempty"\``。
- `AIBackendStatus.Conditions` 保留并由 Controller 维护 `ResolvedRefs` Condition。

### 3. 新增 `MCPBackend`（`backends.go`）

- 复数资源名：`mcpbackends`（含 `mcpbackends/status` 子资源），带 `+genclient`、`+resourceName=mcpbackends`。
- 结构：

```go
type MCPBackend struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   MCPBackendSpec   `json:"spec"`
	Status MCPBackendStatus `json:"status,omitempty"`
}

type MCPBackendSpec struct {
	DisplayName    string                  `json:"displayName,omitempty"`
	BackendRef     BackendReference        `json:"backendRef"`
	// Path 是上游 MCP 绝对路径；省略时默认 /mcp，显式空值无效，保留尾斜杠。
	Path           *string                 `json:"path,omitempty"`
	SecurityPolicy *UpstreamSecurityPolicy `json:"securityPolicy,omitempty"`
}

type MCPBackendStatus struct {
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}
```

- 默认值（`v1alpha1/defaults.go`）：`MCPBackend.Spec.Path == nil` 时默认设为 `"/mcp"`。

### 4. 精简 `MCPRoute`（`mcproute.go`）

`MCPBackendReference` 引用同命名空间的 MCPBackend，并配置对外工具名前缀和路由白名单。

```go
// MCPBackendReference 引用同一 Namespace 内的 MCPBackend。
type MCPBackendReference struct {
	Name       string   `json:"name"`
	ToolPrefix string   `json:"toolPrefix"`
	Tools      []string `json:"tools,omitempty"`
}
```

- 路由引用 1 到 16 个 MCPBackend，每个引用必填同路由内唯一的 `toolPrefix`。上游路径和认证由 MCPBackend 定义。

### 5. 移除 `BackendSecurityPolicy`

- 移除 `pkg/apis/gateway/backendsecuritypolicy.go`、`v1alpha1/backendsecuritypolicy.go`、`validation/backendsecuritypolicy.go`、`internal/apiserver/registry/gateway/backendsecuritypolicy/` 及对应生成客户端、Controller、Admin API 与控制台代码。

---

## 二、统一校验与请求头解析规则（`pkg/apis/gateway/validation`）

由 `ValidateUpstreamSecurityPolicy` 和 `ResolveUpstreamAPIKeyHeader` 提供单一事实来源，API Server、Controller、Admin API 探测共用：

### 1. 请求头与前缀默认值

| `header` 配置 | `prefix` 配置 | 实际注入请求头 | 实际注入值 |
| --- | --- | --- | --- |
| 省略 / `""` | 省略（`nil`） | `Authorization` | `Bearer <apiKey>` |
| `Authorization`（不区分大小写） | 省略（`nil`） | `Authorization` | `Bearer <apiKey>` |
| 省略 / `Authorization` | `""`（显式空串） | `Authorization` | `<apiKey>` |
| `X-API-Key` | 省略（`nil`） | `X-API-Key` | `<apiKey>` |
| `X-API-Key` | `"Token "` | `X-API-Key` | `Token <apiKey>` |

### 2. 安全校验约束

- `secretRef.name`：须满足 DNS Subdomain 命名规范。
- `header`：非空时须满足 RFC 7230 Token（`^[!#$%&'*+\-.^_\`|~0-9A-Za-z]{1,128}$`），且禁止配置以下逐跳、分帧、代理内部及 MCP 协议保留头（大小写不敏感）：
  - 精确禁止：`connection`、`content-length`、`cookie`、`forwarded`、`host`、`keep-alive`、`origin`、`proxy-authenticate`、`proxy-authorization`、`proxy-connection`、`te`、`trailer`、`transfer-encoding`、`upgrade`
  - 前缀禁止：`mcp-`、`x-ai-eg-`、`x-envoy-`、`x-forwarded-`、`x-ingate-`
- `prefix`：非空时最长 64 字节，仅允许可打印 ASCII（`0x20`–`0x7E`），禁止 CR/LF/NUL/Tab。

---

## 三、控制面、Delta ADS 与 AI Proxy 数据面

### 1. Data Plane Protobuf（`internal/pkg/rpc/proto/aidataplane/v1/resource.proto`）

`ModelTarget` 与 `MCPTarget` 统一携带三个认证字段及一致的 protovalidate CEL 约束：

- `authentication_ref`：空串表示匿名；非空时为 `authentication/<namespace>/<secretName>`。
- `authentication_header`：已默认化的 HTTP 请求头名；当且仅当 `authentication_ref != ""` 时必填（`max_len: 128`）。
- `authentication_prefix`：已默认化的前缀；当 `authentication_ref == ""` 时必须为空（`max_len: 64`）。

同一 `Secret` 被多个 `AIBackend` / `MCPBackend` 引用时，Controller 仅发布一份 `Authentication` 资源。

### 2. Controller 依赖图与状态回写

- `AIBackend`：`modelBackend` → `modelBackendBinding`（关联 `networkBackend` + 同空间 `credentialSecret`）。
- `MCPBackend`：`mcpBackend` → `mcpBackendBinding`（关联 `networkBackend` + 同空间 `credentialSecret`）。
- `MCPRoute`：通过 `mcpBackendBinding` 解析网络后端、上游 `path` 与上游认证配置；若引用的 `MCPBackend` 不存在、正在删除或其关联 `Backend` 不可用，保留路由匹配，仅将该目标标记为 `Unavailable`。调用该目标的工具返回 503。
- 状态回写（`ResolvedRefs` Condition，写入 `AIBackend.status.conditions` 与 `MCPBackend.status.conditions`）：
  - 若 `Backend` 缺失或正在删除：`Status=False`, `Reason=BackendNotFound`（当同时配置了无效凭据时，若 Secret 不存在/无效则优先报告 `SecretNotFound` / `InvalidSecret`，以便用户直接识别凭据异常）。
  - 若配置了 `securityPolicy` 但 `Secret` 不存在：`Status=False`, `Reason=SecretNotFound`。
  - 若 `Secret` 存在但非 `Opaque` 或 `data["apiKey"]` 非法：`Status=False`, `Reason=InvalidSecret`。
  - 全部有效：`Status=True`, `Reason=ResolvedRefs`。

### 3. AI Proxy 索引与注入

- `aiconfig` 的 `byAuthentication` 反向索引同时跟踪 `ModelRule` 与 `MCPRoute` 的 `authentication_ref`。
- `ModelBackend` 与 `MCPBackend` 统一私有持有 `authHeader`、`authPrefix`、`apiKey`，并通过 `ApplyAuthentication(header http.Header)` 注入出站请求头（`header.Set` 覆盖客户端同名头；客户端入站 `Authorization` 在转发前已被剥离）。
- 当 `authentication_ref != ""` 但对应 `Authentication` 资源缺失或被撤销时，对应候选标记为 `unavailable`，返回 503，绝不退化为匿名转发。

---

## 四、MySQL 投影、Admin API 与控制台

### 1. MySQL 查询投影（`00002_create_gateway_resources.sql`）

- `aibackends`：新增 `security_policy JSON NULL COMMENT '上游模型服务认证策略'`。
- 新增 `mcpbackends` 表：`id`、`namespace`、`name`、`display_name`、`backend_name`、`path`、`security_policy JSON NULL`、`version`、`created_at`、`updated_at`（唯一键 `(namespace, name)`）。
- `mcproutes`：将 `backend_name` 和 `backend_path` 改为 MCP 服务引用。当前投影使用 `backend_refs JSON NOT NULL` 保存有序引用，详见 [MCP 路由工具聚合与授权设计](mcp-route-aggregation.md)。
- 所有 `security_policy` 列仅保存认证元数据（`type`、`apiKey.secretName`、`header`、`prefix`），绝不存明文密钥。

### 2. Admin API（`api/admin/v1/`）

- 新增共享 proto `api/admin/v1/securitypolicy.proto`：定义 `UpstreamSecurityPolicy`、`UpstreamAPIKeyAuth`、`LocalSecretReference`、`UpstreamCredentialSummary`（`credential_name`、`credential_display_name`、`status`：`RESOLVED` / `INVALID_REF` / `PENDING`）。
- 新增 `api/admin/v1/mcpbackend.proto`（`MCPBackendService`）：
  - `POST/GET/PUT/DELETE /api/admin/v1/namespaces/{namespace}/mcp-backends[/{name}]`（`Get` / `List` 支持 `include_summary` 聚合网络后端与凭据摘要）。
  - `POST /api/admin/v1/namespaces/{namespace}/mcp-backends/{name}:discoverTools`：使用 `MCPBackend` 已绑定的网络后端、上游 `path` 与 `securityPolicy`（服务端调用 `Credential.ReadAPIKey`）实时探测上游工具目录。
- 更新 `api/admin/v1/aibackend.proto`：
  - `CreateAIBackendRequest` / `UpdateAIBackendRequest` / `AIBackend` 新增可选 `security_policy`。
  - `credential_summary` 改为共享 `UpstreamCredentialSummary`（移除 `policy_name` 与 `CONFLICTED`）。
  - `DiscoverAIBackendModels` 改用 `AIBackend.spec.securityPolicy` 及其 `header`/`prefix` 规则发起上游 `/models` 探测。
- 精简 `api/admin/v1/mcproute.proto`：
  - `MCPBackendReference` 仅保留 `name`（引用 `MCPBackend`）。
  - 移除 `MCPRouteService.DiscoverMCPTools`（统一收敛至 `MCPBackendService.DiscoverMCPBackendTools`）。
- 删除 `api/admin/v1/backendsecuritypolicy.proto` 及全套后端实现。

### 3. 控制台 UI（`web/console`）

- **「服务」页**：并列三个 Tab——`后端服务`（`backends`）、`模型服务`（`ai-backends`）、`MCP 服务`（`mcp-backends`）。
- **模型服务编辑器（`ModelServiceEditor`）**：移除全部 `BackendSecurityPolicy` 串联保存逻辑，直接把 `securityPolicy`（默认 `Authorization: Bearer` 或自定义请求头/前缀）随 `AIBackend` 一次提交；详情页继续展示凭据状态徽章与「获取模型列表」。
- **MCP 服务编辑器（`MCPServiceEditor`）与详情**：镜像模型服务编辑器，支持 URL 或已有网络后端、上游 MCP 路径、上游认证（无认证 / 已有凭据 / 新建凭据 + Bearer 或自定义头/前缀）；详情页展示网络地址、上游路径、凭据状态徽章与「获取工具列表」。
- **MCP 路由编辑器与授权（`MCPRouteFields` / `MCPRouteAccess`）**：直接选择或内联新建 `MCPBackend`；配置工具级授权时直接调用 `discoverMCPBackendTools(namespace, mcpBackendName)`。
- **「凭据」页**：移除「认证策略」页签及相关组件（`PolicyEditor.tsx` 等），仅保留 `服务凭据`、`TLS 证书`、`调用方`。

---

## 五、与历史 ADR 的关系

- 本设计演进并替代 [ADR 0018](../decisions/0018-upstream-api-key.md) 中通过独立 `BackendSecurityPolicy` 附着 `AIBackend` 的资源绑定方案；ADR 0018 中的原生 `core/v1 Secret` 存储加密、受保护 mTLS Delta ADS `Authentication` 独立资源分发、热更新与 Fail-Closed 运行机制全部继承并统一扩展至 `AIBackend` 与 `MCPBackend`。
