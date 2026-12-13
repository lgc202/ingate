import { useQuery } from '@tanstack/react-query';
import { RefreshCw } from 'lucide-react';
import { errorMessage } from '../../api/client';
import { aiBackendModelsQuery, mcpBackendToolsQuery } from '../../api/resourceQueries';
import { formatUpstreamAuthHeader, type AIBackend, type MCPBackend } from '../../domain/resources';
import { credentialSummaryState } from '../../domain/security';
import { formatBaseURL } from '../../domain/url';

export function AIBackendDrawerBody({
  model,
  onViewRoutes,
}: {
  model: AIBackend;
  onViewRoutes: (name: string) => void;
}) {
  const {
    data: discovered,
    error,
    isFetching: discovering,
    refetch,
  } = useQuery({
    ...aiBackendModelsQuery(model.namespace, model.name, model.version),
    enabled: false,
  });
  const discoverError = error ? errorMessage(error) : '';

  return (
    <>
      <section className="drawer-section">
        <div className="drawer-section-head">
          <h3>模型接入配置</h3>
          <button type="button" className="text-button" onClick={() => onViewRoutes(model.name)}>
            查看关联路由 →
          </button>
        </div>
        <div className="kv-list">
          <div className="kv-row">
            <span>接口协议</span>
            <strong>
              {!model.schema?.name || model.schema.name === 'OpenAI'
                ? 'OpenAI 兼容'
                : model.schema.name}
            </strong>
          </div>
          <UpstreamConnectionDetails service={model} path={model.schema?.prefix || '/v1'} />
          <UpstreamCredentialDetails service={model} />
        </div>
      </section>
      <section className="drawer-section">
        <div className="drawer-section-head">
          <h3>可用模型</h3>
          <button
            type="button"
            className="button small"
            disabled={discovering}
            onClick={() => void refetch()}
          >
            <RefreshCw className={discovering ? 'spinning' : ''} />
            {discovering ? '获取中…' : discovered ? '刷新列表' : '获取模型列表'}
          </button>
        </div>
        {discoverError ? (
          <div className="notice error" role="alert">
            {discoverError}
          </div>
        ) : discovered ? (
          discovered.length > 0 ? (
            <div className="curl-model-chips">
              {discovered.map((item) => (
                <span
                  key={item.id}
                  className="ns-chip"
                  title={item.ownedBy ? `owned_by: ${item.ownedBy}` : undefined}
                >
                  {item.id}
                </span>
              ))}
            </div>
          ) : (
            <p className="muted">此服务暂无可用模型。</p>
          )
        ) : (
          <p className="muted">可从服务读取当前支持的模型。</p>
        )}
      </section>
    </>
  );
}

export function MCPBackendDrawerBody({
  mcp,
  onViewRoutes,
}: {
  mcp: MCPBackend;
  onViewRoutes: (name: string) => void;
}) {
  const path = mcp.path || '/mcp';
  const {
    data: tools,
    error,
    isFetching: discovering,
    refetch,
  } = useQuery({
    ...mcpBackendToolsQuery(mcp.namespace, mcp.name, mcp.version),
    enabled: false,
  });
  const discoverError = error ? errorMessage(error) : '';

  return (
    <>
      <section className="drawer-section">
        <div className="drawer-section-head">
          <h3>MCP 接入配置</h3>
          <button type="button" className="text-button" onClick={() => onViewRoutes(mcp.name)}>
            查看关联路由 →
          </button>
        </div>
        <div className="kv-list">
          <UpstreamConnectionDetails service={mcp} path={path} />
          <div className="kv-row">
            <span>上游 MCP 路径</span>
            <strong className="mono">{path}</strong>
          </div>
          <UpstreamCredentialDetails service={mcp} />
        </div>
      </section>
      <section className="drawer-section">
        <div className="drawer-section-head">
          <h3>可用工具</h3>
          <button
            type="button"
            className="button small"
            disabled={discovering}
            onClick={() => void refetch()}
          >
            <RefreshCw className={discovering ? 'spinning' : ''} />
            {discovering ? '获取中…' : tools ? '刷新列表' : '获取工具列表'}
          </button>
        </div>
        {discoverError ? (
          <div className="notice error" role="alert">
            {discoverError}
          </div>
        ) : (
          tools &&
          (tools.length > 0 ? (
            <div className="curl-model-chips">
              {tools.map((tool) => (
                <span className="ns-chip" key={tool}>
                  {tool}
                </span>
              ))}
            </div>
          ) : (
            <p className="muted">此服务暂无可用工具。</p>
          ))
        )}
      </section>
    </>
  );
}

function UpstreamConnectionDetails({
  service,
  path,
}: {
  service: AIBackend | MCPBackend;
  path: string;
}) {
  const { backend, backendRef } = service;
  const endpoints = backend?.endpoints ?? [];
  return (
    <>
      <div className="kv-row">
        <span>服务地址</span>
        <strong className="mono">
          {formatBaseURL(backend, path) || backendRef?.name || '未配置'}
        </strong>
      </div>
      {backend && (
        <div className="kv-row">
          <span>TLS / SNI</span>
          <strong className="mono">
            {backend.tls
              ? ['HTTPS · 系统 CA', backend.tls.sni].filter(Boolean).join(' · ')
              : 'HTTP'}
          </strong>
        </div>
      )}
      {endpoints.length > 0 && (
        <div className="kv-row">
          <span>服务节点</span>
          <strong className="mono">
            {endpoints.map((ep) => `${ep.address}:${ep.port} (权重 ${ep.weight})`).join('、')}
          </strong>
        </div>
      )}
    </>
  );
}

function UpstreamCredentialDetails({ service }: { service: AIBackend | MCPBackend }) {
  const { credentialSummary, securityPolicy } = service;
  const name = credentialSummary?.credentialName || securityPolicy?.apiKey.secretRef.name;
  const state = credentialSummaryState(credentialSummary?.status);
  const header = formatUpstreamAuthHeader(securityPolicy);

  return (
    <>
      <div className="kv-row">
        <span>服务凭据</span>
        <strong>
          {name ? (
            <span className="inline-status">
              <span title={name}>{credentialSummary?.credentialDisplayName || name}</span>
              <span className={'badge ' + state.tone}>{state.label}</span>
            </span>
          ) : (
            <span className="muted">未配置</span>
          )}
        </strong>
      </div>
      {header && (
        <div className="kv-row">
          <span>凭据注入方式</span>
          <strong className="mono">{header}</strong>
        </div>
      )}
    </>
  );
}
