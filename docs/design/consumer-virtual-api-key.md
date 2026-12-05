# 下游消费方鉴权（Virtual API Key）设计文档

- **状态**：待评审（设计草案，尚未编码）
- **适用范围**：Ingate 模型代理入口（`POST /v1/chat/completions`、`POST /v1/responses`）
- **关联文档**：[0018 上游 API Key 管理](../decisions/0018-upstream-api-key.md)、[控制面增量编译与配置分发](control-plane-incremental-design.md)、[AI 编译配置契约](ai-compiled-config-contract.md)

---

## 1. 背景与设计目标

当前 Ingate 已打通「上游 API Key 托管」（`BackendSecurityPolicy` + `Secret` + mTLS Delta ADS），解决了**网关到上游厂商（DeepSeek / OpenAI）**的密钥隐藏与轮转问题。但网关入口（如 `:8080` / `:18088`）目前对下游调用方完全匿名放行——任何能访问入口的客户端都可以直接消耗托管的上游付费额度。

本设计为 Ingate 增加**下游消费方虚拟 API Key（`ConsumerKey`）鉴权能力**，目标如下：

1. **防裸奔**：按 `ModelRoute` 粒度开启下游调用方鉴权；开启后未携带有效虚拟 Key 的请求在数据面直接返回 `401 Unauthorized`，绝不转发至上游。
2. **最小权限与隔离**：支持为每把虚拟 Key 配置**允许访问的模型白名单**与**过期时间**，并严格遵守 Ingate 的 **Namespace 隔离边界**（`team-a` 的虚拟 Key 只能访问 `team-a` 的 `ModelRoute`）。
3. **零明文落盘**：虚拟 Key 由服务端安全随机生成，**仅在创建响应中返回一次明文**；etcd、MySQL、Delta ADS、AI Proxy 内存和日志中均只保存不可逆 `SHA-256` 哈希与展示前缀。
4. **Envoy 零重载**：虚拟 Key 的签发、修改、禁用、吊销只通过现有受保护 Delta ADS 增量下发给 `AI Proxy`，**不触发 Envoy 配置变更与连接抖动**。
5. **平滑兼容**：已有 `ModelRoute` 默认不开启下游鉴权（保持匿名兼容），同时不引入新的“策略中间层”增加控制台心智负担。

---

## 2. 总体架构与资源关系

### 2.1 上下游双端密钥分离模型

Ingate 在数据面将**下游调用方身份**与**上游厂商凭据**彻底解耦：

```mermaid
flowchart LR
    Client["业务应用 / OpenAI SDK (Bearer 虚拟 Key)"]
    EnvoyIn["Envoy 入口 (listener/8080)"]
    AIProxy["AI Proxy (验虚拟 Key · 验模型白名单 · 换真实上游 Key)"]
    EnvoyOut["Envoy 出口 (ai/egress · TLS/SNI)"]
    Upstream["上游提供商 (DeepSeek / OpenAI)"]

    Client -->|"HTTP / SSE (虚拟 Key)"| EnvoyIn
    EnvoyIn -->|"UDS ingress.sock (可信入口标识)"| AIProxy
    AIProxy -->|"UDS egress.sock (真实上游 Key)"| EnvoyOut
    EnvoyOut -->|"HTTPS (System CA)"| Upstream
```

### 2.2 声明式资源关系图

所有对象均归属显式 `Namespace`，严格禁止跨空间引用：

```mermaid
erDiagram
    NAMESPACE ||--o{ GATEWAY : "contains"
    NAMESPACE ||--o{ MODEL_ROUTE : "contains"
    NAMESPACE ||--o{ CONSUMER_KEY : "contains"
    NAMESPACE ||--o{ AI_BACKEND : "contains"
    NAMESPACE ||--o{ BACKEND : "contains"
    NAMESPACE ||--o{ BACKEND_SECURITY_POLICY : "contains"
    NAMESPACE ||--o{ SECRET : "contains"

    GATEWAY ||--o{ MODEL_ROUTE : "parentRefs"
    MODEL_ROUTE }o--|| AI_BACKEND : "rules.backendRefs"
    MODEL_ROUTE }o..o{ CONSUMER_KEY : "authentication.mode=Required 时按同空间校验"
    AI_BACKEND }o--|| BACKEND : "backendRef"
    BACKEND_SECURITY_POLICY }o--o{ AI_BACKEND : "targetRefs（上游认证）"
    BACKEND_SECURITY_POLICY }o--|| SECRET : "apiKey.secretRef（上游真实 Key）"
```

