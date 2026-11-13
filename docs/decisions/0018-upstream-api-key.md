# 0018 上游 API Key 管理

- 状态为已接受，2026-11-13 用户确认方案并授权分阶段实现。
- 第一阶段接入原生 Secret、BackendSecurityPolicy、标准存储加密与 API Server 权限链。
- 后续阶段接入受保护 Delta ADS、认证资源编译、请求注入与管理界面。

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
