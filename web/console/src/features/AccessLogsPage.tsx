import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { useSearchParams } from 'react-router-dom';
import { ChevronDown, Copy, RefreshCw, Search, SlidersHorizontal } from 'lucide-react';
import { ResourceSelect, type SelectOption } from '../components/ResourceSelect';
import { Drawer, StatePanel } from '../components/ui';
import { APIError, errorMessage, request } from '../api/client';
import { getSecurityResource, listSecurityResources } from '../api/security';

type AccessLog = {
  requestId: string;
  startTime: string;
  method?: string;
  path?: string;
  durationMs?: string;
  routeName?: string;
  upstreamCluster?: string;
  statusCode?: number;
  responseDetail?: string;
  model?: {
    routeName?: string;
    consumerName?: string;
    backendName?: string;
    requestedModel?: string;
    upstreamModel?: string;
    inputTokens?: string;
    outputTokens?: string;
    interrupted?: boolean;
    reason?: string;
  };
  mcp?: {
    routeName?: string;
    consumerName?: string;
    backendName?: string;
    mcpMethod?: string;
    mcpName?: string;
    interrupted?: boolean;
    reason?: string;
  };
};

type Page = { accessLogs?: AccessLog[]; nextPageToken?: string };

const filterNames = [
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
] as const;
const logTime = new Intl.DateTimeFormat('zh-CN', {
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
});
const number = new Intl.NumberFormat('zh-CN');

export function AccessLogsPage({ namespace }: { namespace: string }) {
  const [params, setParams] = useSearchParams();
  const [consumers, setConsumers] = useState<SelectOption[]>([]);
  const [consumerCursor, setConsumerCursor] = useState<string>();
  const consumerRequest = useRef<AbortController>(null);
  const [consumerLoading, setConsumerLoading] = useState(false);
  const [consumerError, setConsumerError] = useState('');
  const [pageSize, setPageSize] = useState(20);
  const [revision, setRevision] = useState(0);

  useEffect(() => () => consumerRequest.current?.abort(), []);

  const loadConsumers = () => {
    if (consumerRequest.current || consumerCursor === '') return;
    const controller = new AbortController();
    consumerRequest.current = controller;
    setConsumerLoading(true);
    setConsumerError('');
    void listSecurityResources(namespace, 'consumers', 50, consumerCursor ?? '', controller.signal)
      .then(
        ({ items, nextPageToken }) => {
          if (controller.signal.aborted) return;
          setConsumers((current) => [
            ...current,
            ...items.map((item) => ({
              value: item.name,
              label: item.displayName || '未命名调用方',
              detail: item.name,
            })),
          ]);
          setConsumerCursor(nextPageToken);
        },
        (cause) => {
          if (!controller.signal.aborted) setConsumerError(errorMessage(cause));
        },
      )
      .finally(() => {
        consumerRequest.current = null;
        if (!controller.signal.aborted) setConsumerLoading(false);
      });
  };

  return (
    <RequestLogs
      key={params.toString()}
      namespace={namespace}
      params={params}
      onFiltersChange={setParams}
      consumerOptions={consumers}
      consumerError={consumerError}
      canLoadConsumers={consumerCursor === undefined || Boolean(consumerCursor)}
      loadConsumers={loadConsumers}
      consumerLoading={consumerLoading}
      pageSize={pageSize}
      onPageSizeChange={setPageSize}
      revision={revision}
      onRefresh={() => setRevision((value) => value + 1)}
    />
  );
}

