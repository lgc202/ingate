-- 在目标 UTC 日明细完整、写入已暂停时运行。
-- day 为 UTC 日期。stage、usage_stage 和 mcp_usage_stage 必须是新的暂存表名。正式统计表只读。
CREATE TABLE {stage:Identifier} AS access_log_minute_stats;
CREATE TABLE {usage_stage:Identifier} AS model_usage_minute_stats;
CREATE TABLE {mcp_usage_stage:Identifier} AS mcp_usage_minute_stats;

INSERT INTO {stage:Identifier}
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
FROM access_log_events FINAL
WHERE start_time >= toDateTime({day:Date}, 'UTC')
  AND start_time < toDateTime({day:Date}, 'UTC') + INTERVAL 1 DAY
GROUP BY namespace, minute_start
HAVING request_count > 0 OR input_tokens_count > 0 OR output_tokens_count > 0;

INSERT INTO {usage_stage:Identifier}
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
FROM access_log_events FINAL
WHERE start_time >= toDateTime({day:Date}, 'UTC')
  AND start_time < toDateTime({day:Date}, 'UTC') + INTERVAL 1 DAY
  AND event_type = 'model_log'
  AND (isNotNull(input_tokens) OR isNotNull(output_tokens))
GROUP BY namespace, minute_start, requested_model, upstream_model, consumer_name;

INSERT INTO {mcp_usage_stage:Identifier}
SELECT
    namespace,
    toDateTime(toStartOfMinute(start_time), 'UTC') AS minute_start,
    mcp_method,
    mcp_name,
    consumer_name,
    count() AS request_count,
    countIf(status_code >= 400 OR reason != '' OR interrupted) AS error_count,
    countIf(interrupted) AS interrupted_count
FROM access_log_events FINAL
WHERE start_time >= toDateTime({day:Date}, 'UTC')
  AND start_time < toDateTime({day:Date}, 'UTC') + INTERVAL 1 DAY
  AND event_type = 'mcp_log'
GROUP BY namespace, minute_start, mcp_method, mcp_name, consumer_name;

SELECT namespace, minute_start, groupArray((source, metrics)) AS difference
FROM
(
    SELECT
        namespace,
        minute_start,
        source,
        tuple(
            sum(request_count), sum(response_4xx_count), sum(response_5xx_count), sum(duration_ms_sum),
            sum(input_tokens_sum), sum(input_tokens_count), sum(output_tokens_sum), sum(output_tokens_count)
        ) AS metrics
    FROM
    (
        SELECT 'current' AS source, *
        FROM access_log_minute_stats WHERE toDate(minute_start) = {day:Date}
        UNION ALL
        SELECT 'recomputed' AS source, *
        FROM {stage:Identifier}
    )
    GROUP BY namespace, minute_start, source
)
GROUP BY namespace, minute_start
HAVING count() != 2 OR uniqExact(metrics) != 1
ORDER BY namespace, minute_start;

SELECT namespace, minute_start, requested_model, upstream_model, consumer_name,
       groupArray((source, metrics)) AS difference
FROM
(
    SELECT
        namespace,
        minute_start,
        requested_model,
        upstream_model,
        consumer_name,
        source,
        tuple(
            sum(input_tokens_sum), sum(input_tokens_count), sum(output_tokens_sum), sum(output_tokens_count)
        ) AS metrics
    FROM
    (
        SELECT 'current' AS source, *
        FROM model_usage_minute_stats WHERE toDate(minute_start) = {day:Date}
        UNION ALL
        SELECT 'recomputed' AS source, *
        FROM {usage_stage:Identifier}
    )
    GROUP BY namespace, minute_start, requested_model, upstream_model, consumer_name, source
)
GROUP BY namespace, minute_start, requested_model, upstream_model, consumer_name
HAVING count() != 2 OR uniqExact(metrics) != 1
ORDER BY namespace, minute_start, requested_model, upstream_model, consumer_name;

SELECT namespace, minute_start, mcp_method, mcp_name, consumer_name,
       groupArray((source, metrics)) AS difference
FROM
(
    SELECT
        namespace,
        minute_start,
        mcp_method,
        mcp_name,
        consumer_name,
        source,
        tuple(
            sum(request_count), sum(error_count), sum(interrupted_count)
        ) AS metrics
    FROM
    (
        SELECT 'current' AS source, *
        FROM mcp_usage_minute_stats WHERE toDate(minute_start) = {day:Date}
        UNION ALL
        SELECT 'recomputed' AS source, *
        FROM {mcp_usage_stage:Identifier}
    )
    GROUP BY namespace, minute_start, mcp_method, mcp_name, consumer_name, source
)
GROUP BY namespace, minute_start, mcp_method, mcp_name, consumer_name
HAVING count() != 2 OR uniqExact(metrics) != 1
ORDER BY namespace, minute_start, mcp_method, mcp_name, consumer_name;