**关键设计取舍**：
- **鉴权开关直接挂在 `ModelRoute` 上**（`spec.authentication.mode: None | Required`），而不另造 `ClientAuthPolicy` CRD：
  - 优点：少一层 `targetRefs` 间接绑定，避免出现“策略冲突 / 引用缺失”等额外状态负担，控制台在编辑模型路由时只需一个开关。
  - 若未来需要按 Gateway 全局强制鉴权或按路由绑定消费方分组，可平滑在 `ModelRoute.spec.authentication` 扩展字段（如 `allowedKeyNames` / `groups`），无需推翻现有模型。
- **`ConsumerKey` 使用独立声明式资源（`gateway.ingate.io/v1alpha1`）而非 `core/v1.Secret`**：
  - `ConsumerKey` **不存储任何明文密钥**（仅存 `SHA-256` 哈希），不属于需要 KMS 加密的 Secret；
  - 可复用 `pkg/apis/gateway/validation` 强校验 `keyHash`、`allowedModels`、`expiresAt` 与不可变约束。

---

## 3. 控制流（配置写入 → 增量编译 → 实时下发）

```mermaid
flowchart TD
    subgraph Management["管理面"]
        Console["Web 控制台"]
        AdminAPI["Admin API (生成 256-bit 随机 Key · 计算 SHA-256)"]
    end

    subgraph ControlPlane["控制面"]
        APIServer["API Server / etcd (仅存 keyHash 与元数据)"]
        Controller["Controller Manager / krt (仅编译 enabled=true 且未删除的 Key)"]
        Projection["MySQL 投影 (仅同步 ModelRoute.auth_mode)"]
    end

    subgraph Discovery["受保护 Delta ADS (mTLS)"]
        ADS["xDS Server (aidataplane.v1.Resource · 仅授权 AI Proxy)"]
    end

    subgraph DataPlane["数据面"]
        Loader["AI Proxy aiconfig.Loader (不可变 Config · namespace→sha256 索引)"]
        Envoy["Envoy (不感知 ConsumerKey · 零重载)"]
    end

    Console -->|"POST /consumer-keys"| AdminAPI
    AdminAPI -.->|"Create 响应一次性返回明文"| Console
    AdminAPI -->|"写入 keyHash / keyPrefix / 规则"| APIServer

    APIServer -->|"Informer Watch"| Controller
    APIServer -->|"Informer Watch"| Projection
    Controller -->|"增量发布 ConsumerKey 与 ModelRule"| ADS
    ADS -->|"Delta ADS 推送"| Loader
    APIServer -.->|"Envoy 只订阅 LDS/RDS/CDS/EDS"| Envoy
```

### 控制流关键性质

1. **为什么 `ConsumerKey` 不建 MySQL 投影表？**
   - 与已有的 `Credential`、`BackendSecurityPolicy` 保持一致：`Admin API` 直接通过 API Server 原生 `Limit/Continue` 游标读取 `ConsumerKey`。
   - 好处：**读己之写强一致**（点击禁用或吊销后刷新列表立刻看到最新状态，无需等待异步投影），且零额外 MySQL 表迁移。
   - `ModelRoute` 已有 MySQL 投影表，只需新增一列 `auth_mode VARCHAR(32) NOT NULL DEFAULT ''`（增量迁移 `00003`）。
