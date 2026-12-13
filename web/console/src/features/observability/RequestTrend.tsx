import { Link } from 'react-router-dom';
import type { Stats } from '../../api/observability';
import { StatePanel } from '../../components/ui';
import { safeFormatDate } from '../../domain/datetime';
import { formatCount, safeBigInt } from '../../domain/numbers';

export type ObservabilityView = 'traffic' | 'models' | 'mcp';

export type StatsBucket = { start: number; end: number; stats?: Stats };

const hour = 60 * 60_000;
const number = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 1 });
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

export function requestLogSearch(
  namespace: string,
  start: number,
  end: number,
  view: ObservabilityView,
): string {
  const search = new URLSearchParams({
    namespace,
    startTime: new Date(start).toISOString(),
    endTime: new Date(end).toISOString(),
  });
  if (view === 'models') search.set('modelOnly', 'true');
  if (view === 'mcp') search.set('mcpOnly', 'true');

  return search.toString();
}

export function RequestTrend({
  buckets,
  logsStart,
  namespace,
  view,
  daily,
}: {
  buckets: StatsBucket[];
  logsStart: number;
  namespace: string;
  view: ObservabilityView;
  daily: boolean;
}) {
  if (!buckets.length) return <StatePanel title="这段时间暂无趋势数据" />;

  const models = view === 'models';
  const mcp = view === 'mcp';
  const points = buckets.map((bucket) => {
    if (models) {
      return {
        ...bucket,
        base: Number(safeBigInt(bucket.stats?.inputTokens) ?? 0n),
        stacked: Number(safeBigInt(bucket.stats?.outputTokens) ?? 0n),
      };
    }

    if (mcp) {
      const total = Number(safeBigInt(bucket.stats?.requestCount) ?? 0n);
      const errors = Number(safeBigInt(bucket.stats?.errorCount) ?? 0n);
      return { ...bucket, base: Math.max(0, total - errors), stacked: errors };
    }

    return { ...bucket, base: Number(safeBigInt(bucket.stats?.requestCount) ?? 0n), stacked: 0 };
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
            ? safeFormatDate(date, point.start)
            : `${safeFormatDate(dateTime, point.start)}–${safeFormatDate(time, point.end)}`;
          const amount = models
            ? `输入 Token ${formatCount(number, point.stats?.inputTokens, '未上报')}，输出 Token ${formatCount(number, point.stats?.outputTokens, '未上报')}`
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
                {safeFormatDate(date, buckets[index].start)}
              </span>
            );
          }
          return (
            <span key={position}>{safeFormatDate(time, first + (last - first) * position)}</span>
          );
        })}
      </div>
    </div>
  );
}
