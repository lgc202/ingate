import { request } from './client';

export interface ModelAccessDetail {
  routeName?: string;
  consumerName?: string;
  backendName?: string;
  requestedModel?: string;
  upstreamModel?: string;
  inputTokens?: string;
  outputTokens?: string;
  interrupted?: boolean;
  reason?: string;
  fallback?: boolean;
  attemptCount?: number;
}

export interface MCPAccessDetail {
  routeName?: string;
  consumerName?: string;
  backendName?: string;
  mcpMethod?: string;
  mcpName?: string;
  interrupted?: boolean;
  reason?: string;
}

export interface AccessLog {
  requestId?: string;
  startTime?: string;
  durationMs?: string;
  method?: string;
  path?: string;
  routeName?: string;
  upstreamCluster?: string;
  statusCode?: number;
  responseDetail?: string;
  rateLimitRule?: string;
  model?: ModelAccessDetail | null;
  mcp?: MCPAccessDetail | null;
}

export interface AccessLogPage {
  accessLogs?: AccessLog[];
  nextPageToken?: string;
}

export type AccessLogFilter =
  | 'startTime'
  | 'endTime'
  | 'requestId'
  | 'consumerName'
  | 'statusCode'
  | 'requestedModel'
  | 'upstreamModel'
  | 'modelOnly'
  | 'mcpOnly'
  | 'mcpMethod'
  | 'mcpName';

export interface Stats {
  requestCount?: string;
  response4xxCount?: string;
  response5xxCount?: string;
  averageDurationMs?: number;
  response4xxRate?: number;
  response5xxRate?: number;
  inputTokens?: string;
  outputTokens?: string;
  errorCount?: string;
  interruptedCount?: string;
  errorRate?: number;
}

export interface StatsBucket {
  startTime?: string;
  stats?: Stats;
}

export interface StatsReply {
  totals?: Stats;
  buckets?: StatsBucket[];
}

export interface UsageGroup {
  key?: string;
  inputTokens?: string;
  outputTokens?: string;
  requestCount?: string;
  errorCount?: string;
  interruptedCount?: string;
}

interface UsageGroupsReply {
  groups?: UsageGroup[];
}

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
  return queryObservability<StatsReply>(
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
  const reply = await queryObservability<UsageGroupsReply>(
    namespace,
    `${mode}-usage`,
    query,
    signal,
  );
  return reply.groups ?? [];
}