2. **为什么不依赖 Controller 定时扫描过期 Key？**
   - `Controller` 过滤 `enabled == false` 或正在删除（`DeletionTimestamp != nil`）的 `ConsumerKey`，不向数据面下发；
   - 对设置了 `expiresAt` 的 Key，`Controller` 将 `expires_at` 原样下发到 `AI Proxy`，由 `AI Proxy` 在每次请求时用本地 UTC 时钟实时判断 `now >= expires_at`，实现**秒级精准过期**，避免 Controller 定时轮询和时钟重编译抖动。

---

## 4. 数据流（请求处理时序与鉴权决策）

### 4.1 完整请求时序图

```mermaid
sequenceDiagram
    autonumber
    participant Client as 业务应用 / SDK
    participant EnvoyIn as Envoy (listener/8080)
    participant Proxy as AI Proxy (Go)
    participant EnvoyOut as Envoy (ai/egress)
    participant Provider as 上游提供商 (DeepSeek/OpenAI)

    Client->>EnvoyIn: POST /v1/chat/completions 或 /v1/responses (Bearer 虚拟 Key)
    EnvoyIn->>Proxy: 经 UDS ingress.sock 转发并注入可信入口 (port, host_name)

    Note over Proxy: 一次捕获不可变快照 config := loader.Capture()，有界读取请求体并解析 model

    Proxy->>Proxy: ResolveModel(port, hostName, model)

    alt 无匹配 ModelRoute
        Proxy-->>Client: 404 Not Found (model not found)
    else 命中路由且 require_consumer_auth == true
        Proxy->>Proxy: 提取 Bearer Token 并计算 SHA-256，查同 Namespace 有效 Key
        alt 缺失 / 格式错误 / 未命中 / 已过期
            Proxy-->>Client: 401 Unauthorized (WWW-Authenticate: Bearer)
        else 命中 Key 但 model 不在 allowed_models
            Proxy-->>Client: 403 Forbidden (model not allowed)
        else 鉴权与模型授权均通过
            alt 目标后端不可用 (unavailable)
                Proxy-->>Client: 503 Service Unavailable
            else 后端可用
                Note over Proxy: 构造全新出站 Request（不复制客户端 Authorization），改写 model 并注入上游真实 Key
                Proxy->>EnvoyOut: 经 UDS egress.sock 发送到目标 TargetName
                EnvoyOut->>Provider: HTTPS (V4_PREFERRED + System CA + SNI，Bearer 上游 Key)
                Provider-->>EnvoyOut: 200 OK (JSON 或 text/event-stream)
                EnvoyOut-->>Proxy: 流式回传响应
                Proxy-->>Client: 200 OK (流式写回，零缓冲)
            end
        end
    else 命中路由且 require_consumer_auth == false
        Note over Proxy: 按现有匿名链路直接检查后端并转发
        Proxy->>EnvoyOut: 注入上游真实 Key 并转发
        EnvoyOut->>Provider: HTTPS 转发
        Provider-->>Client: 200 OK
    end
```

### 4.2 数据面鉴权决策树

```mermaid
flowchart TD
    Start["收到模型请求 (可信 port · host_name · 有界 Body)"] --> Parse["解析顶层 model 字段"]
    Parse -->|"JSON 非法或缺少 model"| E400["400 Bad Request"]
    Parse -->|"解析成功"| Match["按优先级匹配 ModelRule (Exact 优先 → 创建时间 → 名称)"]

    Match -->|"无匹配规则"| E404["404 Not Found"]
    Match -->|"命中规则"| NeedAuth{"规则开启下游鉴权？ (require_consumer_auth)"}

    NeedAuth -->|"否 (None)"| CheckBackend
    NeedAuth -->|"是 (Required)"| Extract["解析单个 Authorization: Bearer token"]

    Extract -->|"缺失 / 多头 / 非 Bearer"| E401["401 Unauthorized (WWW-Authenticate: Bearer)"]
    Extract -->|"提取到 token"| HashLookup["计算 SHA-256 查同 Namespace 的 ConsumerKey"]

    HashLookup -->|"未命中或已过期"| E401
    HashLookup -->|"命中有效 Key"| CheckModel{"allowed_models 为空或包含请求 model？"}

    CheckModel -->|"否"| E403["403 Forbidden"]
    CheckModel -->|"是"| CheckBackend{"目标后端可用？"}

    CheckBackend -->|"unavailable 或缺上游凭据"| E503["503 Service Unavailable"]
    CheckBackend -->|"可用"| Forward["新建出站请求 (剥离客户端 Auth · 覆盖 model · 注入上游 Key)"]
```