function RequestLogs({
  namespace,
  params,
  onFiltersChange,
  consumerOptions,
  consumerError,
  canLoadConsumers,
  loadConsumers,
  consumerLoading,
  pageSize,
  onPageSizeChange,
  revision,
  onRefresh,
}: {
  namespace: string;
  params: URLSearchParams;
  onFiltersChange: (params: URLSearchParams) => void;
  consumerOptions: SelectOption[];
  consumerError: string;
  canLoadConsumers: boolean;
  loadConsumers: () => void;
  consumerLoading: boolean;
  pageSize: number;
  onPageSizeChange: (pageSize: number) => void;
  revision: number;
  onRefresh: () => void;
}) {
  const [draft, setDraft] = useState(() => logFilters(params));
  const [advancedFiltersOpen, setAdvancedFiltersOpen] = useState(() =>
    Boolean(
      draft.modelOnly ||
        draft.requestedModel ||
        draft.upstreamModel ||
        draft.mcpOnly ||
        draft.mcpMethod ||
        draft.mcpName,
    ),
  );
  const [cursors, setCursors] = useState(['']);
  const [page, setPage] = useState<Page>();
  const [failure, setFailure] = useState('');
  const [selected, setSelected] = useState<AccessLog>();
  const callerNames = useRef(new Map<string, string>());
  const [pageNames, setPageNames] = useState(callerNames.current);
  const cursor = cursors.at(-1) ?? '';

  useEffect(() => {
    const controller = new AbortController();
    const query = new URLSearchParams({ pageSize: String(pageSize) });
    if (cursor) query.set('pageToken', cursor);
    for (const name of filterNames) {
      const value = params.get(name);
      if (value) query.set(name, value);
    }

    setPage(undefined);
    setFailure('');
    void request<Page>(`/namespaces/${encodeURIComponent(namespace)}/access-logs?${query}`, {
      signal: controller.signal,
    }).then(
      (value) => {
        if (!controller.signal.aborted) setPage(value);
      },
      (cause) => {
        if (!controller.signal.aborted) setFailure(errorMessage(cause));
      },
    );
    return () => controller.abort();
  }, [namespace, params, cursor, pageSize, revision]);

  useEffect(() => {
    const callers = new Set([
      params.get('consumerName'),
      ...(page?.accessLogs ?? []).map((log) => logConsumerName(log)),
    ]);
    const missing = [...callers].filter((name): name is string =>
      Boolean(name && !callerNames.current.has(name)),
    );
    if (missing.length === 0) return;

    const controller = new AbortController();
    void Promise.allSettled(
      missing.map((name) => getSecurityResource(namespace, 'consumers', name, controller.signal)),
    ).then((results) => {
      if (controller.signal.aborted) return;
      results.forEach((result, index) => {
        if (result.status === 'fulfilled') {
          callerNames.current.set(missing[index], result.value.displayName || '未命名调用方');
        } else if (result.reason instanceof APIError && result.reason.status === 404) {
          callerNames.current.set(missing[index], '历史调用方');
        }
      });
      setPageNames(new Map(callerNames.current));
    });
    return () => controller.abort();
  }, [namespace, params, page]);

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const next = new URLSearchParams({ namespace });
    for (const name of filterNames) {
      const value =
        name === 'requestedModel' || name === 'upstreamModel' ? draft[name] : draft[name].trim();
      if (!value) continue;
      if (name === 'startTime' || name === 'endTime') {
        const original = params.get(name);
        next.set(
          name,
          original && value === localDateTime(original) ? original : new Date(value).toISOString(),
        );
      } else {
        next.set(name, value);
      }
    }
    if (next.toString() === params.toString()) {
      setCursors(['']);
      onRefresh();
    } else {
      onFiltersChange(next);
    }
  };

  const logs = page?.accessLogs ?? [];
  const nextCursor = page?.nextPageToken;
  const hasAppliedFilters = filterNames.some((name) => params.has(name));
  const hasFilter = hasAppliedFilters || filterNames.some((name) => draft[name]);
  const requestType =
    draft.mcpOnly || draft.mcpMethod || draft.mcpName
      ? 'mcp'
      : draft.modelOnly || draft.requestedModel || draft.upstreamModel
        ? 'model'
        : '';
  const hasAdvancedFilter = requestType !== '';
  const isModelQuery =
    params.get('modelOnly') === 'true' ||
    params.has('requestedModel') ||
    params.has('upstreamModel');
  const isMCPQuery =
    params.get('mcpOnly') === 'true' || params.has('mcpMethod') || params.has('mcpName');
  const showUpstreamModel = params.has('upstreamModel');
  const targetColumnLabel = isMCPQuery ? 'MCP 调用' : isModelQuery ? '对外模型' : '模型 / MCP';
  const consumerLabels = new Map(pageNames);
  for (const option of consumerOptions) consumerLabels.set(option.value, option.label);

  return (
    <section className="collection-body request-logs" aria-label="请求日志">
      <form className="request-log-filters" onSubmit={submit} aria-label="筛选请求日志">
        <div className="request-log-filter-fields">
          <fieldset className="request-log-date-range">
            <legend>时间范围</legend>
            <div className="request-log-filter-time">
              <input
                type="datetime-local"
                aria-label="开始时间"
                value={draft.startTime}
                max={draft.endTime || undefined}
                onChange={(event) => setDraft({ ...draft, startTime: event.target.value })}
              />
              <span aria-hidden="true">至</span>
              <input
                type="datetime-local"
                aria-label="结束时间"
                value={draft.endTime}
                min={draft.startTime || undefined}
                onChange={(event) => setDraft({ ...draft, endTime: event.target.value })}
              />
            </div>
          </fieldset>
          <label>
            请求 ID
            <input
              placeholder="输入完整请求 ID"
              value={draft.requestId}
              maxLength={36}
              onChange={(event) => setDraft({ ...draft, requestId: event.target.value })}
            />
          </label>
          <label>
            HTTP 状态码
            <input
              placeholder="如 200"
              type="number"
              min={100}
              max={599}
              value={draft.statusCode}
              onChange={(event) => setDraft({ ...draft, statusCode: event.target.value })}
            />
          </label>
          <div
            className="request-log-filter-label"
            onFocusCapture={() => {
              if (
                consumerOptions.length === 0 &&
                !consumerLoading &&
                !consumerError &&
                canLoadConsumers
              )
                loadConsumers();
            }}
          >
            <span>调用方</span>
            <ResourceSelect
              label="调用方"
              value={draft.consumerName}
              options={consumerOptions}
              selected={
                draft.consumerName
                  ? {
                      value: draft.consumerName,
                      label: consumerLabels.get(draft.consumerName) ?? '调用方',
                    }
                  : undefined
              }
              loading={consumerLoading}
              error={consumerError}
              onRetry={loadConsumers}
              required={false}
              onChange={(consumerName) => setDraft({ ...draft, consumerName })}
            >
              {canLoadConsumers && !consumerLoading && !consumerError && (
                <div className="select-footer">
                  <button className="text-button" type="button" onClick={loadConsumers}>
                    加载更多调用方
                  </button>
                </div>
              )}
            </ResourceSelect>
          </div>
        </div>
        <div className="request-log-filter-bar">
          <button
            type="button"
            className="button request-log-model-toggle"
            aria-expanded={advancedFiltersOpen}
            aria-controls="request-log-model-filters"
            data-active={hasAdvancedFilter}
            onClick={() => setAdvancedFiltersOpen((open) => !open)}
          >
            <SlidersHorizontal aria-hidden="true" />
            模型 / MCP 筛选
            <ChevronDown className="model-filter-chevron" aria-hidden="true" />
          </button>
          <div className="request-log-filter-actions">
            <button
              type="button"
              className="icon-button"
              onClick={onRefresh}
              aria-label="刷新请求日志"
              title="刷新"
            >
              <RefreshCw aria-hidden="true" />
            </button>
            <button
              className="button"
              type="button"
              disabled={!hasFilter}
              onClick={() => {
                setDraft(logFilters());
                if (hasAppliedFilters) {
                  onFiltersChange(new URLSearchParams({ namespace }));
                }
              }}
            >
              重置
            </button>
            <button className="button primary" type="submit">
              <Search aria-hidden="true" /> 查询
            </button>
          </div>
        </div>
        <div
          id="request-log-model-filters"
          className="request-log-model-filters"
          hidden={!advancedFiltersOpen}
        >
          <label>
            请求类型
            <select
              value={requestType}
              onChange={(event) => {
                const value = event.target.value;
                if (value === 'model') {
                  setDraft({
                    ...draft,
                    modelOnly: 'true',
                    mcpOnly: '',
                    mcpMethod: '',
                    mcpName: '',
                  });
                } else if (value === 'mcp') {
                  setDraft({
                    ...draft,
                    modelOnly: '',
                    requestedModel: '',
                    upstreamModel: '',
                    mcpOnly: 'true',
                  });
                } else {
                  setDraft({
                    ...draft,
                    modelOnly: '',
                    requestedModel: '',
                    upstreamModel: '',
                    mcpOnly: '',
                    mcpMethod: '',
                    mcpName: '',
                  });
                }
              }}
            >
              <option value="">全部请求</option>
              <option value="model">模型请求</option>
              <option value="mcp">MCP 请求</option>
            </select>
          </label>
          {requestType === 'mcp' ? (
            <>
              <label>
                MCP 方法
                <input
                  placeholder="如 tools/call"
                  maxLength={128}
                  value={draft.mcpMethod}
                  onChange={(event) => setDraft({ ...draft, mcpMethod: event.target.value })}
                />
              </label>
              <label>
                MCP 目标名
                <input
                  placeholder="输入工具、资源或提示名"
                  maxLength={255}
                  value={draft.mcpName}
                  onChange={(event) => setDraft({ ...draft, mcpName: event.target.value })}
                />
              </label>
            </>
          ) : (
            <>
              <label>
                对外模型
                <input
                  placeholder="输入完整模型名"
                  value={draft.requestedModel}
                  onChange={(event) =>
                    setDraft({
                      ...draft,
                      requestedModel: event.target.value,
                      mcpOnly: '',
                      mcpMethod: '',
                      mcpName: '',
                    })
                  }
                />
              </label>
              <label>
                实际模型
                <input
                  placeholder="输入完整模型名"
                  value={draft.upstreamModel}
                  onChange={(event) =>
                    setDraft({
                      ...draft,
                      upstreamModel: event.target.value,
                      mcpOnly: '',
                      mcpMethod: '',
                      mcpName: '',
                    })
                  }
                />
              </label>
            </>
          )}
        </div>
      </form>

      <div className="table-card request-log-results" aria-busy={!page && !failure}>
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
                          onClick={() => setSelected(log)}
                        >
                          <span>{log.method || '—'}</span>
                          <code title={log.path}>{log.path || '—'}</code>
                        </button>
                      </td>
                      <td>
                        <time dateTime={log.startTime}>
                          {logTime.format(new Date(log.startTime))}
                        </time>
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
            第 {cursors.length} 页{page && ` · 本页 ${logs.length} 条`}
          </span>
          <div>
            <label>
              每页{' '}
              <select
                aria-label="每页数量"
                value={pageSize}
                onChange={(event) => {
                  setCursors(['']);
                  onPageSizeChange(Number(event.target.value));
                }}
              >
                {[10, 20, 50].map((size) => (
                  <option key={size}>{size}</option>
                ))}
              </select>{' '}
              条
            </label>
            <button
              type="button"
              className="button"
              disabled={cursors.length === 1}
              onClick={() => setCursors((current) => current.slice(0, -1))}
            >
              上一页
            </button>
            <button
              type="button"
              className="button"
              disabled={!nextCursor}
              onClick={() => nextCursor && setCursors((current) => [...current, nextCursor])}
            >
              下一页
            </button>
          </div>
        </footer>
      </div>

      {selected && (
        <RequestDetail
          log={selected}
          namespace={namespace}
          consumerLabel={consumerLabels.get(logConsumerName(selected))}
          onClose={() => setSelected(undefined)}
        />
      )}
    </section>
  );
}

