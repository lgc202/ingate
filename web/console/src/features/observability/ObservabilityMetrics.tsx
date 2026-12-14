import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { ArrowUpRight, RefreshCw } from 'lucide-react';
import { errorMessage } from '../../api/client';
import { getObservabilityStats, type Stats } from '../../api/observability';
import { formatCount, safeBigInt } from '../../domain/numbers';
import { StatePanel } from '../../components/ui';
import {
  RequestTrend,
  requestLogSearch,
  type ObservabilityView,
  type StatsBucket,
} from './RequestTrend';
import { UsageBreakdown } from './UsageBreakdown';

export { RequestTrend } from './RequestTrend';

type Overview = {
  totals: Stats;
  buckets: StatsBucket[];
  period: { start: number; end: number; logsStart: number };
};

const minute = 60_000;
const hour = 60 * minute;
const utcDay = 24 * hour;
// 请求明细的保留期对应 internal/pkg/accesslog/event.go。
const detailRetentionDays = 8;
const ranges = [
  { days: 1, label: '今天' },
  { days: 7, label: '近 7 天' },
  { days: 15, label: '近 15 天' },
  { days: 30, label: '近 30 天' },
] as const;
type Range = (typeof ranges)[number]['days'];

const number = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 });
const percent = new Intl.NumberFormat('zh-CN', { style: 'percent', maximumFractionDigits: 1 });

const viewMeta: Record<
  ObservabilityView,
  {
    title: string;
    trendTitle: string;
    trendUnit: string;
    logLinkLabel: string;
    emptyTitle: string;
  }
> = {
  traffic: {
    title: '网关流量',
    trendTitle: '请求趋势',
    trendUnit: '公网请求数',
    logLinkLabel: '查看网关请求',
    emptyTitle: '这段时间暂无请求',
  },
  models: {
    title: '模型用量',
    trendTitle: 'Token 趋势',
    trendUnit: '已上报的 Token',
    logLinkLabel: '查看模型请求',
    emptyTitle: '这段时间暂无 Token 用量上报',
  },
  mcp: {
    title: 'MCP 用量',
    trendTitle: '调用趋势',
    trendUnit: 'MCP 调用数',
    logLinkLabel: '查看 MCP 请求',
    emptyTitle: '这段时间暂无 MCP 调用',
  },
};

