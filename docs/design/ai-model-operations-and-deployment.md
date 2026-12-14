# AI Proxy 操作、请求链与部署

- 状态：模型（OpenAI + Anthropic 原生及跨协议转换）、MCP、限流配额、Delta ADS 与上游 TLS 已实现。
- 更新日期：2026-12-14。
- 范围：统一 Go HTTP Proxy 的当前运行契约。

## 架构与职责

普通 HTTP 请求由 Envoy 直接转发；模型与 MCP 共用一个 Go AI Proxy 进程，但分别实现协议。
Envoy 与 Go 同机或同 Pod 部署，经两段不同的 Unix 域套接字（UDS）通信。
Controller 不在请求路径上，配置通过两路 Delta ADS 分别交给 Envoy 与 Go。

![配置流转](../diagrams/ai-current-config-flow.svg)

API Server/etcd 保存领域资源，PostgreSQL 提供异步管理查询。
Controller 使用 controller-runtime Informer 快照解析引用、附着与冲突，
Envoy 消费网络资源，Go 只消费 Entry、ModelRule、MCPRoute。
详见[增量设计](control-plane-incremental-design.md)与[编译资源契约](ai-compiled-config-contract.md)。

这是对参考项目责任分工的采用，不是照搬其请求拓扑。此前核对的 Agent Router 固定提交
`daa9f891a8afcb18576d4593ad18870d1d18abac` 中，模型走 ExtProc，MCP 走 HTTP Proxy；
Ingate 已确认将两者统一为 Go HTTP Proxy。上游版本、源码与采用差异集中维护在
[上游设计对照](ai-gateway-upstream-alignment.md)，本文不将旧资料当作最新官方能力。

## 模型操作

| 项目 | 当前契约 |
| --- | --- |
| 创建入口 | `POST /v1/chat/completions`、`POST /v1/responses`、`POST /v1/messages` |
| 列表入口 | `GET /v1/models`（支持 `Authorization: Bearer` 与 `x-api-key`） |
| 协议 | OpenAI 原生转发（`/v1/chat/completions`、`/v1/responses`）、Anthropic 原生转发（`/v1/messages`，兼容 Claude Code / Anthropic SDK），以及双向跨协议转换（`POST /v1/chat/completions` → Anthropic `POST <prefix>/messages` 与 `POST /v1/messages` → OpenAI `POST <prefix>/chat/completions`，均支持非流式与 SSE 流式、工具调用与思维链） |
| 选路字段 | 请求 JSON 顶层非空字符串 `model`，按原值匹配，不修剪或改变大小写 |
| 模型覆盖 | `modelNameOverride` 非空时覆盖顶层 `model`；空值保留原模型 |
| 上游路径 | 已默认化的 `schema.prefix`（OpenAI / Anthropic 默认 `/v1`）与 `chat/completions`、`responses` 或 `messages` 拼接 |
| 请求边界 | 显式正文大小上限、UTF-8 JSON 对象、精确字段名和重复顶层键检查；`/v1/messages` 支持 `x-api-key` 或 `Authorization: Bearer` 调用方认证，并透传 `anthropic-version`（缺省 `2023-06-01`）与 `anthropic-beta` |
| 响应 | 上游状态、允许转发的端到端 Header、普通正文与原始/转换后 SSE；`/v1/messages` 本地错误遵循 Anthropic 错误信封，OpenAI 入口遵循 OpenAI 错误信封 |
| 未注册操作 | 不自动代理 `/v1/*`、Responses GET/DELETE、查询、取消、后台任务或 WebSocket；不支持的操作/协议组合（如 `/v1/responses` → Anthropic）返回 400 `MODEL_OPERATION_UNSUPPORTED` |

schema.name 表示格式，不证明后端实现了所有操作；接入方须将规则配置到实际支持该操作的后端。
网关不校验完整 messages、input、工具或提供商扩展对象，也不执行响应中的工具调用。

Responses 的 background=true 在转发前拒绝；省略、null、false 保留原始字段。
previous_response_id、conversation 等状态引用原样交给后端，不承诺跨目标、账号或配置变更的亲和性。