function ResponseStatus({ log }: { log: AccessLog }) {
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

function RequestDetail({
  log,
  namespace,
  consumerLabel,
  onClose,
}: {
  log: AccessLog;
  namespace: string;
  consumerLabel?: string;
  onClose: () => void;
}) {
  const model = log.model;
  const mcp = log.mcp;
  const consumerId = logConsumerName(log);
  const [copyStatus, setCopyStatus] = useState('');

  const copyRequestId = async () => {
    try {
      await navigator.clipboard.writeText(log.requestId);
      setCopyStatus('已复制');
    } catch {
      setCopyStatus('复制失败');
    }
  };

  return (
    <Drawer title="请求详情" namespace={namespace} onClose={onClose}>
      <div className="drawer-detail">
        <div className="request-detail-path">
          <code>
            <strong>{log.method}</strong> {log.path}
          </code>
          <ResponseStatus log={log} />
        </div>
        <section className="drawer-section">
          <h3>HTTP 请求</h3>
          <dl className="request-detail-fields">
            <DetailField label="请求 ID">
              <code>{log.requestId}</code>
              <button
                type="button"
                className="icon-button"
                onClick={() => void copyRequestId()}
                aria-label="复制请求 ID"
                title="复制请求 ID"
              >
                <Copy aria-hidden="true" />
              </button>
              {copyStatus && (
                <span className="muted" role="status">
                  {copyStatus}
                </span>
              )}
            </DetailField>
            <DetailField label="开始时间">
              {new Date(log.startTime).toLocaleString('zh-CN')}
            </DetailField>
            <DetailField label="耗时">
              {number.format(Number(log.durationMs ?? '0'))} ms
            </DetailField>
          </dl>
        </section>
        {model && (
          <section className="drawer-section">
            <h3>模型调用</h3>
            <dl className="request-detail-fields">
              {consumerLabel && <DetailField label="调用方">{consumerLabel}</DetailField>}
              <DetailField label="对外模型">{model.requestedModel || '—'}</DetailField>
              <DetailField label="实际模型">{model.upstreamModel || '—'}</DetailField>
              <DetailField label="输入 Token">
                {model.inputTokens === undefined
                  ? '未上报'
                  : number.format(BigInt(model.inputTokens))}
              </DetailField>
              <DetailField label="输出 Token">
                {model.outputTokens === undefined
                  ? '未上报'
                  : number.format(BigInt(model.outputTokens))}
              </DetailField>
              {model.reason && <DetailField label="模型响应原因">{model.reason}</DetailField>}
            </dl>
          </section>
        )}
        {mcp && (
          <section className="drawer-section">
            <h3>MCP 调用</h3>
            <dl className="request-detail-fields">
              {consumerLabel && <DetailField label="调用方">{consumerLabel}</DetailField>}
              <DetailField label="MCP 方法">{mcp.mcpMethod || '—'}</DetailField>
              <DetailField label="目标名称">{mcp.mcpName || '—'}</DetailField>
              {mcp.reason && <DetailField label="MCP 响应原因">{mcp.reason}</DetailField>}
            </dl>
          </section>
        )}
        {(log.routeName ||
          log.upstreamCluster ||
          log.responseDetail ||
          model?.routeName ||
          model?.backendName ||
          mcp?.routeName ||
          mcp?.backendName ||
          consumerId) && (
          <details className="technical">
            <summary>诊断信息</summary>
            <dl className="request-detail-fields">
              {log.routeName && <DetailField label="入口路由">{log.routeName}</DetailField>}
              {log.upstreamCluster && (
                <DetailField label="上游集群">{log.upstreamCluster}</DetailField>
              )}
              {log.responseDetail && (
                <DetailField label="HTTP 响应原因">{log.responseDetail}</DetailField>
              )}
              {model?.routeName && <DetailField label="模型路由">{model.routeName}</DetailField>}
              {model?.backendName && (
                <DetailField label="模型后端标识">{model.backendName}</DetailField>
              )}
              {mcp?.routeName && <DetailField label="MCP 路由">{mcp.routeName}</DetailField>}
              {mcp?.backendName && (
                <DetailField label="MCP 后端标识">{mcp.backendName}</DetailField>
              )}
              {consumerId && <DetailField label="调用方标识">{consumerId}</DetailField>}
            </dl>
          </details>
        )}
      </div>
    </Drawer>
  );
}

function DetailField({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}

function logFilters(params = new URLSearchParams()) {
  const mcpOnly = params.get('mcpOnly') === 'true' ? 'true' : '';
  const mcpMethod = params.get('mcpMethod') ?? '';
  const mcpName = params.get('mcpName') ?? '';
  const hasMCP = Boolean(mcpOnly || mcpMethod || mcpName);

  return {
    requestId: params.get('requestId') ?? '',
    statusCode: params.get('statusCode') ?? '',
    consumerName: params.get('consumerName') ?? '',
    startTime: localDateTime(params.get('startTime')),
    endTime: localDateTime(params.get('endTime')),
    modelOnly: hasMCP ? '' : params.get('modelOnly') === 'true' ? 'true' : '',
    requestedModel: hasMCP ? '' : (params.get('requestedModel') ?? ''),
    upstreamModel: hasMCP ? '' : (params.get('upstreamModel') ?? ''),
    mcpOnly,
    mcpMethod,
    mcpName,
  };
}

function logConsumerName(log: AccessLog): string {
  return log.model?.consumerName || log.mcp?.consumerName || '';
}

function logTargetSummary(log: AccessLog): string {
  if (log.model?.requestedModel) return log.model.requestedModel;
  if (log.mcp?.mcpMethod) {
    return log.mcp.mcpName ? `${log.mcp.mcpMethod} · ${log.mcp.mcpName}` : log.mcp.mcpMethod;
  }

  return '';
}

function localDateTime(value: string | null): string {
  if (!value) return '';
  const date = new Date(value);
  if (Number.isNaN(date.valueOf())) return '';

  return new Date(date.valueOf() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}
