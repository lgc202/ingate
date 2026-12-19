# Ingate 技术文档

当前代码库采用 **Ingate V2 原生双态架构**：两个对称 Go 二进制（`ingate-control-plane`、`ingate-dataplane`）+ 官方无魔改 Envoy + 静态 React/TypeScript Web Console，全仓零 Kubernetes / etcd 依赖。

## 架构与运行文档

| 文档 | 内容 |
| --- | --- |
| [系统架构与边界](../ARCHITECTURE.md) | 拓扑图、显式子命令、`depguard` 编译期依赖边界与包目录索引 |
| [V2 架构详细设计](design/product-architecture-v2.md) | 控制面 / 数据面职责拆分、PostgreSQL 双域隔离、`edge`/`ai` 安全域、限流计费与 API 安全闭环 |
| [V2 原生领域模型与全栈契约](decisions/0025-v2-native-domain-model.md) | 纯 Go 严格 YAML、统一 `Credential`、自包含后端、扁平 REST 契约与 11 项安全/执行闭环修复 |
| [本地开发与单机运行](development.md) | Docker Compose 极简单机栈、本机源码调试、前后端联调与验证命令 |
| [代码评审与 GoCanon 入口](../AGENTS.md) | GoCanon 接入、代码评审清单与静态/测试验收命令 |

实现核心入口：

- 控制面：`cmd/ingate-control-plane`、`internal/controlplane/{app.go,config.go,resource,store,admin,xds,analyzer}`
- 数据面：`cmd/ingate-dataplane`、`internal/dataplane/{snapshot,edge,ai}`
- 跨平面共享基础包：`internal/pkg/{gateway,conf,rpc,notifier,ratelimit,session,accesslog,crypto,serve}`
- 管理控制台：`web/console/src`

## 专题设计文档

以下专题设计记录细分领域的协议细节与演进背景（涉及资源命名、REST 形态或配置字段时，以 [0025](decisions/0025-v2-native-domain-model.md) 及当前代码为准）：

- [网关访问日志详细设计](design/access-log.md)：ALS、WAL、ClickHouse 块级去重、分钟物化视图与可选 Kafka Sink。
- [AI 编译配置契约](design/ai-compiled-config-contract.md)：Delta ADS 配置分发、版本确认与重连语义。
- [AI 模型操作与部署](design/ai-model-operations-and-deployment.md)：OpenAI/Anthropic 协议、SSE 与 UDS 边界。
- [调用方虚拟 API Key](design/consumer-virtual-api-key.md)：Consumer 与 ConsumerKey 鉴权与密钥哈希机制。
- [MCP 路由工具聚合与授权](design/mcp-route-aggregation.md)：`MCPRoute` 多后端工具前缀、路由白名单与调用方授权。
- [全链路限流与 Token 配额](design/rate-limiting-and-quota.md)：两阶段预扣、断连结算与故障降级语义。
- [统一上游服务与认证](design/upstream-service-and-authentication.md)：自包含 `AIBackend`/`MCPBackend` 与上游 TLS/鉴权。
- [网关资源契约](design/ai-gateway-resource-contract.md)：命名空间隔离、同空间引用与匹配规则语义。

## 架构决策记录（ADR）

| 决策 | 状态 | 主题 |
| --- | --- | --- |
| [0025](decisions/0025-v2-native-domain-model.md) | 现行 | V2 原生领域模型、统一 REST 契约与数据面安全闭环 |
| [0024](decisions/0024-product-architecture-v2.md) | 现行 | 产品级 AI + API 网关 V2 双态架构演进 |
| [0023](decisions/0023-adminapi-gin-and-internal-rpc-layout.md) | 现行 | Admin API 采用 Gin 与内部 RPC Proto 归位 `internal/pkg/rpc` |
| [0022](decisions/0022-adminapi-flat-layer-architecture.md) | 现行 | Admin API 扁平分层架构边界 |
| [0020](decisions/0020-gateway-https.md) | 现行 | 网关入口 HTTPS、TLS 凭据与 Envoy SDS 热更新 |
| [0019](decisions/0019-consumer-route-authorization.md) | 现行 | Consumer 路由级授权与调用方密钥鉴权 |
| [0017](decisions/0017-client-startup-probes.md) | 现行 | 客户端启动探测约定 |
| [0016](decisions/0016-gocanon-template-alignment.md) | 现行 | GoCanon 规范对齐与 `.golangci.yml` 固定策略 |
| [0008](decisions/0008-build-version.md) / [0009](decisions/0009-logging-initialization.md) | 现行 | 构建版本注入与结构化日志初始化 |
| [0004](decisions/0004-admin-authentication.md) / [0007](decisions/0007-redis-client-lifecycle.md) | 现行 | 管理端 Cookie+CSRF / Bearer 认证与 Redis 客户端生命周期 |
| [0001](decisions/0001-gateway-first-slice.md)–[0003](decisions/0003-generated-clients.md)、[0005](decisions/0005-admin-resource-management.md)、[0006](decisions/0006-mysql-client-lifecycle.md)、[0010](decisions/0010-unified-ai-proxy-config-delivery.md)–[0015](decisions/0015-ai-proxy-package-layout.md)、[0018](decisions/0018-upstream-api-key.md)、[0021](decisions/0021-dataplane-policy-and-rate-limiting.md) | 已被 V2 替代 | 历史 V1 架构与演进记录（仅供追溯，不作为当前契约） |
