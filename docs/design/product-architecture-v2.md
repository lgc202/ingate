# 产品级 AI + API 网关 V2 架构详细设计

> **状态**：设计定稿（待分阶段实施，2026-12-18）
> **关联决策**：[0024 产品级双态架构演进](../decisions/0024-product-architecture-v2.md)
> **目标范围**：面向全新产品级 **AI + API + MCP + API 安全网关** 的端到端目标架构，同时覆盖**极简单机部署**与**高可用多节点集群部署**。

---

## 1. 背景、定位与核心取舍

### 1.1 现行架构（V1）的结构性痛点

现行架构由 **7 个 Go 二进制**（`ingate-apiserver`、`ingate-controller-manager`、`ingate-admin-api`、`ingate-ai-proxy`、`ingate-policy-server`、`ingate-als`、`ingate-sink-worker`）+ Envoy + Web Console 组成，强依赖 **5 套有状态中间件**（`etcd`、`PostgreSQL`、`Redis`、`Kafka`、`ClickHouse`）。经代码审查与多轮架构对抗，其在面向“独立产品交付（兼顾单机与集群）”场景下存在六处结构性硬伤：

1. **自建 `k8s.io/apiserver + etcd + PG 异步 CQRS 投影` 是净负资产**：
   - 在非 K8s 场景自建 K8s APIServer 并维护 `etcd` 与上百个代码生成/注册文件，但 `etcd` 无法承接控制台分页/筛选，仍被迫引入 PostgreSQL 做异步投影（见 ADR 0005）。
   - 写 `etcd`、读 PG 导致无 Read-Your-Own-Writes；Controller 回写 `Status` 会递增 `resourceVersion`，在投影滞后窗口内触发幽灵 `409 Conflict`。
   - 付出整套 K8s 生态复杂度，却无非 K8s 用户需要用 `kubectl` 直连自建 APIServer。
2. **单机与集群部署鸿沟巨大**：
   - 哪怕单机试用，也必须同时拉起 14 个进程/容器并维护 5 套有状态中间件，无法优雅退化；生产集群则迫使客户运维 5 套有状态高可用集群。
3. **日志去重污染热路径 Redis**：
   - 现行 `sinkworker/dedup.go` 对**每条访问日志**执行 Redis `GETEX/SET` 去重，与 `policy-server` 的实时限流/Token 配额共享同一套 Redis，日志突发即可击穿限流热路径。
4. **控制面直连私网上游做 Discovery 存在网络死穴与 SSRF 风险**：
   - `adminapi/discovery` 直接从管理面拨号私网 LLM/MCP 端点，在控制面与数据面 VPC 隔离的生产拓扑下不可达，且使控制面沦为 SSRF 跳板。
5. **AI Token 事后补扣导致高并发超发与断连白嫖**：
   - 现行准入只读检查、响应结束后再经 UDS 异步补扣 `RecordTokens`；LLM 单请求持续 5~30s，并发突发下会严重超发，且客户端在最终 `usage` 返回前主动断连即可白嫖 Token。
6. **进程碎片化与多跳叠加**：
   - 同镜像 4 个数据面进程靠 3 条 UDS 互调；若未来再叠加 API 安全 `ext_proc`，普通 HTTP 请求将串行穿越 `ext_authz → ratelimit → ext_proc`（3~5 次跨进程 RPC）。

### 1.2 核心设计原则（不妥协与不做伪简化）

1. **依然是纯正的声明式 API 架构**：声明式范式的本质是“期望终态（`Spec`）与实际终态（`Status`）分离 + 水平触发调谐循环（Reconciler）”，与是否使用 `etcd` / `k8s.io/apiserver` 无关。PostgreSQL 直接承接声明式 `Spec`/`Status` 与版本调谐。
2. **模块化单体（2 个 Go 二进制 + `--role` 弹性拆合）**：既不退回 7 个碎二进制，也不把生产数据面硬揉进 1 个不安全的巨石进程。单机通过 `--role=all` 合体极简启动；生产同镜像按 `--role` 物理分域隔离与独立扩缩。
3. **保留官方未魔改 Envoy + 统一 Egress**：普通 L4/L7 流量、TLS/mTLS、连接池、熔断、异常点驱逐与上游出向治理全部复用官方标准 Envoy，避免在 Go 中重造第二套行为分裂的网络栈。
4. **单机零负担、集群不妥协**：只在真正随单机/集群变化的 **4 个单职责接缝**（`notifier`、`ratelimit`、`kv`、`accesslog`）放极简 Go 接口，业务代码零 `if standalone` 分支，所有装配与降级收口在组合根并通过统一契约测试（Contract Test）验证等价性。

---

## 2. 整体架构全景与部署拓扑

### 2.1 架构全景图

```mermaid
flowchart LR
    Console[Web Console<br/>纯静态前端 / 可内嵌] -->|HTTP Cookie+CSRF / Bearer| CP[ingate-control-plane<br/>--role=all / api / xds / analyzer<br/>可选 --config-file DB-less YAML]

    CP <--> PG_CFG[(PG config_dsn<br/>configstore: 配置真源 + 不可变发布快照)]
    CP <--> PG_OPS[(PG ops_dsn 可选独立实例<br/>opsstore: Session / 节点收敛态 / API与账号资产)]
    CP -->|只读查询| CH[(ClickHouse<br/>obsstore: 可选日志与用量分析)]
    CP <-.->|多副本唤醒| Notifier[notifier<br/>单机: memory / 集群: pg或redis]

    CP <==>|gRPC mTLS + SDS轮换<br/>Delta ADS + 15s双向心跳 + 探测指令| Edge
    CP <==>|gRPC mTLS + SDS轮换<br/>AISnapshot 独立SAN授权| AI
    CP -->|Delta ADS| Envoy

    Client[客户端] --> Envoy[Envoy 官方标准版<br/>RoutePolicyIR两档 + Dynamic Metadata + 统一Egress]

    subgraph POD["生产数据面: 单 Pod 三容器共享 emptyDir(Memory) /run/ingate/{edge,ai,egress}<br/>单机模式: Envoy + dataplane --role=all 两容器"]
        Edge["ingate-dataplane --role=edge (独立UID)<br/>edge-sync.sock: 单跳ext_proc + 限流配额<br/>edge-als.sock: ALS + 本地WAL<br/>独立探测通道: discovery (零上游明文Key)"]
        AI["ingate-dataplane --role=ai (独立UID)<br/>ai.sock: model + mcp 代理<br/>H2C over egress.sock 回Envoy<br/>(唯一持上游明文Key, 零Redis/CH)"]
    end

    Envoy <-->|edge-sync.sock| Edge
    Envoy -->|edge-als.sock 仅公网入口| Edge
    Envoy -->|ai.sock| AI
    AI -->|egress.sock 禁ALS| Envoy
    AI -->|bridge UDS/bufconn gRPC| Edge

    Edge <--> State[ratelimit & kv<br/>单机: memory / 集群: redis<br/>限流按LKG limit÷N / KV显式fail-open或close]
    Edge -->|WriteBatch batchID + WAL| Sink[accesslog Sink<br/>单机: stdout/CH / 大集群: 可选Kafka]
    Sink --> CH
    Sink -.->|Pod>6 或 >15k eps 或 >3 INSERT/s| Kafka[(Kafka)]
    Kafka -.->|Consumer Group| CP

    Envoy --> HTTPUp[普通 HTTP/gRPC 上游]
    Envoy --> AIUp[LLM / MCP 上游]
```