### 模型列表

Envoy 只在有模型规则的 Listener/Host 上将 `GET /v1/models` 交给 AI Proxy。
AI Proxy 从该入口当前生效的 ADS 配置读取列表，一次请求只使用一份配置视图。
列表只包含显式配置的对外模型名。若 `coding` 转发到提供商的 `code-v2`，
列表的 `id` 为 `coding`。通配规则可处理请求，但无法从规则枚举模型名。

同名模型沿用调用时的路由优先级。命中的规则缺少可用的后端绑定或调用方无权访问时，
该名称从列表省略。匿名请求只看到公开模型。有效调用密钥还可看到该调用方获准访问的模型，
提供无效密钥返回 401。列表按 `id` 排序，空列表返回 `data: []`。
每个模型的 `created` 是命中路由的创建时间（Unix 秒），`owned_by` 为 `ingate`。
列表响应禁止缓存，生成列表期间不探测上游服务。

### 模型名映射示例

客户端请求 model=coding。ModelRoute 匹配 coding，引用 model-service AIBackend，
并设置 modelNameOverride=code-v2。AIBackend 选择 OpenAI 和 /v1，再引用 model-network Backend。
以下时序描述该示例的请求和响应，不代表图中的服务已部署：

![模型请求时序](../diagrams/ai-current-model-sequence.svg)

两处 Envoy 是同一个进程的不同职责。Go 先按原始 coding 选路，再将上游正文中的 model 改为 code-v2，
最终仍由 Envoy 选择端点。普通 HTTP 请求不进入此链。

### 代理包结构

[model.Proxy](../../internal/aiproxy/model/proxy.go) 统一承担可信入口解析、有界读取、不可变快照捕获、
模型选路、限流准入、固定出口转发、流式响应写回与访问日志记录；直接基于标准库 `net/http` 运行，不借 Context 传递可变状态。

协议线缆结构体与转换器采用单向分层解耦：

- [model/sse](../../internal/aiproxy/model/sse/splitter.go)：纯字节 SSE 帧切分与事件 data 提取原语；
- [model/schema/openai](../../internal/aiproxy/model/schema/openai/openai.go) 与 [model/schema/anthropic](../../internal/aiproxy/model/schema/anthropic/anthropic.go)：强类型线缆结构体、内容块联合体与错误信封；
- [model/translator](../../internal/aiproxy/model/translator/translator.go)：按 `(Operation, APISchemaName)` 分派的透传适配器（`openai_passthrough`、`anthropic_passthrough`）与双向跨协议翻译器（`chat_to_anthropic`、`messages_to_openai`），同协议透传基于 `RawMessage` 保留未知字段与数字精度。

## 首版 MCP：Streamable HTTP（2026-07-28）

MCP 入口使用 2026-07-28 Streamable HTTP。每条路由可关联 1 到 16 个 MCPBackend，每个引用必填同路由内唯一的 `toolPrefix`。
客户端使用 `<toolPrefix>__<upstreamToolName>`，扩容时保留已有前缀即可保留工具名及授权。网关应答服务发现和 ping，并发读取各目标的分页目录，按声明顺序合并成功结果。
工具调用返回上游 JSON 或 SSE。详见 [MCP 路由聚合设计](mcp-route-aggregation.md)。

请求经过 Envoy 的精确路径入口、入站 UDS、MCPProxyHandler、mcpproxy.Service，
再从固定出站 UDS 交给 Envoy。路径匹配保留尾斜杠，客户端查询参数不参与选路也不转发。
上游路径使用所选 MCPBackend 已默认化的固定路径。

Envoy 先匹配已注册的模型方法和路径，再匹配 MCP 精确路径。Go 只转发 MCP POST，
其他 HTTP 方法返回 405 和 Allow: POST。同路径只使用按来源排序后的首条路由。
同一个 Listener/Host 已启用模型路由时，MCP 路径与三个模型创建路径（`/v1/chat/completions`、`/v1/responses`、`/v1/messages`）完全重叠会阻止该批 AI 编译。
若共用 `/v1/models`，GET 返回模型列表，POST 交给 MCP。仅启用 MCP 的入口可使用上述三个路径。

