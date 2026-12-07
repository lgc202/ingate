import { useEffect, useRef, useState, type RefObject } from 'react';
import { Link } from 'react-router-dom';
import { ArrowUpRight } from 'lucide-react';
import { errorMessage, request } from '../api/client';
import { getSecurityResource } from '../api/security';
import { StatePanel } from '../components/ui';

type MCPUsageGroup = {
  key?: string;
  requestCount?: string;
  errorCount?: string;
  interruptedCount?: string;
};
type Period = { start: number; end: number; logsStart: number };

const dimensions = [
  { label: 'MCP 目标名', groupBy: 'mcp_name', filter: 'mcpName', emptyLabel: '未指定目标' },
  { label: 'MCP 方法', groupBy: 'mcp_method', filter: 'mcpMethod', emptyLabel: '未记录方法' },
  { label: '调用方', groupBy: 'consumer_name', filter: 'consumerName', emptyLabel: '未关联调用方' },
] as const;
const number = new Intl.NumberFormat('zh-CN');

export function MCPUsageBreakdown({
  namespace,
  period,
  refresh,
}: {
  namespace: string;
  period?: Period;
  refresh: number;
}) {
  const [dimension, setDimension] = useState<(typeof dimensions)[number]>(dimensions[0]);
  const consumerNames = useRef({ refresh, names: new Map<string, string>() });

  return (
    <section className="table-card model-usage-panel" aria-labelledby="mcp-usage-title">
      <header className="model-usage-head">
        <div>
          <h3 id="mcp-usage-title">调用分布</h3>
          <span>按调用次数排序，最多 20 项</span>
        </div>
        <div className="segmented-control" role="group" aria-label="分组维度">
          {dimensions.map((item) => (
            <button
              key={item.groupBy}
              className={item === dimension ? 'active' : undefined}
              aria-pressed={item === dimension}
              type="button"
              onClick={() => setDimension(item)}
            >
              {item.label}
            </button>
          ))}
        </div>
      </header>
      {period ? (
        <UsageTable
          key={`${namespace}/${period.start}/${period.end}/${dimension.groupBy}/${refresh}`}
          namespace={namespace}
          period={period}
          dimension={dimension}
          consumerNames={consumerNames}
          refresh={refresh}
        />
      ) : (
        <StatePanel title="正在读取用量…" />
      )}
    </section>
  );
}

function UsageTable({
  namespace,
  period,
  dimension,
  consumerNames,
  refresh,
}: {
  namespace: string;
  period: Period;
  dimension: (typeof dimensions)[number];
  consumerNames: RefObject<{ refresh: number; names: Map<string, string> }>;
  refresh: number;
}) {
  const [groups, setGroups] = useState<MCPUsageGroup[]>();
  const [failure, setFailure] = useState('');
  const [revision, setRevision] = useState(0);
  const [names, setNames] = useState(() => new Map<string, string>());
  const { start, end, logsStart } = period;
  const { groupBy, label, filter, emptyLabel } = dimension;

  useEffect(() => {
    const controller = new AbortController();
    const query = new URLSearchParams({
      groupBy,
      startTime: new Date(start).toISOString(),
      endTime: new Date(end).toISOString(),
    });
    setFailure('');
    void request<{ groups?: MCPUsageGroup[] }>(
      `/namespaces/${encodeURIComponent(namespace)}/mcp-usage?${query}`,
      { signal: controller.signal },
    ).then(
      (reply) => {
        if (!controller.signal.aborted) setGroups(reply.groups ?? []);
      },
      (cause) => {
        if (!controller.signal.aborted) setFailure(errorMessage(cause));
      },
    );
    return () => controller.abort();
  }, [namespace, start, end, groupBy, revision]);

  useEffect(() => {
    if (groupBy !== 'consumer_name' || !groups) return;
    if (consumerNames.current.refresh !== refresh) {
      consumerNames.current = { refresh, names: new Map() };
    }
    const cache = consumerNames.current.names;
    const missing = groups.flatMap(({ key }) => (key && !cache.has(key) ? [key] : []));
    setNames(new Map(cache));
    if (missing.length === 0) return;

    const controller = new AbortController();
    void Promise.allSettled(
      missing.map((key) => getSecurityResource(namespace, 'consumers', key, controller.signal)),
    ).then((results) => {
      if (controller.signal.aborted) return;
      for (const result of results) {
        if (result.status === 'fulfilled') {
          cache.set(result.value.name, result.value.displayName);
        }
      }
      setNames(new Map(cache));
    });
    return () => controller.abort();
  }, [namespace, groupBy, groups, consumerNames, refresh]);

  if (failure) {
    return (
      <StatePanel
        title="读取调用分布失败"
        message={failure}
        onRetry={() => setRevision((value) => value + 1)}
      />
    );
  }
  if (!groups) return <StatePanel title="正在读取用量…" />;
  if (groups.length === 0) return <StatePanel title="这段时间暂无分组统计" />;

  const drilldown = new URLSearchParams({
    namespace,
    mcpOnly: 'true',
    startTime: new Date(Math.max(start, logsStart)).toISOString(),
    endTime: new Date(end).toISOString(),
  });

  return (
    <>
      <div className="table-scroll">
        <table className="model-usage-table" aria-label="MCP 调用分布">
          <thead>
            <tr>
              <th scope="col">{label}</th>
              <th scope="col">调用次数</th>
              <th scope="col">异常次数</th>
              <th scope="col">流中断</th>
              <th scope="col">明细</th>
            </tr>
          </thead>
          <tbody>
            {groups.map(
              ({ key = '', requestCount = '0', errorCount = '0', interruptedCount = '0' }) => {
                const name =
                  (groupBy === 'consumer_name' ? names.get(key) : undefined) || key || emptyLabel;
                const search = new URLSearchParams(drilldown);
                search.set(filter, key);
                return (
                  <tr key={key}>
                    <td title={key}>{name}</td>
                    <td>{number.format(BigInt(requestCount))}</td>
                    <td>{number.format(BigInt(errorCount))}</td>
                    <td>{number.format(BigInt(interruptedCount))}</td>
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
              },
            )}
          </tbody>
        </table>
      </div>
      {start < logsStart && <p className="model-usage-note">请求明细保留 8 个 UTC 自然日。</p>}
    </>
  );
}