### 2.2 为什么数据面必须刚好切在 `edge` 与 `ai` 两个安全域？

| 维度 | `edge` 安全域（`--role=edge`） | `ai` 安全域（`--role=ai`） | 拆分原因 |
| --- | --- | --- | --- |
| **敏感凭据** | **零上游明文 API Key**（仅持 Consumer Key Hash；`discovery` 仅按单次探测透传临时凭据，用完即焚） | 唯一持有上游 LLM/MCP 明文 API Key | 满足最小权限原则。`edge` 直面全站外部流量且含主动外拨探测，即便遭遇解析漏洞或 SSRF，攻击者也无法窃取全站上游密钥池 |
| **流量特征与 SLA** | 高 QPS、小报文、要求亚毫秒级尾延迟 | 低/中 QPS、大 Prompt JSON（百 KB~数 MB）、30s+ 长 SSE 流 | 故障爆炸半径隔离。`ai` 大报文引发 Go GC STW 甚至 OOM 重启时，全站普通 HTTP API 路由 0 感知 |
| **外部存储依赖** | 连 Redis（`ratelimit`/`kv`）与 ClickHouse/Kafka（`accesslog`） | **零 Redis、零 ClickHouse、零 Kafka、零 PG** | 切断存储凭据扩散，控制 `ai` 攻击面与依赖树 |
| **协议形态** | 纯 Envoy gRPC 回调与控制通道 | HTTP/SSE 反向代理（H2C over UDS 走 Envoy Egress） | 监听协议、缓冲模型与排空周期天然一致 |

### 2.3 `--role` 端口、Socket 与单机/生产部署矩阵

#### 控制面 `ingate-control-plane`

| `--role` | 监听端口 / 行为 | 说明 |
| --- | --- | --- |
| `api` | `:8080`（HTTP Admin API + 可选内嵌 Console 静态资源） | 管理接口、认证、Dry-Run 校验、配置读写 |
| `xds` | `:18000`（gRPC mTLS） | Delta ADS 推送、15s 双向心跳（节点 ACK/NACK 聚合 + 下发 `active_edge_count`）、私网探测指令下发 |
| `analyzer` | 无对外端口（后台 Worker） | API 资产聚类、登录规则总结与账号画像 |
| `all`（默认） | 单进程并行监听 `:8080` + `:18000` + `:9090`（health/metrics） | 单机一体化启动，`api` 写完 PG 通过 `configstore` 直接唤醒同进程 `xds`；默认关闭重聚类大扫表 |
| `--config-file` | 只读 DB-less YAML 模式 | 零 PG 5 分钟试用与 GitOps；自动禁用 Admin 写操作与安全闭环 |

#### 数据面 `ingate-dataplane`

| `--role` | 监听 Socket / 端口 | 说明 |
| --- | --- | --- |
| `edge` | `/run/ingate/edge/edge-sync.sock`（同步热路径）<br/>`/run/ingate/edge/edge-als.sock`（异步 ALS/日志）<br/>独立 mTLS 管理/反向控制通道（`discovery`） | 同步热路径与异步日志彻底分 Socket、分 `grpc.Server` 实例，根绝 HTTP/2 连接级队头阻塞 |
| `ai` | `/run/ingate/ai/ai.sock`（HTTP/SSE 入口）<br/>出站经 `/run/ingate/egress/egress.sock` 回 Envoy | 唯一持上游明文 Key；通过 `bridge` 经 UDS gRPC 调 `edge` |
| `all`（单机默认） | 单进程并行开启上述监听 + `:9091`（health/metrics） | **依然严禁 `edge/` 与 `ai/` 进程内直调**，统一走 UDS/`bufconn` gRPC 契约 |

#### 渐进式部署档位（同一套二进制、零业务分支）

| 部署档位 | 进程/容器拓扑 | 外部中间件 | 适用场景 |
| --- | --- | --- | --- |
| **极简 5 分钟体验** | `control-plane(--config-file)` + `envoy` + `dataplane(--role=all)` | **无（0 中间件）** | 开发者试用、GitOps 只读边缘节点 |
| **标准单机** | `control-plane(--role=all, 嵌 UI)` + `envoy` + `dataplane(--role=all)` + `PG`（共 4 容器） | **仅 PostgreSQL**（限流/KV 走 `memory`，日志走 `stdout`，`AISnapshot` 走 `memory-only`） | 小团队、内部开发环境、轻量私有化 |
| **中小稳态生产** | 同上，或生产 Helm **3 容器 Pod**（`envoy` + `edge` + `ai`） | **PG + ClickHouse**（同步大批量直写，单机免 Keeper 块去重）+ 按需 Redis | 单集群稳定流量（`edge Pod ≤ 6`、`<15k eps`） |
| **高可用大集群** | 多副本 `control-plane`（可拆 `api/xds/analyzer`）+ N 个 **3 容器数据面 Pod** | **PG（可独立 `ops_dsn`）+ Redis + ClickHouse 集群 + 可选 Kafka** | 百节点生产集群、金融级隔离、实时 API/账号安全分析 |

