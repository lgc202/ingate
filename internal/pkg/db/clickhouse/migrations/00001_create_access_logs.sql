-- +goose NO TRANSACTION
-- +goose Up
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
SETTINGS non_replicated_deduplication_window = 1000
COMMENT '公网访问、模型推理与 MCP 调用事件明细表';

CREATE TABLE access_log_minute_stats
(
    namespace LowCardinality(String) COMMENT '资源所属命名空间',
    minute_start DateTime('UTC') COMMENT '统计分钟起始时间（UTC）',
    request_count UInt64 COMMENT '公网请求总数',
    response_4xx_count UInt64 COMMENT '4xx 响应次数',
    response_5xx_count UInt64 COMMENT '5xx 响应次数',
    duration_ms_sum UInt64 COMMENT '请求总耗时累加值（毫秒）',
    input_tokens_sum UInt64 COMMENT '输入 Token 累加值',
    input_tokens_count UInt64 COMMENT '上报输入 Token 的请求数',
    output_tokens_sum UInt64 COMMENT '输出 Token 累加值',
    output_tokens_count UInt64 COMMENT '上报输出 Token 的请求数'
)
ENGINE = SummingMergeTree
PARTITION BY toDate(minute_start)
ORDER BY (namespace, minute_start)
TTL toDateTime(toDate(minute_start), 'UTC') + INTERVAL 31 DAY
COMMENT '按命名空间与分钟预聚合的流量与 Token 统计表';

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
HAVING request_count > 0 OR input_tokens_count > 0 OR output_tokens_count > 0
COMMENT '将访问与模型事件按分钟实时汇总写入 access_log_minute_stats';

CREATE TABLE model_usage_minute_stats
(
    namespace LowCardinality(String) COMMENT '资源所属命名空间',
    minute_start DateTime('UTC') COMMENT '统计分钟起始时间（UTC）',
    requested_model String COMMENT '客户端请求的模型名',
    upstream_model String COMMENT '发往上游的实际模型名',
    consumer_name String COMMENT '调用方名称',
    input_tokens_sum UInt64 COMMENT '输入 Token 累加值',
    input_tokens_count UInt64 COMMENT '上报输入 Token 的请求数',
    output_tokens_sum UInt64 COMMENT '输出 Token 累加值',
    output_tokens_count UInt64 COMMENT '上报输出 Token 的请求数'
)
ENGINE = SummingMergeTree
PARTITION BY toDate(minute_start)
ORDER BY (namespace, minute_start, requested_model, upstream_model, consumer_name)
TTL toDateTime(toDate(minute_start), 'UTC') + INTERVAL 31 DAY
COMMENT '按模型与调用方维度预聚合的分钟级 Token 用量表';

CREATE MATERIALIZED VIEW model_usage_minute_mv
TO model_usage_minute_stats
DEFINER = CURRENT_USER SQL SECURITY DEFINER AS
SELECT
    namespace,
    toDateTime(toStartOfMinute(start_time), 'UTC') AS minute_start,
    requested_model,
    upstream_model,
    consumer_name,
    sum(ifNull(input_tokens, toUInt64(0))) AS input_tokens_sum,
    count(input_tokens) AS input_tokens_count,
    sum(ifNull(output_tokens, toUInt64(0))) AS output_tokens_sum,
    count(output_tokens) AS output_tokens_count
FROM access_log_events
WHERE event_type = 'model_log' AND (isNotNull(input_tokens) OR isNotNull(output_tokens))
GROUP BY namespace, minute_start, requested_model, upstream_model, consumer_name
COMMENT '将模型推理 Token 用量按分钟实时汇总写入 model_usage_minute_stats';

CREATE TABLE mcp_usage_minute_stats
(
    namespace LowCardinality(String) COMMENT '资源所属命名空间',
    minute_start DateTime('UTC') COMMENT '统计分钟起始时间（UTC）',
    mcp_method LowCardinality(String) COMMENT 'MCP JSON-RPC 方法名',
    mcp_name String COMMENT 'MCP 工具、资源或提示词名称',
    consumer_name String COMMENT '调用方名称',
    request_count UInt64 COMMENT 'MCP 调用总次数',
    error_count UInt64 COMMENT 'MCP 失败或异常次数',
    interrupted_count UInt64 COMMENT 'MCP 中途中断次数'
)
ENGINE = SummingMergeTree
PARTITION BY toDate(minute_start)
ORDER BY (namespace, minute_start, mcp_method, mcp_name, consumer_name)
TTL toDateTime(toDate(minute_start), 'UTC') + INTERVAL 31 DAY
COMMENT '按 MCP 方法、工具与调用方维度预聚合的分钟级用量表';

CREATE MATERIALIZED VIEW mcp_usage_minute_mv
TO mcp_usage_minute_stats
DEFINER = CURRENT_USER SQL SECURITY DEFINER AS
SELECT
    namespace,
    toDateTime(toStartOfMinute(start_time), 'UTC') AS minute_start,
    mcp_method,
    mcp_name,
    consumer_name,
    count() AS request_count,
    countIf(status_code >= 400 OR reason != '' OR interrupted) AS error_count,
    countIf(interrupted) AS interrupted_count
FROM access_log_events
WHERE event_type = 'mcp_log'
GROUP BY namespace, minute_start, mcp_method, mcp_name, consumer_name
COMMENT '将 MCP 调用事件按分钟实时汇总写入 mcp_usage_minute_stats';

-- +goose Down
DROP VIEW mcp_usage_minute_mv;
DROP TABLE mcp_usage_minute_stats;
DROP VIEW model_usage_minute_mv;
DROP TABLE model_usage_minute_stats;
DROP VIEW access_log_minute_mv;
DROP TABLE access_log_minute_stats;
DROP TABLE access_log_events;