### 信封与 Origin

[mcp/protocol.go](../../internal/aiproxy/mcp/protocol.go) 校验 JSON-RPC 信封，不解释工具参数：

- MCP-Protocol-Version 必须唯一且为所支持版本；请求中还须与 params._meta 的协议版本一致。
- 请求的 Mcp-Method 与 method 一致；tools/call、prompts/get 的 name 及 resources/read 的 uri
  与解码后的 Mcp-Name 一致。
- 通知只要求已支持的版本头，不新增方法与名称镜像要求。
- 拒绝批量、响应信封、重复已解释字段、非法 id 和非 UTF-8 JSON；id 保留原始字节。

协议版本不匹配使用 `-32022`，镜像字段不一致使用 `-32020`，未支持的 JSON-RPC 方法使用 `-32601`。
`tools/list` 同时应用路由白名单和调用方授权，每个上游目录页最多读取 1 MiB。目标全部不可用返回 503，发起的目录请求全部失败返回 502。
`tools/call` 同时还原正文中的 `params.name` 和 `Mcp-Name`。目标不可用或上游返回 5xx 时返回 503。

Origin 缺失时放行；存在时必须是单一合法来源，并与 Envoy 匹配后保留的外部 authority 同源。
公共 Listener 支持 HTTP 和 HTTPS。Envoy 按已匹配入口覆盖写入协议，由 AI Proxy 从受保护的 Unix 入口读取。
同源判断比较协议、主机与规范化端口。客户端提供的 Forwarded/X-Forwarded-* 不参与判断。

[mcp.Proxy](../../internal/aiproxy/mcp/proxy.go) 负责 Origin、方法、有界读取、不可变快照捕获、精确选路、
调用方鉴权与 JSON-RPC 错误写回；[mcp/catalog.go](../../internal/aiproxy/mcp/catalog.go) 与
[mcp/forward.go](../../internal/aiproxy/mcp/forward.go) 分别负责工具目录聚合与 `tools/call` 固定出口转发。未知参数 Header 可以透传，但移除逐跳 Header、
Authorization、Cookie、内部入口标记和 Envoy/Forwarded 控制字段。

### 控制台连接测试和工具试运行

在「路由 → MCP」的详情页选择网关入口，查看可复制的服务地址。点击「测试连接」时，
控制台用官方 MCP TypeScript SDK 从该入口发送 `server/discover`。SDK 通过 `tools/list` 读取网关目录，详情每页展示 10 个工具。
工具由后端声明。只有用户明确提交参数时，控制台才发送 `tools/call`。受保护的路由需要填写本次试调使用的调用密钥。
切换入口或修改试调密钥会清除工具列表和测试结果。路由的鉴权模式及授权名单在编辑页配置。

在编辑页选择「指定工具」时，控制台自动读取所选服务的目录，管理员可搜索勾选、刷新或手动补充工具名。
管理 API 使用已保存的 MCPBackend 及其网络 Backend 发起服务发现与 `tools/list`，读取上游各页并返回工具原名。
部署须允许 Admin API 访问这些 Backend 端点。探测只发送 MCP 发现和工具列表请求，使用 Backend TLS 配置校验服务器身份，拒绝重定向。

部署时让控制台与用于在线测试的 MCP 入口共用浏览器源。开发环境通过 Vite 转发到
本机 Envoy 的 HTTP 入口。浏览器不携带管理会话，Envoy 与 AI Proxy 继续执行已有协议校验。
连接测试结果属于当前页面，不写入路由状态。外部客户端仍按对应 Listener 的公开地址接入。

## 可信入口与受限出口

Envoy 公共入口匹配 Listener/Host 后，覆盖写入内部协议、端口和 Host 标识；
AI Proxy 只在受保护 UDS 上使用这些值。标识用于定位入口，不替代客户端认证。

模型与 MCP 精确入口排在该 Host 的普通 HTTP 路由之前。删除模型或 MCP 路由会撤销相应入口，
其后请求可能重新匹配已有普通 HTTP 路由，不提供永久路径封禁。

