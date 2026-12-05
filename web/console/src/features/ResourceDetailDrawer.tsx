import { useEffect, useState } from 'react';
import { Check, Copy, RefreshCw } from 'lucide-react';
import { discoverAIBackendModels, getResource, type DiscoveredModel } from '../api/resources';
import { errorMessage } from '../api/client';
import { ResourceName } from '../components/ResourceName';
import { Drawer } from '../components/ui';
import {
  buildModelCurlCommand,
  resolveGatewayAddress,
  type ModelEndpointKind,
} from '../domain/curl';
import {
  extractRouteModels,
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
import { RouteConsumerKeyEditor } from './ConsumerKeyEditor';
import { ModelRouteAccess } from './ModelRouteAccess';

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
  const [creatingKey, setCreatingKey] = useState(false);
  const [keyRevision, setKeyRevision] = useState(0);

  return (
    <>
      <Drawer
        namespace={namespace}
        title={title(resource)}
        active={!creatingKey}
        onClose={onClose}
        footer={
          <>
            <button type="button" className="button" onClick={onClose}>
              关闭
            </button>
            <button type="button" className="button primary" onClick={onEdit}>
              编辑{labels[kind]}
            </button>
          </>
        }
      >
        <div className="drawer-detail">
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
              <ModelRouteAccess
                route={modelRoute}
                revision={keyRevision}
                onCreateKey={() => setCreatingKey(true)}
              />
              <ModelRouteDrawerBody namespace={namespace} route={modelRoute} />
            </>
          )}
          {kind === 'http-routes' && (
            <HTTPRouteDrawerBody namespace={namespace} route={resource as HTTPRoute} />
          )}
          {kind === 'mcp-routes' && (
            <MCPRouteDrawerBody namespace={namespace} route={resource as MCPRoute} />
          )}

          <details className="technical">
            <summary>技术标识</summary>
            <dl>
              <dt>命名空间</dt>
              <dd>{resource.namespace}</dd>
              <dt>稳定标识</dt>
              <dd>{resource.name}</dd>
              <dt>版本</dt>
              <dd>{resource.version}</dd>
            </dl>
          </details>
        </div>
      </Drawer>
      {modelRoute && creatingKey && (
        <RouteConsumerKeyEditor
          route={modelRoute}
          returnLabel="返回路由详情"
          onClose={() => setCreatingKey(false)}
          onCreated={() => setKeyRevision((current) => current + 1)}
        />
      )}
    </>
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
                HTTP :{listener.port} · {listener.hostname || '全部域名'}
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
        <h3>上游连接</h3>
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
            <span>上游地址</span>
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
              <span>上游节点</span>
              <strong className="mono">
                {backend!
                  .endpoints!.map((ep) => `${ep.address}:${ep.port} (w=${ep.weight})`)
                  .join(', ')}
              </strong>
            </div>
          )}
          <div className="kv-row">
            <span>上游 API Key</span>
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
          <h3>上游可用模型</h3>
          <button
            type="button"
            className="button small"
            disabled={discovering}
            onClick={() => void probeModels()}
          >
            <RefreshCw className={discovering ? 'spinning' : ''} />
            {discovering ? '探测中…' : discovered ? '重新探测' : '探测 /models'}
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
            <p className="muted">上游 /models 返回了空列表。</p>
          )
        ) : (
          <p className="muted">点击「探测 /models」实时查看该上游提供商暴露的模型 ID。</p>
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
  const models = extractRouteModels(route);
  const [selectedModel, setSelectedModel] = useState(models[0] ?? 'your-model');
  const [endpoint, setEndpoint] = useState<ModelEndpointKind>('chat-completions');
  const [gateway, setGateway] = useState<Gateway>();
  const [copied, setCopied] = useState(false);

  const primaryParent = route.parentRefs?.[0];
  const parentName = primaryParent?.name ?? '';

  useEffect(() => {
    setSelectedModel(models[0] ?? 'your-model');
    setCopied(false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [route.name, route.version]);

  useEffect(() => {
    if (!parentName) {
      setGateway(undefined);
      return;
    }

    const controller = new AbortController();
    getResource(namespace, 'gateways', parentName, controller.signal).then(
      (found) => {
        if (!controller.signal.aborted) setGateway(found);
      },
      () => {
        if (!controller.signal.aborted) setGateway(undefined);
      },
    );
    return () => controller.abort();
  }, [namespace, parentName]);

  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), 2000);
    return () => clearTimeout(timer);
  }, [copied]);

  const address = resolveGatewayAddress(gateway, primaryParent?.sectionName);
  const requireAuth = isModelRouteAuthRequired(route);
  const curlCommand = buildModelCurlCommand({
    endpoint,
    baseURL: address.baseURL,
    hostHeader: address.hostHeader,
    model: selectedModel,
    requireAuth,
  });

  const copyCurl = async () => {
    try {
      await navigator.clipboard.writeText(curlCommand);
      setCopied(true);
    } catch {
      /* clipboard may be unavailable outside secure context */
    }
  };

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

      <section className="drawer-section">
        <div className="drawer-section-head">
          <h3>调用示例</h3>
          <div className="curl-controls">
            <div className="segmented compact" role="tablist" aria-label="接口格式">
              <button
                type="button"
                role="tab"
                aria-selected={endpoint === 'chat-completions'}
                className={endpoint === 'chat-completions' ? 'active' : ''}
                onClick={() => setEndpoint('chat-completions')}
              >
                Chat
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={endpoint === 'responses'}
                className={endpoint === 'responses' ? 'active' : ''}
                onClick={() => setEndpoint('responses')}
              >
                Responses
              </button>
            </div>
            <button type="button" className="button small" onClick={() => void copyCurl()}>
              {copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
              {copied ? '已复制' : '复制 curl'}
            </button>
          </div>
        </div>

        {models.length > 1 && (
          <div className="curl-model-chips">
            {models.map((item) => (
              <button
                key={item}
                type="button"
                className={item === selectedModel ? 'ns-chip active' : 'ns-chip'}
                onClick={() => setSelectedModel(item)}
              >
                {item}
              </button>
            ))}
          </div>
        )}

        <pre className="code-snippet">
          <code>{curlCommand}</code>
        </pre>
        {models.length === 0 && (
          <p className="field-hint">
            当前路由匹配所有模型，请将示例中的 your-model 替换为实际模型名。
          </p>
        )}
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
