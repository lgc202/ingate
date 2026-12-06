import { useEffect, useRef, useState, type RefObject } from 'react';
import { Link } from 'react-router-dom';
import { ArrowUpRight } from 'lucide-react';
import { errorMessage, request } from '../api/client';
import { getSecurityResource } from '../api/security';
import { StatePanel } from '../components/ui';

type UsageGroup = { key?: string; inputTokens?: string; outputTokens?: string };
type Period = { start: number; end: number; logsStart: number };

const dimensions = [
  { label: '对外模型', groupBy: 'requested_model', filter: 'requestedModel' },
  { label: '实际模型', groupBy: 'upstream_model', filter: 'upstreamModel' },
  { label: '调用方', groupBy: 'consumer_name', filter: 'consumerName' },
] as const;
const number = new Intl.NumberFormat('zh-CN');

export function ModelUsageBreakdown({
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
    <section className="table-card model-usage-panel" aria-labelledby="model-usage-title">
      <header className="model-usage-head">
        <div>
          <h3 id="model-usage-title">用量分布</h3>
          <span>按总 Token 排序，最多 20 项</span>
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
  const [groups, setGroups] = useState<UsageGroup[]>();
  const [failure, setFailure] = useState('');
  const [revision, setRevision] = useState(0);
  const [names, setNames] = useState(() => new Map<string, string>());
  const { start, end, logsStart } = period;
  const { groupBy, label, filter } = dimension;

  useEffect(() => {
    const controller = new AbortController();
    const query = new URLSearchParams({
      groupBy,
      startTime: new Date(start).toISOString(),
      endTime: new Date(end).toISOString(),
    });
    setFailure('');
    void request<{ groups?: UsageGroup[] }>(
      `/namespaces/${encodeURIComponent(namespace)}/model-usage?${query}`,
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
        title="读取用量分布失败"
        message={failure}
        onRetry={() => setRevision((value) => value + 1)}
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

  return (
    <>
      <div className="table-scroll">
        <table className="model-usage-table" aria-label="模型用量分布">
          <thead>
            <tr>
              <th scope="col">{label}</th>
              <th scope="col">输入 Token</th>
              <th scope="col">输出 Token</th>
              <th scope="col">总 Token</th>
              <th scope="col">明细</th>
            </tr>
          </thead>
          <tbody>
            {groups.map(({ key = '', inputTokens, outputTokens }) => {
              const name =
                (groupBy === 'consumer_name' ? names.get(key) : undefined) ||
                key ||
                (filter === 'consumerName' ? '未关联调用方' : '未记录模型');
              const total = BigInt(inputTokens ?? '0') + BigInt(outputTokens ?? '0');
              const search = new URLSearchParams(drilldown);
              search.set(filter, key);
              return (
                <tr key={key}>
                  <td title={key}>{name}</td>
                  <td>{inputTokens === undefined ? '—' : number.format(BigInt(inputTokens))}</td>
                  <td>{outputTokens === undefined ? '—' : number.format(BigInt(outputTokens))}</td>
                  <td>{number.format(total)}</td>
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
