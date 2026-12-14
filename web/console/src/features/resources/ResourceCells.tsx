import { formatPriorityLabel, tierWeightPercent } from '../../domain/modelRows';
import { listenerProtocol } from '../../domain/resources';
import { ResourceName } from '../../components/ResourceName';
import {
  isMCPRouteAuthRequired,
  isModelRouteAuthRequired,
  isUpstreamServiceKind,
  timestamp,
  title,
  type AnyResource,
  type Kind,
  type Gateway,
  type Backend,
  type AIBackend,
  type HTTPRoute,
  type ModelRoute,
  type MCPBackend,
  type MCPRoute,
} from '../../domain/resources';
import { credentialSummaryState } from '../../domain/security';
import { formatBaseURL } from '../../domain/url';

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
  const created = <td className="timestamp">{timestamp(resource.createTime)}</td>;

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
        <td>{backend.tls ? 'HTTPS · 系统 CA' : 'HTTP'}</td>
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
        ? (service as AIBackend).schema?.prefix || '/v1'
        : (service as MCPBackend).path || '/mcp';
    const url = formatBaseURL(service.backend, path);
    const extra = (service.backend?.endpoints?.length ?? 0) - 1;
    const summary = service.credentialSummary;
    const credentialName = summary?.credentialName || service.securityPolicy?.apiKey.secretRef.name;
    const state = credentialSummaryState(summary?.status);

    return (
      <>
        {name}
        <td>
          {url ? (
            <span className="mono">
              {url}
              {extra > 0 && <span className="muted"> (+{extra} 节点)</span>}
            </span>
          ) : service.backendRef?.name ? (
            <span className="mono muted">{service.backendRef.name}</span>
          ) : (
            <span className="muted">未配置</span>
          )}
        </td>
        <td>
          {credentialName ? (
            <div className="cell-auth">
              <span>{summary?.credentialDisplayName || credentialName}</span>
              <span className={'status-dot ' + state.tone}>{state.shortLabel}</span>
            </div>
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
      {route.parentRefs?.map((parent) => (
        <div key={parent.name + ':' + (parent.sectionName ?? '')}>
          <ResourceName namespace={resource.namespace} kind="gateways" name={parent.name} />
          {parent.sectionName && <span className="muted"> · {parent.sectionName}</span>}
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
                        `${match.path?.type === 'PATH_MATCH_TYPE_EXACT' ? '精确' : '前缀'} ${match.path?.value || '/'}`,
                    )
                    .join(' / ')
                : '前缀 /'}
            </div>
          ))}
        </td>
        <td>
          {http.rules?.map((rule, index) => (
            <div key={index}>
              {rule.backendRefs?.map((ref) => (
                <ResourceName
                  key={ref.name}
                  namespace={resource.namespace}
                  kind="backends"
                  name={ref.name}
                />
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
              {rule.matches?.length
                ? rule.matches
                    .map((match) =>
                      match.headers?.length
                        ? match.headers.map((header) => header.value).join(' & ')
                        : '所有模型',
                    )
                    .join(' / ')
                : '所有模型'}
              {rule.backendRefs?.some((ref) => ref.modelNameOverride) && (
                <span className="muted">
                  {' → '}
                  {rule.backendRefs
                    .map((ref) => ref.modelNameOverride)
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
              {rule.backendRefs?.map((ref, refIndex) => {
                const multi = (rule.backendRefs?.length ?? 0) > 1;
                const percent = multi
                  ? tierWeightPercent(rule.backendRefs ?? [], refIndex)
                  : undefined;
                return (
                  <div key={`${ref.name}-${ref.modelNameOverride ?? ''}-${refIndex}`}>
                    {multi && (
                      <span className="muted">
                        [{formatPriorityLabel(ref.priority ?? 0)}
                        {percent !== undefined ? ` ${percent}%` : ''}]{' '}
                      </span>
                    )}
                    <ResourceName
                      namespace={resource.namespace}
                      kind="ai-backends"
                      name={ref.name}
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
        {mcp.backendRefs?.map((ref) => (
          <div className="mcp-backend-cell" key={ref.name}>
            <ResourceName namespace={resource.namespace} kind="mcp-backends" name={ref.name} />
            <code className="muted">{ref.toolPrefix ? `${ref.toolPrefix}__` : '待配置'}</code>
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
