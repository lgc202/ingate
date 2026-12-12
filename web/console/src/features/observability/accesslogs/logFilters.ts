import type { AccessLogFilter } from '../../../api/observability';
import { toLocalDateTimeInput } from '../../../domain/datetime';

export const filterNames = [
  'requestId',
  'statusCode',
  'consumerName',
  'startTime',
  'endTime',
  'modelOnly',
  'requestedModel',
  'upstreamModel',
  'mcpOnly',
  'mcpMethod',
  'mcpName',
] as const satisfies readonly AccessLogFilter[];

export function logFilters(params = new URLSearchParams()) {
  const mcpOnly = params.get('mcpOnly') === 'true' ? 'true' : '';
  const mcpMethod = params.get('mcpMethod') ?? '';
  const mcpName = params.get('mcpName') ?? '';
  const hasMCP = Boolean(mcpOnly || mcpMethod || mcpName);

  return {
    requestId: params.get('requestId') ?? '',
    statusCode: params.get('statusCode') ?? '',
    consumerName: params.get('consumerName') ?? '',
    startTime: toLocalDateTimeInput(params.get('startTime')),
    endTime: toLocalDateTimeInput(params.get('endTime')),
    modelOnly: hasMCP ? '' : params.get('modelOnly') === 'true' ? 'true' : '',
    requestedModel: hasMCP ? '' : (params.get('requestedModel') ?? ''),
    upstreamModel: hasMCP ? '' : (params.get('upstreamModel') ?? ''),
    mcpOnly,
    mcpMethod,
    mcpName,
  };
}

export type LogFilters = ReturnType<typeof logFilters>;
