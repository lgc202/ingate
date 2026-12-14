CREATE TABLE IF NOT EXISTS access_log_events
(
    namespace LowCardinality(String),
    request_id UUID,
    start_time DateTime64(3, 'UTC'),
    event_type Enum8('access_log' = 1, 'model_log' = 2, 'mcp_log' = 3),
    method LowCardinality(String),
    path String,
    status_code UInt16,
    duration_ms UInt64,
    route_name String,
    upstream_cluster String,
    response_detail String,
    rate_limit_rule String,
    consumer_name String,
    backend_name String,
    requested_model String,
    upstream_model String,
    input_tokens Nullable(UInt64),
    output_tokens Nullable(UInt64),
    interrupted Bool,
    reason String,
    fallback Bool,
    attempt_count UInt16,
    mcp_method LowCardinality(String),
    mcp_name String
)
ENGINE = ReplacingMergeTree
PARTITION BY toDate(start_time)
ORDER BY (namespace, start_time, request_id, event_type)
TTL toDateTime(toDate(start_time), 'UTC') + INTERVAL 8 DAY;

ALTER TABLE access_log_events
    ADD COLUMN IF NOT EXISTS rate_limit_rule String AFTER response_detail;

ALTER TABLE access_log_events
    ADD COLUMN IF NOT EXISTS fallback Bool AFTER reason;

ALTER TABLE access_log_events
    ADD COLUMN IF NOT EXISTS attempt_count UInt16 AFTER fallback;

CREATE TABLE IF NOT EXISTS access_log_minute_stats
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

CREATE MATERIALIZED VIEW IF NOT EXISTS access_log_minute_mv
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

CREATE TABLE IF NOT EXISTS model_usage_minute_stats
(
    namespace LowCardinality(String),
    minute_start DateTime('UTC'),
    requested_model String,
    upstream_model String,
    consumer_name String,
    input_tokens_sum UInt64,
    input_tokens_count UInt64,
    output_tokens_sum UInt64,
    output_tokens_count UInt64
)
ENGINE = SummingMergeTree
PARTITION BY toDate(minute_start)
ORDER BY (namespace, minute_start, requested_model, upstream_model, consumer_name)
TTL toDateTime(toDate(minute_start), 'UTC') + INTERVAL 31 DAY;

CREATE MATERIALIZED VIEW IF NOT EXISTS model_usage_minute_mv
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
GROUP BY namespace, minute_start, requested_model, upstream_model, consumer_name;

CREATE TABLE IF NOT EXISTS mcp_usage_minute_stats
(
    namespace LowCardinality(String),
    minute_start DateTime('UTC'),
    mcp_method LowCardinality(String),
    mcp_name String,
    consumer_name String,
    request_count UInt64,
    error_count UInt64,
    interrupted_count UInt64
)
ENGINE = SummingMergeTree
PARTITION BY toDate(minute_start)
ORDER BY (namespace, minute_start, mcp_method, mcp_name, consumer_name)
TTL toDateTime(toDate(minute_start), 'UTC') + INTERVAL 31 DAY;

CREATE MATERIALIZED VIEW IF NOT EXISTS mcp_usage_minute_mv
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
GROUP BY namespace, minute_start, mcp_method, mcp_name, consumer_name;
