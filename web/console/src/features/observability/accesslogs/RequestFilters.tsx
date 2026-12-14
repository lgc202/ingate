import { useState, type FormEvent } from 'react';
import { ChevronDown, RefreshCw, Search, SlidersHorizontal } from 'lucide-react';
import { ResourceSelect, type SelectOption } from '../../../components/ResourceSelect';
import { toLocalDateTimeInput } from '../../../domain/datetime';

import { filterNames, logFilters } from './logFilters';
import { AdvancedRequestFilters } from './AdvancedRequestFilters';

export function RequestFilters({
  namespace,
  params,
  onFiltersChange,
  onRefresh,
  consumerOptions,
  consumerError,
  consumerLabels,
  canLoadConsumers,
  loadConsumers,
  consumerLoading,
}: {
  namespace: string;
  params: URLSearchParams;
  onFiltersChange: (params: URLSearchParams) => void;
  onRefresh: (resetPage?: boolean) => void;
  consumerOptions: SelectOption[];
  consumerError: string;
  consumerLabels: ReadonlyMap<string, string>;
  canLoadConsumers: boolean;
  loadConsumers: () => void;
  consumerLoading: boolean;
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
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const next = new URLSearchParams({ namespace });
    for (const name of filterNames) {
      const value =
        name === 'requestedModel' || name === 'upstreamModel' ? draft[name] : draft[name].trim();
      if (!value) continue;
      if (name === 'startTime' || name === 'endTime') {
        const original = params.get(name);
        const date = new Date(value);
        if (Number.isFinite(date.getTime())) {
          next.set(
            name,
            original && value === toLocalDateTimeInput(original) ? original : date.toISOString(),
          );
        }
      } else {
        next.set(name, value);
      }
    }
    if (sameParams(next, params)) {
      onRefresh(true);
    } else {
      onFiltersChange(next);
    }
  };

  const hasAppliedFilters = filterNames.some((name) => params.has(name));
  const hasFilter = hasAppliedFilters || filterNames.some((name) => draft[name]);
  const requestType =
    draft.mcpOnly || draft.mcpMethod || draft.mcpName
      ? 'mcp'
      : draft.modelOnly || draft.requestedModel || draft.upstreamModel
        ? 'model'
        : '';
  const hasAdvancedFilter = requestType !== '';
  return (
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
            onClick={() => onRefresh()}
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
      <AdvancedRequestFilters
        draft={draft}
        setDraft={setDraft}
        requestType={requestType}
        open={advancedFiltersOpen}
      />
    </form>
  );
}

function sameParams(a: URLSearchParams, b: URLSearchParams): boolean {
  if (a.size !== b.size) return false;
  for (const key of a.keys()) {
    const left = a.getAll(key);
    const right = b.getAll(key);
    if (left.length !== right.length || left.some((value, index) => value !== right[index])) {
      return false;
    }
  }
  return true;
}
