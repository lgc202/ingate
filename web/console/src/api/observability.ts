import { request } from './client';

export interface ModelAccessDetail {
  routeName?: string;
  consumer?: string;
  backendName?: string;
  requestedModel?: string;
  upstreamModel?: string;
  inputTokens?: number;
  outputTokens?: number;
  interrupted?: boolean;
  reason?: string;
  fallback?: boolean;
  attemptCount?: number;
}

export interface MCPAccessDetail {
  routeName?: string;
  consumer?: string;
  backendName?: string;
  mcpMethod?: string;
  mcpName?: string;
  interrupted?: boolean;
  reason?: string;
}

export interface AccessLog {
  requestId?: string;
  startTime?: string;
  durationMs?: number;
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
  items?: AccessLog[];
  nextCursor?: string;
}

export type AccessLogFilter =
  | 'startTime'
  | 'endTime'
  | 'requestId'
  | 'consumer'
  | 'statusCode'
  | 'requestedModel'
  | 'upstreamModel'
  | 'modelOnly'
  | 'mcpOnly'
  | 'mcpMethod'
  | 'mcpName';

export interface Stats {
  requestCount?: number;
  response4xxCount?: number;
  response5xxCount?: number;
  averageDurationMs?: number;
  response4xxRate?: number;
  response5xxRate?: number;
  inputTokens?: number;
  outputTokens?: number;
  errorCount?: number;
  interruptedCount?: number;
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
  inputTokens?: number;
  outputTokens?: number;
  requestCount?: number;
  errorCount?: number;
  interruptedCount?: number;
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
