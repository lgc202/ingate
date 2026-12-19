# 0024 产品级 AI + API 网关 V2 双态架构演进

## 状态

已接受（V2 双态架构与原生领域模型重构已全面落地，详见 [0025](0025-v2-native-domain-model.md)，2026-12-19）

## 背景

Ingate 的产品定位是**同时支持极简单机部署与高可用多节点集群部署的产品级 AI + API + MCP + API 安全网关**。

现行 V1 架构包含 7 个 Go 二进制（`ingate-apiserver`、`ingate-controller-manager`、`ingate-admin-api`、`ingate-ai-proxy`、`ingate-policy-server`、`ingate-als`、`ingate-sink-worker`）+ Envoy + Web Console，并强依赖 5 套有状态中间件（`etcd`、`PostgreSQL`、`Redis`、`Kafka`、`ClickHouse`）。在明确**无需在非 K8s 环境下支持 `kubectl` 直连自建 `ingate-apiserver`** 后，现行架构暴露出六项结构性负担：

1. 自建 `k8s.io/apiserver + etcd` 与 PostgreSQL 异步查询投影构成双存储 CQRS（见 [0005](0005-admin-resource-management.md)），既丧失 Read-Your-Own-Writes、又因 `Status` 回写递增 `resourceVersion` 引发幽灵 409 冲突，并背负 27 个 `k8s.io/*` 依赖与大量生成文件。
2. 单机交付强绑 14 个进程与 5 套有状态中间件，缺乏渐进式退化能力；生产集群则强迫运维 5 套有状态高可用集群。
3. 现行日志去重（`sinkworker/dedup.go`）逐条访问热路径 Redis，与实时限流/配额混部存在雪崩风险；且 AI Token 事后补扣在并发突发与客户端中途断连时存在超发与白嫖漏洞。
4. 控制面直接拨号私网上游执行模型/MCP 发现（`adminapi/discovery`），在管理面与数据面 VPC 隔离下不可达且扩大 SSRF 风险。
5. 数据面 3 个 Go 边车碎片化拆分带来多套运维与跨进程样板；若直接粗暴合进单进程又会击穿“上游明文 API Key”与“低延迟热路径”的安全和故障隔离边界。

## 决策

采用经过多轮红蓝与四方终审收敛的 **V2 产品级双态架构**（完整设计细节、原因推导与验收标准见 [产品级 AI + API 网关 V2 架构详细设计](../design/product-architecture-v2.md)）：

1. **收敛为 2 个 Go 二进制 + 官方 Envoy + 静态 Console，通过 `--role` 弹性拆合**：
   - `cmd/ingate-control-plane`（`--role=all|api|xds|analyzer`，另支持 `--config-file` DB-less 只读 YAML 体验模式，可选内嵌 Console 静态资源）。
   - `cmd/ingate-dataplane`（`--role=all|edge|ai`）：单机默认与 Envoy 组成 2 容器极简启动；生产 Helm 默认单 Pod 3 容器（`envoy` + `edge` + `ai`，独立非 root UID、独立 UDS 子目录 `/run/ingate/{edge,ai,egress}` `0660`、`SO_PEERCRED` 校验与逆序优雅停机 `envoy → ai → edge`）。
   - `depguard` 静态禁止 `dataplane/edge/**` 与 `dataplane/ai/**` 双向互导，单机与生产统一经 `internal/pkg/rpc/gen`（UDS / `bufconn`）通信，确保 `edge` 零上游明文 Key、`ai` 零 Redis/ClickHouse 依赖。

2. **移除自建 `ingate-apiserver`、`etcd`、`k8s.io/*` 与顶层 `pkg/`，PostgreSQL 升格为声明式配置唯一真源**：
   - `controlplane/store` 拆为 `configstore`（`config_dsn`）、`opsstore`（可选独立 `ops_dsn`，存 Admin Session、节点收敛态与安全资产）、`obsstore`（ClickHouse 只读）。
   - `configstore` 内部封装无锁 `PG SEQUENCE`、`InTx` 原子 `pg_notify` 与主库 `(count, bit_xor_rev, max_rev)` 摘要水位巡检，`Status` 与收敛态旁路写入 `opsstore`，不递增 `spec_revision`。
   - `reconciler` 仅依赖只读 `SnapshotSource`，无侵入兼容 PostgreSQL、DB-less YAML（禁明文 Key）与未来 K8s CRD 源；全仓引入 `cluster` 维度、Dry-Run 预演、不可变发布快照与 NACK 自动回切 LKG。

