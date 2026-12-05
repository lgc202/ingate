import { useEffect, useState } from 'react';
import { getResource } from '../api/resources';
import { CredentialName } from '../components/CredentialPicker';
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
import { policyState, type BackendSecurityPolicy } from '../domain/security';
import { formatBaseURL } from '../domain/url';

function ModelServiceURLCell({
  namespace,
  backendName,
  prefix,
}: {
  namespace: string;
  backendName: string;
  prefix: string;
}) {
  const [backend, setBackend] = useState<Backend>();
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    if (!backendName) return;
    const controller = new AbortController();
    setFailed(false);
    getResource(namespace, 'backends', backendName, controller.signal).then(
      (found) => {
        if (!controller.signal.aborted) setBackend(found);
      },
      () => {
        if (!controller.signal.aborted) setFailed(true);
      },
    );
    return () => controller.abort();
  }, [namespace, backendName]);

  if (!backendName) return <span className="muted">未配置</span>;
  if (backend) {
    const url = formatBaseURL(backend, prefix);
    const extra = (backend.endpoints?.length ?? 0) - 1;
    return (
      <span className="mono">
        {url || backendName}
        {extra > 0 && <span className="muted"> (+{extra} 节点)</span>}
      </span>
    );
  }
  if (failed) return <span className="mono muted">{backendName}</span>;
  return <span className="muted">读取中…</span>;
}

export function ResourceCells({
  kind,
  resource,
  onDetail,
  onViewGatewayRoutes,
  onViewAIBackendRoutes,
  onViewBackendRoutes,
  policies = [],
  disabled = false,
}: {
  kind: Kind;
  resource: AnyResource;
  onDetail: () => void;
  onViewGatewayRoutes?: (gateway: Gateway) => void;
  onViewAIBackendRoutes?: (model: AIBackend) => void;
  onViewBackendRoutes?: (backend: Backend, targetKind: 'http-routes' | 'mcp-routes') => void;
  policies?: BackendSecurityPolicy[];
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
              HTTP :{listener.port}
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
          {onViewBackendRoutes ? (
            <div className="cell-links">
              <button
                type="button"
                className="text-button"
                disabled={disabled}
                onClick={() => onViewBackendRoutes(backend, 'http-routes')}
              >
                API 路由
              </button>
              <button
                type="button"
                className="text-button"
                disabled={disabled}
                onClick={() => onViewBackendRoutes(backend, 'mcp-routes')}
              >
                MCP 路由
              </button>
            </div>
          ) : (
            '—'
          )}
        </td>
        {created}
      </>
    );
  }

  if (kind === 'ai-backends') {
    const ai = resource as AIBackend;
    const matched = policies.filter((policy) =>
      policy.spec.targetRefs.some((target) => target.name === ai.name),
    );
    const primary = matched[0];
    const state = primary ? policyState(primary) : undefined;
    const statusText =
      state?.tone === 'success' ? '正常' : state?.tone === 'error' ? '异常' : state?.label;

    return (
      <>
        {name}
        <td>
          <ModelServiceURLCell
            namespace={resource.namespace}
            backendName={ai.backendRef?.name ?? ''}
            prefix={ai.schema?.prefix || '/v1'}
          />
        </td>
        <td>
          {primary ? (
            <div className="cell-auth">
              <CredentialName
                namespace={resource.namespace}
                name={primary.spec.apiKey.secretRef.name}
              />
              {statusText && (
                <span className={'status-dot ' + (state?.tone ?? 'neutral')}>{statusText}</span>
              )}
            </div>
          ) : (
            <span className="status-dot muted">未配置</span>
          )}
        </td>
        <td>
          {onViewAIBackendRoutes ? (
            <button
              type="button"
              className="text-button"
              disabled={disabled}
              onClick={() => onViewAIBackendRoutes(ai)}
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
              {rule.backendRefs?.map((ref) => (
                <ResourceName
                  key={ref.name}
                  namespace={resource.namespace}
                  kind="ai-backends"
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

  const mcp = resource as MCPRoute;
  return (
    <>
      {name}
      {parents}
      <td className="mono">{mcp.path ?? '/mcp'}</td>
      <td>
        {mcp.backendRefs?.map((ref) => (
          <div key={ref.name}>
            <ResourceName namespace={resource.namespace} kind="backends" name={ref.name} />
            <span className="mono muted"> · {ref.path ?? '/mcp'}</span>
          </div>
        ))}
      </td>
      {created}
    </>
  );
}
