import { exposedMCPToolName } from '../domain/mcpRoute';
import { listenerProtocol } from '../domain/resources';
import { useEffect, useId, useState } from 'react';
import { RefreshCw } from 'lucide-react';
import {
  discoverAIBackendModels,
  discoverMCPBackendTools,
  type DiscoveredModel,
} from '../api/resources';
import { errorMessage } from '../api/client';
import { ResourceName } from '../components/ResourceName';
import { Drawer, EditorSurface, Tabs } from '../components/ui';
import {
  formatUpstreamAuthHeader,
  labels,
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
} from '../domain/resources';
import { credentialSummaryState } from '../domain/security';
import { formatBaseURL } from '../domain/url';
import { MCPRouteTest } from './MCPRouteTest';
import { ModelRouteTest } from './ModelRouteTest';
import { RoutePermissions } from './RoutePermissions';

export type RouteDetailTab = 'overview' | 'access' | 'trial';

const routeTabs: { value: RouteDetailTab; label: string }[] = [
  { value: 'overview', label: '概览' },
  { value: 'access', label: '访问权限' },
  { value: 'trial', label: '试调' },
];

export function ResourceDetailDrawer({
  namespace,
  kind,
  resource,
  initialTab,
  onClose,
  onEdit,
  onPermissionsSaved,
  onViewGatewayRoutes,
  onViewServiceRoutes,
}: {
  namespace: string;
  kind: Kind;
  resource: AnyResource;
  initialTab: RouteDetailTab;
  onClose: () => void;
  onEdit: () => void;
  onPermissionsSaved: (resource: ModelRoute | MCPRoute) => void;
  onViewGatewayRoutes?: (gateway: Gateway) => void;
  onViewServiceRoutes: (name: string) => void;
}) {
  if (kind === 'model-routes' || kind === 'mcp-routes') {
    return (
      <AIRouteDetail
        routeProps={
          kind === 'model-routes'
            ? { kind, route: resource as ModelRoute }
            : { kind, route: resource as MCPRoute }
        }
        initialTab={initialTab}
        onClose={onClose}
        onEdit={onEdit}
        onPermissionsSaved={onPermissionsSaved}
      />
    );
  }

  return (
    <Drawer
      namespace={namespace}
      title={title(resource)}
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
          <BackendDrawerBody backend={resource as Backend} onViewRoutes={onViewServiceRoutes} />
        )}
        {kind === 'ai-backends' && (
          <AIBackendDrawerBody model={resource as AIBackend} onViewRoutes={onViewServiceRoutes} />
        )}
        {kind === 'mcp-backends' && (
          <MCPBackendDrawerBody mcp={resource as MCPBackend} onViewRoutes={onViewServiceRoutes} />
        )}
        {kind === 'http-routes' && (
          <HTTPRouteDrawerBody namespace={namespace} route={resource as HTTPRoute} />
        )}
        <TechnicalDetails resource={resource} />
      </div>
    </Drawer>
  );
}

function AIRouteDetail({
  routeProps,
  initialTab,
  onClose,
  onEdit,
  onPermissionsSaved,
}: {
  routeProps: { kind: 'model-routes'; route: ModelRoute } | { kind: 'mcp-routes'; route: MCPRoute };
  initialTab: RouteDetailTab;
  onClose: () => void;
  onEdit: () => void;
  onPermissionsSaved: (route: ModelRoute | MCPRoute) => void;
}) {
  const [tab, setTab] = useState(initialTab);
  const id = useId();
  const { route, kind } = routeProps;
  const { namespace } = route;

  return (
    <EditorSurface
      mode="page"
      title={title(route)}
      subtitle={routeProps.kind === 'mcp-routes' ? (routeProps.route.path ?? '/mcp') : undefined}
      breadcrumbs={[{ label: '路由', onClick: onClose }, { label: labels[kind] }]}
      namespace={namespace}
      onClose={onClose}
    >
      <Tabs
        label="路由详情"
        panelId={id}
        idPrefix={id}
        items={routeTabs}
        value={tab}
        onChange={setTab}
      />
      <section
        className="drawer-detail route-detail-panel"
        role="tabpanel"
        id={id}
        aria-labelledby={id + '-' + tab}
      >
        {tab === 'overview' && (
          <>
            <div className="drawer-section-head">
              <h2>转发配置</h2>
              <button type="button" className="button small" onClick={onEdit}>
                编辑路由
              </button>
            </div>
            {routeProps.kind === 'model-routes' ? (
              <ModelRouteDrawerBody namespace={namespace} route={routeProps.route} />
            ) : (
              <MCPRouteDrawerBody namespace={namespace} route={routeProps.route} />
            )}
          </>
        )}
        {tab === 'access' && <RoutePermissions {...routeProps} onSaved={onPermissionsSaved} />}
        {routeProps.kind === 'model-routes' && tab !== 'access' && (
          <ModelRouteTest
            key={route.version}
            namespace={namespace}
            route={routeProps.route}
            testing={tab === 'trial'}
            onTest={() => setTab('trial')}
          />
        )}
        {routeProps.kind === 'mcp-routes' && tab === 'trial' && (
          <MCPRouteTest key={route.version} namespace={namespace} route={routeProps.route} />
        )}
        {tab === 'overview' && <TechnicalDetails resource={route} showCreationTime />}
      </section>
    </EditorSurface>
  );
}

function TechnicalDetails({
  resource,
  showCreationTime,
}: {
  resource: AnyResource;
  showCreationTime?: boolean;
}) {
  return (
    <details className="technical">
      <summary>技术标识</summary>
      <dl>
        <dt>命名空间</dt>
        <dd>{resource.namespace}</dd>
        <dt>稳定标识</dt>
        <dd>{resource.name}</dd>
        <dt>版本</dt>
        <dd>{resource.version}</dd>
        {showCreationTime && (
          <>
            <dt>创建时间</dt>
            <dd>{timestamp(resource.createTime)}</dd>
          </>
        )}
      </dl>
    </details>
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
  onViewRoutes: (name: string) => void;
}) {
  return (
    <section className="drawer-section">
      <div className="drawer-section-head">
        <h3>服务连接</h3>
        <button type="button" className="text-button" onClick={() => onViewRoutes(backend.name)}>
          API 路由 →
        </button>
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
  onViewRoutes: (name: string) => void;
}) {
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

function MCPBackendDrawerBody({
  mcp,
  onViewRoutes,
}: {
  mcp: MCPBackend;
  onViewRoutes: (name: string) => void;
}) {
  const path = mcp.path || '/mcp';
  const [discovering, setDiscovering] = useState(false);
  const [tools, setTools] = useState<string[]>();
  const [discoverError, setDiscoverError] = useState('');

  async function probeTools() {
    if (discovering) return;
    setDiscovering(true);
    setDiscoverError('');
    try {
      setTools(await discoverMCPBackendTools(mcp.namespace, mcp.name));
    } catch (cause) {
      setDiscoverError(errorMessage(cause));
    } finally {
      setDiscovering(false);
    }
  }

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
            onClick={() => void probeTools()}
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
    </>
  );
}