**顺序设计的安全考量**：
1. **先鉴权再判 `503 unavailable`**：即使路由指向的 `AIBackend` 或上游 `Secret` 暂时故障，未认证请求也只收到 `401`，避免向未授权调用方暴露内部后端健康状态。
2. **模型白名单校验针对客户端请求的原始 `model` 名**（覆盖前）：业务方按对外公开的模型名（如 `deepseek-test`）申请授权，管理员切换底层 `modelNameOverride`（如从 `deepseek-chat` 切到 `deepseek-flash`）时无需修改所有消费方 Key 的白名单。
3. **统一 401 提示语**：不存在、跨空间、已禁用、已过期均返回相同错误码与安全提示文本（`"invalid or expired API key"`），避免枚举有效 Key。

---

## 5. 虚拟 Key 生命周期与状态机

```mermaid
stateDiagram-v2
    [*] --> Active : Admin API Create (仅响应返回一次明文，落盘只存 SHA-256)

    Active --> Disabled : Update enabled=false (Controller 从 ADS 摘除，立即 401)
    Disabled --> Active : Update enabled=true (Controller 重新下发 ADS)

    Active --> Expired : 当前 UTC 时间达到 expiresAt (AI Proxy 实时 401)
    Expired --> Active : Update 延长或清空 expiresAt

    Active --> Revoked : Delete ConsumerKey (永久删除并摘除 ADS)
    Disabled --> Revoked : Delete ConsumerKey
    Expired --> Revoked : Delete ConsumerKey
    Revoked --> [*]
```

**轮转（零停机）策略**：
- `spec.keyHash` 与 `spec.keyPrefix` 创建后**不可变（Immutable）**；
- 业务方需要轮转 Key 时，管理员签发一把新 `ConsumerKey` → 业务方切到新 Key → 管理员禁用观察或删除旧 `ConsumerKey`，全程平滑零中断。

---

## 6. 核心数据契约设计

### 6.1 声明式 API（`pkg/apis/gateway/v1alpha1`）

#### 新增 `ConsumerKey`

```yaml
apiVersion: gateway.ingate.io/v1alpha1
kind: ConsumerKey
metadata:
  name: consumerkey-8k3p9w2m4x7v6n1q
  namespace: dev
spec:
  displayName: "客服助手生产密钥"
  keyPrefix: "sk-ig-a8f3k2"
  keyHash: "sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
  enabled: true
  allowedModels:
    - "deepseek-test"
  expiresAt: "2027-01-01T00:00:00Z"
```

| 字段 | 约束 | 可编辑性 | 说明 |
| --- | --- | --- | --- |
| `displayName` | 可选，≤ 128 字符 | 可改 | 展示名，允许重复 |
| `keyPrefix` | 必填，`^sk-ig-[A-Za-z0-9_-]{6}$` | **不可变** | 列表辨认前缀，不含足够熵还原明文 |
| `keyHash` | 必填，`^sha256:[0-9a-f]{64}$` | **不可变** | 完整虚拟 Key 原文的 SHA-256 摘要 |
| `enabled` | bool（默认 `true`） | 可改 | 禁用后立即从数据面摘除 |
| `allowedModels` | 可选，元素非空且去重，≤ 128 项 | 可改 | 空列表表示允许同空间全部受保护模型 |
| `expiresAt` | 可选，RFC3339 时间戳 | 可改 | 空表示永不过期 |

#### 扩展 `ModelRoute`

