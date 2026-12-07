import { listenerProtocol } from '../domain/resources';
import { useEffect, useState } from 'react';
import { RefreshCw } from 'lucide-react';
import { discoverAIBackendModels, type DiscoveredModel } from '../api/resources';
import { errorMessage } from '../api/client';
import { ResourceName } from '../components/ResourceName';
import { Drawer } from '../components/ui';
import {
  isMCPRouteAuthRequired,
  isModelRouteAuthRequired,
  labels,
  timestamp,
  title,
  type AIBackend,
  type AnyResource,
  type Backend,
  type Gateway,
  type HTTPRoute,
  type Kind,
  type MCPRoute,
  type ModelRoute,
} from '../domain/resources';
import { credentialSummaryState } from '../domain/security';
import { formatBaseURL } from '../domain/url';
import { MCPRouteAccess } from './MCPRouteAccess';
import { MCPRouteTest } from './MCPRouteTest';
import { ModelRouteAccess } from './ModelRouteAccess';
import { ModelRouteTest } from './ModelRouteTest';

export function ResourceDetailDrawer({
  namespace,
  kind,
  resource,
  onClose,
  onEdit,
  onViewGatewayRoutes,
  onViewAIBackendRoutes,
  onViewBackendRoutes,
}: {
  namespace: string;
  kind: Kind;
  resource: AnyResource;
  onClose: () => void;
  onEdit: () => void;
  onViewGatewayRoutes?: (gateway: Gateway) => void;
  onViewAIBackendRoutes?: (model: AIBackend) => void;
  onViewBackendRoutes?: (backend: Backend, targetKind: 'http-routes' | 'mcp-routes') => void;
}) {
  const modelRoute = kind === 'model-routes' ? (resource as ModelRoute) : undefined;
  const mcpRoute = kind === 'mcp-routes' ? (resource as MCPRoute) : undefined;
  const [testingRoute, setTestingRoute] = useState('');
  const testing = !!modelRoute && testingRoute === modelRoute.name;

  return (
    <Drawer
      namespace={namespace}
      title={testing ? `${title(resource)} · 测试调用` : title(resource)}
      onClose={onClose}
      footer={
        testing ? (
          <button type="button" className="button" onClick={() => setTestingRoute('')}>
            返回详情
          </button>
        ) : (
          <>
            <button type="button" className="button" onClick={onClose}>
              关闭
            </button>
            <button type="button" className="button primary" onClick={onEdit}>
              编辑{labels[kind]}
            </button>
          </>
        )
      }
    >
      <div className="drawer-detail">
        {!testing && (
          <>
            {!mcpRoute && (
              <div className="kv-list">
                <div className="kv-row">
                  <span>类型</span>
                  <strong>{labels[kind]}</strong>
                </div>
                <div className="kv-row">
                  <span>创建时间</span>
                  <strong className="mono">{timestamp(resource.createTime)}</strong>
                </div>
              </div>
            )}

            {kind === 'gateways' && (
              <GatewayDrawerBody gateway={resource as Gateway} onViewRoutes={onViewGatewayRoutes} />
            )}
            {kind === 'backends' && (
              <BackendDrawerBody backend={resource as Backend} onViewRoutes={onViewBackendRoutes} />
            )}
            {kind === 'ai-backends' && (
              <AIBackendDrawerBody
                model={resource as AIBackend}
                onViewRoutes={onViewAIBackendRoutes}
              />
            )}
            {modelRoute && (
              <>
                {isModelRouteAuthRequired(modelRoute) ? (
                  <ModelRouteAccess route={modelRoute} />
                ) : (
                  <p className="muted">公开访问</p>
                )}
                <ModelRouteDrawerBody namespace={namespace} route={modelRoute} />
              </>
            )}
            {kind === 'http-routes' && (
              <HTTPRouteDrawerBody namespace={namespace} route={resource as HTTPRoute} />
            )}
            {mcpRoute && <MCPRouteDrawerBody namespace={namespace} route={mcpRoute} />}
          </>
        )}
        {modelRoute && (
          <ModelRouteTest
            key={`${namespace}/${modelRoute.name}/${modelRoute.version}`}
            namespace={namespace}
            route={modelRoute}
            testing={testing}
            onTest={() => setTestingRoute(modelRoute.name)}
          />
        )}

        {!testing && (
          <details className="technical">
            <summary>技术标识</summary>
            <dl>
              <dt>命名空间</dt>
              <dd>{resource.namespace}</dd>
              <dt>稳定标识</dt>
              <dd>{resource.name}</dd>
              <dt>版本</dt>
              <dd>{resource.version}</dd>
              {mcpRoute && (
                <>
                  <dt>创建时间</dt>
                  <dd>{timestamp(resource.createTime)}</dd>
                </>
              )}
            </dl>
          </details>
        )}
      </div>
    </Drawer>
  );
}

