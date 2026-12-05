import { ResourceName } from '../components/ResourceName';
import {
  timestamp,
  title,
  type AnyResource,
  type Kind,
  type Gateway,
  type Backend,
  type AIBackend,
  type HTTPRoute,
  type ModelRoute,
  type MCPRoute,
} from '../domain/resources';

export function ResourceCells({
  kind,
  resource,
  onDetail,
  disabled = false,
}: {
  kind: Kind;
  resource: AnyResource;
  onDetail: () => void;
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
              {listener.name} · HTTP :{listener.port}
            </div>
          ))}
        </td>
        <td className="mono muted">
          {gateway.listeners?.map((listener) => (
            <div key={listener.name}>{listener.hostname || '全部主机名'}</div>
          ))}
        </td>
        {created}
      </>
    );
  }

  if (kind === 'backends') {
    const backend = resource as Backend;
    return (
      <>
        {name}
        <td className="mono">
          {backend.endpoints?.map((endpoint) => (
            <div key={endpoint.address + ':' + endpoint.port}>
              {endpoint.address}:{endpoint.port}
              {backend.endpoints && backend.endpoints.length > 1 ? ` (w=${endpoint.weight})` : ''}
            </div>
          ))}
        </td>
        <td>{backend.tls ? 'HTTPS · 系统 CA' : 'HTTP'}</td>
        {created}
      </>
    );
  }

  if (kind === 'ai-backends') {
    const backend = resource as AIBackend;
    return (
      <>
        {name}
        <td>
          <ResourceName
            namespace={resource.namespace}
            kind="backends"
            name={backend.backendRef?.name ?? ''}
            link
          />
        </td>
        <td className="mono">
          {backend.schema?.name || 'OpenAI'} · {backend.schema?.prefix || '/v1'}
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
          <ResourceName namespace={resource.namespace} kind="gateways" name={parent.name} link />
          {parent.sectionName ? (
            <span className="muted"> · {parent.sectionName}</span>
          ) : (
            <span className="muted"> · 全部入口</span>
          )}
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
                  link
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
            </div>
          ))}
        </td>
        <td>
          {model.rules?.map((rule, index) => (
            <div key={index}>
              {rule.backendRefs?.map((ref) => (
                <div key={ref.name}>
                  <ResourceName
                    namespace={resource.namespace}
                    kind="ai-backends"
                    name={ref.name}
                    link
                  />
                  {ref.modelNameOverride && (
                    <span className="cell-sub mono">→ {ref.modelNameOverride}</span>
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

  const mcp = resource as MCPRoute;
  return (
    <>
      {name}
      {parents}
      <td className="mono">{mcp.path ?? '/mcp'}</td>
      <td>
        {mcp.backendRefs?.map((ref) => (
          <div key={ref.name}>
            <ResourceName namespace={resource.namespace} kind="backends" name={ref.name} link />
            <span className="muted mono"> · {ref.path ?? '/mcp'}</span>
          </div>
        ))}
      </td>
      {created}
    </>
  );
}
