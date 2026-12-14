import { useId, useState } from 'react';
import { Drawer, EditorSurface, NoticeBanner, Tabs } from '../../components/ui';
import type { Notice } from '../../components/useNotice';
import {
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
} from '../../domain/resources';
import { MCPRouteTest } from './MCPRouteTest';
import { ModelRouteTest } from './ModelRouteTest';
import { RoutePermissions } from './RoutePermissions';

import { GatewayDrawerBody, BackendDrawerBody } from './NetworkDetails';
import { AIBackendDrawerBody, MCPBackendDrawerBody } from './UpstreamDetails';
import { ModelRouteDrawerBody, HTTPRouteDrawerBody, MCPRouteDrawerBody } from './RouteDetails';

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
  notice,
  onDismissNotice,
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
  notice?: Notice;
  onDismissNotice?: () => void;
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
        notice={notice}
        onDismissNotice={onDismissNotice}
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
  notice,
  onDismissNotice,
  onClose,
  onEdit,
  onPermissionsSaved,
}: {
  routeProps: { kind: 'model-routes'; route: ModelRoute } | { kind: 'mcp-routes'; route: MCPRoute };
  initialTab: RouteDetailTab;
  notice?: Notice;
  onDismissNotice?: () => void;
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
      title={title(route)}
      subtitle={routeProps.kind === 'mcp-routes' ? (routeProps.route.path ?? '/mcp') : undefined}
      breadcrumbs={[{ label: '路由', onClick: onClose }, { label: labels[kind] }]}
    >
      <NoticeBanner notice={notice} onClose={onDismissNotice ?? (() => {})} />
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