function GatewayDrawerBody({
  gateway,
  onViewRoutes,
}: {
  gateway: Gateway;
  onViewRoutes?: (gateway: Gateway) => void;
}) {
  return (
    <>
      <section className="drawer-section">
        <div className="drawer-section-head">
          <h3>监听入口</h3>
          {onViewRoutes && (
            <button type="button" className="text-button" onClick={() => onViewRoutes(gateway)}>
              查看挂载路由 →
            </button>
          )}
        </div>
        <div className="kv-list">
          {gateway.listeners?.map((listener) => (
            <div className="kv-row" key={listener.name}>
              <span>{listener.name}</span>
              <strong className="mono">
                {listenerProtocol(listener)} :{listener.port} · {listener.hostname || '全部域名'}
              </strong>
            </div>
          ))}
        </div>
      </section>
    </>
  );
}

function BackendDrawerBody({
  backend,
  onViewRoutes,
}: {
  backend: Backend;
  onViewRoutes?: (backend: Backend, targetKind: 'http-routes' | 'mcp-routes') => void;
}) {
  return (
    <section className="drawer-section">
      <div className="drawer-section-head">
        <h3>服务连接</h3>
        {onViewRoutes && (
          <div className="cell-links">
            <button
              type="button"
              className="text-button"
              onClick={() => onViewRoutes(backend, 'http-routes')}
            >
              API 路由 →
            </button>
            <button
              type="button"
              className="text-button"
              onClick={() => onViewRoutes(backend, 'mcp-routes')}
            >
              MCP 路由 →
            </button>
          </div>
        )}
      </div>
      <div className="kv-list">
        <div className="kv-row">
          <span>连接方式</span>
          <strong>{backend.tls ? 'HTTPS · 系统 CA' : 'HTTP'}</strong>
        </div>
        {backend.tls?.sni && (
          <div className="kv-row">
            <span>SNI</span>
            <strong className="mono">{backend.tls.sni}</strong>
          </div>
        )}
        {backend.endpoints?.map((ep, idx) => (
          <div className="kv-row" key={ep.address + ':' + ep.port + ':' + idx}>
            <span>节点 {idx + 1}</span>
            <strong className="mono">
              {ep.address}:{ep.port}
              {(backend.endpoints?.length ?? 0) > 1 ? ` (权重 ${ep.weight})` : ''}
            </strong>
          </div>
        ))}
      </div>
    </section>
  );
}

