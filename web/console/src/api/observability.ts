import { request } from './client';

import type {
  AccessLogJson,
  AccessLogStatsJson,
  GetAccessLogStatsReplyJson,
  GetMCPUsageStatsReplyJson,
  ListAccessLogsReplyJson,
  ListAccessLogsRequestJson,
  ListMCPUsageReplyJson,
  ListModelUsageReplyJson,
  MCPUsageGroupJson,
  MCPUsageStatsJson,
  ModelUsageGroupJson,
} from './generated/admin/v1/accesslog_pb';

export type AccessLog = AccessLogJson;
export type AccessLogPage = ListAccessLogsReplyJson;
export type AccessLogFilter = Exclude<
  keyof ListAccessLogsRequestJson,
  'namespace' | 'pageSize' | 'pageToken'
>;
export type Stats = AccessLogStatsJson & MCPUsageStatsJson;
export type UsageGroup = ModelUsageGroupJson & MCPUsageGroupJson;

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
