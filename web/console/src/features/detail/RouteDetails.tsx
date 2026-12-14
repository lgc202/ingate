import { formatCount } from '../../domain/numbers';
import { exposedMCPToolName } from '../../domain/mcpRoute';
import { formatPriorityLabel, tierWeightPercent } from '../../domain/modelRows';
import { ResourceName } from '../../components/ResourceName';
import {
  describeRateLimitRule,
  rateLimitFailureModes,
  type HTTPRoute,
  type MCPRoute,
  type ModelRoute,
  type RateLimitConfig,
} from '../../domain/resources';

function ParentRefsList({
  namespace,
  parents,
}: {
  namespace: string;
  parents?: { name: string; sectionName?: string }[];
}) {
  return (
    <section className="drawer-section">
      <h3>入口网关</h3>
      <div className="kv-list">
        {parents?.map((parent) => (
          <div className="kv-row" key={parent.name + ':' + (parent.sectionName ?? '')}>
            <span>
              <ResourceName namespace={namespace} kind="gateways" name={parent.name} />
            </span>
            <strong className="mono">{parent.sectionName || '全部合格入口'}</strong>
          </div>
        ))}
      </div>
    </section>
  );
}

const ruleCount = new Intl.NumberFormat('zh-CN');

export function RateLimitDetailSection({
  rateLimit,
  title = '限流与配额',
}: {
  rateLimit?: RateLimitConfig | null;
  title?: string;
}) {
  return (
    <section className="drawer-section">
      <h3>{title}</h3>
      {rateLimit ? (
        <div className="kv-list">
          {rateLimit.rules.map((rule) => {
            const { label, unit } = describeRateLimitRule(rule);
            return (
              <div className="kv-row" key={rule.name}>
                <span>{label}</span>
                <strong>
                  {formatCount(ruleCount, rule.limit)} {unit}
                </strong>
              </div>
            );
          })}
          <div className="kv-row">
            <span>限流服务不可用时</span>
            <strong>
              {rateLimitFailureModes[rateLimit.failureMode ?? 'RATE_LIMIT_FAILURE_MODE_FAIL_OPEN']}
            </strong>
          </div>
        </div>
      ) : (
        <p className="muted">未启用</p>
      )}
    </section>
  );
}

export function ModelRouteDrawerBody({
  namespace,
  route,
}: {
  namespace: string;
  route: ModelRoute;
}) {
  return (
    <>
      <ParentRefsList namespace={namespace} parents={route.parentRefs} />
      <section className="drawer-section">
        <h3>模型规则</h3>
        <div className="kv-list">
          {route.rules?.map((rule, index) => (
            <div className="kv-row" key={index}>
              <span className="mono">
                {rule.matches?.length
                  ? rule.matches
                      .map((m) =>
                        m.headers?.length ? m.headers.map((h) => h.value).join(' & ') : '所有模型',
                      )
                      .join(' / ')
                  : '所有模型'}
              </span>
              <strong>
                {rule.backendRefs?.map((ref, refIndex) => {
                  const multi = (rule.backendRefs?.length ?? 0) > 1;
                  const percent = multi
                    ? tierWeightPercent(rule.backendRefs ?? [], refIndex)
                    : undefined;
                  return (
                    <div key={`${ref.name}-${ref.modelNameOverride ?? ''}-${refIndex}`}>
                      {multi && (
                        <span className="badge">
                          {formatPriorityLabel(ref.priority ?? 0)}
                          {percent !== undefined ? ` · ${percent}%` : ''}
                        </span>
                      )}{' '}
                      <ResourceName namespace={namespace} kind="ai-backends" name={ref.name} />
                      {ref.modelNameOverride && (
                        <span className="mono muted"> → {ref.modelNameOverride}</span>
                      )}
                    </div>
                  );
                })}
              </strong>
            </div>
          ))}
        </div>
      </section>
      <RateLimitDetailSection rateLimit={route.rateLimit} />
    </>
  );
}

export function HTTPRouteDrawerBody({ namespace, route }: { namespace: string; route: HTTPRoute }) {
  return (
    <>
      <ParentRefsList namespace={namespace} parents={route.parentRefs} />
      <section className="drawer-section">
        <h3>转发规则</h3>
        <div className="kv-list">
          {route.rules?.map((rule, index) => (
            <div className="kv-row" key={index}>
              <span className="mono">
                {rule.matches?.length
                  ? rule.matches
                      .map(
                        (m) =>
                          `${m.path?.type === 'PATH_MATCH_TYPE_EXACT' ? '精确' : '前缀'} ${m.path?.value || '/'}`,
                      )
                      .join(' / ')
                  : '前缀 /'}
              </span>
              <strong>
                {rule.backendRefs?.map((ref) => (
                  <div key={ref.name}>
                    <ResourceName namespace={namespace} kind="backends" name={ref.name} />
                  </div>
                ))}
              </strong>
            </div>
          ))}
        </div>
      </section>
      <RateLimitDetailSection title="请求限流" rateLimit={route.rateLimit} />
    </>
  );
}

export function MCPRouteDrawerBody({ namespace, route }: { namespace: string; route: MCPRoute }) {
  return (
    <>
      <ParentRefsList namespace={namespace} parents={route.parentRefs} />
      <section className="drawer-section">
        <h3>MCP 转发</h3>
        <div className="kv-list">
          <div className="kv-row">
            <span>入口路径</span>
            <strong className="mono">{route.path ?? '/mcp'}</strong>
          </div>
        </div>
        <ul className="mcp-backend-refs mcp-backend-details">
          {route.backendRefs?.map((ref) => (
            <li className="mcp-backend-ref kv-list" key={ref.name}>
              <div className="kv-row">
                <span>MCP 服务</span>
                <strong>
                  <ResourceName namespace={namespace} kind="mcp-backends" name={ref.name} />
                </strong>
              </div>
              <div className="kv-row">
                <span>工具前缀</span>
                <strong>{ref.toolPrefix ? <code>{ref.toolPrefix}</code> : '待配置'}</strong>
              </div>
              <div className="kv-row">
                <span>暴露工具</span>
                <strong>
                  {ref.toolPrefix ? (
                    <code>
                      {ref.tools?.length
                        ? ref.tools
                            .map((tool) => exposedMCPToolName(ref.toolPrefix, tool))
                            .join('、')
                        : exposedMCPToolName(ref.toolPrefix, '<工具名>')}
                    </code>
                  ) : (
                    '待配置'
                  )}
                </strong>
              </div>
            </li>
          ))}
        </ul>
      </section>
      <RateLimitDetailSection title="请求限流" rateLimit={route.rateLimit} />
    </>
  );
}
