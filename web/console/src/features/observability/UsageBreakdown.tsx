import { useQuery } from '@tanstack/react-query';
import { useId, useState } from 'react';
import { Link } from 'react-router-dom';
import { ArrowUpRight } from 'lucide-react';
import { errorMessage } from '../../api/client';
import { listUsageGroups, type UsageGroup } from '../../api/observability';
import { StatePanel } from '../../components/ui';
import { useConsumerDisplayNames } from '../../components/useConsumerDisplayNames';
import { formatCount, safeBigInt } from '../../domain/numbers';

type Mode = 'model' | 'mcp';
type Period = { start: number; end: number; logsStart: number };
type Dimension = { label: string; groupBy: string; filter: string; emptyLabel: string };
type Column = { label: string; value: (group: UsageGroup) => string | bigint | undefined };

const consumer: Dimension = {
  label: '调用方',
  groupBy: 'consumer_name',
  filter: 'consumerName',
  emptyLabel: '未关联调用方',
};
const presentations: Record<
  Mode,
  {
    title: string;
    sort: string;
    dimensions: Dimension[];
    columns: Column[];
  }
> = {
  model: {
    title: '用量分布',
    sort: '按总 Token 排序，最多 20 项',
    dimensions: [
      {
        label: '对外模型',
        groupBy: 'requested_model',
        filter: 'requestedModel',
        emptyLabel: '未记录模型',
      },
      {
        label: '实际模型',
        groupBy: 'upstream_model',
        filter: 'upstreamModel',
        emptyLabel: '未记录模型',
      },
      consumer,
    ],
    columns: [
      { label: '输入 Token', value: (group) => group.inputTokens },
      { label: '输出 Token', value: (group) => group.outputTokens },
      {
        label: '总 Token',
        value: (group) =>
          (safeBigInt(group.inputTokens) ?? 0n) + (safeBigInt(group.outputTokens) ?? 0n),
      },
    ],
  },
  mcp: {
    title: '调用分布',
    sort: '按调用次数排序，最多 20 项',
    dimensions: [
      { label: 'MCP 目标名', groupBy: 'mcp_name', filter: 'mcpName', emptyLabel: '未指定目标' },
      { label: 'MCP 方法', groupBy: 'mcp_method', filter: 'mcpMethod', emptyLabel: '未记录方法' },
      consumer,
    ],
    columns: [
      { label: '调用次数', value: (group) => group.requestCount ?? '0' },
      { label: '异常次数', value: (group) => group.errorCount ?? '0' },
      { label: '流中断', value: (group) => group.interruptedCount ?? '0' },
    ],
  },
};
const number = new Intl.NumberFormat('zh-CN');

export function UsageBreakdown({
  mode,
  namespace,
  period,
  refresh,
}: {
  mode: Mode;
  namespace: string;
  period?: Period;
  refresh: number;
}) {
  const { title, sort, dimensions, columns } = presentations[mode];
  const [dimensionIndex, setDimensionIndex] = useState(0);
  const id = useId();
  const dimension = dimensions[dimensionIndex];

  return (
    <section className="table-card model-usage-panel" aria-labelledby={id}>
      <header className="model-usage-head">
        <div>
          <h3 id={id}>{title}</h3>
          <span>{sort}</span>
        </div>
        <div className="segmented-control" role="group" aria-label="分组维度">
          {dimensions.map((item, index) => (
            <button
              key={item.groupBy}
              className={index === dimensionIndex ? 'active' : undefined}
              aria-pressed={index === dimensionIndex}
              type="button"
              onClick={() => setDimensionIndex(index)}
            >
              {item.label}
            </button>
          ))}
        </div>
      </header>
      {period ? (
        <UsageTable
          key={JSON.stringify([
            mode,
            namespace,
            period.start,
            period.end,
            dimension.groupBy,
            refresh,
          ])}
          mode={mode}
          namespace={namespace}
          period={period}
          dimension={dimension}
          columns={columns}
        />
      ) : (
        <StatePanel title="正在读取用量…" />
      )}
    </section>
  );
}

function UsageTable({
  mode,
  namespace,
  period: { start, end, logsStart },
  dimension,
  columns,
}: {
  mode: Mode;
  namespace: string;
  period: Period;
  dimension: Dimension;
  columns: Column[];
}) {
  const { groupBy, label, filter, emptyLabel } = dimension;
  const query = new URLSearchParams({
    groupBy,
    startTime: new Date(start).toISOString(),
    endTime: new Date(end).toISOString(),
  });
  const {
    data: groups,
    error,
    refetch,
  } = useQuery({
    queryKey: ['usage-groups', namespace, mode, query.toString()],
    queryFn: ({ signal }) => listUsageGroups(namespace, mode, query, signal),
  });
  const callers = filter === 'consumerName' ? (groups ?? []).map(({ key }) => key ?? '') : [];
  const names = useConsumerDisplayNames(namespace, callers);

  if (error) {
    return (
      <StatePanel
        title={`读取${presentations[mode].title}失败`}
        message={errorMessage(error)}
        onRetry={() => void refetch()}
      />
    );
  }
  if (!groups) return <StatePanel title="正在读取用量…" />;
  if (groups.length === 0) return <StatePanel title="这段时间暂无分组统计" />;

  const drilldown = new URLSearchParams({
    namespace,
    startTime: new Date(Math.max(start, logsStart)).toISOString(),
    endTime: new Date(end).toISOString(),
  });
  if (mode === 'mcp') drilldown.set('mcpOnly', 'true');

  return (
    <>
      <div className="table-scroll">
        <table
          className="model-usage-table"
          aria-label={mode === 'mcp' ? 'MCP 调用分布' : '模型用量分布'}
        >
          <thead>
            <tr>
              <th scope="col">{label}</th>
              {columns.map(({ label }) => (
                <th key={label} scope="col">
                  {label}
                </th>
              ))}
              <th scope="col">明细</th>
            </tr>
          </thead>
          <tbody>
            {groups.map((group) => {
              const key = group.key ?? '';
              const name = names.get(key) || key || emptyLabel;
              const search = new URLSearchParams(drilldown);
              search.set(filter, key);
              return (
                <tr key={key}>
                  <td title={key}>{name}</td>
                  {columns.map(({ label, value }) => (
                    <td key={label}>{formatCount(number, value(group))}</td>
                  ))}
                  <td>
                    {key && end > logsStart ? (
                      <Link
                        className="text-button traffic-log-link"
                        aria-label={`查看 ${name} 的请求`}
                        to={{ pathname: '/observability/requests', search: search.toString() }}
                      >
                        查看请求 <ArrowUpRight aria-hidden="true" />
                      </Link>
                    ) : (
                      '—'
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {start < logsStart && <p className="model-usage-note">请求明细保留 8 个 UTC 自然日。</p>}
    </>
  );
}