> **双态默认规则**：单机/Compose 默认 2 容器（`envoy` + `dataplane --role=all`）+ `memory-only`；生产官方 K8s Helm Chart 默认 **3 容器安全基线**（独立 UID + UDS 子目录 + `SO_PEERCRED` + 逆序停机），小客户若要压缩资源可显式配置 `profile=compact`（启动打印降级告警）。

---

## 3. 控制面详细设计（`ingate-control-plane`）

### 3.1 PostgreSQL 唯一配置真源与无锁并发同步

**为什么不用单行计数器 `UPDATE config_meta SET revision = revision + 1`？**
单行更新会让所有并发配置写入在同一行排他锁上串行化并制造大量 MVCC 死元组膨胀。

**为什么不能仅靠 `PG SEQUENCE` + 朴素 `rev <= lastApplied` 或 `pg_snapshot_xmin`？**
1. 并发事务中，事务 A 可能拿到 `seq=100`、事务 B 拿到 `seq=101`；若 B 先提交而 A 后提交，仅靠 `rev <= lastApplied` 会漏掉 `seq=100`。
2. 若仅用 `pg_snapshot_xmin(pg_current_snapshot())` 阻塞推进低水位，同库任意慢查询或 `idle in transaction` 会钉死 `xmin`，导致全网配置巡检停滞。

**最终方案（100% 封装在 `store/configstore` 内部，不泄露给 `service` 与 `reconciler`）**：
1. **无锁版本号生成**：每张声明式资源表包含 `id, cluster, namespace, name, version (乐观锁), spec_revision (BIGINT), spec (JSONB), deleted_at, updated_at`；写入时从无锁 **`PG SEQUENCE`** 分配 `spec_revision`，更新用 `WHERE version = $old` 提供严格 409 Conflict 乐观锁保护。
2. **事务内发布与旁路分离**：
   - `service` **严禁直接调用 `notifier`**，全部下沉到 `configstore` 写方法内。
   - PG 通知模式在 `InTx` 内直接执行 `SELECT pg_notify('ingate_config_changed', rev::text)`，随事务原子提交或回滚；Redis/Memory 模式仅在 `tx.Commit()` 成功后触发 best-effort `onCommit(rev)`（失败仅记日志不回滚业务）。
   - `Status` 与节点收敛态写入严禁递增 `spec_revision`，绝不触发配置重算风暴。
3. **主库轻量摘要巡检（零漏扫、零 `xmin` 钉死）**：
   - `notifier` 仅作为防抖唤醒信号；`reconciler` 每次被唤醒或每隔 15s 兜底巡检时，调用 `configstore.LoadIfChanged(ctx, lastWatermark)`。
   - `configstore` 强制**读主库**（防主从复制延迟导致状态回退），对活跃配置表执行覆盖索引摘要查询：
     `(count(*), bit_xor(spec_revision), max(spec_revision))`（耗时 `< 2ms`，用 `BIT_XOR` 替代 `SUM` 防止 `int64` 溢出）。
   - 只要摘要三元组与不透明的 `Watermark` 不同（无论长事务是否乱序提交小 `seq`），立即触发全量加载；同时 `configstore` 连接池强制配置 `idle_in_transaction_session_timeout = 5s`。

### 3.2 `store` 三拆与双 DSN 物理隔离

PostgreSQL 同实例双连接池只隔离连接数，不隔离 Disk IOPS、`shared_buffers` 与 Autovacuum。因此将 `internal/controlplane/store/` 按存储域严格拆为 3 个子包，并在配置层显式支持双 DSN：

| 子包 | 数据源配置 | 职责 | 连接池与隔离策略 |
| --- | --- | --- | --- |
| `store/configstore` | `config_dsn`（必填） | 网关声明式资源 `Spec`、不可变发布快照表、乐观锁与 `spec_revision` 水位 | 小连接池、短查询超时、仅读主库摘要，保 xDS 发布绝对稳定 |
| `store/opsstore` | `ops_dsn`（可选，缺省复用 `config_dsn` 独立连接池/独立 Schema） | Admin 账户与登录 Session、数据面节点 ACK/NACK 收敛态、API/账号安全资产与告警 | 生产一键指向独立 PG 实例，彻底隔离高频写与 VACUUM 抖动 |
| `store/obsstore` | ClickHouse DSN（可选） | 访问日志、Model/MCP 用量统计只读查询 | 只读连接；`depguard` 严禁 `xds` 导入 `opsstore` 与 `obsstore` |

### 3.3 DB-less 只读 YAML 模式与 K8s CRD 预留门

- **`reconciler` 只依赖一个单方法只读接缝**：
  ```go
  type SnapshotSource interface {
      LoadIfChanged(ctx context.Context, last Watermark) (Snapshot, Watermark, bool, error)
  }
  ```
- **三种后端零侵入复用全套 xDS 与数据面**：
  1. **PostgreSQL 模式（默认）**：`configstore` 实现 `SnapshotSource`。
  2. **DB-less YAML 模式（`--config-file`）**：`reconciler` 内置单文件 YAML 源实现 `SnapshotSource`（支持文件热重载，重载前强制 Dry-Run，失败守 LKG）；**严禁 YAML 中出现明文 Secret/API Key**，只允许 `env://` 与 `file://` 引用。DB-less 模式下自动关闭 Admin 写接口与安全分析闭环，不引入 SQLite 方言维护债。
  3. **未来 K8s CRD 模式**：只需实现 `K8sCRDSource` 将客户集群 `kube-apiserver` 的 CRD 转为同一份 `internal/pkg/spec` 快照，后端 xDS 编译器与数据面零改动。

### 3.4 发布防毒丸闭环与多集群预留