function AIBackendDrawerBody({
  model,
  onViewRoutes,
}: {
  model: AIBackend;
  onViewRoutes?: (model: AIBackend) => void;
}) {
  const refName = model.backendRef?.name ?? '';
  const backend = model.backend;
  const prefix = model.schema?.prefix || '/v1';
  const url = formatBaseURL(backend, prefix);
  const summary = model.credentialSummary;
  const state = summary ? credentialSummaryState(summary.status) : undefined;
  const [discovering, setDiscovering] = useState(false);
  const [discovered, setDiscovered] = useState<DiscoveredModel[]>();
  const [discoverError, setDiscoverError] = useState('');

  useEffect(() => {
    setDiscovered(undefined);
    setDiscoverError('');
  }, [model.namespace, model.name, model.version]);

  const probeModels = async () => {
    if (discovering) return;
    setDiscovering(true);
    setDiscoverError('');
    try {
      const models = await discoverAIBackendModels(model.namespace, model.name);
      setDiscovered(models);
    } catch (cause) {
      setDiscoverError(errorMessage(cause));
    } finally {
      setDiscovering(false);
    }
  };

  return (
    <>
      <section className="drawer-section">
        <div className="drawer-section-head">
          <h3>模型接入配置</h3>
          {onViewRoutes && (
            <button type="button" className="text-button" onClick={() => onViewRoutes(model)}>
              查看关联路由 →
            </button>
          )}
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
          <div className="kv-row">
            <span>服务地址</span>
            <strong className="mono">{url || refName || '未配置'}</strong>
          </div>
          {backend?.tls?.sni && (
            <div className="kv-row">
              <span>TLS / SNI</span>
              <strong className="mono">系统 CA · {backend.tls.sni}</strong>
            </div>
          )}
          {(backend?.endpoints?.length ?? 0) > 1 && (
            <div className="kv-row">
              <span>服务节点</span>
              <strong className="mono">
                {backend!
                  .endpoints!.map((ep) => `${ep.address}:${ep.port} (w=${ep.weight})`)
                  .join(', ')}
              </strong>
            </div>
          )}
          <div className="kv-row">
            <span>服务凭据</span>
            <strong>
              {summary ? (
                <span className="inline-status">
                  <span>
                    {summary.credentialDisplayName || summary.credentialName || '未命名凭据'}
                  </span>
                  {state && <span className={'badge ' + state.tone}>{state.label}</span>}
                </span>
              ) : (
                <span className="muted">未配置</span>
              )}
            </strong>
          </div>
        </div>
      </section>
      <section className="drawer-section">
        <div className="drawer-section-head">
          <h3>可用模型</h3>
          <button
            type="button"
            className="button small"
            disabled={discovering}
            onClick={() => void probeModels()}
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

function ModelRouteDrawerBody({ namespace, route }: { namespace: string; route: ModelRoute }) {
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
                {rule.backendRefs?.map((ref) => (
                  <div key={ref.name}>
                    <ResourceName namespace={namespace} kind="ai-backends" name={ref.name} />
                    {ref.modelNameOverride && (
                      <span className="mono muted"> → {ref.modelNameOverride}</span>
                    )}
                  </div>
                ))}
              </strong>
            </div>
          ))}
        </div>
      </section>
    </>
  );
}

function HTTPRouteDrawerBody({ namespace, route }: { namespace: string; route: HTTPRoute }) {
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
    </>
  );
}

function MCPRouteDrawerBody({ namespace, route }: { namespace: string; route: MCPRoute }) {
  const requiresAuth = isMCPRouteAuthRequired(route);

  return (
    <>
      <section className="drawer-section">
        <h3>访问权限</h3>
        <div className="kv-row">
          <span>访问方式</span>
          <strong>{requiresAuth ? '要求调用密钥' : '公开访问'}</strong>
        </div>
        {requiresAuth && (
          <MCPRouteAccess
            key={namespace}
            namespace={namespace}
            grants={route.authentication?.grants ?? []}
          />
        )}
      </section>
      <MCPRouteTest
        key={`${namespace}/${route.name}/${route.version}`}
        namespace={namespace}
        route={route}
      />
      <ParentRefsList namespace={namespace} parents={route.parentRefs} />
      <section className="drawer-section">
        <h3>MCP 转发</h3>
        <div className="kv-list">
          <div className="kv-row">
            <span>入口路径</span>
            <strong className="mono">{route.path ?? '/mcp'}</strong>
          </div>
          {route.backendRefs?.map((ref) => (
            <div className="kv-row" key={ref.name}>
              <span>
                <ResourceName namespace={namespace} kind="backends" name={ref.name} />
              </span>
              <strong className="mono">{ref.path ?? '/mcp'}</strong>
            </div>
          ))}
        </div>
      </section>
    </>
  );
}
