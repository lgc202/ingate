# 0018 上游 API Key 管理

> 当前编译、目标身份和 ADS 证书重读方式见[控制面增量设计](../design/control-plane-incremental-design.md)。下文保留原决策记录。

- 状态为已接受，2026-11-13 用户确认方案并授权分阶段实现。
- 已实现原生 Secret、BackendSecurityPolicy、标准存储加密接入与 API Server 权限链。
- 已实现受保护 Delta ADS、认证资源编译、请求注入与管理界面，本地模拟模型链路已验证。
- 真实提供商调用与生产委托授权部署仍待验收，各阶段验证范围见下文。

## 资源关系

ModelRoute 引用 AIBackend，AIBackend 引用网络 Backend。
BackendSecurityPolicy 使用 targetRefs 附着同 Namespace 的 AIBackend，
APIKey 认证使用同 Namespace 的 Secret，固定读取 data.apiKey。
Secret 直接采用 Kubernetes core/v1 类型及官方 Registry，不另建凭据数据模型。

Policy 使用 gateway.ingate.io/v1alpha1，包含 Spec、Conditions 和 status 子资源。
Spec 声明 targetRefs、type 与 apiKey.secretRef。首版只支持 APIKey，
targetRefs 的 group 固定为 gateway.ingate.io，kind 固定为 AIBackend，
引用不包含 namespace。一个 Policy 可以引用多个 AIBackend，列表不得为空或重复。
单对象规则由 API validation 拥有，引用存在性与多 Policy 冲突由 Controller 裁决。
创建允许引用暂时不存在的对象，存储成功只表示期望状态已保存。

APIKey 注入上游 Authorization，格式为 Bearer 加密钥。
未配置认证策略允许匿名访问，已经配置但引用失效或冲突时保留匹配并拒绝请求。
显式移除策略意味着取消该认证配置。

## 存储与权限

Secret 使用现有 RecommendedOptions 的 encryption-provider-config、认证及委托鉴权。
存储加密由 Kubernetes 官方 Transformer 完成，部署方管理加密配置与加密密钥。
原生 Secret 的 Base64 编码不提供加密。组件身份与允许的 Namespace、资源和操作
须在部署使用的授权服务中配置。开发环境关闭认证授权时，只能使用测试凭据。
普通管理查询只返回凭据元数据，Secret 原文不进入 MySQL 投影或公开模型配置。

## 分发和请求

Controller 解析 Policy 和 Secret，通过 krt 依赖更新独立认证资源。
模型目标引用认证资源，密钥轮转无需把密钥复制到所有路由。
Delta ADS 必须加密、认证并根据组件身份限制资源订阅，之后才接入敏感内容。
AI Proxy 捕获不可变配置视图并在请求时注入凭据，Envoy 负责网络出口。

更新接受后新请求使用新密钥，已开始的请求沿用捕获的视图。
删除 Secret 传播到数据面后禁止依赖它的新请求。断线沿用最后接受的配置，
重连对账。提供商侧撤销负责作废仍在传播或被在途请求持有的旧密钥。

## ADS 身份与订阅授权

Controller 的 discovery_security 启用 mTLS，AI Proxy 的 discovery.tls 配置
信任根、服务端 DNS 身份及客户端证书。Envoy 在原生 ADS Cluster 配置 TLS。
证书、信任根与授权名单属于启动配置，更新需要重启组件。

角色通过已验证客户端证书的明确 DNS SAN 匹配，配置名称使用小写。
Common Name、通配符和客户端自报的 Node ID 均不授予角色。
一个证书有多个已配置 SAN 时，拥有这些身份所明确授予的角色。
所有角色只访问 ingate-shared-data-plane，Envoy 可以订阅当前支持的原生资源，
AI Proxy 可以订阅 aidataplane.v1.Resource。

请求流程使用 go-control-plane 的原生回调。

```text
TLS 握手验证证书链
    ↓
OnDeltaStreamOpen 校验 SAN 并保存流角色
    ↓
OnStreamDeltaRequest 检查资源类型与数据面组
    ↓
原生缓存处理订阅、版本与差异
    ↓
OnDeltaStreamClosed 释放流状态
```

