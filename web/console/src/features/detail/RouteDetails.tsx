import { formatCount } from '../../domain/numbers';
import { exposedMCPToolName } from '../../domain/mcpRoute';
import { formatPriorityLabel, tierWeightPercent } from '../../domain/modelRows';
import { ResourceName } from '../../components/ResourceName';
import {
  describeRateLimitRule,
  rateLimitFailureModes,
  type GatewayRef,
  type HTTPRoute,
  type MCPRoute,
  type ModelRoute,
  type RateLimitConfig,
} from '../../domain/resources';

function GatewayRefsList({
  namespace,
  gatewayRefs,
}: {
  namespace: string;
  gatewayRefs?: GatewayRef[];
}) {
  return (
    <section className="drawer-section">
      <h3>入口网关</h3>
      <div className="kv-list">
        {gatewayRefs?.map((ref) => (
          <div className="kv-row" key={ref.gateway + ':' + (ref.listener ?? '')}>
            <span>
              <ResourceName namespace={namespace} kind="gateways" name={ref.gateway} />
            </span>
            <strong className="mono">{ref.listener || '全部合格入口'}</strong>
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
            <strong>{rateLimitFailureModes[rateLimit.failureMode ?? 'fail_open']}</strong>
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
      <GatewayRefsList namespace={namespace} gatewayRefs={route.gatewayRefs} />
      <section className="drawer-section">
        <h3>模型规则</h3>
        <div className="kv-list">
          {route.rules?.map((rule, index) => (
            <div className="kv-row" key={index}>
              <span className="mono">
                {rule.models?.length
                  ? rule.models.map((m) => (m === '*' ? '所有模型' : m)).join(' / ')
                  : '所有模型'}
              </span>
              <strong>
                {rule.targets?.map((target, refIndex) => {
                  const multi = (rule.targets?.length ?? 0) > 1;
                  const percent = multi
                    ? tierWeightPercent(rule.targets ?? [], refIndex)
                    : undefined;
                  return (
                    <div key={`${target.backend}-${target.modelOverride ?? ''}-${refIndex}`}>
                      {multi && (
                        <span className="badge">
                          {formatPriorityLabel(target.priority ?? 0)}
                          {percent !== undefined ? ` · ${percent}%` : ''}
                        </span>
                      )}{' '}
                      <ResourceName
                        namespace={namespace}
                        kind="ai-backends"
                        name={target.backend}
                      />
                      {target.modelOverride && (
                        <span className="mono muted"> → {target.modelOverride}</span>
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
      <GatewayRefsList namespace={namespace} gatewayRefs={route.gatewayRefs} />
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
                          `${m.path?.type === 'exact' ? '精确' : '前缀'} ${m.path?.value || '/'}`,
                      )
                      .join(' / ')
                  : '前缀 /'}
              </span>
              <strong>
                {rule.targets?.map((target, tIdx) => (
                  <div key={`${target.backend}-${tIdx}`}>
                    <ResourceName namespace={namespace} kind="backends" name={target.backend} />
                    {(rule.targets?.length ?? 0) > 1 && (
                      <span className="muted"> (权重 {target.weight ?? 1})</span>
                    )}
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
      <GatewayRefsList namespace={namespace} gatewayRefs={route.gatewayRefs} />
      <section className="drawer-section">
        <h3>MCP 转发</h3>
        <div className="kv-list">
          <div className="kv-row">
            <span>入口路径</span>
            <strong className="mono">{route.path ?? '/mcp'}</strong>
          </div>
        </div>
        <ul className="mcp-backend-refs mcp-backend-details">
          {route.targets?.map((target) => (
            <li className="mcp-backend-ref kv-list" key={target.backend + ':' + target.toolPrefix}>
              <div className="kv-row">
                <span>MCP 服务</span>
                <strong>
                  <ResourceName namespace={namespace} kind="mcp-backends" name={target.backend} />
                </strong>
              </div>
              <div className="kv-row">
                <span>工具前缀</span>
                <strong>{target.toolPrefix ? <code>{target.toolPrefix}</code> : '待配置'}</strong>
              </div>
              <div className="kv-row">
                <span>暴露工具</span>
                <strong>
                  {target.toolPrefix ? (
                    <code>
                      {target.tools?.length
                        ? target.tools
                            .map((tool) => exposedMCPToolName(target.toolPrefix, tool))
                            .join('、')
                        : exposedMCPToolName(target.toolPrefix, '<工具名>')}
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