[newEnvoyClient](../../internal/aiproxy/server.go) 返回原生 HTTP Client：
只拨指定 UDS，不读取环境代理，不跟随重定向，不自动解压，不做 TCP 或提供商直连回退。
Service 从已选目标构造请求，不采用客户端 URL、查询参数或 Host；模型只保留 Accept。
选中目标后，按已捕获视图中的认证绑定注入提供商 Bearer 凭据，客户端密钥或 Cookie 不参与上游认证。

Go 写入绑定模型协议和网络身份的 target Header，Envoy 用精确 Header 与 POST 匹配静态 Cluster，
不使用客户端可任意选择 Cluster 的 cluster_header。转发上游前移除目标 Header，
根据选中端点重写模型/MCP 上游 Host。未知或撤销目标拒绝；出口 Listener 已撤销时连接也可能失败，
不能保证始终得到统一的 503。

## 响应、取消与配置更新

[响应写回](../../internal/aiproxy/model/proxy.go)（以及 MCP 侧的 [mcp/forward.go](../../internal/aiproxy/mcp/forward.go)）接管并最终关闭上游 Body，
复制状态与端到端 Header，移除逐跳字段，流式复制正文，读取到 EOF 后交付 Trailer。
SSE 和未知长度响应先刷新响应头，再逐段刷新，不缓存完整流。

响应开始后的读取、写入或 Flush 失败，通过 net/http.ErrAbortHandler 中断连接，
不能追加错误 JSON。后续增加 panic 恢复中间件时，必须保留这个原生中断约定。
不转发中间 1xx，拒绝非预期 101，不声称实现通用 ReverseProxy 的全部能力。

本地模型错误使用 OpenAI 形状的 error envelope，cause 与 metadata 不序列化；
本地 MCP 错误使用 JSON-RPC 2.0。上游错误响应不经过本地错误编码。

每次请求只 Capture 一份不可变配置。更新不会修改已捕获视图，新请求使用新视图。
两路 Delta ADS 分别传播，不比较每请求整份 revision，不提供跨代理原子提交。
传播窗口可暂时失败。已捕获规则的请求到达 Envoy 时，使用 Envoy 当时生效的端点和 TLS 配置。

客户端取消沿请求 Context 传给原生 Client。普通测试覆盖本地链路取消，但真实 Envoy 到上游
的取消效果仍需验收。代码关闭了模型 Route 的整体请求超时和 Go 整体请求超时，
不代表 Envoy 其他空闲、连接或部署超时全部关闭。

## 模型访问日志

AI Proxy 在模型请求处理结束时写一条 `model request` 结构化日志。
`operation` 是注册的 API 路径，`listener_port` 和 `entry` 来自可信入口，
`latency` 是包含正文读取、代理和响应写回的耗时，单位是秒。
收到上游响应后，`route` 记录命中的编译规则标识，`consumer` 记录通过授权的调用方标识。
匿名请求的 `consumer` 为空。模型列表涉及多条路由，`route` 和 `consumer` 为空。
入口校验失败时，`listener_port` 为 0，`entry` 为空。

`code` 记录准备写出的 HTTP 状态，`reason` 记录本地错误原因。
如果 SSE 已开始后断开，日志可以是 `code=200`、`interrupted=true`、`reason=RESPONSE_INTERRUPTED`。
正常完成、4xx 和客户端取消按 `debug` 记录，5xx 以及客户端未取消时的响应中断按 `error` 记录。
访问日志不写请求正文、查询参数、调用密钥、上游凭据或底层错误内容。

将 AI Proxy 的 `log.level` 设为 `debug` 后，`input_tokens` 和 `output_tokens` 记录上游明确报告的用量。
普通 JSON 响应从 `usage` 读取。Chat Completions 流式响应读取最终用量块，Responses 流式响应读取终止事件中的 `response.usage`。
代理保留调用方的 `stream_options`。调用 Chat Completions 时可用 `stream_options.include_usage=true` 请求上游发送用量块。
Handler 在写回响应时读取用量，Server 随访问日志一起输出。单个 JSON 正文或 SSE 事件的用量采集上限是 1 MiB。
上游未报告完整用量、响应格式不支持观察、超过上限或未开启 `debug` 时，日志中的两个字段为 `null`，表示用量未知。

