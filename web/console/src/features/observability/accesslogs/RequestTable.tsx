import type { AccessLog, AccessLogPage } from '../../../api/observability';
import { StatePanel } from '../../../components/ui';
import { safeFormatDate } from '../../../domain/datetime';

const logTime = new Intl.DateTimeFormat('zh-CN', {
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
});
const number = new Intl.NumberFormat('zh-CN');

export function logConsumerName(log: AccessLog): string {
  return log.model?.consumerName || log.mcp?.consumerName || '';
}

export function RequestTable({
  page,
  failure,
  fetching,
  params,
  pageNumber,
  pageSize,
  consumerLabels,
  onRefresh,
  onSelect,
  onPageSizeChange,
  onPrevious,
  onNext,
}: {
  page?: AccessLogPage;
  failure: string;
  fetching: boolean;
  params: URLSearchParams;
  pageNumber: number;
  pageSize: number;
  consumerLabels: ReadonlyMap<string, string>;
  onRefresh: () => void;
  onSelect: (log: AccessLog) => void;
  onPageSizeChange: (size: number) => void;
  onPrevious: () => void;
  onNext: () => void;
}) {
  const logs = page?.accessLogs ?? [];
  const nextCursor = page?.nextPageToken;
  const isModelQuery =
    params.get('modelOnly') === 'true' ||
    params.has('requestedModel') ||
    params.has('upstreamModel');
  const isMCPQuery =
    params.get('mcpOnly') === 'true' || params.has('mcpMethod') || params.has('mcpName');
  const showUpstreamModel = params.has('upstreamModel');
  const targetColumnLabel = isMCPQuery ? 'MCP 调用' : isModelQuery ? '对外模型' : '模型 / MCP';
  return (
    <div className="table-card request-log-results" aria-busy={fetching}>
      <div className="request-log-scroll" role="region" aria-label="请求日志列表" tabIndex={0}>
        {failure ? (
          <StatePanel title="读取请求日志失败" message={failure} onRetry={onRefresh} />
        ) : !page ? (
          <StatePanel title="正在读取请求日志…" />
        ) : logs.length === 0 ? (
          <StatePanel title="暂无匹配的请求" />
        ) : (
          <table className="request-log-table" aria-label="请求列表">
            <thead>
              <tr>
                <th scope="col">请求</th>
                <th scope="col">时间</th>
                <th scope="col">状态</th>
                <th scope="col">耗时</th>
                <th scope="col">{targetColumnLabel}</th>
                {showUpstreamModel && <th scope="col">实际模型</th>}
                <th scope="col">调用方</th>
              </tr>
            </thead>
            <tbody>
              {logs.map((log) => {
                const target = logTargetSummary(log);
                const caller = logConsumerName(log);

                return (
                  <tr key={log.requestId}>
                    <td>
                      <button
                        type="button"
                        className="request-log-target name-button"
                        title="查看请求详情"
                        onClick={() => onSelect(log)}
                      >
                        <span>{log.method || '—'}</span>
                        <code title={log.path}>{log.path || '—'}</code>
                      </button>
                    </td>
                    <td>
                      <time dateTime={log.startTime}>{safeFormatDate(logTime, log.startTime)}</time>
                    </td>
                    <td>
                      <ResponseStatus log={log} />
                    </td>
                    <td className="request-log-duration">
                      {number.format(Number(log.durationMs ?? '0'))} ms
                    </td>
                    <td>
                      <span className="request-log-value" title={target}>
                        {target || '—'}
                      </span>
                    </td>
                    {showUpstreamModel && (
                      <td>
                        <span className="request-log-value" title={log.model?.upstreamModel}>
                          {log.model?.upstreamModel || '—'}
                        </span>
                      </td>
                    )}
                    <td>
                      <span className="request-log-value" title={caller}>
                        {caller ? (consumerLabels.get(caller) ?? '—') : '—'}
                      </span>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </div>
      <footer className="pagination">
        <span>
          第 {pageNumber} 页{page && ` · 本页 ${logs.length} 条`}
        </span>
        <div>
          <label>
            每页{' '}
            <select
              aria-label="每页数量"
              value={pageSize}
              onChange={(event) => {
                onPageSizeChange(Number(event.target.value));
              }}
            >
              {[10, 20, 50].map((size) => (
                <option key={size}>{size}</option>
              ))}
            </select>{' '}
            条
          </label>
          <button type="button" className="button" disabled={pageNumber === 1} onClick={onPrevious}>
            上一页
          </button>
          <button
            type="button"
            className="button"
            disabled={fetching || !nextCursor}
            onClick={onNext}
          >
            下一页
          </button>
        </div>
      </footer>
    </div>
  );
}

export function ResponseStatus({ log }: { log: AccessLog }) {
  const code = log.statusCode ?? 0;
  const tone =
    code >= 500 ? 'error' : code >= 400 ? 'warning' : code >= 200 && code < 300 ? 'success' : '';

  return (
    <div className="request-log-status">
      <span className={`badge ${tone}`}>{code || '未返回'}</span>
      {(log.model?.interrupted || log.mcp?.interrupted) && (
        <span className="badge warning">流中断</span>
      )}
    </div>
  );
}

function logTargetSummary(log: AccessLog): string {
  if (log.model?.requestedModel) return log.model.requestedModel;
  if (log.mcp?.mcpMethod) {
    return log.mcp.mcpName ? `${log.mcp.mcpMethod} · ${log.mcp.mcpName}` : log.mcp.mcpMethod;
  }

  return '';
}