3. **数据面热路径收口、统一 Egress 与两阶段防白嫖计费**：
   - `edge` 拆 `/run/ingate/edge/edge-sync.sock`（同步热路径）与 `/run/ingate/edge/edge-als.sock`（异步 ALS/日志）消除 HTTP/2 队头阻塞；私网 `discovery` 撤出热路径并落实 4 道 SSRF/Slowloris 防线。
   - 砍掉独立 Envoy RLS，采用 `RoutePolicyIR` 两档自动编译：透传/静态限流走 Envoy 原生零 RPC / `local_ratelimit`，动态鉴权/账号提取/分布式限流走单跳 header-only `ext_proc`（写不可伪造 `Dynamic Metadata`）。
   - 一期 AI/MCP 保留经 `egress.sock`（H2C over UDS，禁用 egress ALS 防双计）复用 Envoy 统一出向治理；二期按需为白名单托管 Provider 开放受控直连出向池。
   - 限流与 Token 配额采用单条 Redis Lua 原子两阶段预扣（带短 TTL）+ `context.WithoutCancel` 断连幂等结算；降级 `limit ÷ N` 的在线节点数 `N` 通过 15s mTLS 双向心跳推送并守 LKG `N` + `min_nodes` 下限。
   - `AISnapshot` 默认 `memory-only`；开启加密落盘时由节点独立 KEK 执行带 `key_id` 信封头的 AES-256-GCM 加密。

4. **3 个一期极简单职责接缝与 ClickHouse 块级去重**：
   - 跨组件基础设施收口于 `internal/pkg/`，一期仅保留 3 个有真实消费者的极简接缝（顶层接口+内存实现，重驱动放子包）：`notifier`、`ratelimit`、`accesslog`（二期不透明登录会话映射按业务语义独立建 `session` 包，不预建泛化 `kv` 包）。
   - 确立 PG/Redis 账本为计费唯一真源，ClickHouse 仅作可观测统计；`accesslog.Sink.WriteBatch(ctx, batchID, events)` 统一透传 `insert_deduplication_token`（单机无 Keeper 配 `non_replicated_deduplication_window = 1000`，集群配 `ReplicatedReplacingMergeTree`），在 3 张 MV 触发前拦截 WAL 重放；触及 `edge Pod > 6`、`> 15,000 events/s` 或 `> 3 sync INSERT/s` 任一红线时平滑切可选 Kafka Sink。
   - 统一包名消歧：`internal/pkg/serve`（合并 `unixsocket`，提供 `Runner` 生命周期）、`internal/pkg/spec`、`internal/pkg/redis`、`internal/pkg/crypto`、`dataplane/edge/als`。

## 后果

- **替代或演进既有决策**：本决策在后续按阶段落地时，将替代 [0002](0002-shared-data-plane-controller.md)（共享单集群控制面）、[0003](0003-generated-clients.md)（K8s 生成客户端）、[0005](0005-admin-resource-management.md)（etcd + PG 异步投影）、[0014](0014-upstream-core-resources.md)（原生 K8s 资源）与 [0021](0021-dataplane-policy-and-rate-limiting.md)（独立 `ingate-policy` 边车与单独 RLS 服务），并演进 [0010](0010-unified-ai-proxy-config-delivery.md)、[0015](0015-ai-proxy-package-layout.md) 与 [0018](0018-upstream-api-key.md)。
- **代码落地状态**：本决策与 [0025](0025-v2-native-domain-model.md) 定义的 V2 架构及原生领域模型已全仓落地，V1 Kubernetes/etcd 依赖与旧实现已完全移除；最新架构总览见 [ARCHITECTURE.md](../../ARCHITECTURE.md) 与 [docs/README.md](../README.md)。