1. **多集群维度（`cluster`）**：所有核心资源表、xDS 节点元信息与不可变发布快照首日内置 `cluster` 字段（默认 `"default"`），支撑未来一套控制面纳管多个 VPC/边缘网关组与定向私网探测。
2. **防毒丸五步护栏**：
   - **落库前 Dry-Run**：Admin 写操作提交前，先在内存预跑一次 `xds` 编译校验（语法、引用完整性、正则合法性、监听冲突），阻断毒丸入库。
   - **不可变发布快照**：每次配置变更生成不可变 `ReleaseSnapshot`（保留近 N 版，如 100 版），支持按 `release_id` 秒级回滚，且利于 xDS 按 `(cluster, instance_group, release_id)` 复用编译缓存。
   - **防抖与分批推送**：`reconciler` 对突发变更做短防抖（如 100~300ms），避免多副本重算惊群；二期支持按 `instance_group` 金丝雀灰度。
   - **节流收敛态上报**：复用数据面 15s 轻量 mTLS 双向心跳上报各节点当前 ACK 的 `release_id` 与 NACK 原因；控制面在 **`xds` 内存中聚合**，每 10~30s 节流批量落 **`opsstore`**（绝不直写 `configstore`）。
   - **NACK 自动回切 LKG**：当数据面 NACK 率超阈值时自动冻结推广并回切至 Last-Known-Good 发布版本。

---

## 4. 数据面详细设计（`ingate-dataplane` + Envoy）

### 4.1 同 Pod 三容器 UDS 安全隔离与有序优雅停机

#### UDS 子目录、UID 与 `SO_PEERCRED` 最小权限
若 `edge` 与 `ai` 共用同 UID 或共享 `/run/ingate` 根目录写权限，一旦暴露面更大的 `edge` 被攻陷，即可 `unlink("ai.sock")` 劫持上游明文密钥或冒充连接 `egress.sock`。生产单 Pod 三容器强制执行：
1. **三容器独立非 root UID**：`envoy`、`edge`、`ai` 各自使用独立非 root UID，挂载同一内存型 `emptyDir (medium: Memory)`。
2. **按所有权拆分子目录**：
   - `/run/ingate/edge/`（仅 `edge` 可写，内含 `edge-sync.sock`、`edge-als.sock`，`0660` 授权 `envoy` 与 `ai` 组连接）
   - `/run/ingate/ai/`（仅 `ai` 可写，内含 `ai.sock`，`0660` 仅授权 `envoy` 组连接，`edge` 无权限）
   - `/run/ingate/egress/`（仅 `envoy` 可写，内含 `egress.sock`，`0660` 仅授权 `ai` 组连接，`edge` 无权限）
3. **`SO_PEERCRED` 对端核验与 `flock` 清理**：`internal/pkg/serve.ListenUnix` 在 `Accept` 建连时一次性执行 `SO_PEERCRED` 校验对端 UID/GID（长连接热路径零开销）；启动监听前持文件锁 `flock` 清理 CrashLoop 残留 `.sock` 文件，杜绝竞态。

#### 逆序优雅停机与宽限期公式
三容器并行收到 `SIGTERM` 时若 `edge` 先退出，正在排空 30s 长 SSE 的 `ai` 将无法完成末尾 `Reconcile` 结算与日志上报。生产 Helm 通过 K8s Native Sidecar / `preStop` 编排严格逆序：
1. **`envoy` 先摘流并排空存量连接**（`envoy_drain`）
2. **`ai` 排空在途长 SSE 流并完成 `WithoutCancel` 末批结算与日志上报**（`ai_sse_drain`）
3. **`edge` 最后执行 `serve.Runner` 末批 Flush**（短超时直写 CH，失败立即转写本地有界 WAL，绝不死等远程数据库）后退出（`edge_flush`）
4. **Pod 宽限期硬公式**：`terminationGracePeriodSeconds ≥ envoy_drain + ai_sse_drain + edge_flush + 15s`。

### 4.2 双 Socket 隔离与 `RoutePolicyIR` 两档编译

1. **废除单一 `edge.sock`，拆为双 Socket + 双 `grpc.Server`**：
   - `/run/ingate/edge/edge-sync.sock`：专职同步热路径（Envoy `ext_proc` + `ai` 的 `Allow/Reconcile`），20~50ms 硬超时、严格并发流控。
   - `/run/ingate/edge/edge-als.sock`：专职异步旁路（Envoy ALS 长流 + `ai` 批量日志），独立大缓冲与背压丢弃，彻底切断日志突发造成的 HTTP/2 队头阻塞。
2. **砍掉独立 Envoy RLS，采用 `RoutePolicyIR` 两档自动编译**：
   - **第一档（零 RPC 极致路径）**：无策略透传路由通过 `typed_per_filter_config` 设 `ext_proc` `disabled: true`（**0 次 gRPC**）；仅需静态单机限流的普通 HTTP 路由直接下发 Envoy C++ 原生 `local_ratelimit`（零 RPC，原生支持 `limit ÷ N`）。
   - **第二档（单跳合流 `ext_proc`）**：凡需动态 Consumer 鉴权、账号识别、不透明 Session 反查或分布式 Redis 精确限流的路由，统一走单跳 `ext_proc`——**编译期强锁 `REQUEST_HEADERS=SEND`，其余 `RESPONSE_HEADERS/BODY` 默认全 `SKIP/NONE`**。单次往返内原子完成「清洗伪造保留头 → 鉴权 → 查 Session KV → 限流判定」，拒绝直接返回 `ImmediateResponse(401/403/429 + Retry-After)`，放行则将 `Principal` 写入不可伪造的 Envoy **`Dynamic Metadata`**。

### 4.3 `ai → edge` 统一桥接、H2C Egress 与防双计

1. **单机与生产 100% 同构的 `ai → edge` 桥接**：
   - 无论单机 `--role=all` 还是生产双进程，**`depguard` 永久严禁 `dataplane/edge/**` 与 `dataplane/ai/**` 互相导入**。
   - 跨角色通信唯一允许经 `internal/pkg/rpc/gen/{policy/v1,als/v1}`：生产走本机 UDS gRPC（~20μs），单机 `--role=all` 走本机 UDS 或组合根 `bufconn`（~10μs），确保单机测通即生产行为一致。
