import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { ArrowUpRight, RefreshCw } from 'lucide-react';
import { errorMessage, request } from '../api/client';
import { StatePanel } from '../components/ui';
import { MCPUsageBreakdown } from './MCPUsageBreakdown';
import { ModelUsageBreakdown } from './ModelUsageBreakdown';

type Stats = {
  requestCount?: string;
  response4xxCount?: string;
  response5xxCount?: string;
  averageDurationMs?: number;
  inputTokens?: string;
  outputTokens?: string;
  errorCount?: string;
  interruptedCount?: string;
};

type StatsReply = {
  totals?: Stats;
  buckets?: { startTime: string; stats?: Stats }[];
};

type Bucket = { start: number; end: number; stats?: Stats };
type Overview = {
  totals: Stats;
  buckets: Bucket[];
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
const date = new Intl.DateTimeFormat('zh-CN', { month: '2-digit', day: '2-digit' });
const time = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
const dateTime = new Intl.DateTimeFormat('zh-CN', {
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});

type View = 'traffic' | 'models' | 'mcp';

export function ObservabilityMetrics({ namespace, view }: { namespace: string; view: View }) {
  const [range, setRange] = useState<Range>(1);
  const [revision, setRevision] = useState(0);
  const [overview, setOverview] = useState<Overview>();
  const [failure, setFailure] = useState('');

  const daily = range > 1;
  const endpoint = view === 'mcp' ? 'mcp-usage-stats' : 'access-log-stats';

  useEffect(() => {
    const controller = new AbortController();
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

    setOverview(undefined);
    setFailure('');
    void request<StatsReply>(`/namespaces/${encodeURIComponent(namespace)}/${endpoint}?${query}`, {
      signal: controller.signal,
    }).then(
      (reply) => {
        if (controller.signal.aborted) return;
        const stats = new Map(
          (reply.buckets ?? []).map((bucket) => [Date.parse(bucket.startTime), bucket.stats]),
        );
        const buckets: Bucket[] = [];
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
        setOverview({ totals: reply.totals ?? {}, buckets, period: { start, end, logsStart } });
      },
      (cause) => {
        if (!controller.signal.aborted) setFailure(errorMessage(cause));
      },
    );
    return () => controller.abort();
  }, [namespace, endpoint, range, daily, revision]);

  const refresh = () => setRevision((value) => value + 1);
  const totals = overview?.totals;
  const requests = BigInt(totals?.requestCount ?? '0');
  const clientErrors = BigInt(totals?.response4xxCount ?? '0');
  const serverErrors = BigInt(totals?.response5xxCount ?? '0');
  const mcpErrors = BigInt(totals?.errorCount ?? '0');
  const mcpInterrupted = BigInt(totals?.interruptedCount ?? '0');
  const input = totals?.inputTokens;
  const output = totals?.outputTokens;
  const hasUsage = input !== undefined || output !== undefined;
  const models = view === 'models';
  const mcp = view === 'mcp';
  const title = models ? '模型用量' : mcp ? 'MCP 用量' : '网关流量';
  const period = overview?.period;

  return (
    <section className="collection-body" aria-label={title} aria-busy={!overview && !failure}>
      <div className="observability-toolbar">
        <h2>{title}</h2>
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
            aria-label={'刷新' + title}
            title="刷新"
          >
            <RefreshCw aria-hidden="true" />
          </button>
        </div>
      </div>
      {failure ? (
        <div className="table-card">
          <StatePanel title={'读取' + title + '失败'} message={failure} onRetry={refresh} />
        </div>
      ) : (
        <>
          <dl className="traffic-metrics table-card">
            {models ? (
              <>
                <Metric
                  label="总 Token"
                  value={
                    hasUsage ? number.format(BigInt(input ?? '0') + BigInt(output ?? '0')) : '—'
                  }
                />
                <Metric label="输入 Token" value={formatCount(input)} />
                <Metric label="输出 Token" value={formatCount(output)} />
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
                    totals?.averageDurationMs === undefined
                      ? '—'
                      : number.format(totals.averageDurationMs)
                  }
                  unit={totals?.averageDurationMs === undefined ? undefined : 'ms'}
                />
              </>
            )}
          </dl>
          <div className={models || mcp ? 'traffic-panels model-traffic-panels' : 'traffic-panels'}>
            <section className="table-card traffic-panel" aria-labelledby="traffic-trend-title">
              <header className="traffic-panel-head">
                <div>
                  <h3 id="traffic-trend-title">
                    {models ? 'Token 趋势' : mcp ? '调用趋势' : '请求趋势'}
                  </h3>
                  <span>
                    {daily ? '每日' : '每小时'}
                    {models ? '已上报的 Token' : mcp ? 'MCP 调用数' : '公网请求数'}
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
                    {models ? '查看模型请求' : mcp ? '查看 MCP 请求' : '查看网关请求'}{' '}
                    <ArrowUpRight aria-hidden="true" />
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
                  <StatePanel
                    title={
                      models
                        ? '这段时间暂无 Token 用量上报'
                        : mcp
                          ? '这段时间暂无 MCP 调用'
                          : '这段时间暂无请求'
                    }
                  />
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
          {models && (
            <ModelUsageBreakdown
              namespace={namespace}
              period={overview?.period}
              refresh={revision}
            />
          )}
          {mcp && (
            <MCPUsageBreakdown namespace={namespace} period={overview?.period} refresh={revision} />
          )}
        </>
      )}
    </section>
  );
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

function RequestTrend({
  buckets,
  logsStart,
  namespace,
  view,
  daily,
}: {
  buckets: Bucket[];
  logsStart: number;
  namespace: string;
  view: View;
  daily: boolean;
}) {
  const models = view === 'models';
  const mcp = view === 'mcp';
  const points = buckets.map((bucket) => {
    if (models) {
      return {
        ...bucket,
        base: Number(bucket.stats?.inputTokens ?? 0),
        stacked: Number(bucket.stats?.outputTokens ?? 0),
      };
    }

    if (mcp) {
      const total = Number(bucket.stats?.requestCount ?? 0);
      const errors = Number(bucket.stats?.errorCount ?? 0);
      return { ...bucket, base: Math.max(0, total - errors), stacked: errors };
    }

    return { ...bucket, base: Number(bucket.stats?.requestCount ?? 0), stacked: 0 };
  });
  const peak = Math.max(1, ...points.map((point) => point.base + point.stacked));
  const magnitude = 10 ** Math.floor(Math.log10(peak));
  const step = Math.max(1, Math.ceil(peak / (3 * magnitude)) * magnitude);
  const ceiling = step * 3;
  const first = buckets[0].start;
  const last = buckets[buckets.length - 1].end;
  const positions = [0, 0.25, 0.5, 0.75, 1];

  return (
    <div className="traffic-chart">
      <div className="traffic-axis-y" aria-hidden="true">
        {[ceiling, 2 * step, step, 0].map((value) => (
          <span key={value}>{number.format(value)}</span>
        ))}
      </div>
      <div className="traffic-bars" aria-label={daily ? '每日趋势' : '每小时趋势'}>
        {points.map((point) => {
          const period = daily
            ? date.format(point.start)
            : `${dateTime.format(point.start)}–${time.format(point.end)}`;
          const amount = models
            ? `输入 Token ${formatCount(point.stats?.inputTokens, '未上报')}，输出 Token ${formatCount(point.stats?.outputTokens, '未上报')}`
            : mcp
              ? `总调用 ${number.format(point.base + point.stacked)} 次，异常 ${number.format(point.stacked)} 次`
              : `${number.format(point.base)} 次请求`;
          const label = `${period}，${point.stats || point.end > logsStart ? amount : '无统计记录'}`;
          const style = { flexGrow: daily ? 1 : (point.end - point.start) / hour };
          const bars = (
            <>
              <span aria-hidden="true" style={{ height: `${(point.base / ceiling) * 100}%` }} />
              {(models || mcp) && (
                <span
                  className={models ? 'traffic-bar-output' : 'traffic-bar-error'}
                  aria-hidden="true"
                  style={{ height: `${(point.stacked / ceiling) * 100}%` }}
                />
              )}
            </>
          );
          if (point.end <= logsStart) {
            const title = label + '，超出请求明细保留期';
            return (
              <span
                key={point.start}
                className="traffic-bar"
                role="img"
                style={style}
                title={title}
                aria-label={title}
              >
                {bars}
              </span>
            );
          }

          const search = requestLogSearch(
            namespace,
            Math.max(point.start, logsStart),
            point.end,
            view,
          );
          return (
            <Link
              key={point.start}
              className="traffic-bar"
              style={style}
              title={label}
              aria-label={label + '，查看请求日志'}
              to={{ pathname: '/observability/requests', search }}
            >
              {bars}
            </Link>
          );
        })}
      </div>
      <div
        className={daily ? 'traffic-axis-x daily' : 'traffic-axis-x'}
        style={
          daily ? { gridTemplateColumns: `repeat(${buckets.length}, minmax(0, 1fr))` } : undefined
        }
        aria-hidden="true"
      >
        {positions.map((position) => {
          if (daily) {
            const index = Math.round(position * (buckets.length - 1));
            return (
              <span key={position} style={{ gridColumn: index + 1 }}>
                {date.format(buckets[index].start)}
              </span>
            );
          }
          return <span key={position}>{time.format(first + (last - first) * position)}</span>;
        })}
      </div>
    </div>
  );
}

function requestLogSearch(namespace: string, start: number, end: number, view: View): string {
  const search = new URLSearchParams({
    namespace,
    startTime: new Date(start).toISOString(),
    endTime: new Date(end).toISOString(),
  });
  if (view === 'models') search.set('modelOnly', 'true');
  if (view === 'mcp') search.set('mcpOnly', 'true');

  return search.toString();
}

function calendarDay(now: Date, offset: number): number {
  return new Date(now.getFullYear(), now.getMonth(), now.getDate() + offset).valueOf();
}

function formatCount(value: string | undefined, absent = '—'): string {
  return value === undefined ? absent : number.format(BigInt(value));
}