每次订阅、ACK 和 NACK 都通过同一权限检查，拒绝返回 PermissionDenied。
证书链或服务端名称错误由原生 TLS 握手拒绝。
省略安全配置保留无敏感资源的开发通道，凭据编译和分发在后续切片接入。

## 参考与差异

认证策略的 targetRefs、APIKey 和 secretRef 参考 Agent Router。
本项目限制同 Namespace 引用，分发使用现有 Delta ADS，后续实现需要独立审查。
Kubernetes Secret 类型、校验、存储及加密复用仓库锁定的 v0.37.0 实现。

- [Agent Router API](https://theagentrouter.ai/docs/next/api/)
- [agentgateway 后端认证](https://agentgateway.dev/docs/standalone/latest/documentation/configuration/security/backend-authn/)
- [Kubernetes 存储加密](https://kubernetes.io/docs/tasks/administer-cluster/encrypt-data/)

## 第一阶段实现与审查

本阶段接入原生 Secret Registry、BackendSecurityPolicy 主资源及 status、
类型转换、OpenAPI 和生成客户端。API Key 的解析、下发和注入属于下一阶段。

本轮通过 GoCanon MCP 核对构建 1bb46c0，构建日期为 2026-11-09，
规则来源为 /Users/lgc202/workspace/source/lgc202/gocanon，checkout revision 为
1bb46c058fb0febb4354a9324431b1bad2a4f2fe，工作区 clean。
已读取开发入口、规范索引、命名与函数、错误、参数校验、测试及 APIServer 规范，
并读取 Registry Strategy、REST Storage 的完整组件参考。
资源追加计划工具因 .dev/tmux.sock 无法扫描项目，存储按完整参考与现有布局适配。
check_project 返回 not_managed，受管理文件检查未执行。

手写代码逐文件审查采用 GO-FUNC-012..015、ERROR-005/008/015、
VALIDATION-009/010、APISERVER-007..012 和 TEST-003/009/010/012。

- 声明顺序以 backendsecuritypolicy/strategy.go、etcd.go 的类型、构造入口、方法和私有函数为依据。
- 创建 Secret 存储失败会释放已创建的 ConfigMap 与 Namespace Store，Group 构造失败也释放此前的主资源 Store；错误增加构造目标信息并保留原因。
- validation 的元数据校验与 Spec 校验、测试的对象准备、实际调用与结果断言按语义分隔；错误赋值与检查保持相邻。功能审查后另行复查换行与空行。

已通过 gofmt、git diff --check、全仓 golangci-lint、go vet、go test、go build，
以及 API Server integration 检查。integration 标签下的 API Server 代码另行 lint 通过。
固定 API 生成脚本重跑后，30 个生成文件的内容哈希一致。
首次全仓 lint 在包加载阶段超时，缓存准备后单独重跑通过。

真实 HTTPS 和隔离 etcd 验证 Secret 的 CRUD、筛选、Watch、版本冲突与 immutable，
以及加密存储前缀、原文不落盘和 API 解密读取。
Policy 验证包含命名空间隔离、Spec/status 保护、生成客户端和严格字段解码。
TokenReview/SAR 使用隔离 HTTPS 授权替身，验证允许读取、跨空间拒绝、禁止删除和未知身份拒绝。

部署侧的加密配置、组件身份及授权规则需要实际配置与验收。
本阶段尚未进行真实提供商调用，ADS 安全接入、凭据注入和控制台在后续阶段实现。

## ADS 安全接入实现与审查

本阶段完成 Controller 的 ADS mTLS、证书身份与订阅授权，以及 AI Proxy 的客户端 TLS。
使用上述同一 GoCanon 构建与规则快照，完整读取 Controller Manager 和配置生命周期规范、
函数声明及语义分隔规则，并核对 Manager、启动命令的完整组件参考。

- 声明顺序以 xds/security.go 的配置、运行结构、加载入口和认证方法，以及 aiproxy/discovery.go 的连接入口、凭据构造为依据。
- 启动直接读取证书，加载失败沿调用链返回并保留原因。原生 TLS 完成证书验证，原生 Delta 回调依次完成开流认证和逐请求授权，错误返回 PermissionDenied。
- 启动准备、证书读取、信任根构造、权限校验和状态登记按语义分隔。测试分别组织证书准备、调用与断言，另行复查换行和空行。

已通过 gofmt、git diff --check、全仓 golangci-lint、go vet、go test、go build，
以及 proto-lint。固定配置生成命令重跑后，55 个生成文件的内容哈希一致。
ADS 与 AI Proxy 两个包的竞态检查通过。

隔离 gRPC mTLS 验证覆盖合法订阅、角色越权、自报 Node ID、Common Name、通配符、
未知身份、错误数据面组、流内切换类型与组、无客户端证书、不可信证书及错误服务端名称。
AI Proxy 使用实际启动连接入口完成握手、配置接收与 ACK，启动证书读取失败保留原始错误。

证书及授权名单在启动时加载，更新需要重启。现有无敏感资源的开发配置继续使用明文通道。
本阶段未进行真实 Envoy 的 TLS 部署验证，凭据编译、下发、注入与控制台仍待实现。

## 策略引用状态实现与审查

本阶段在现有 Manager 缓存与 resourceSource 上接入 BackendSecurityPolicy 和 Secret，
通过 krt 的按键依赖与目标索引维护 Accepted、ResolvedRefs。
状态投影只保留 Secret 的身份及 Bearer 凭据有效性，Conditions 使用固定错误原因及资源名称。
目标缺失、Secret 缺失或无效、竞争策略、引用切换和删除恢复都由集合事件重新裁决。

同一目标上的所有未删除策略参与冲突判断，凭据失效不会使竞争策略自动退出。
Accepted 聚合目标存在性与冲突，ResolvedRefs 聚合目标及 Secret 有效性。
状态回写由 Reconcile 独立执行，核对 UID、Generation 和删除状态，
保留其他 Condition，相同内容跳过写入，API 失败沿工作队列重试。

本轮再次通过 GoCanon MCP 核对构建及规则 revision 为
1bb46c058fb0febb4354a9324431b1bad2a4f2fe，规则源 checkout clean，来源与上一阶段相同。
按 GO-FUNC-012..015、ERROR-005/008/015、Controller 与测试规范逐文件复查，
并核对 Manager 的完整组件参考。三个审查锚点如下。

- securitypolicy.go 先声明状态结果，再定义集合注册、引用计算和投影，沿计算路径阅读。
- securitypolicy_status.go 的 Get 与 Update 错误增加策略名称及操作上下文并保留原因，错误向 Reconcile 返回，由框架处理重试与最终日志。
- 引用读取、Condition 组装和回写分别按语义分隔，测试区分对象准备、事件或操作、状态断言，功能审查后独立复查空行。

已通过 gofmt、git diff --check、全仓 golangci-lint、go vet、go test 和 go build，
Gateway Controller 包的竞态检查通过。新增文件另外核对尾部空白，文档本地链接检查通过。
用例覆盖跨 Namespace 不匹配、缺失引用恢复、无效 Bearer 值、双向冲突、
引用切换、删除与同名重建、无关策略结果复用、状态去重、旧代次保护及 API 失败保留原因。

当前 Conditions 确认引用裁决。认证资源编译、受保护分发、请求注入及控制台仍待实现，
真实 API Server、委托授权与 Controller 跨进程运行留待部署验收。

## 凭据运行链路实现与审查

本阶段在既有资源及状态处理上接通凭据编译、受保护下发和模型请求注入。
每个 AIBackend 通过 krt 查询目标索引中的 Policy，单策略绑定同空间 Secret，
多策略使本目标不可用。发布前核对认证绑定的源对象身份，收敛期间保留最近有效 AI 输出。
此核对与普通 HTTP 发布分别执行。

独立资源使用 authentication/{namespace}/{secretName} 命名，模型目标通过
authentication_ref 引用。同一 Secret 的多个使用者共享认证资源，轮转只更新该资源，
模型规则及 Envoy 的目标内容寻址保持独立。仅编译被有效模型规则实际引用的凭据。
同一 Policy 的各目标分别裁决，Conditions 汇总该 Policy 的目标与引用问题。

发布器与 Server 共用启动时加载的 Security，凭据发布权限由实际 ADS 传输模式决定。
启用 mTLS 时由原生 TLS 及证书角色控制分发。开发通道过滤 Authentication，
保留模型目标的认证引用，Proxy 遇到缺失认证时拒绝依赖请求。

```text
Secret、Policy、AIBackend
           ↓ krt 按键及目标索引依赖
   独立 Authentication + ModelRule 引用
           ↓ Delta ADS 与 mTLS
   Proxy 批次候选及认证反向索引
           ↓ 原子交换不可变视图
   选择模型 → 新建请求 → 注入 Bearer → Envoy 出口
```

Proxy 通过反向索引只重建凭据关联的入口，更新与删除同批应用。
在途视图继续持有旧密钥，新请求捕获更新后的视图。
Secret 缺失、删除或无效时撤销认证资源并保留规则引用，首个命中后拒绝。
Policy 冲突保留规则的 unavailable，显式移除 Policy 恢复匿名配置。
模型后端的私有字段持有凭据，ApplyAuthentication 只作用于 Service 新建的出站 Header。
Chat Completions 与 Responses 复用同一条注入流程。

敏感校验失败只返回资源身份或通用 NACK，订阅重连日志沿用该脱敏结果。
Secret 的运行投影现在包含私有的只读密钥字段，状态结果继续只携带可用性与固定消息。
敏感集合未接入调试转储，凭据内容不写入 MySQL 或 Envoy 配置。

继续使用上述同一 GoCanon 构建及规则快照，核对 GO-FUNC-012..015、ERROR-005/008/015、
Controller、生命周期和测试规范。手写代码按声明、调用与状态更新路径逐文件复查。

- authentication.go 从认证结果类型、集合计算到发布核对排列，aiResourceSource 只转换变化的凭据消息。
- 引用暂缺通过认证引用表达并在请求选择时拒绝，输入结构约束沿用 API validation。发布、客户端调用和状态错误沿既有边界返回，敏感校验错误使用脱敏结果。
- Proxy 将批次解码、候选复制、索引更新、关联入口重建与视图交接按语义分隔；复制后的索引按键另行拥有，旧视图保持只读。功能审查后独立复查空行。

原生 TLS/gRPC、计算图及请求用例覆盖合法身份接收密钥、Envoy 越权拒绝、明文过滤、
只更新认证资源、旧视图保留、删除后拒绝且不回退、冲突与显式取消、引用收敛及陈旧入口保护，
并验证两个模型操作的 Header 注入和敏感 NACK 脱敏。
已通过 gofmt、git diff --check、全仓 golangci-lint、go vet、go test、go build 和 proto-lint。
计算图、ADS、Proxy 视图及模型 Service 的竞态检查通过，固定协议生成命令重跑后
55 个生成 Go 文件的内容哈希一致。新增文件尾部空白与文档本地链接检查通过。
真实 Envoy/提供商调用、完整委托授权部署及控制台凭据管理仍待后续验收或实现。

## 凭据管理 API 实现与审查

Admin API 新增 CredentialService 的创建、详情、列表、更新和删除，HTTP 与 gRPC
共用既有管理员 Session、协议校验与错误响应。Service 生成 credential- 前缀的稳定名称，
展示名称存入注解，允许重复。Repository 写入原生 Opaque Secret，只管理带
gateway.ingate.io/credential-type=api-key 标签的对象。

详情和列表使用 Kubernetes 官方 metadata 客户端，响应只保留管理元数据。
列表直接使用原生 Limit/Continue，协议暴露 page_size、page_token 和 next_page_token，
默认每页 50 项，上限 200 项。凭据元数据直接读取 API Server。
更新通过带 resourceVersion 的 Merge Patch 原子检查版本，省略 api_key 时保留密钥，
显式提交时校验并替换。删除核对管理标签并携带 UID、resourceVersion 前置条件。
外部存储错误的文本由固定消息替代，Unwrap 保留分类与原因链。

本轮重新核对 GoCanon 构建 1bb46c0，规则来源为
/Users/lgc202/workspace/source/lgc202/gocanon，checkout revision 为
1bb46c058fb0febb4354a9324431b1bad2a4f2fe，工作区 clean。
完整读取开发入口、规范索引、Web 布局、Repository 边界与请求校验，
对照 Book 的完整 Handler、Service、Repository 参考及函数、错误、测试规范审查。
API 追加工具因 .dev/tmux.sock 无法扫描项目，手写接线按上述完整参考及现有结构适配，
协议代码由仓库固定版本 Buf 生成。

- 声明顺序以 CredentialHandler 的类型、构造入口、协议方法、转换与错误适配为依据。Service 和 Repository 的同一接收者方法集中排列。
- 协议负责结构校验，Service 构造原生 Secret，Repository 保留 API Server 错误分类并屏蔽外部敏感文本，Handler 只转换 Service 错误。
- Repository 按元数据读取、管理范围或版本核对、补丁构造、调用和结果裁剪分隔阶段。测试按准备、操作和断言复查空行，赋值与对应错误检查保持相邻。

已通过 gofmt、git diff --check、全仓 golangci-lint、go vet、go test、go build 和 proto-lint。
API Server 全部 integration 测试及该标签下 lint 通过，凭据 Repository 与 Server 竞态检查通过。
原生 API Server/etcd 用例验证元数据 HTTP 响应不含 Secret.data、筛选与游标分页、
只改展示名称保留密钥、显式轮转和陈旧版本冲突。HTTP/gRPC 用例覆盖认证与协议校验先于存储，
并检查查询范围、可选密钥存在性、响应脱敏及存储错误保留原因。
手写文件完成独立空行复查，新增文件尾部空白与文档本地链接检查通过。
固定协议生成命令重跑后，包含本次新增文件的 58 个生成 Go 文件内容哈希一致。

管理 API 的策略绑定与控制台操作留在后续步骤，真实 Envoy/提供商调用及完整委托授权部署仍待验收。

## 策略绑定管理 API 实现与审查

本阶段通过 BackendSecurityPolicyService 暴露既有策略资源的 Namespace 级 CRUD。
创建由服务端生成稳定名称，输入 Spec 直接表达多个 AIBackend 目标与同空间 Secret 引用。
Service 保存期望状态，Controller 继续负责目标、凭据和竞争策略裁决。
详情及列表直接读取 API Server，列表复用原生 Limit/Continue，默认 50 项，上限 200 项。
响应保留 generation 与只读 Conditions，调用方可识别旧代数的观测结果。
更新完整替换 Spec，保留原生元数据及状态，并由 resourceVersion 防止并发覆盖。
删除携带读取到的 UID 与版本前置条件。

继续使用本轮重新核对的 GoCanon 构建 1bb46c0，规则来源、revision 和 clean 状态同上。
已完整重读开发入口与规范索引、GO-FUNC-012..015 和错误规范，
Web、Repository、请求校验与测试沿用同源已完整读取的规范。
重新获取 Book 文件索引及完整 Handler、Service、Repository 参考。
API 追加工具仍因 .dev/tmux.sock 无法扫描项目，手写接线依据完整参考和现有结构适配，
协议产物由固定版本 Buf 生成。

- 声明顺序以 BackendSecurityPolicyHandler 的类型、构造入口、五个协议方法和转换、错误辅助函数为依据，Service 和 Repository 方法按主调用路径集中排列。
- 入站校验拥有 protobuf 结构约束，API Server 拥有完整资源校验；Service 翻译稳定结果，Handler 只映射 Service 错误。错误链保留存储原因，记录边界沿用公共 Server。
- Repository 按读取与错误检查、版本比较、Spec 替换、写入和结果转换分隔阶段。手写代码在功能审查后独立复查空行，测试区分准备、调用、断言和下一项操作。

已通过 gofmt、git diff --check、全仓 golangci-lint、go vet、go test、go build 和 proto-lint。
策略 Repository、Server 和 Service 竞态检查通过，固定协议生成命令重跑后
61 个生成 Go 文件内容哈希一致。新增文件尾部空白与文档本地链接检查通过。
用例验证 HTTP/gRPC 接线、认证与结构校验先于存储、双目标转换、Namespace 隔离、
分页参数与游标、元数据和状态保留、更新后旧代数 Conditions 保留、
读取及写入阶段的版本冲突、删除前置条件，以及公开 code、reason、message 和内部原因链。
业务接口用例使用原生客户端 Fake 与 httptest、bufconn，
Admin API、API Server、Controller 的跨进程联调仍待部署验收。

控制台凭据管理与模型服务绑定交互属于下一阶段，真实 Envoy/提供商调用及完整委托授权部署仍待验收。

## 控制台凭据与策略管理实现与审查

控制台新增凭据入口，API Key 与认证策略分别使用既有管理接口。
凭据支持创建、名称修改、显式替换密钥、元数据详情和删除。
认证策略支持选择同 Namespace 的一个凭据与多个模型服务，并保留完整 Spec 编辑。
模型服务详情提供认证策略管理入口。列表、抽屉、行操作、确认和提示复用现有组件与样式。

两类资源共用原生游标查询 Hook，写入、删除、刷新及切换页签获取新快照。
编辑打开时读取当前版本，冲突保留草稿。密钥只在创建或明确替换时作为参数提交，
重命名省略 apiKey。关闭抽屉、保存成功、Namespace 切换和会话失效释放编辑状态。
策略状态按 generation 与 observedGeneration 的字符串值判断，保留 int64 精度，
当前 Accepted 和 ResolvedRefs 都为 True 时显示“引用已解析”。

本轮再次核对 GoCanon 构建 1bb46c0，规则源为 /Users/lgc202/workspace/source/lgc202/gocanon，
checkout revision 为 1bb46c058fb0febb4354a9324431b1bad2a4f2fe，工作区 clean。
完整读取开发入口及规范索引，重读 GO-FUNC-012..015，
后端提交前复核沿用同源已读取的 Web、Repository、错误与测试规范。
前端沿用仓库 React/TypeScript 结构，并使用 frontend-design 和 webapp-testing 技能。
手写前端逐文件核对类型与组件顺序、数据与协议边界、取消及失败路径，随后独立复查换行和空行。

浏览器验证采用隔离内存响应，使用已有 Node Playwright 与 Chrome。
用例核对增删改后的列表刷新、原生游标和选择器分页、重命名保留密钥、显式轮转、
元数据详情、版本冲突草稿、多模型绑定、重复目标反馈及旧代数状态。
另验证键盘页签焦点、选择器失败恢复、模型服务管理入口、Namespace 取消查询和 Session 失效交互，
并检查桌面与移动端截图、运行时错误及浏览器持久化存储。

Node.js 24.21.0 下 npm run format:check、24 个 npm test 用例与 npm run build 通过。
13 组隔离浏览器场景通过，桌面与移动端截图已检查，浏览器无运行时错误。
git diff --check、新增文件尾部空白及文档本地链接检查通过。
后端策略接口提交前已复核全仓 Go lint、vet、test、build 及 gofmt，本阶段继续新增前端与文档代码。

Admin API、API Server、Controller、代理及提供商的真实跨组件联调仍待验收。

## 本地跨进程管理链路验证

2026-11-13 在控制台提交 c96b5fec 后，恢复现有 OrbStack 依赖容器，保留原有数据卷，
重新构建并启动 API Server、Controller 和 Admin API。验证使用临时 Namespace 与合成密钥，
通过显式 Ingate kubeconfig 操作资源，结束后确认 Namespace 删除并撤销验证 Session。

真实管理接口验证通过以下操作。

- 创建凭据后，原生 Opaque Secret 持久化对应值，公开接口只返回元数据。
- 省略 apiKey 的名称修改保留原值，显式替换更新密钥，过期 version 返回 409。
- 原生游标分页只返回受管理凭据，未标记 Secret 和跨 Namespace 查询返回 404。
- 缺失 Secret 时，当前代数的 ResolvedRefs 为 False；改为有效引用后恢复为 True。
- 两个策略绑定同一模型服务时，两者均报告 Conflicted；删除竞争策略后恢复。
- 删除被引用 Secret 后，Controller 通过真实 Watch 报告引用缺失；重新绑定后恢复。
- 策略删除后读取返回 404，Namespace 回收完成。

继续使用已有 Playwright 与 Chrome 连接本地 Vite 和真实 Admin API，
通过浏览器 Session 验证凭据创建、名称修改、显式轮转和删除后的列表刷新。
策略编辑器可选择真实模型服务和凭据，页面刷新后显示 Controller 当前代数的“引用已解析”；
删除凭据后显示“引用异常”，删除策略后列表为空。
浏览器无运行时错误，合成密钥未进入 localStorage 或 sessionStorage，状态页截图已检查。

随后以当前提交重新构建 AI Proxy 并启动现有数据面容器，复用本地 Envoy 镜像，
Envoy 与 AI Proxy 容器健康检查、Envoy /ready 通过。

本轮没有变更 Go 或前端实现。默认开发 ADS 仍使用明文，认证资源被过滤；
上述结果只覆盖管理写入与引用状态，真实 mTLS 数据面凭据下发和提供商调用仍待验收。

## 本地 ADS mTLS 接线与凭据请求验证

本阶段为开发入口启用现有 ADS mTLS。首次 dev-init 生成独立 ADS CA 及
Controller、Envoy、AI Proxy 三份证书，服务端与客户端用途分别限定为 serverAuth 与 clientAuth。
已有 .dev 通过 dev-discovery-init 补齐，重复执行保留证书与显式安全配置。
生成在隔离临时目录完成，证书成组安装，Controller 配置通过临时文件替换；
初始化锁避免两个命令同时覆盖同一组文件。失败清理只作用于本次临时目录和锁。

Controller 配置授权 envoy.ingate.internal 与 ai-proxy.ingate.internal 对应角色。
容器各自只读挂载角色目录，挂载源缺失时由 Compose 返回错误。
Envoy 接线使用原生 UpstreamTlsContext，设置客户端证书、受信 CA、明确服务名匹配和 h2。
实际使用现有 Envoy v1.39.1 完成配置校验和跨进程运行，字段依据来自官方协议。
[Envoy TLS 协议](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/transport_sockets/tls/v3/tls.proto)、
[证书校验字段](https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/transport_sockets/tls/v3/common.proto)、
[Compose 挂载定义](https://docs.docker.com/reference/compose-file/services/#volumes)。

本轮核对 GoCanon 构建 1bb46c0，规则源为 /Users/lgc202/workspace/source/lgc202/gocanon，
revision 为 1bb46c058fb0febb4354a9324431b1bad2a4f2fe，checkout clean。
完整读取开发入口与规范索引，采用稳定 BUILD-003/004/007/008 和 RUNTIME-001..005、009、012。
本轮变更为开发 Shell、Make、YAML 与文档，组件配置继续使用现有严格加载入口。

隔离证书测试覆盖链与主机名校验、客户端用途拒绝、角色目录内容、重复初始化不变和生成失败清理。
另在带空格的临时检出目录执行完整 dev-init，核对独立 CA、配置接线和私有文件权限。
Compose 配置与实际 Envoy --mode validate 通过。真实 ADS 拒绝无客户端证书、
错误服务名、Envoy 订阅 AI 资源、AI Proxy 订阅 Envoy 资源及错误数据面组。

通过真实 Admin API 写入临时 Namespace 内的网关、模型路由、Backend、AIBackend、
Secret 与 BackendSecurityPolicy，并经 Envoy、AI Proxy 调用本地模拟模型服务。
两个模型创建接口均验证密钥注入、模型名映射、普通响应、SSE 和未匹配模型拒绝。
Secret 轮转经 Delta ADS 生效，Envoy 配置内容及两个数据面容器的启动时间保持不变。
删除 Secret 后两接口均返回 503，后续请求未到达上游；策略重新绑定有效凭据后恢复。
合成密钥未出现在 Envoy 配置或本次数据面日志中。临时 Namespace、Session、诊断容器和模拟服务已清理。

最初诊断请求受客户端未发送自定义 Host 和已有 8080 Listener 冲突影响，
调整为原生 HTTP 客户端和独立测试端口后重跑。Envoy 配置比较先解析 JSON 并规范化对象键顺序，
避免将字段输出顺序变化解释为配置更新。上述完整验证最终通过，真实提供商调用仍待验收。

交付前逐文件复核新增及修改的 Shell、Make、YAML 与文档，并独立检查换行、空行及失败清理路径。
Shell 语法、证书回归、现有 tmux 托管回归、文档本地链接、未跟踪文件尾部空白和 git diff --check 通过。
全仓 gofmt、golangci-lint、go vet、go test 和 go build 通过，开发 Controller 与 Envoy 就绪检查通过。
