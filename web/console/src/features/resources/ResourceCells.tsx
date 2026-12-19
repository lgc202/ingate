import { formatPriorityLabel, tierWeightPercent } from '../../domain/modelRows';
import {
  isMCPRouteAuthRequired,
  isModelRouteAuthRequired,
  isUpstreamServiceKind,
  listenerProtocol,
  timestamp,
  title,
  type AIBackend,
  type AnyResource,
  type Backend,
  type Gateway,
  type HTTPRoute,
  type Kind,
  type MCPBackend,
  type MCPRoute,
  type ModelRoute,
} from '../../domain/resources';
import { ResourceName } from '../../components/ResourceName';
import { describeUpstreamTLS, formatBaseURL } from '../../domain/url';

export function ResourceCells({
  kind,
  resource,
  onDetail,
  onViewGatewayRoutes,
  onViewServiceRoutes,
  disabled = false,
}: {
  kind: Kind;
  resource: AnyResource;
  onDetail: () => void;
  onViewGatewayRoutes?: (gateway: Gateway) => void;
  onViewServiceRoutes: (name: string) => void;
  disabled?: boolean;
}) {
  const name = (
    <td>
      <button type="button" className="name-button" disabled={disabled} onClick={onDetail}>
        <span>{title(resource)}</span>
      </button>
    </td>
  );
  const created = <td className="timestamp">{timestamp(resource.createdAt)}</td>;

  if (kind === 'gateways') {
    const gateway = resource as Gateway;
    return (
      <>
        {name}
        <td className="mono">
          {gateway.listeners?.map((listener) => (
            <div key={listener.name}>
              {listenerProtocol(listener)} :{listener.port}
              {gateway.listeners && gateway.listeners.length > 1 ? ` · ${listener.name}` : ''}
            </div>
          ))}
        </td>
        <td className="mono muted">
          {gateway.listeners?.map((listener) => (
            <div key={listener.name}>{listener.hostname || '全部域名'}</div>
          ))}
        </td>
        <td>
          {onViewGatewayRoutes ? (
            <button
              type="button"
              className="text-button"
              disabled={disabled}
              onClick={() => onViewGatewayRoutes(gateway)}
            >
              查看路由
            </button>
          ) : (
            '—'
          )}
        </td>
        {created}
      </>
    );
  }

  if (kind === 'backends') {
    const backend = resource as Backend;
    const url = formatBaseURL(backend);
    const extra = (backend.endpoints?.length ?? 0) - 1;
    return (
      <>
        {name}
        <td className="mono">
          {url || '—'}
          {extra > 0 && <span className="muted"> (+{extra} 节点)</span>}
        </td>
        <td>{describeUpstreamTLS(backend.tls)}</td>
        <td>
          <button
            type="button"
            className="text-button"
            disabled={disabled}
            onClick={() => onViewServiceRoutes(backend.name)}
          >
            API 路由
          </button>
        </td>
        {created}
      </>
    );
  }

  if (isUpstreamServiceKind(kind)) {
    const service = resource as AIBackend | MCPBackend;
    const path =
      kind === 'ai-backends'
        ? (service as AIBackend).basePath || '/v1'
        : (service as MCPBackend).path || '/mcp';
    const url = formatBaseURL(service, path);
    const extra = (service.endpoints?.length ?? 0) - 1;
    const credentialName = service.auth?.credential;

    return (
      <>
        {name}
        <td>
          {url ? (
            <span className="mono">
              {url}
              {extra > 0 && <span className="muted"> (+{extra} 节点)</span>}
            </span>
          ) : (
            <span className="muted">未配置</span>
          )}
        </td>
        <td>
          {credentialName ? (
            <span className="mono">{credentialName}</span>
          ) : (
            <span className="status-dot muted">未配置</span>
          )}
        </td>
        <td>
          <button
            type="button"
            className="text-button"
            disabled={disabled}
            onClick={() => onViewServiceRoutes(service.name)}
          >
            查看路由
          </button>
        </td>
        {created}
      </>
    );
  }

  const route = resource as HTTPRoute | ModelRoute | MCPRoute;
  const parents = (
    <td>
      {route.gatewayRefs?.map((ref) => (
        <div key={ref.gateway + ':' + (ref.listener ?? '')}>
          <ResourceName namespace={resource.namespace} kind="gateways" name={ref.gateway} />
          {ref.listener && <span className="muted"> · {ref.listener}</span>}
        </div>
      ))}
    </td>
  );

  if (kind === 'http-routes') {
    const http = resource as HTTPRoute;
    return (
      <>
        {name}
        {parents}
        <td>
          {http.rules?.map((rule, index) => (
            <div className="mono" key={index}>
              {rule.matches?.length
                ? rule.matches
                    .map(
                      (match) =>
                        `${match.path?.type === 'exact' ? '精确' : '前缀'} ${match.path?.value || '/'}`,
                    )
                    .join(' / ')
                : '前缀 /'}
            </div>
          ))}
        </td>
        <td>
          {http.rules?.map((rule, index) => (
            <div key={index}>
              {rule.targets?.map((target, tIdx) => (
                <div key={`${target.backend}-${tIdx}`}>
                  <ResourceName
                    namespace={resource.namespace}
                    kind="backends"
                    name={target.backend}
                  />
                  {(rule.targets?.length ?? 0) > 1 && (
                    <span className="muted"> (权重 {target.weight ?? 1})</span>
                  )}
                </div>
              ))}
            </div>
          ))}
        </td>
        {created}
      </>
    );
  }

  if (kind === 'model-routes') {
    const model = resource as ModelRoute;
    return (
      <>
        {name}
        {parents}
        <td>
          {model.rules?.map((rule, index) => (
            <div className="mono" key={index}>
              {rule.models?.length
                ? rule.models.map((m) => (m === '*' ? '所有模型' : m)).join(' / ')
                : '所有模型'}
              {rule.targets?.some((t) => t.modelOverride) && (
                <span className="muted">
                  {' → '}
                  {rule.targets
                    .map((t) => t.modelOverride)
                    .filter(Boolean)
                    .join(', ')}
                </span>
              )}
            </div>
          ))}
        </td>
        <td>
          {model.rules?.map((rule, index) => (
            <div key={index}>
              {rule.targets?.map((target, refIndex) => {
                const multi = (rule.targets?.length ?? 0) > 1;
                const percent = multi ? tierWeightPercent(rule.targets ?? [], refIndex) : undefined;
                return (
                  <div key={`${target.backend}-${target.modelOverride ?? ''}-${refIndex}`}>
                    {multi && (
                      <span className="muted">
                        [{formatPriorityLabel(target.priority ?? 0)}
                        {percent !== undefined ? ` ${percent}%` : ''}]{' '}
                      </span>
                    )}
                    <ResourceName
                      namespace={resource.namespace}
                      kind="ai-backends"
                      name={target.backend}
                    />
                  </div>
                );
              })}
            </div>
          ))}
        </td>
        <td>
          {isModelRouteAuthRequired(model) ? (
            <span className="badge success">需调用密钥</span>
          ) : (
            <span className="muted">公开访问</span>
          )}
        </td>
        {created}
      </>
    );
  }

  const mcp = resource as MCPRoute;
  return (
    <>
      {name}
      {parents}
      <td className="mono">{mcp.path ?? '/mcp'}</td>
      <td>
        {mcp.targets?.map((target) => (
          <div className="mcp-backend-cell" key={target.backend + ':' + target.toolPrefix}>
            <ResourceName
              namespace={resource.namespace}
              kind="mcp-backends"
              name={target.backend}
            />
            <code className="muted">{target.toolPrefix ? `${target.toolPrefix}__` : '待配置'}</code>
          </div>
        ))}
      </td>
      <td>
        {isMCPRouteAuthRequired(mcp) ? (
          <span className="badge success">需调用密钥</span>
        ) : (
          <span className="muted">公开访问</span>
        )}
      </td>
      {created}
    </>
  );
}