2. **AI/MCP 转发与 Envoy 统一 Egress（含万级 SSE 调优）**：
   - 一期全部走 `Envoy → ai.sock → egress.sock → Envoy → Upstream`，复用统一 Backend Cluster IR（连接池、熔断、异常点驱逐、EDS 热更与上游 mTLS）。
   - **万级 SSE 必须落地的三项调优**：
     1. `ai → egress.sock` 由 HTTP/1.1 升级为 **H2C over UDS**，配置多连接池并限制单连接 `max_concurrent_streams`（防 H2 流表打爆与队头阻塞）；
     2. Envoy `ai` 与 `egress` 路由显式配置 `stream_idle_timeout`（60~120s）与 `per_connection_buffer_limit_bytes`（32~64KB 防慢客户端 OOM）；
     3. SSE 帧解析改用原位扫描，消除每帧多次 `bytes.ReplaceAll` 内存拷贝；上游 4xx/5xx 建连错误实施白名单脱敏映射，严禁透传内部 Cluster 名与拓扑地址。
   - **彻底杜绝双 ALS 重复计量**：仅公网入口 Listener 挂载 Envoy ALS；**`egress.sock` Listener 禁用 Envoy ALS**。`ai` 透传入口注入的 `x-request-id`，将上游耗时、状态码、Model/MCP 明细经 `edge-als.sock` 异步批量上报，按 `request_id` 与入口记录精确关联。
   - **二期可选托管 Provider 直连出向池（Opt-in）**：为支持同请求级跨 Provider 首包 Fallback 并节省 5k+ 并发 SSE 约 15~25% CPU，二期仅对白名单托管 Provider 开放可选直连池，且必须满足四条红线：① 默认关闭，高合规租户可锁死且 NetworkPolicy 禁 `ai` 出网；② 自定义上游与 MCP 永走 `egress.sock`；③ 按 Provider 隔离 `http.Transport` 并强制 Dial 层防 SSRF/DNS Rebinding、TLS 校验、熔断与 `MaxConnsPerHost`；④ 强制经 `edge-als.sock` 上报同口径审计日志。

### 4.4 两阶段防白嫖 Token 计费与 `limit ÷ N` 降级

1. **单次 Lua 原子两阶段预扣结算（消灭高并发超发与断连白嫖）**：
   - `internal/pkg/ratelimit` 定义两方法：`Allow(ctx, CheckReq) (Decision, error)` 与 `Reconcile(ctx, ReconcileReq) error`。
   - **准入预扣（`Allow`）**：单条 Redis Lua 脚本原子校验 RPM + TPM，并按 `promptBytes/3 + min(max_tokens, defaultReserve)` 预扣额度，写入带**短 TTL（2~5 分钟）的 `LeaseID=event_id`**（防止 `ai` 突然 OOM 崩溃导致预扣额度永久锁死）。
   - **流式估算与断连强结算（`Reconcile`）**：`ai` 在 SSE 流式输出过程中本地增量估算已吐出 Token；无论正常结束还是客户端中途主动 `RST`/cancel 断连，均以 **`context.WithoutCancel`** 按 `event_id` 幂等回写差值 `actual - reserved`（多退少补；若上游未返 `usage` 则按本地增量估算值结算）。若 `Reconcile` UDS 瞬断，进入 `ai` 本地有界重试队列并收紧后续准入。
2. **`limit ÷ N` 降级的 `N` 来源与防归零护栏**：
   - 在线节点数 `N` **既不从 Redis 读（故障时不可用），也不塞进 ADS 快照（防 HPA 扩缩容引发全网重编风暴）**。
   - 由控制面复用已有 mTLS 双向轻量心跳（15s 周期 + 30s 防抖）下发 `active_edge_count` 至 `edge` 本地 `atomic.Int32`，以闭包 `peerCount func() int` 注入本地降级限流器。
   - **失联护栏**：控制面失联时绝不将 `N` 归零或重置为 1，始终保留 **Last-Known-Good `N` 且不低于配置的 `min_nodes` 下限**；心跳强制 mTLS 防恶意伪造改 `N`。

### 4.5 快照加密落盘、密钥轮换与私网 Discovery 防线

1. **快照安全分层与 `key_id` 滚动轮换**：
   - ADS 物理拆分为 `EdgeSnapshot`（零上游明文 Key）与 `AISnapshot`（含上游明文 Key）。
   - `AISnapshot` **默认 `memory-only`**（不落盘，首日零 KMS 门槛）；当客户显式开启“控制面失联冷重启恢复”时，必须提供节点独立注入的 KEK（环境变量/KMS，不落快照盘）执行 **AES-256-GCM 信封加密**（随机 96-bit Nonce，AAD 绑定 `node_id+revision`，`0600` 原子 `rename`）；**未配 KEK 时严禁将密钥落盘**。
   - PG 密钥存储与快照密文自第一天起统一携带 **`key_id` 信封头**（`internal/pkg/crypto`），支持双 KEK 同时解密与平滑轮换；控制面与数据面间采用短寿命 mTLS 证书并支持 SDS 热重载。
2. **私网 `discovery` 独立通道与 4 道硬防线**：
   - `discovery` 彻底撤出 `edge-sync.sock`，由控制面经反向控制通道（或独立仅控制面可达的 mTLS 管理口）触发，配独立有界并发信号量（`maxInflight ≤ 8`），与热路径零竞争；上游凭据仅随单次请求透传，用完即焚。
   - 强制 4 道防护：① 自定义 `net.Dialer.Control` 在 DNS 解析后建连前拦截 `Loopback` / `LinkLocal(169.254.0.0/16)` / 非显式管理员白名单私网段（根绝 DNS Rebinding SSRF）；② 禁跨网段重定向（或每跳重校 IP）；③ 硬超时（TLS 3s / Header 3s / 总计 5s）；④ `io.LimitReader(body, 1MB)` 防止 Slowloris 与无限 Chunked 流。

---

## 5. 可观测性、ClickHouse 去重与 API/账号安全闭环

### 5.1 ClickHouse MV 双计根治与量化切 Kafka 红线

