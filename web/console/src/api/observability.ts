import { request } from './client';

import type {
  AccessLogJson,
  AccessLogStatsJson,
  AccessLogStatsBucketJson,
  GetAccessLogStatsReplyJson,
  GetAccessLogStatsRequestJson,
  GetMCPUsageStatsReplyJson,
  GetMCPUsageStatsRequestJson,
  ListAccessLogsReplyJson,
  ListAccessLogsRequestJson,
  ListMCPUsageReplyJson,
  ListMCPUsageRequestJson,
  ListModelUsageReplyJson,
  ListModelUsageRequestJson,
  MCPUsageGroupJson,
  MCPUsageStatsBucketJson,
  MCPAccessDetailJson,
  ModelAccessDetailJson,
  MCPUsageStatsJson,
  ModelUsageGroupJson,
} from './generated/admin/v1/accesslog_pb';

import type { AssertWire, WireKeys } from './wireContract';

export type AccessLog = AccessLogJson;
export type AccessLogPage = ListAccessLogsReplyJson;
export type AccessLogFilter = Exclude<
  keyof ListAccessLogsRequestJson,
  'namespace' | 'pageSize' | 'pageToken'
>;
export type Stats = AccessLogStatsJson & MCPUsageStatsJson;
export type UsageGroup = ModelUsageGroupJson & MCPUsageGroupJson;

// Keep additions to these replies visible even when a screen uses only a subset of the fields.
export type ObservabilityWireContract = [
  AssertWire<
    WireKeys<
      ListAccessLogsRequestJson,
      | 'namespace'
      | 'pageSize'
      | 'pageToken'
      | 'requestId'
      | 'consumerName'
      | 'statusCode'
      | 'startTime'
      | 'endTime'
      | 'requestedModel'
      | 'upstreamModel'
      | 'modelOnly'
      | 'mcpOnly'
      | 'mcpMethod'
      | 'mcpName'
    >
  >,
  AssertWire<
    WireKeys<
      GetAccessLogStatsRequestJson,
      'namespace' | 'startTime' | 'endTime' | 'granularity' | 'timeZone'
    >
  >,
  AssertWire<
    WireKeys<
      GetMCPUsageStatsRequestJson,
      'namespace' | 'startTime' | 'endTime' | 'granularity' | 'timeZone'
    >
  >,
  AssertWire<
    WireKeys<ListModelUsageRequestJson, 'namespace' | 'startTime' | 'endTime' | 'groupBy'>
  >,
  AssertWire<WireKeys<ListMCPUsageRequestJson, 'namespace' | 'startTime' | 'endTime' | 'groupBy'>>,
  AssertWire<WireKeys<ListAccessLogsReplyJson, 'accessLogs' | 'nextPageToken'>>,
  AssertWire<
    WireKeys<
      AccessLogJson,
      | 'requestId'
      | 'startTime'
      | 'durationMs'
      | 'method'
      | 'path'
      | 'routeName'
      | 'upstreamCluster'
      | 'statusCode'
      | 'responseDetail'
      | 'rateLimitRule'
      | 'model'
      | 'mcp'
    >
  >,
  AssertWire<
    WireKeys<
      ModelAccessDetailJson,
      | 'routeName'
      | 'consumerName'
      | 'backendName'
      | 'requestedModel'
      | 'upstreamModel'
      | 'inputTokens'
      | 'outputTokens'
      | 'interrupted'
      | 'reason'
    >
  >,
  AssertWire<
    WireKeys<
      MCPAccessDetailJson,
      | 'routeName'
      | 'consumerName'
      | 'backendName'
      | 'mcpMethod'
      | 'mcpName'
      | 'interrupted'
      | 'reason'
    >
  >,
  AssertWire<WireKeys<GetAccessLogStatsReplyJson, 'totals' | 'buckets'>>,
  AssertWire<WireKeys<AccessLogStatsBucketJson, 'startTime' | 'stats'>>,
  AssertWire<
    WireKeys<
      AccessLogStatsJson,
      | 'requestCount'
      | 'response4xxCount'
      | 'response5xxCount'
      | 'averageDurationMs'
      | 'inputTokens'
      | 'outputTokens'
      | 'response4xxRate'
      | 'response5xxRate'
    >
  >,
  AssertWire<WireKeys<GetMCPUsageStatsReplyJson, 'totals' | 'buckets'>>,
  AssertWire<WireKeys<MCPUsageStatsBucketJson, 'startTime' | 'stats'>>,
  AssertWire<
    WireKeys<MCPUsageStatsJson, 'requestCount' | 'errorCount' | 'interruptedCount' | 'errorRate'>
  >,
  AssertWire<WireKeys<ListModelUsageReplyJson, 'groups'>>,
  AssertWire<WireKeys<ModelUsageGroupJson, 'key' | 'inputTokens' | 'outputTokens'>>,
  AssertWire<WireKeys<ListMCPUsageReplyJson, 'groups'>>,
  AssertWire<
    WireKeys<MCPUsageGroupJson, 'key' | 'requestCount' | 'errorCount' | 'interruptedCount'>
  >,
];

function queryObservability<T>(
  namespace: string,
  endpoint: string,
  query: URLSearchParams,
  signal: AbortSignal,
): Promise<T> {
  return request(`/namespaces/${encodeURIComponent(namespace)}/${endpoint}?${query}`, { signal });
}

export function listAccessLogs(namespace: string, query: URLSearchParams, signal: AbortSignal) {
  return queryObservability<AccessLogPage>(namespace, 'access-logs', query, signal);
}

export function getObservabilityStats(
  namespace: string,
  mcp: boolean,
  query: URLSearchParams,
  signal: AbortSignal,
) {
  return queryObservability<GetAccessLogStatsReplyJson | GetMCPUsageStatsReplyJson>(
    namespace,
    mcp ? 'mcp-usage-stats' : 'access-log-stats',
    query,
    signal,
  );
}

export async function listUsageGroups(
  namespace: string,
  mode: 'model' | 'mcp',
  query: URLSearchParams,
  signal: AbortSignal,
): Promise<UsageGroup[]> {
  const reply = await queryObservability<ListModelUsageReplyJson | ListMCPUsageReplyJson>(
    namespace,
    `${mode}-usage`,
    query,
    signal,
  );
  return reply.groups ?? [];
}
