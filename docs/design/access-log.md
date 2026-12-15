# 网关访问日志设计

## 1. 目标与方案

控制台按命名空间查询公网请求，展示入口响应、耗时、路由和上游。模型请求附带调用方、模型映射、流中断状态和已上报的 Token；MCP 请求附带调用方、后端服务、JSON-RPC 方法、工具或资源名称及错误原因。概览使用预聚合数据展示请求趋势、HTTP 错误率、平均耗时和 Token 用量。首版面向运行监控和排障。计费与结算需要独立的计量及修正契约。

| 决策 | 依据 |
| --- | --- |
| 公网 Envoy 和 AI Proxy 分别上报，由旁路 ALS 收集 | 两者各自知道入口结果和模型用量。共享请求 ID 即可关联，日志积压留在旁路。Agent Router 的示例从 Envoy 动态元数据取模型字段，适合其 Envoy 内的处理位置。 [Agent Router 访问日志示例](https://github.com/theagentrouter/agent-router/blob/2631be5128ff02d58ebcd10c1beb0b4a273308ef/examples/access-log/basic.yaml#L39-L62) |
| ALS 内存直发 Kafka，断连时用本地磁盘缓冲 | 内存路径省一次磁盘写入，Kafka 和磁盘分别接住下游变慢、Broker 不可达时的积压。代价是落盘或投递前的内存记录可能随进程退出丢失。 [rsyslog 磁盘辅助队列](https://docs.rsyslog.com/doc/concepts/queues.html) |
| 独立 Go 消费进程按分区串行组批，使用 Redis 去重 | OpenMeter 在写 ClickHouse 前去掉重复事件，写入确认后更新去重标记和 Kafka 位点。独立进程便于按分区扩容，也能直接控制 Redis、ClickHouse 和提交之间的顺序。Kafka Connect 自带消费与批写，采用它要另行适配这里的事件校验、去重和失败处理。 [OpenMeter 的方案演进](https://openmeter.io/blog/consistent-kafka-consumer) |
| ClickHouse 在写入时聚合，异常时按日补算 | 预聚合避免看板扫描明细，也使晚到事件在入库后立即进入对应时间桶。常态去重交给消费者。低概率的统计偏差按范围修复，日常无需反复扫描留存明细。 [ClickHouse 增量物化视图](https://clickhouse.com/docs/concepts/features/materialized-views/incremental-materialized-view) |

## 2. 总体架构

```text
HTTP   Client ─── Envoy (public) ────────────────────────── HTTP backend
Model  Client ─── Envoy (public) ─── AI Proxy ─── Envoy (egress) ─── Model backend
MCP    Client ─── Envoy (public) ─── AI Proxy ─── Envoy (egress) ─── MCP backend

                  Envoy (public)       AI Proxy
                        │                 │
                    Envoy ALS v3   ModelLog / MCPLog RPC
                        │                 │
                        └─────┐     ┌─────┘
                              ▼     ▼
     Local disk queue ◀───── ingate-als ─────▶ Kafka
          recovery └────────────▲                │
                                                 ▼
                         Redis ◀──────── ingate-sink-worker
                                                 │
                                                 ▼
                                          ClickHouse events ───▶ ClickHouse minute stats
                                                 │                        │
                                                 └────────────┐   ┌───────┘
                                                              ▼   ▼
                                                             Admin API
                                                                  │
                                                                  ▼
                                                               Console
```

每组数据面就近部署 `ingate-als`，Envoy 与 AI Proxy 经受保护的 Unix socket 上报日志。Controller 只给公网 Envoy 监听器配置 ALS。模型请求虽经过两次 Envoy，入口访问事件仍由公网 Envoy 产生一次。AI Proxy 使用自己的异步队列提交模型详情。日志接收、Kafka 投递和 ClickHouse 写入均在公网请求处理之外。未匹配路由的请求没有所属命名空间，命名空间日志与统计仅纳入可归属的入口请求。 [现有 Envoy ALS 接线](../../internal/controllermanager/dataplane/envoy/filters.go) · [现有 AI Proxy 上报](../../internal/aiproxy/accesslog.go)

`ingate-sink-worker` 和 ALS 独立部署。Kafka 承接跨进程传输和积压，Redis 保存已入库事件的去重标记，ClickHouse 提供明细与预聚合结果。Admin API 沿用管理端鉴权和命名空间查询边界，使用独立的 ClickHouse 只读账号。 [管理端鉴权决策](../decisions/0004-admin-authentication.md) · [命名空间决策](../decisions/0013-namespaced-resources.md)

## 3. 事件与 Kafka 契约

### 3.1 请求和事件身份

公网 Envoy 清除调用方传入的 `X-Request-ID`，生成 UUID，用于内部转发、公网响应和日志。命名空间来自 Controller 编译后的路由归属。AI Proxy 从受保护的入口取得这两个值。

各类事件共用公网请求开始时间 `start_time`。公网入口启用 ALS 时，Envoy 为模型与 MCP 转发覆盖写入 `x-ingate-request-start-time`，值取 `%START_TIME%`。关闭 ALS 时移除该请求头，AI Proxy 缺少有效标识或可信时间时跳过该条模型或 MCP 日志。时间统一为 UTC 毫秒。 [Envoy 格式化指令](https://www.envoyproxy.io/docs/envoy/latest/configuration/advanced/substitution_formatter#supported-commands)

| 对象 | 标识与语义 |
| --- | --- |
| 一次公网请求 | `namespace + request_id`。列表以它关联入口和模型或 MCP 详情。 |
| 一条访问日志事件 | `namespace + request_id + access_log`。来源为公网 Envoy，记录 HTTP 状态及总耗时。 |
| 一条模型日志事件 | `namespace + request_id + model_log`。来源为 AI Proxy，记录实际模型、已知 Token 和流结束结果。 |
| 一条 MCP 日志事件 | `namespace + request_id + mcp_log`。来源为 AI Proxy，记录 MCP 方法、目标名称（工具、资源或提示）、调用方、后端、流中断状态和错误原因，不记录工具参数或响应体。 |
| Kafka 分区键 | `<namespace>/<request_id>`。同一请求的各类日志进入同一分区，各自保留事件身份。 |

一次请求最多产生入口事件与一条模型或 MCP 详情事件。重试沿用原来的事件身份、开始时间和载荷。普通 HTTP 请求只有入口事件。模型和 MCP 详情日志可能先到或晚到。公网 HTTP 200 可与流中断同时出现。Token 未上报时保持缺失，已上报的 0 仍是有效值。

### 3.2 消息格式与分区

Topic 为 `ingate.access-logs.v1`，消费组为 `ingate-sink-worker`。一条消息保存一个 protobuf 事件。公共字段为 `namespace`、`request_id` 和 `google.protobuf.Timestamp start_time`，载荷使用 `oneof` 区分 `access_log`、`model_log` 和 `mcp_log`。三类载荷字段与明细表对应，Token 使用 `optional uint64`。本地 `ReportModelLogs` 与 `ReportMCPLogs` 协议携带公网请求开始时间。 [模型批量协议](../../internal/pkg/rpc/proto/als/v1/model_log.proto) · [MCP 批量协议](../../internal/pkg/rpc/proto/als/v1/mcp_log.proto)

生产端和磁盘回放共用同一个分区键及分区器。Topic v1 的分区数在使用期间固定，扩分区先规划 Topic 切换并排空旧链路，避免同一键在切换期间落入两个分区。同一分区按位点处理，两类事件的关联仍允许乱序到达。Topic 采用 `cleanup.policy=delete`，因为共享分区键下允许保留两条不同事件，生产部署预建 Topic，并用 TLS、SASL 和独立账号限制访问。 [Kafka 分区与顺序](https://kafka.apache.org/intro) · [OpenMeter 分区策略](https://openmeter.io/blog/consistent-kafka-consumer#idempotent-processing)

ALS 从 Envoy 和模型载荷提取明细表所需字段。请求路径去掉查询字符串并按现有规则截断，事件只携带表中列出的诊断字段。消费端校验协议、命名空间、UUID、开始时间、事件类型和分区键。原始载荷留在源 Topic 的保留期内供故障排查。 [现有 ALS 字段处理](../../internal/als/server.go)

## 4. ALS 投递与磁盘队列

1. ALS 校验并把记录交给有界队列。模型 RPC 成功表示整批被接收，队列无法为整批预留空间时返回可重试错误。AI Proxy 继续使用异步上报及有限重试。Envoy ALS 流没有逐批持久化确认，队列用尽时新到事件计数后丢弃。 [Envoy ALS v3 协议](https://www.envoyproxy.io/docs/envoy/latest/api-v3/service/accesslog/v3/als.proto)
2. ALS 通过 `franz-go` 异步提交记录，最多同时等待 512 条 Kafka 投递结果，相当于四个满批次。客户端按分区组批、压缩和流水线发送，逐条确认后释放内存。生产配置使用 `acks=all`、三副本和 `min.insync.replicas=2`。 [Kafka 生产者配置](https://kafka.apache.org/41/configuration/producer-configs/) · [Kafka Topic 配置](https://kafka.apache.org/41/configuration/topic-configs/)
3. 投递失败、在途预算用完或磁盘积压占住投递窗口时，待发记录进入 ALS 独占卷上的 `go-diskqueue`。每条记录按 4 字节键长度、键、值编码，键和值都可以包含零字节。磁盘批次保存每条记录的长度，最多包含 128 条。分段上限从 `queue_bytes` 推导且最多为 8 MiB。容量按分段文件长度检查，包含消息帧和库隔离为 `.bad` 的分段。可轮转的分段至少能容纳两个磁盘批次，避免单批分段被预读后在轮转时留下已消费文件。 [go-diskqueue 固定版本](https://github.com/nsqio/go-diskqueue/tree/ff2a02e5299f130a68a7ffa6d200b9bb55671b73)
4. ALS 通过 `PeekChan` 读出一批并异步回放，等整批得到 Kafka 确认才推进磁盘队列。进程内只重试出错的记录，等待间隔从 200 毫秒增至最多 5 秒。进程在确认前退出时，整批仍可重新投递，已被 Kafka 接收的部分可能重复。库自动删除已消费的封闭分段，空队列再次写入时回收末段。仍只在内存的直发记录可能在强杀时丢失。

`queue_path` 指向由 ALS 独占的目录，新建目录时使用 `0700`，配置示例为 `/var/lib/ingate/access-logs/queue`。升级前用旧版 ALS 将 `queue.db` 中的积压投递完，再切换到新目录。磁盘满或写盘失败后继续使用有界内存，内存耗尽时按上报协议拒收或丢弃。停止接收时给在途 RPC 最多 5 秒退出，随后强制关闭 gRPC 连接。ALS 再收集 Kafka 投递结果并落盘剩余记录。磁盘容量不足时，停机会报告写回失败。

## 5. Kafka 消费与写入确认

### 5.1 分区内串行，分区间并行

`ingate-sink-worker` 直接使用 `franz-go` 管理批次和位点，使用 `clickhouse-go/v2` 批量写入。Redis 复用项目的 `UniversalClient`，Redis Cluster 下以每条 key 一个命令的 pipeline 执行批查和批写，并按命令结果区分不存在、成功和错误。组合根负责连接探测与关闭。 [franz-go 消费组](https://pkg.go.dev/github.com/twmb/franz-go/pkg/kgo) · [ClickHouse Go 驱动](https://clickhouse.com/integrations/go) · [项目 Redis 客户端](../../internal/pkg/redis/redis.go) · [Redis 接入决策](../decisions/0007-redis-client-lifecycle.md)

同一个分区一次只处理一批，正常持有期间由消费组分配给一个消费者。相同事件进入同一分区后，同批副本可在内存中去重，后续批次可以看到前一批写入的 Redis 标记。如果两个副本落入不同分区，两个进程可能同时查到 Redis 中没有该 key，随后各自写入 ClickHouse。不同请求可分布到不同分区并行处理，同一请求的两类事件仍分别去重。 [OpenMeter 生产分区键与去重约束](https://github.com/openmeterio/openmeter/blob/main/openmeter/ingest/kafkaingest/collector.go#L132-L163)

### 5.2 批次处理

1. 拉取有界批次并关闭自动提交。同一分区按位点校验和去重，不同分区分别处理和提交。每个分区的单次处理最多 25 秒。发生短暂错误时保留该分区的当前批次，以 200 毫秒起步、最高 5 秒的指数退避原地重试。当前拉取返回的各分区处理完再进行下一次拉取。
2. 用 Redis `GETEX` 批查已入库标记并刷新命中键的 TTL。将未命中事件同步 INSERT 到 ClickHouse，设置 `async_insert=0` 和 `materialized_views_ignore_errors=0`。收到 ClickHouse 确认后，再用带 TTL 的标记记录新事件已入库。Redis 批写失败时从标记阶段重试，避免重复发出已确认的 INSERT。
3. 将永久无效记录发送到 `ingate.access-logs.dlq.v1`，消息只包含源 Topic、分区、位点和错误类别。等待 Kafka 确认后再提交该分区最后一个位点。部分死信投递失败时只重试未确认的消息，提交位点失败时只重试提交。
4. 重试过程中阻止当前拉取批次被重平衡打断。消费会话失去提交资格时重新入组，从 Kafka 已提交位点恢复。位点因保留期越界时停止并报错。

```mermaid
sequenceDiagram
    participant K as Kafka
    participant W as Sink Worker
    participant R as Redis
    participant C as ClickHouse
    K-->>W: 返回一个或多个分区的记录
    Note over W: 以下步骤在每个分区独立执行
    W->>W: 校验并按事件身份去重
    W->>R: 批查标记并刷新命中的 TTL
    R-->>W: 返回命中结果
    W->>C: 同步写入未命中的事件
    C-->>W: 确认写入
    W->>R: 写入带 TTL 的标记
    R-->>W: 确认标记
    W->>K: 发送本批死信并等待确认
    W->>K: 提交已完成的连续位点
```

Worker 只接受保留期内及最多快于当前时钟 5 分钟的事件。去重采用三层处理。Redis 默认使用 `dedup_ttl: 900s` 的滑动窗口，通过已入库标记拦截近期重试和重放，最低可配置为 60 秒，Redis 需支持 `GETEX`（6.2 起）。ClickHouse 的 `ReplacingMergeTree` 明细按事件身份归并超出窗口的重复写入。增量物化视图可能已将重复写入计入分钟表，少数需要修正的日期可用单日对账 SQL 从去重明细重算。 [OpenMeter 批次确认与异常处理](https://github.com/openmeterio/openmeter/blob/f4015e466d486b41285a8e247d80a09664fcb756/openmeter/sink/sink.go#L319-L369) · [单日对账 SQL](../../deploy/clickhouse/reconcile-access-log-day.sql)

### 5.3 失败后的可见结果

| 故障位置 | 恢复与影响 |
| --- | --- |
| ClickHouse 写入前失败或不可达 | 新事件未写入 Redis 标记，位点保持原状。Worker 原地重试该批次。 |
| ClickHouse 已接收，INSERT 响应丢失或明细与视图写入结果不一致 | 重试已提交状态不明的批次，明细或统计可能发生部分写入。记录批次并核对受影响的时间范围。 |
| ClickHouse 成功，Redis 标记成功，Kafka 提交失败 | 原地重试提交。重新入组后若重读，仍有效的 Redis 标记可以跳过已入库事件。 |
| ClickHouse 成功，Redis 标记与 Kafka 位点都未保存 | 重读时可能写入第二次。明细列表仍按请求归并，增量统计可能多计。已知故障记录批次，突然退出由进程重启和消费组恢复线索排查。 |
| ClickHouse 成功，Redis 标记失败 | 重试标记阶段，等写入确认后再发送死信及提交位点。 |
| ALS 或 AI Proxy 突然退出 | 仍在内存且尚未落盘或投递的记录可能缺失。已到达的入口事件照常展示，缺少模型详情时留空。 |
| ALS 回放批次已部分送达 Kafka，然后在整批确认前被强杀 | 重启后从仍留在磁盘的批次重新发送，可能重复投递已经到达 Kafka 的记录。 |

正常停机取消当前拉取与重试。下一实例从已提交位点恢复尚未确认的批次。这条链路按至少一次交付处理已进入 Kafka 的有效事件，重复由分区内串行和 Redis 标记控制。ClickHouse INSERT 与依赖视图的超时可能留下不确定结果，后台合并明细也不会撤销已经写入分钟表的计数。 [ClickHouse INSERT 重试限制](https://clickhouse.com/docs/concepts/features/operations/insert/deduplicating-inserts-on-retries#limitations)

## 6. ClickHouse 存储与查询

### 6.1 事件明细

明细一行保存一个事件，字段对应 [Admin API 访问日志协议](../../api/admin/v1/accesslog.proto)。Schema 迁移文件维护在 [internal/pkg/db/clickhouse/migrations/00001_create_access_logs.sql](../../internal/pkg/db/clickhouse/migrations/00001_create_access_logs.sql)，由 `ingate-sink-worker migrate --conf <config>` 通过 `goose` 统一执行（与控制面 PostgreSQL 的 `ingate-admin-api migrate` 对称）。HTTP 方法、路径、状态、耗时、集群和响应原因来自公网 Envoy。模型路由、调用方、模型服务、模型名、用量、流结果、降级与尝试次数，以及 MCP 路由、调用方、后端、方法和目标名来自 AI Proxy。`route_name` 按类型保存各自观察到的路由。类型无关字段使用默认值，未知 Token 保持 `NULL`，HTTP 状态码 `0` 表示未记录到响应状态。

```sql
CREATE TABLE access_log_events
(
    namespace LowCardinality(String) COMMENT '资源所属命名空间',
    request_id UUID COMMENT '公网请求唯一标识（X-Request-ID）',
    start_time DateTime64(3, 'UTC') COMMENT '请求开始时间（UTC 毫秒精度）',
    event_type Enum8('access_log' = 1, 'model_log' = 2, 'mcp_log' = 3) COMMENT '事件类型：公网访问/模型推理/MCP 调用',
    method LowCardinality(String) COMMENT 'HTTP 请求方法',
    path String COMMENT 'HTTP 请求路径',
    status_code UInt16 COMMENT 'HTTP 响应状态码',
    duration_ms UInt64 COMMENT '请求总耗时（毫秒）',
    route_name String COMMENT '命中的路由资源名称',
    upstream_cluster String COMMENT '上游集群标识',
    response_detail String COMMENT 'Envoy 响应标志或错误详情',
    rate_limit_rule String COMMENT '触发限流的规则名称',
    consumer_name String COMMENT '调用方名称',
    backend_name String COMMENT '实际服务的上游后端名称',
    requested_model String COMMENT '客户端请求的模型名',
    upstream_model String COMMENT '发往上游的实际模型名',
    input_tokens Nullable(UInt64) COMMENT '输入 Token 数量',
    output_tokens Nullable(UInt64) COMMENT '输出 Token 数量',
    interrupted Bool COMMENT '响应是否在中途被中断',
    reason String COMMENT '错误或中断原因码',
    fallback Bool COMMENT '是否发生模型上游降级（含切换尝试或冷却直落备层）',
    attempt_count UInt16 COMMENT '本次请求上游尝试次数',
    mcp_method LowCardinality(String) COMMENT 'MCP JSON-RPC 方法名',
    mcp_name String COMMENT 'MCP 工具、资源或提示词名称'
)
ENGINE = ReplacingMergeTree
PARTITION BY toDate(start_time)
ORDER BY (namespace, start_time, request_id, event_type)
TTL toDateTime(toDate(start_time), 'UTC') + INTERVAL 8 DAY
COMMENT '公网访问、模型推理与 MCP 调用事件明细表';
```

DDL 使用单分片本地表语法。明细示例保留当天与之前七个完整 UTC 日，生产按查询和补算需求定值。消费端对已超出明细保留期的事件登记死信原因，避免旧记录写入后立即过期。自建多副本部署分别使用复制版表引擎。`ReplacingMergeTree` 以完整排序键合并重复行，共享的公网开始时间保证同一事件重放仍命中相同分区与排序键。需要立即读去重后的明细时，用查询归并或按范围使用 `FINAL`。 [ReplacingMergeTree](https://clickhouse.com/docs/engines/table-engines/mergetree-family/replacingmergetree)

### 6.2 分钟统计

统计粒度为 `namespace + UTC 分钟`，时间取公网请求开始时间。公网事件贡献请求数、状态次数和总耗时，模型事件贡献已上报 Token。模型日志独立到达也可贡献用量，晚到事件在写入时补进原来的分钟。每项 Token 分别保存总量和已知样本数，以区分「上报了 0」和「没有上报」。

```sql
CREATE TABLE access_log_minute_stats
(
    namespace LowCardinality(String),
    minute_start DateTime('UTC'),
    request_count UInt64,
    response_4xx_count UInt64,
    response_5xx_count UInt64,
    duration_ms_sum UInt64,
    input_tokens_sum UInt64,
    input_tokens_count UInt64,
    output_tokens_sum UInt64,
    output_tokens_count UInt64
)
ENGINE = SummingMergeTree
PARTITION BY toDate(minute_start)
ORDER BY (namespace, minute_start)
TTL toDateTime(toDate(minute_start), 'UTC') + INTERVAL 31 DAY;

CREATE MATERIALIZED VIEW access_log_minute_mv
TO access_log_minute_stats
DEFINER = CURRENT_USER SQL SECURITY DEFINER AS
SELECT
    namespace,
    toDateTime(toStartOfMinute(start_time), 'UTC') AS minute_start,
    countIf(event_type = 'access_log') AS request_count,
    countIf(event_type = 'access_log' AND status_code BETWEEN 400 AND 499) AS response_4xx_count,
    countIf(event_type = 'access_log' AND status_code BETWEEN 500 AND 599) AS response_5xx_count,
    sumIf(duration_ms, event_type = 'access_log') AS duration_ms_sum,
    sumIf(ifNull(input_tokens, toUInt64(0)), event_type = 'model_log') AS input_tokens_sum,
    countIf(event_type = 'model_log' AND isNotNull(input_tokens)) AS input_tokens_count,
    sumIf(ifNull(output_tokens, toUInt64(0)), event_type = 'model_log') AS output_tokens_sum,
    countIf(event_type = 'model_log' AND isNotNull(output_tokens)) AS output_tokens_count
FROM access_log_events
GROUP BY namespace, minute_start
HAVING request_count > 0 OR input_tokens_count > 0 OR output_tokens_count > 0;
```

物化视图对每个新写入块计算局部和，`SummingMergeTree` 在后台合并相同分钟的行。查询用 `sum` 合并尚未后台合并的部分结果。使用有权读取明细和写入统计表的固定账号通过 `ingate-sink-worker migrate` 安装视图，Worker 运行账号只需向明细表插入。分钟统计保留 31 个 UTC 自然日，覆盖浏览器时区下近 30 个自然日可能跨越的 UTC 分区。 [ClickHouse 增量物化视图](https://clickhouse.com/docs/concepts/features/materialized-views/incremental-materialized-view)

### 6.3 控制台查询

- **请求列表。** 沿用 `GET /api/admin/v1/namespaces/{namespace}/access-logs`。查询强制执行明细留存边界，再按命名空间、`[start_time, end_time)`、游标及筛选条件缩小范围。普通查询先按 `start_time DESC, request_id DESC` 选取一页去重后的入口请求。按模型、MCP 或调用方筛选时，ClickHouse 按排序键前缀归并候选，保留入口和对应详情条件均匹配的请求再分页；仅按调用方筛选时同时匹配模型和 MCP 请求，同时传入互斥的模型与 MCP 条件返回 `400`。两种查询都只为页内候选读取详情。模型趋势和用量分组跳转会预填请求类型、时间或相应模型筛选项，用户可以直接修改。游标用毫秒时间与 UUID 编码为 32 字符的 Base64URL。
- **概览。** 新增 `GET /api/admin/v1/namespaces/{namespace}/access-log-stats`，接收 `start_time`、`end_time`、`granularity`（分钟、小时、日）和用于自然日分组的 IANA `time_zone`，默认 UTC。返回区间汇总和按时间排序的统计桶。区间首尾以整分钟为界，自然日按控制台时区确定边界并换算为 UTC。请求和各类状态次数求和，平均耗时用 `sum(duration_ms_sum) / sum(request_count)`，错误率用对应状态次数除以请求数。请求数为 0 时平均耗时与错误率留空。Token 样本数为 0 时对应总量留空。控制台名称使用「已上报 Token」。

请求列表默认每页 20 条，控制台可选 10、20 或 50 条。切换每页条数时保留筛选条件，并从第一页重新查询。

例如 `dev` 的 `R1` 先到模型事件，携带 120 输入与 30 输出 Token。分钟统计先显示这笔用量。入口事件到达后，列表显示 HTTP 200、320 毫秒和 120／30 Token，分钟统计的请求数加一。两类事件的写入顺序不影响最终结果。

网关流量和模型用量默认查询浏览器时区的当天，按小时展示。近 7、15、30 天均包含当天，按浏览器时区的自然日分组。图表只为仍有明细保留的时间段提供请求日志入口。

### 6.4 模型用量分组

`model_usage_minute_stats` 按命名空间、UTC 分钟、对外模型、上游模型和调用方预聚合。物化视图只处理上报了输入或输出 Token 的模型事件，分别累加两种 Token 及各自样本数。样本数为零时该项显示为空。统计保留 31 个 UTC 自然日。

`GET /api/admin/v1/namespaces/{namespace}/model-usage` 接收整分钟的 `[start_time, end_time)` 和一个 `group_by`。页面沿用模型用量趋势的日期范围，按对外模型、上游模型或调用方展示已上报总 Token 最多的 20 组。调用方按资源标识聚合，使用当前展示名称。点击分组查看同一维度值在明细留存期内的请求。

已有库升级时先安装新增统计表、物化视图和读取权限，再恢复写入。需要补齐仍在留存期的历史分组时，按第 7 节从 `access_log_events FINAL` 重建分区。较早日期没有可用于恢复维度的明细，原有总量仍可查询。

### 6.5 MCP 用量统计与分组

`mcp_usage_minute_stats` 按命名空间、UTC 分钟、MCP 方法、目标名称和调用方预聚合。物化视图只处理 `event_type = 'mcp_log'` 的事件，统计总调用次数、异常次数（HTTP 状态码 `>= 400`、网关拒绝原因非空或流中断）和流中断次数。统计保留 31 个 UTC 自然日。

`GET /api/admin/v1/namespaces/{namespace}/mcp-usage-stats` 接收整分钟的 `[start_time, end_time)`、`granularity`（分钟、小时、日）和自然日分组的 IANA `time_zone`，返回区间汇总与趋势桶。`GET /api/admin/v1/namespaces/{namespace}/mcp-usage` 按 `mcp_name`、`mcp_method` 或 `consumer_name` 返回调用次数最多的 20 组。点击趋势柱或分组可跳转至带 `mcpOnly=true` 及对应筛选条件的请求日志。

已有库升级接入 MCP 用量看板时，先创建 `mcp_usage_minute_stats`、`mcp_usage_minute_mv` 并为只读账号授予查询权限，再恢复写入。

## 7. 异常定位与按需补算

运维在 ClickHouse 写入状态不明、Redis 标记与 Kafka 提交异常、消费者异常退出或人工回放后检查影响范围。消费者可记录 Topic、分区、批次位点范围、最早和最晚的请求时间、失败阶段。突然退出可能来不及记录当批，结合容器退出时间、Kafka 已提交位点和恢复后的消费范围缩小查询区间。告警提示可能不一致，需比对后才能确认。首版把检测放在故障排查和回放流程中。

1. **先核对明细。** 消费追平后优雅停止该逻辑分片的写入者，确认没有在途 INSERT，并核对目标 UTC 日的明细完整性和副本状态。事件漏入库且 Kafka 源消息仍保留时，先按分区和位点补齐有效事件，再追平并暂停写入。
2. **重算三张统计表。** [单日对账 SQL](../../deploy/clickhouse/reconcile-access-log-day.sql) 接收 `day`、`stage`、`usage_stage` 和 `mcp_usage_stage`。它读取所有命名空间的该日去重明细，分别写入总量、模型分组和 MCP 用量暂存表，并返回各结果集中有差异的行。重跑时使用新的暂存表名。
3. **在同一维护窗口替换。** 核对暂存数据后，为 `access_log_minute_stats`、`model_usage_minute_stats` 和 `mcp_usage_minute_stats` 分别执行 `REPLACE PARTITION`。某张表的重算结果为空，且核对确认正式分区多出记录时，删除该分区。全部统计表完成替换及复查后再恢复写入。ClickHouse 分别提交各表替换，维护中查询可能看到只修复了部分表的中间结果。明细已不完整的日期保留原统计并记录偏差。 [ClickHouse REPLACE PARTITION](https://clickhouse.com/docs/reference/statements/alter/partition#replace-partition)

暂存表有数据时，在日志数据库中使用第 2 步传入的同一日期和表名执行以下语句。

```sql
ALTER TABLE access_log_minute_stats REPLACE PARTITION {day:Date} FROM {stage:Identifier};
ALTER TABLE model_usage_minute_stats REPLACE PARTITION {day:Date} FROM {usage_stage:Identifier};
ALTER TABLE mcp_usage_minute_stats REPLACE PARTITION {day:Date} FROM {mcp_usage_stage:Identifier};
```

例如 `dev` 的 10:03 本应有一笔 120 Token。重放后，分钟表显示 240，明细 `FINAL` 重算仍是 120。使用完整 UTC 日的去重明细重建该日分区，10:03 恢复到 120，其余分钟也按各自明细重新生成。只合并或删除明细重复行不会修正分钟表。

## 8. 部署与观测

ALS 可随数据面独立启动。Kafka 暂不可用时，ALS 仍可以接收日志并写入本地队列。Sink Worker 在 Kafka Topic、ClickHouse 日志表及物化视图和 Redis 就绪后启动，Admin API 使用只读账号查询。ClickHouse 一份逻辑分片负责整个日志数据集，生产按可用性需求部署副本，开发可运行单节点。ALS 独占本地持久卷，Sink Worker 无本地持久状态，副本上限随 Kafka 分区数确定。正式链路从启用后新采集的事件开始。

| 位置 | 主要观察项 |
| --- | --- |
| ALS | 两类接收及丢弃数、内存队列占用、磁盘占用、最老积压年龄、未确认的 Kafka 投递。 |
| Kafka 与 Worker | 分区 lag、最老未提交消息年龄、批写耗时、Redis 读写错误和去重命中数、位点提交错误、进程重启、死信数。 |
| ClickHouse 与查询 | 明细和分钟表写入错误、按日分区大小、查询扫描量和延迟、日志与请求的可见时差、已知模型请求的详情缺失率。 |

磁盘缓冲秒数按可写物理字节数除以断连时磁盘实际净增长字节每秒估算。恢复时间按积压记录数除以「成功提交记录每秒减去新到记录每秒」估算，净速率必须为正。Kafka 保留时长覆盖故障加追赶的时间。Redis 活跃键数约为每秒新事件数乘 TTL 秒数，模型请求通常贡献两个键，容量还要乘实测单键占用及副本系数。例如每秒 3,000 个新事件、TTL 15 分钟、没有重复命中时，稳态约有 270 万键。反复命中的键会延长驻留时间，按负载实测调整容量。

Sink Worker 的 `redis` 配置使用 `addrs` 指定地址，单种子 Redis Cluster 设置
`is_cluster_mode: true`。启动探测期限单独指定，例如 `ping_timeout: 3s`。

## 9. 实现与验收

已在开发接线上贯通 ALS、Kafka、Redis、ClickHouse、Admin API 和控制台。 [开发环境运行说明](../development.md#数据面边界)

1. **上报和投递。** 核对公网 HTTP 与模型请求的 UUID、命名空间和共享开始时间。验证外部同名请求头被覆盖、内网 Envoy 不重复上报、输入日志字段符合契约。分别模拟 Kafka 写入前断连与确认丢失，验证落盘、重启重发、磁盘满和请求仍可正常代理。
2. **消费和明细。** 在真实 Kafka 上验证同一事件始终进入同一分区，同批和跨批重投各写一次，另一事件类型同请求 ID 也会独立写入。验证死信确认、位点连续性、重平衡，以及 Redis 读失败时位点保持。覆盖两类事件乱序、命名空间隔离、同毫秒分页、未知和零用量。
3. **聚合和修正。** 验证增量统计、晚到事件、后台未合并时的查询，以及跨分钟的耗时和 Token 计算。用一笔 120 Token 在 ClickHouse 写入后、Redis 标记和 Kafka 提交前终止 Worker。重启后检查偏差可被定位、按日补算后恢复到 120，并验证相邻日期和其他命名空间结果。另测 ClickHouse 响应丢失和视图写入错误。
4. **环境验收。** 使用目标负载测量 Redis 键容量、磁盘缓冲、积压追赶、写入对查询的影响、复制同步及补算耗时。单机 SQL 实验只覆盖表、聚合与修复语义，真实 Kafka／Redis／ClickHouse 联调和故障演练作为正式链路的验收依据。

已在单节点 ClickHouse 验证 DDL、增量聚合与按日替换。Go 集成测试使用真实 Kafka、Redis 和 ClickHouse，从本地 ALS 的两种 RPC 入口检查关联查询、跨批重发去重、迟到用量和自然日汇总。测试要求用独立 Kafka 消费组环境和可丢弃的存储实例。

旧版 bbolt 路径曾在独立环境验证 Kafka 不可达时的落盘和重启回放。当前分段队列用本地测试覆盖二进制帧、未确认批次在重开后可重放、磁盘上限和回收，真实 Kafka 断连重启仍需按新版路径验证。

使用独立开发容器暂停 Redis 写命令，在 ClickHouse 统计出现 120 Token 后终止 Sink Worker，确认 Redis 标记尚未建立。解除暂停并启动同一消费组后观察到重放，统计变为 240，执行单日对账和分区替换后恢复到 120。这个实验覆盖单节点的崩溃窗口，复制与目标吞吐另按部署环境验收。

```sh
INGATE_LOG_TEST_KAFKA="$test_kafka_addr" \
INGATE_LOG_TEST_CLICKHOUSE="$test_clickhouse_addr" \
INGATE_LOG_TEST_READER_PASSWORD="$test_reader_password" \
INGATE_LOG_TEST_WRITER_PASSWORD="$test_writer_password" \
INGATE_LOG_TEST_REDIS="$test_redis_addr" \
go test -tags=integration ./internal/integration -run '^TestLogDelivery$' -count=1
```