**为什么不能简单砍掉 Redis 去重改用 `ReplacingMergeTree`？**
ClickHouse 现有迁移中 `access_log_events`（`ReplacingMergeTree`）挂载了 3 张 `MATERIALIZED VIEW` 写向 `SummingMergeTree` 统计表。**ClickHouse 的 MV 是写入瞬时触发器，在 `ReplacingMergeTree` 后台合并去重之前执行**——一旦本地 WAL 故障重放同一批数据，3 张统计表将永久双计。

**最终根治方案（Go 侧零代码分支 + 确立账本真源）**：
1. **确立真源边界**：**PG / Redis 账本是计费与预算控制的唯一真源**；ClickHouse 仅承担可观测日志与趋势分析统计，绝不反向驱动热路径限流。
2. **确定性批去重**：`edge/als` 的 WAL 批处理器封批即生成确定性 `batchID`，调用 `Sink.WriteBatch(ctx, batchID, events)`；`accesslog/clickhouse` 统一透传 ClickHouse 原生 `insert_deduplication_token = batchID`（且保持 `async_insert = 0` 同步确认防静默丢数）：
   - **单机 ClickHouse（无 Keeper）**：`ReplacingMergeTree SETTINGS non_replicated_deduplication_window = 1000`（CH 23.3+ 在本地磁盘记录近 1000 批哈希，按 2 INSERT/s 覆盖 >8 分钟 WAL 重试窗口），在 3 张 MV 触发前整批拦截重放。
   - **集群 ClickHouse（有 Keeper）**：`ReplicatedReplacingMergeTree`（`replicated_deduplication_window = 1000`）+ `deduplicate_blocks_in_dependent_materialized_views = 1`。
   - 明细查询沿用 `GROUP BY + optimize_aggregation_in_order = 1`，严禁 `FINAL` 性能悬崖。
3. **量化切 Kafka 红线**：
   - 直写模式须将聚批调大至 **5,000~10,000 行（或 2MB / 3~5s）**，将单表+3 MV 的 Part 生成速率压在 CH 安全阈值内（单分区 ≤ 2~3 INSERT/s）。
   - 触发以下**任一量化阈值**时，通过配置无缝切换为可选 **Kafka Sink** + 独立汇聚消费（2~5 万行/批，控 ≤ 2 INSERT/s），且同样由 CH 块级去重兜底、绝不碰限流 Redis：
     - 数据面 **`edge Pod > 6`**；
     - 集群总日志速率 **`> 15,000 events/s`**；
     - 集群总同步写 CH 频次 **`> 3 INSERT/s`**；
     - 或需要多消费者实时流式安全分析/对接外部 SIEM。

### 5.2 API 资产与账号识别自进化闭环（二期沿既定接缝落地）

```mermaid
flowchart LR
    A[1. Envoy 公网 ALS<br/>全量轻量 AccessLog] --> B[2. analyzer 有界微批<br/>5万槽位LRU聚类 → API资产目录]
    B --> C[3. 识别疑似登录/认证 API<br/>仅对1~3条登录路由下发低频采样]
    C --> D[4. 登录采样安全提取<br/>剥离Accept-Encoding + ≤64KB + 并发信号量]
    D --> E[5. 确认账号规则落 configstore<br/>xDS 下发 Envoy ext_proc]
    E --> F[6. 实时识别写入 Dynamic Metadata<br/>不透明Session同步短超时写kv]
    F --> G[7. 实时按账号限流/封禁<br/>+ 新日志自动带 Principal 打标]
    G -.->|反哺账号画像与异常告警| B
```

关键工程约束：
1. **压缩体与抗慢速 Body DoS**：仅对命中的 1~3 条登录/采样路由在 `ext_proc` 请求头阶段改写 `Accept-Encoding: identity`（若上游强返 `gzip/br` 则走 ≤64KB 受限解压防 Zip Bomb）；Body 超 64KB 直接放行不返回 500；配独立读超时与并发信号量，超载即降级跳过采样，绝不拖垮 `edge-sync.sock`。
2. **消灭写 Redis 竞态与显式降级语义**：不透明 Session（如 `JSESSIONID` / 随机 Token）在登录响应阶段**必须同步短超时写入 `kv`（5~20ms 硬超时，失败不阻断登录仅打点）**后再向 Envoy 返回 `Continue`，消灭前端瞬间并发请求的匿名穿透。当 Redis 抖动时，身份 `kv` 绝不伪装 `limit ÷ N`，节点保留短 TTL 只读热缓存，未命中按路由策略显式 `FailOpen`（打 `session_degraded` 标）或高敏路由 `503 FailClosed`。
3. **有界内存分析**：`analyzer` 禁止全量扫明细，采用微批 + 固定上限 LRU 路径归一化表（5 万槽位淘汰低频长尾）；单机 `--role=all` 默认关闭重聚类，生产独立部署 `--role=analyzer` Pod 限资源，单机消费 ClickHouse 游标，大集群消费 Kafka Consumer Group（按 `host`/`principal` 分区）。
4. **统一 `Plugin` 编排契约**：`internal/pkg/spec` 预留统一 `Plugin` 配置位，安全分级执行——官方签名内建支持 `ext_proc` / 未来 Dynamic Modules（防第三方崩溃引发 Envoy `SIGSEGV`）；第三方自定义插件仅开放带内存/CPU 配额沙箱的 Envoy **Wasm (ECDS)** 或外部 `ext_proc`。

---

## 6. 代码架构、4 个极简接缝、包树与 `depguard` 门禁

### 6.1 为什么干掉顶层 `pkg/` 并只留 4 个极简接缝？