```yaml
apiVersion: gateway.ingate.io/v1alpha1
kind: ModelRoute
metadata:
  name: modelroute-xxxx
  namespace: dev
spec:
  displayName: "DeepSeek 路由"
  authentication:
    mode: Required # None（默认）| Required
  parentRefs:
    - name: gateway-xxxx
      sectionName: http
  rules:
    - matches:
        - headers:
            - name: x-ai-eg-model
              type: Exact
              value: deepseek-test
      backendRefs:
        - name: aibackend-xxxx
          modelNameOverride: deepseek-chat
```

### 6.2 AI 数据面编译契约（`api/aidataplane/v1/resource.proto`）

- `Resource.payload` 新增 `ConsumerKey consumer_key = 6;`（资源名格式：`consumer-key/<namespace>/<name>`）：
  - `namespace`、`name`、`key_hash`（64 位小写 hex）、`allowed_models`、`expires_at`。
- `ModelRule` 新增 `bool require_consumer_auth = 7;`。

### 6.3 Admin API 契约（`api/admin/v1/consumerkey.proto`）

| RPC / HTTP 路径 | 说明 |
| --- | --- |
| `POST /api/admin/v1/namespaces/{namespace}/consumer-keys` | 服务端生成 `sk-ig-<43位base64url>`（256-bit 熵），保存 `keyHash`；响应返回 `key` 元数据 + **一次性 `plaintext_key`** |
| `GET /api/admin/v1/namespaces/{namespace}/consumer-keys` | 原生 `page_size` / `page_token` 游标分页，只返回元数据与 `key_prefix`，绝不返回明文或哈希 |
| `GET /api/admin/v1/namespaces/{namespace}/consumer-keys/{name}` | 返回元数据（含 `version`） |
| `PUT /api/admin/v1/namespaces/{namespace}/consumer-keys/{name}` | 需带 `version` 乐观锁；可改 `display_name`、`enabled`、`allowed_models`、`expires_at` |
| `DELETE /api/admin/v1/namespaces/{namespace}/consumer-keys/{name}` | 吊销并永久删除 |

> `plaintext_key` 字段**仅存在于 `CreateConsumerKeyReply`**，其余任何 `ConsumerKey` 响应消息定义中均不包含该字段，在类型层面杜绝误返明文。

---

## 7. 安全边界与防泄漏清单

| 风险点 | 防护设计 |
| --- | --- |
| 密钥原文持久化泄露 | `Admin API` 生成后只落盘 `SHA-256(key)`；etcd / MySQL / ADS / AI Proxy 内存均无明文 |
| 暴力穷举哈希 | 密钥由 `crypto/rand` 生成 32 字节（256-bit）高熵随机数，不可字典破解；前 6 位随机字符作为展示前缀后仍保留 >220-bit 秘密熵 |
| 客户端虚拟 Key 泄露给上游 | `modelproxy.newModelRequest` 新建干净出站 `http.Request`，不复制入站 `Authorization` Header |
| 上游真实 Key 泄露给客户端 | 仅在 `ApplyAuthentication` 注入出站请求，任何错误路径与响应头不透出上游凭据 |
| 跨 Namespace 越权调用 | `aiconfig` 按 `namespace -> keyHash` 两层索引查找；`ModelRoute` 的 `Origin.Namespace` 决定鉴权域 |
| 并发请求中配置撕裂 | `aiconfig.Loader.Capture()` 单次原子捕获不可变 `Config`（同时包含路由、消费方 Key 与上游凭据） |
| 错误信息枚举 Key | 未命中 / 跨空间 / 已禁用 / 已过期均返回一致的 `401 Unauthorized` |

---

## 8. 控制台交互设计

保持现有 4 项左侧导航（**网关 / 路由 / 服务 / 凭据**），不膨胀顶层菜单：

1. **凭据页**增加两个清晰页签：
   - **上游凭据**（已有：管理 DeepSeek / OpenAI 等厂商 API Key）
   - **调用密钥**（新增：管理签发给业务方的虚拟 Key）
     - 列表展示：名称、密钥前缀（如 `sk-ig-a8f3k2••••`）、状态（启用 / 已禁用 / 已过期）、模型权限（全部模型 / 指定模型）、过期时间、操作（详情 / 编辑 / 启停 / 删除）。
     - 编辑已有密钥时，默认直接列出授权模型。点击「更改模型权限」展开选择，保存后应用修改。
     - **新建弹窗/抽屉**：填写名称、可选允许模型、可选过期时间 → 保存成功后弹出**一次性密钥展示卡片**（明确提示“此密钥仅显示一次，关闭后无法再次查看”，提供一键复制按钮）。