export function ObservabilityMetrics({
  namespace,
  view,
}: {
  namespace: string;
  view: ObservabilityView;
}) {
  const [range, setRange] = useState<Range>(1);
  const queryClient = useQueryClient();

  const daily = range > 1;
  const mcp = view === 'mcp';
  const models = view === 'models';
  const meta = viewMeta[view];

  const {
    data: overview,
    error,
    isFetching,
    refetch,
  } = useQuery({
    queryKey: ['observability-stats', namespace, mcp, range],
    queryFn: ({ signal }) => fetchOverview(namespace, mcp, range, daily, signal),
  });

  const failure = error ? errorMessage(error) : '';
  const refresh = () => {
    void refetch();
    if (models || mcp) {
      void queryClient.invalidateQueries({
        queryKey: ['usage-groups', namespace, mcp ? 'mcp' : 'model'],
      });
    }
  };
  const totals = overview?.totals;
  const requests = safeBigInt(totals?.requestCount) ?? 0n;
  const clientErrors = safeBigInt(totals?.response4xxCount) ?? 0n;
  const serverErrors = safeBigInt(totals?.response5xxCount) ?? 0n;
  const mcpErrors = safeBigInt(totals?.errorCount) ?? 0n;
  const mcpInterrupted = safeBigInt(totals?.interruptedCount) ?? 0n;
  const input = totals?.inputTokens;
  const output = totals?.outputTokens;
  const hasUsage = input !== undefined || output !== undefined;
  const period = overview?.period;

  return (
    <section className="collection-body" aria-label={meta.title} aria-busy={isFetching}>
      <div className="observability-toolbar">
        <h2>{meta.title}</h2>
        <div className="observability-controls">
          <div className="segmented-control" role="group" aria-label="统计范围">
            {ranges.map(({ days, label }) => (
              <button
                key={days}
                type="button"
                className={range === days ? 'active' : undefined}
                aria-pressed={range === days}
                onClick={() => setRange(days)}
              >
                {label}
              </button>
            ))}
          </div>
          <button
            type="button"
            className="icon-button"
            onClick={refresh}
            aria-label={'刷新' + meta.title}
            title="刷新"
          >
            <RefreshCw className={isFetching ? 'spinning' : undefined} aria-hidden="true" />
          </button>
        </div>
      </div>
      {failure ? (
        <div className="table-card">
          <StatePanel title={'读取' + meta.title + '失败'} message={failure} onRetry={refresh} />
        </div>
      ) : (
        <>
          <dl className="traffic-metrics table-card">
            {models ? (
              <>
                <Metric
                  label="总 Token"
                  value={
                    hasUsage
                      ? number.format((safeBigInt(input) ?? 0n) + (safeBigInt(output) ?? 0n))
                      : '—'
                  }
                />
                <Metric label="输入 Token" value={formatCount(number, input)} />
                <Metric label="输出 Token" value={formatCount(number, output)} />
              </>
            ) : mcp ? (
              <>
                <Metric label="MCP 调用数" value={totals ? number.format(requests) : '—'} />
                <Metric
                  label="异常率"
                  value={requests > 0n ? percent.format(Number(mcpErrors) / Number(requests)) : '—'}
                />
                <Metric label="流中断数" value={totals ? number.format(mcpInterrupted) : '—'} />
              </>
            ) : (
              <>
                <Metric label="请求数" value={totals ? number.format(requests) : '—'} />
                <Metric
                  label="HTTP 错误率"
                  value={
                    requests > 0n
                      ? percent.format(Number(clientErrors + serverErrors) / Number(requests))
                      : '—'
                  }
                />
                <Metric
                  label="平均耗时"
                  value={
                    typeof totals?.averageDurationMs !== 'number'
                      ? '—'
                      : number.format(totals.averageDurationMs)
                  }
                  unit={typeof totals?.averageDurationMs !== 'number' ? undefined : 'ms'}
                />
              </>
            )}
          </dl>
          <div className={models || mcp ? 'traffic-panels model-traffic-panels' : 'traffic-panels'}>
            <section className="table-card traffic-panel" aria-labelledby="traffic-trend-title">
              <header className="traffic-panel-head">
                <div>
                  <h3 id="traffic-trend-title">{meta.trendTitle}</h3>
                  <span>
                    {daily ? '每日' : '每小时'}
                    {meta.trendUnit}
                  </span>
                </div>
                {period && (
                  <Link
                    className="text-button traffic-log-link"
                    to={{
                      pathname: '/observability/requests',
                      search: requestLogSearch(
                        namespace,
                        Math.max(period.start, period.logsStart),
                        period.end,
                        view,
                      ),
                    }}
                  >
                    {meta.logLinkLabel} <ArrowUpRight aria-hidden="true" />
                  </Link>
                )}
              </header>
              {models && hasUsage && (
                <div className="traffic-legend">
                  <span>
                    <i className="traffic-dot" aria-hidden="true" />
                    输入 Token
                  </span>
                  <span>
                    <i className="traffic-dot output" aria-hidden="true" />
                    输出 Token
                  </span>
                </div>
              )}
              {mcp && requests > 0n && (
                <div className="traffic-legend">
                  <span>
                    <i className="traffic-dot" aria-hidden="true" />
                    正常调用
                  </span>
                  <span>
                    <i className="traffic-dot danger" aria-hidden="true" />
                    异常调用
                  </span>
                </div>
              )}
              {overview ? (
                (models ? hasUsage : requests > 0n) ? (
                  <RequestTrend
                    buckets={overview.buckets}
                    logsStart={overview.period.logsStart}
                    namespace={namespace}
                    view={view}
                    daily={daily}
                  />
                ) : (
                  <StatePanel title={meta.emptyTitle} />
                )
              ) : (
                <StatePanel title="正在读取趋势…" />
              )}
            </section>
            {view === 'traffic' && (
              <aside
                className="table-card traffic-panel traffic-breakdown"
                aria-label="HTTP 错误明细"
              >
                <h3>HTTP 错误</h3>
                <dl>
                  <Breakdown
                    label="4xx 客户端错误"
                    tone="warning"
                    value={totals ? number.format(clientErrors) : '—'}
                  />
                  <Breakdown
                    label="5xx 服务端错误"
                    tone="danger"
                    value={totals ? number.format(serverErrors) : '—'}
                  />
                </dl>
              </aside>
            )}
          </div>
          {(models || mcp) && (
            <UsageBreakdown
              key={view}
              mode={mcp ? 'mcp' : 'model'}
              namespace={namespace}
              period={overview?.period}
            />
          )}
        </>
      )}
    </section>
  );
}

async function fetchOverview(
  namespace: string,
  mcp: boolean,
  range: Range,
  daily: boolean,
  signal: AbortSignal,
): Promise<Overview> {
  const now = new Date();
  const end = (Math.floor(now.valueOf() / minute) + 1) * minute;
  const start = calendarDay(now, 1 - range);
  const logsStart =
    Math.floor(now.valueOf() / utcDay) * utcDay - (detailRetentionDays - 1) * utcDay;
  const query = new URLSearchParams({
    startTime: new Date(start).toISOString(),
    endTime: new Date(end).toISOString(),
    granularity: daily ? 'day' : 'hour',
  });
  if (daily) query.set('timeZone', Intl.DateTimeFormat().resolvedOptions().timeZone);

  const reply = await getObservabilityStats(namespace, mcp, query, signal);
  const stats = new Map(
    (reply.buckets ?? []).map((bucket) => [Date.parse(bucket.startTime ?? ''), bucket.stats]),
  );
  const buckets: StatsBucket[] = [];
  let boundary = daily ? start : Math.floor(start / hour) * hour;
  while (boundary < end) {
    const next = daily ? calendarDay(new Date(boundary), 1) : boundary + hour;
    buckets.push({
      start: Math.max(boundary, start),
      end: Math.min(next, end),
      stats: stats.get(boundary),
    });
    boundary = next;
  }

  return { totals: reply.totals ?? {}, buckets, period: { start, end, logsStart } };
}

function Metric({ label, value, unit }: { label: string; value: string; unit?: string }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd>
        {value}
        {unit && <span>{unit}</span>}
      </dd>
    </div>
  );
}

function Breakdown({ label, tone, value }: { label: string; tone: string; value: string }) {
  return (
    <div>
      <dt>
        <span className={'traffic-dot ' + tone} aria-hidden="true" />
        {label}
      </dt>
      <dd>{value}</dd>
    </div>
  );
}

function calendarDay(now: Date, offset: number): number {
  return new Date(now.getFullYear(), now.getMonth(), now.getDate() + offset).valueOf();
}