1. **移除顶层 `pkg/`**：Ingate 是单仓自包含产品，前端是 TypeScript、Envoy 走 Protobuf xDS，无外部 Go 仓库直接导入内部资源结构；将跨面纯模型收进 `internal/pkg/spec` 可彻底消除过早的公开 SemVer 负担（未来若发布 Go SDK 再独立暴露稳定模块）。
2. **4 个单职责接缝 + 业务接口不暴露 `Close()`**：
   - `internal/pkg/notifier`：配置变更唤醒（顶层接口+内存实现；重驱动放 `notifier/{pg,redis}`）。
   - `internal/pkg/ratelimit`：两阶段原子限流与 Token 配额（顶层接口 `Allow`/`Reconcile` + 内存实现；重驱动放 `ratelimit/redis`）。
   - `internal/pkg/kv`：精确 TTL 键值映射，服务不透明 Session 等（顶层接口+内存实现；重驱动放 `kv/{pg,redis}`）。
   - `internal/pkg/accesslog`：`AccessEvent` 契约 + 批写入 `Sink.WriteBatch(ctx, batchID, events)` + `stdout`/`noop`/`multi`（重驱动放 `accesslog/{clickhouse,kafka}`）。
   - **生命周期统一交由 `internal/pkg/serve.Runner`（`Run(ctx) error`）**：主动循环（订阅器、异步 WAL 刷盘器）实现 `Runner`（退出时 `context.WithoutCancel` 有界末批 Flush）；被动句柄（连接池、`kv`、`ratelimit`）由组合根 `defer + errors.Join` 逆序关闭，业务接口绝不污染 `Close()`。
   - **消除 `--role` 装配意大利面条**：`app.go` 将 `--role` 解析为 `roleMask`，每个角色独立 `wireAPI` / `wireXDS` / `wireAnalyzer` / `wireEdge` / `wireAI` 返回 `[]serve.Runner`，最终单行 `serve.Run(ctx, runners...)` 编排。
   - **统一契约测试（Contract Test）**：每个接缝编写一套公共行为测试函数，同时灌入内存实现与 Redis/PG/CH 实现运行，从 CI 层锁死单机与集群语义等价。

### 6.2 最终包结构（零重名、零泛化包、1:1 对齐 `cmd/` 与 `internal/`）

```text
cmd/
├── ingate-control-plane/         # --role=all|api|xds|analyzer（+ --config-file DB-less）
└── ingate-dataplane/             # --role=all|edge|ai

internal/
├── controlplane/                 # conf/ + app.go（roleMask + wire* 装配）
│   ├── api/                      # 纯 HTTP Request/Response DTO 叶子包（零框架/零驱动）
│   ├── types/                    # 管理面查询/分页/视图纯类型（零框架/零驱动）
│   ├── errno/                    # 控制面业务错误码叶子包
│   ├── server/                   # Gin HTTP（可选内嵌 Console）+ gRPC xDS/心跳/探测 Server
│   ├── middleware/               # Auth / CSRF / Namespace
│   ├── handler/                  # 薄 Handler（复用 ginx/core 泛型 helper）
│   ├── service/                  # 业务逻辑 + Dry-Run 预演 + 有状态校验
│   ├── store/
│   │   ├── configstore/          # config_dsn：配置真源 + 不可变发布快照 + SEQUENCE + pg_notify + 摘要水位
│   │   ├── opsstore/             # ops_dsn：Admin Session + 节点收敛态 + API/账号安全资产
│   │   └── obsstore/             # ClickHouse 只读观测查询
│   ├── reconciler/               # 水平触发调谐（只依赖只读 SnapshotSource：PG 或 DB-less YAML）
│   ├── xds/                      # Envoy Delta ADS（RoutePolicyIR 两档 + 统一 Egress IR）+ 心跳聚合 + LKG
│   └── analyzer/                 # 有界微批 API 资产聚类 / 登录规则总结 / 账号画像
│
├── dataplane/                    # conf/ + app.go（roleMask + wireEdge/wireAI）
│   ├── snapshot/                 # ADS 客户端 + 不可变内存态（默认 memory-only；可选 key_id AEAD 落盘）
│   ├── edge/                     # server.go（edge-sync.sock + edge-als.sock + 独立探测控制通道）
│   │   ├── policy/               # 鉴权 / 限流 / 两阶段 Token 预扣结算（LKG N 降级）
│   │   ├── extproc/              # 单跳合流 ext_proc（账号识别 / 登录采样 → Dynamic Metadata）
│   │   ├── als/                  # Envoy ALS & ai 日志接收 + 本地有界 WAL（serve.Runner 末批 Flush）
│   │   └── discovery/            # 独立并发上限(≤8) + 4 道 SSRF/DNS-Rebinding/Slowloris 防线
│   └── ai/                       # server.go（ai.sock，零 Redis/CH）
│       ├── model/                # LLM 多协议代理、流式本地 Token 估算、Key 池与 Fallback
│       ├── mcp/                  # MCP 代理、聚合与 Tool 权限治理
│       ├── egress/               # H2C over UDS 经 egress.sock 回 Envoy（egress 禁 ALS 防双计）
│       └── bridge/               # 经 UDS/bufconn gRPC 调 edge（Allow / Reconcile / ReportLogs）
│
└── pkg/                          # 全部共享包收口于 internal/pkg，零 k8s.io/* 依赖
    ├── spec/                     # 跨面纯值模型（含 cluster 与 Plugin 编排位）+ 无 IO 结构校验
    ├── notifier/                 # 接缝 1：接口+内存实现；子包 notifier/{pg,redis}
    ├── ratelimit/                # 接缝 2：Allow/Reconcile 接口+内存实现；子包 ratelimit/redis
    ├── kv/                       # 接缝 3：TTL KV 接口+内存实现；子包 kv/{pg,redis}
    ├── accesslog/                # 接缝 4：AccessEvent + WriteBatch(batchID)；子包 accesslog/{clickhouse,kafka}
    ├── crypto/                   # 带 key_id 信封头的 AES-256-GCM 加密（PG 密钥 + 可选快照落盘）
    ├── db/{postgres,clickhouse}/ # 关系/列存驱动与迁移（隔离于 redis）
    ├── redis/                    # 独立 Redis 客户端（区分数据面 ≤20ms 短超时 vs 控制面常规超时）
    ├── errorsx/                  # 双协议统一结构化错误
    ├── ginx/                     # Gin core 泛型 helper & 通用中间件
    ├── rpc/                      # 内部 proto & gen（policy/v1, als/v1, control/v1）
    ├── serve/                    # Runner 生命周期 + ListenUnix（含 0660/flock/SO_PEERCRED/H2C）
    └── log/                      # 结构化日志
```

### 6.3 命名消歧记录（为什么这样命名）