2. **模型路由编辑器 & 详情抽屉**：
   - 编辑器的「访问权限」提供「要求调用密钥」开关，默认公开访问。打开开关并填写对外模型名后，可直接配置密钥。提交授权或签发只保存密钥，路由改动由编辑器的保存操作提交。
   - 授权已有密钥时，选择密钥及本路由的对外模型。提交时读取密钥最新版本并追加所选模型，保留已有范围、启停和过期配置。已有全部模型授权时保持原范围。版本冲突交由操作者重新确认。
   - 编辑器在模型映射区提示同一网关监听入口的精确模型名重叠，列出其他路由及冲突模型。相同精确模型名的路由仍按数据面优先级排序。
   - 详情的「访问权限」展示鉴权状态。已开启鉴权时，按当前配置列出有效密钥，分别展示全部受保护模型授权和对外模型名授权。
   - 可从编辑器或详情为当前模型生成密钥，按具名模型预选授权范围；通配规则使用实际请求模型名。签发后展示一次明文，再返回原页面刷新权限。
   - 调用密钥详情可查看并打开授权涉及的路由。授权按同一命名空间内的对外模型名匹配，同名模型可能由多条受保护路由暴露。
   - 详情抽屉的 **`curl` 调用示例**在路由开启鉴权时自动附加 `-H 'Authorization: Bearer <YOUR_VIRTUAL_KEY>'`。

---

## 9. 分阶段实施与验证计划

| 阶段 | 范围 | 核心验证 |
| --- | --- | --- |
| **阶段 1** | `pkg/apis/gateway`（`ConsumerKey` 类型、`ModelRoute.spec.authentication`、校验/默认值/转换/生成客户端）+ `internal/apiserver`（etcd Registry 与不可变约束） | 单元测试 + `go test -tags=integration ./internal/apiserver`（含不可变字段修改拒绝） |
| **阶段 2** | `api/aidataplane/v1` + `internal/controllermanager`（`krt` 增量编译 `ConsumerKey` 与 `ModelRule.require_consumer_auth`、禁用过滤与 Delta ADS 发布） | 增量编译单测 + ADS mTLS 订阅授权测试（验证 Envoy 无法订阅） |
| **阶段 3** | `internal/aiproxy`（`aiconfig` 哈希索引、`modelproxy` & `handler` 鉴权/401/403 决策与错误编码） | 匿名/401/403/过期/跨空间拒绝/模型白名单/200 换 Key 单测 + `-race` 并发测试 |
| **阶段 4** | `api/admin/v1` + `internal/adminapi`（`ConsumerKeyService`、`ModelRoute` `auth_mode` MySQL 迁移与投影） | 仓储/服务/HTTP/gRPC 契约单测（验证仅 Create 返回明文、版本冲突 409、鉴权拦截） |
| **阶段 5** | `web/console`（凭据页「调用密钥」页签、一次性复制卡片、模型路由鉴权开关与 `curl` 联动）+ 全链路实机联调 | 前端单测/构建 + 本地真实 Envoy/AI Proxy/DeepSeek 验证 401/403/200/禁用即时生效与零密钥泄露 |

---

## 10. 明确的非目标（首版不做）

- 不包含 `HTTPRoute` / `MCPRoute` 的下游 API Key 鉴权（后续可复用同一 `ConsumerKey` 模型平滑扩展）。
- 不包含按 Key 的 RPM/TPM 限流、Token 计费统计与额度熔断（本设计预留了 `ConsumerKey` 身份标识，后续观测与限流直接挂接在已认证的 `ConsumerKey` 身份之上）。
- 不包含 OAuth / JWT / 多租户 RBAC 用户体系。