## 部署与生命周期

Ingate API Server 不具备 Pod 调度、kubelet 文件投射或 sidecar 注入能力。
由外部部署系统共同运行 Envoy 与 Go；Controller 中的 socket 配置是数据面主机路径，
不是 Controller 本机要连接的文件。

组合根 [Run](../../internal/aiproxy/app.go) 严格加载 protobuf 启动配置，创建日志、ADS 连接、
xDS 客户端、受限目录下的 Unix Listener 与标准库 `net/http.Server`。
HTTP 停止接收并按显式 shutdown_timeout 有界排空后，取消并等待 Loader，
再关闭空闲出站连接、发现连接和日志。超时可能中断仍在进行的 SSE。

入口和出口 Socket 的权限为 `0660`。Go 与 Envoy 可以使用不同用户，通过同一受信任的工作组访问 Socket。
部署侧负责限制 Socket 目录及祖先目录的写权限，并确保新建 Socket 继承预期的组。
Go 入口先取得独占锁，再探测已有 Socket。连接被拒绝时清除残留 Socket。

启动示例和依赖顺序见[初始化说明](../control-plane-initialization.md)。
ADS 可显式配置 mTLS 与证书 SAN 订阅授权，配置示例见[初始化说明](../control-plane-initialization.md#ads-mtls)。
省略配置时为无敏感资源的开发通道。Manager 仅支持单副本，同组可以有多个数据面副本。

## 上游 TLS 的运行前提

Backend 的可选 tls 已贯通资源、管理 API、查询投影、Controller 与 Envoy Cluster。
当前只支持显式 DNS SNI、系统 CA 和同身份 DNS SAN 验证；不支持私有 CA、mTLS 或跳过校验。

Envoy 读取固定系统 bundle `/etc/ssl/certs/ca-certificates.crt`，不是读取 Go 或 Controller 的证书池；
部署须提供该路径。Go 到 Envoy 仍为 UDS HTTP，TLS 只发生在 Envoy 到后端之间。
上游端口必须显式配置，不自动改为 443；普通 HTTP Host 不因 SNI 自动改写。

完整更新主动省略 tls 可以恢复明文期望；证书或连接失败不会触发明文重试。
入口 HTTPS 独立配置，见 [0020](../decisions/0020-gateway-https.md)。上游 CA 文件、实际握手、错名/不受信任证书拒绝
及旧连接行为，仍需真实 Envoy 环境验收。

## 验证与未实现范围

现有普通测试包含本地 HTTP/UDS、JSON/SSE、首帧、取消、公开错误、目标隔离、
Origin/信封反例、配置更新与在途视图、原生 ADS 订阅/删除/重连和编译发布恢复。
这些测试可以验证受控输入下的本地契约，不等于运行了真实 Envoy 或模型提供商。

原生 Secret 与 BackendSecurityPolicy 存储已按 [0018](../decisions/0018-upstream-api-key.md) 接入。
提供商 Bearer 密钥已接通原生 Secret、Policy、独立认证资源、注入、轮转及凭据管理 API；
策略绑定管理接口、凭据管理与策略绑定界面已接入。
模型路由多上游高可用已接入：单条 `ModelRoute` 规则支持 1..8 个 `AIBackendReference`（含同优先级相对权重 `weight` 与故障降级层级 `priority`），AI Proxy 在首字节写出前对 `429 / 5xx / 网络故障` 自动按优先级与权重切换下一个候选（支持跨协议翻译与模型名重写），对 `429`（遵循 `Retry-After`）与连续 `5xx` 施加短时被动冷却，并通过 `X-Ingate-Fallback` / `X-Ingate-Attempts` 响应头与 ALS / ClickHouse `fallback` / `attempt_count` 字段提供调用方和控制台双侧观测。

尚未实现完整 Responses API、完整 MCP 会话、配置分块、ADS 自动证书管理及控制面高可用。