| 调整前 | 调整后 | 原因 |
| --- | --- | --- |
| `internal/pkg/server` | `internal/pkg/serve` | 消除与 `controlplane/server` 同文件撞名（告别 `pkgserver` 别名） |
| `internal/pkg/unixsocket` | 并入 `internal/pkg/serve` | 仅 ~170 行监听辅助，与 `ListenUnix` / `flock` / `SO_PEERCRED` 天然内聚 |
| `internal/pkg/db/redis` | `internal/pkg/redis` | Redis 非 SQL/列存库，独立成包便于 `depguard` 精准拦截与超时分层 |
| `internal/pkg/gateway` | `internal/pkg/spec` | 避免与产品名同义沦为大杂烩 `util` 包，严格限定为跨面纯配置/领域模型 |
| `internal/pkg/quota` | 拆为 `ratelimit` + `kv` | 限流（可 `limit÷N`）与身份 Session KV（精确语义）降级契约冲突，彻底解耦 |
| `dataplane/edge/accesslog` | `dataplane/edge/als` | 消除与 `internal/pkg/accesslog` 同名冲突 |
| `dataplane/runtime` | `dataplane/snapshot` | 避免遮蔽 Go 标准库 `runtime`，语义直指不可变配置快照；数据面仅引 `discoveryv3` 不撞名 |
| `internal/analyzer` | `internal/controlplane/analyzer` | `cmd/` 与 `internal/` 严格 1:1 对齐，未来独立拆二进制时再外提 |

### 6.4 `.golangci.yml` `depguard` 静态门禁清单

首日写入 `.golangci.yml` 并随 CI 强制校验：
1. `internal/dataplane/edge/**` ↔ `internal/dataplane/ai/**` **双向严禁互导**（跨角色通信唯一允许 `internal/pkg/rpc/gen/**`）。
2. `internal/dataplane/ai/**` **严禁导入** `internal/pkg/db/**`、`internal/pkg/redis/**`、`internal/pkg/ratelimit/**`、`internal/pkg/kv/**`、`internal/pkg/accesslog/clickhouse`、`internal/pkg/accesslog/kafka`。
3. `internal/dataplane/edge/**` **严禁导入** `internal/pkg/db/postgres`。
4. `internal/controlplane/xds`、`reconciler`、`analyzer` **严禁导入** `controlplane/{api,server,middleware,handler}`；且 `xds`、`reconciler` **严禁导入** `store/opsstore`、`store/obsstore` 及任何 SQL 驱动。
5. `internal/pkg/spec`、`internal/controlplane/{api,types,errno}` **严禁导入** Web 框架（Gin/HTTP Server）与任何数据库/缓存/MQ 驱动。
6. 全仓 **严禁导入** `k8s.io/**`。

---

## 7. 分阶段实施与验收路线

### 一期（MVP — 立稳零债骨架，全套生产红线首日落地）
1. **工程骨架与门禁**：建立 `cmd/{ingate-control-plane,ingate-dataplane}` 与目标包树，落地全部 `depguard` 门禁、`serve.Runner`（含 `ListenUnix` 的 `0660`/`flock`/`SO_PEERCRED`/H2C）及 4 个接缝的 Contract Test。
2. **控制面合一（去 `apiserver/etcd/CQRS`）**：落地 `store/{configstore,opsstore,obsstore}`（双 DSN + 无锁 `SEQUENCE` + `InTx pg_notify` + 主库 `(count, bit_xor_rev, max_rev)` 摘要水位）、`crypto`（预埋 `key_id`）、Dry-Run 预演、不可变发布快照、15s 双向心跳（ACK/NACK 节流落 `opsstore` + `active_edge_count`）、NACK 回切 LKG、短寿命 mTLS 轮换与可选 DB-less `--config-file` YAML 模式。
3. **数据面重塑**：合并为 `ingate-dataplane`（`--role=all|edge|ai`）、`edge-sync`/`edge-als` 双 Socket、`RoutePolicyIR` 两档编译（砍独立 Envoy RLS）、`ai` H2C over `egress.sock`（禁 egress ALS）+ 零拷贝 SSE + 流控参数、单条 Lua 两阶段 `Allow/Reconcile`（含预扣短 TTL、`WithoutCancel` 断连结算、LKG `N` 降级）、4 道防线私网 `discovery`、`AISnapshot` 默认 `memory-only`（可选 KEK 加密落盘）。
4. **可观测与双态交付包**：落地 `accesslog.Sink.WriteBatch(batchID)`（单机 CH `non_replicated_deduplication_window = 1000` / 集群 `ReplicatedReplacingMergeTree`）；同步交付“单机 5 分钟 Compose”与“生产 3 容器安全基线 Helm Chart”（含逆序优雅停机公式）。

### 二期（沿既定接缝平滑演进，不拆承重墙）
1. **API & 账号安全闭环**：落地 `controlplane/analyzer`（5 万槽位有界 LRU 聚类 + 登录规则总结）、登录路由定向采样（剥离 `Accept-Encoding` + 64KB 熔断 + 并发信号量 + 同步短超时写 `kv`）。
2. **AI 商业化纵深**：白名单托管 Provider 可选直连出向池（4 条安全红线）、多租户定价表与 FinOps 预算账本、多 `instance_group` 金丝雀编排。
3. **生态与超大规模扩展**：KMS/Vault 自动密钥与证书轮换、第三方沙箱 Envoy Wasm 插件生态、大集群 Kafka Sink（沿 `edge Pod > 6 / >15k eps / >3 sync INSERT/s` 红线切换）。

### 关键实测验收门槛（上线前必测）
- 普通 HTTP 路由 2 万 QPS 下 `ext_proc`（`REQUEST_HEADERS=SEND`）CPU 与 P99 延迟基线；
- 5,000 并发长 SSE 流下 H2C over UDS 内存占用与客户端中途 `RST` 防白嫖结算验证；
- 三容器同 Pod 滚动升级（`SIGTERM`）期间零 502、零 Token 漏结算、零日志丢失验证；
- 单机 ClickHouse `non_replicated_deduplication_window = 1000` 下 WAL 故障重放验证 3 张 MV 零双计；
- PG 并发长事务乱序提交下 `(count, bit_xor_rev, max_rev)` 摘要巡检零漏扫验证。
