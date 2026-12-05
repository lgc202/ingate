import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom';
import { Plus, RefreshCw } from 'lucide-react';
import { deleteResource, getResource, type ListQuery } from '../api/resources';
import { listSecurityResources } from '../api/security';
import { useResourcePage } from '../api/useResource';
import { waitForProjection, type SavedChange } from '../api/projection';
import { errorMessage } from '../api/client';
import {
  collectionRoute,
  detailRoute,
  editRoute,
  isResourceKind,
  labels,
  namespaceSearch,
  newSpec,
  shortTabLabels,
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
  type RouteKind,
  type Spec,
} from '../domain/resources';
import { policyState, type BackendSecurityPolicy } from '../domain/security';
import { Breadcrumb, Confirm, InsetField, StatePanel, Tabs } from '../components/ui';
import { ResourceName } from '../components/ResourceName';
import { CredentialName } from '../components/CredentialPicker';
import { RowActions } from '../components/RowActions';
import { ResourceCells } from './ResourceCells';

interface DetailNavigationState {
  savedResource?: AnyResource;
  change?: SavedChange;
  notice?: string;
}

const routeTabs: RouteKind[] = ['model-routes', 'http-routes', 'mcp-routes'];

function InfoStrip({ entries }: { entries: [string, ReactNode, ReactNode?][] }) {
  return (
    <div className="kv-strip">
      {entries.map(([label, value, sub]) => (
        <div className="kv-cell" key={label}>
          <span className="kv-label">{label}</span>
          <div className="kv-value">{value}</div>
          {sub && <div className="kv-sub">{sub}</div>}
        </div>
      ))}
    </div>
  );
}

export function ResourceDetailPage({
  namespace,
  fixedKind,
}: {
  namespace: string;
  fixedKind?: Kind;
}) {
  const params = useParams<{ kind?: string; name?: string }>();
  const navigate = useNavigate();
  const location = useLocation();
  const navState = (location.state ?? undefined) as DetailNavigationState | undefined;
  const resolvedKind =
    fixedKind ?? (params.kind && isResourceKind(params.kind) ? params.kind : undefined);
  const name = params.name ?? '';

  const [resource, setResource] = useState<AnyResource | undefined>(
    navState?.savedResource?.name === name ? navState.savedResource : undefined,
  );
  const [loading, setLoading] = useState(!resource);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState(navState?.notice ?? '');
  const [noticeTone, setNoticeTone] = useState<'success' | 'warning' | 'error'>('success');
  const [revision, setRevision] = useState(0);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState('');
  const consumedState = useRef(false);

  useEffect(() => {
    if (!resolvedKind || !name) return;
    const controller = new AbortController();

    const load = async () => {
      if (!resource) setLoading(true);
      setError('');
      try {
        if (!consumedState.current && navState?.change) {
          consumedState.current = true;
          const converged = await waitForProjection(
            namespace,
            resolvedKind,
            navState.change,
            controller.signal,
          );
          if (controller.signal.aborted) return;
          if (!converged && navState.notice) {
            setNoticeTone('warning');
            setNotice(navState.notice + '，查询视图同步较慢，请稍后刷新。');
          }
        }
        const current = await getResource(namespace, resolvedKind, name, controller.signal);
        if (!controller.signal.aborted) setResource(current);
      } catch (cause) {
        if (!controller.signal.aborted && !resource) setError(errorMessage(cause));
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    };

    void load();
    return () => controller.abort();
  }, [namespace, resolvedKind, name, revision]);

  useEffect(() => {
    if (!notice || noticeTone !== 'success') return;
    const timer = setTimeout(() => setNotice(''), 5000);
    return () => clearTimeout(timer);
  }, [notice, noticeTone]);

  if (!resolvedKind || !name) {
    return <StatePanel title="无效的资源地址" message="请从左侧导航重新选择资源。" />;
  }

  const listPath = collectionRoute(namespace, resolvedKind);
  const rootLabel =
    resolvedKind === 'gateways'
      ? '网关'
      : resolvedKind === 'backends' || resolvedKind === 'ai-backends'
        ? '服务'
        : '路由';

  if (loading && !resource) {
    return <StatePanel title={'正在加载' + labels[resolvedKind] + '…'} />;
  }

  if (error && !resource) {
    return (
      <StatePanel
        title="无法读取资源"
        message={error}
        onRetry={() => setRevision((value) => value + 1)}
        action={
          <Link className="button" to={listPath}>
            返回列表
          </Link>
        }
      />
    );
  }

  if (!resource) {
    return <StatePanel title="未找到资源" />;
  }

  const remove = async () => {
    if (deleting) return;
    setDeleting(true);
    setDeleteError('');
    try {
      await deleteResource(namespace, resolvedKind, resource.name);
      navigate(listPath, {
        replace: true,
        state: {
          change: { deleted: resource.name } as SavedChange,
          notice: '已删除「' + title(resource) + '」',
        },
      });
    } catch (cause) {
      setDeleteError(errorMessage(cause));
    } finally {
      setDeleting(false);
    }
  };

  const goCreateRoute = (routeKind: RouteKind) => {
    const initial = newSpec(routeKind) as Spec<HTTPRoute | ModelRoute | MCPRoute>;
    if (resolvedKind === 'gateways') {
      const gateway = resource as Gateway;
      initial.parentRefs = [
        {
          name: gateway.name,
          sectionName: gateway.listeners?.length === 1 ? gateway.listeners[0].name : '',
        },
      ];
    } else if (routeKind === 'mcp-routes') {
      (initial as Spec<MCPRoute>).backendRefs = [{ name: resource.name, path: '/mcp' }];
    } else if (routeKind === 'model-routes') {
      (initial as Spec<ModelRoute>).rules![0].backendRefs = [{ name: resource.name }];
    } else {
      (initial as Spec<HTTPRoute>).rules![0].backendRefs = [{ name: resource.name }];
    }
    navigate(editRoute(namespace, routeKind), {
      state: {
        initial,
        returnTo: detailRoute(namespace, resolvedKind, resource.name),
        returnCrumb: {
          label: title(resource),
          to: detailRoute(namespace, resolvedKind, resource.name),
        },
      },
    });
  };

  return (
    <div className="detail-page">
      <div className="head-stack">
        <Breadcrumb
          items={[
            { label: rootLabel, to: listPath },
            ...(resolvedKind !== 'gateways' ? [{ label: labels[resolvedKind], to: listPath }] : []),
            { label: title(resource) },
          ]}
        />
        <header className="page-heading">
          <div>
            <h1>{title(resource)}</h1>
            <p className="page-subtitle mono">
              {namespace} · {resource.name} · 创建于 {timestamp(resource.createTime)}
            </p>
          </div>
          <div className="page-actions">
            {resolvedKind === 'backends' && (
              <>
                <button
                  type="button"
                  className="button"
                  onClick={() => goCreateRoute('http-routes')}
                >
                  <Plus />
                  添加 API 路由
                </button>
                <button
                  type="button"
                  className="button"
                  onClick={() => goCreateRoute('mcp-routes')}
                >
                  <Plus />
                  添加 MCP 路由
                </button>
              </>
            )}
            {resolvedKind === 'ai-backends' && (
              <button
                type="button"
                className="button"
                onClick={() => goCreateRoute('model-routes')}
              >
                <Plus />
                添加模型路由
              </button>
            )}
            <Link
              className="button primary"
              to={editRoute(namespace, resolvedKind, resource.name)}
              state={{
                observed: resource,
                returnTo: detailRoute(namespace, resolvedKind, resource.name),
              }}
            >
              编辑{labels[resolvedKind]}
            </Link>
            <button
              type="button"
              className="button danger-outline"
              onClick={() => {
                setDeleteError('');
                setConfirmDelete(true);
              }}
            >
              删除
            </button>
          </div>
        </header>
      </div>

      {notice && (
        <div className={'notice ' + noticeTone} role={noticeTone === 'error' ? 'alert' : 'status'}>
          {notice}
          <button type="button" aria-label="关闭提示" onClick={() => setNotice('')}>
            ×
          </button>
        </div>
      )}

      {resolvedKind === 'gateways' && (
        <>
          <section className="detail-card">
            <header className="detail-card-head">
              <h2>监听入口</h2>
            </header>
            <div className="listener-strip">
              {(resource as Gateway).listeners?.map((listener) => (
                <div className="kv-cell" key={listener.name}>
                  <span className="kv-label">{listener.name}</span>
                  <div className="kv-value mono">HTTP :{listener.port}</div>
                  <div className="kv-sub mono">{listener.hostname || '全部主机名'}</div>
                </div>
              ))}
            </div>
          </section>
          <GatewayRoutesSection
            namespace={namespace}
            gateway={resource as Gateway}
            onCreateRoute={goCreateRoute}
          />
        </>
      )}

      {resolvedKind === 'backends' && <BackendDetailBody backend={resource as Backend} />}

      {resolvedKind === 'ai-backends' && (
        <AIBackendDetailBody namespace={namespace} backend={resource as AIBackend} />
      )}

      {(resolvedKind === 'http-routes' ||
        resolvedKind === 'model-routes' ||
        resolvedKind === 'mcp-routes') && (
        <RouteDetailBody
          namespace={namespace}
          kind={resolvedKind}
          route={resource as HTTPRoute | ModelRoute | MCPRoute}
        />
      )}

      <details className="technical">
        <summary>技术标识</summary>
        <dl>
          <dt>namespace</dt>
          <dd>{resource.namespace}</dd>
          <dt>name</dt>
          <dd>{resource.name}</dd>
          <dt>version</dt>
          <dd>{resource.version}</dd>
        </dl>
      </details>

      {confirmDelete && (
        <Confirm
          title={'删除' + labels[resolvedKind]}
          busy={deleting}
          error={deleteError}
          onClose={() => setConfirmDelete(false)}
          onConfirm={() => void remove()}
        >
          <p>确认删除「{title(resource)}」？</p>
          <p className="mono muted">
            {namespace} · {resource.name}
          </p>
          <p className="muted">只删除当前资源，不会自动级联删除其他资源。</p>
        </Confirm>
      )}
    </div>
  );
}

function GatewayRoutesSection({
  namespace,
  gateway,
  onCreateRoute,
}: {
  namespace: string;
  gateway: Gateway;
  onCreateRoute: (kind: RouteKind) => void;
}) {
  const navigate = useNavigate();
  const [routeKind, setRouteKind] = useState<RouteKind>('model-routes');
  const [draftName, setDraftName] = useState('');
  const [query, setQuery] = useState<ListQuery>({
    pageNum: 1,
    pageSize: 20,
    gatewayName: gateway.name,
  });
  const [revision, setRevision] = useState(0);
  const [candidate, setCandidate] = useState<AnyResource>();
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState('');
  const [notice, setNotice] = useState('');
  const [noticeTone, setNoticeTone] = useState<'success' | 'warning' | 'error'>('success');
  const [syncing, setSyncing] = useState(false);
  const projectionRequest = useRef<AbortController | undefined>(undefined);
  const result = useResourcePage(namespace, routeKind, query, revision);

  useEffect(() => () => projectionRequest.current?.abort(), []);

  useEffect(() => {
    setQuery((current) => ({ ...current, pageNum: 1, gatewayName: gateway.name }));
  }, [gateway.name]);

  const changeKind = (next: RouteKind) => {
    projectionRequest.current?.abort();
    setSyncing(false);
    setRouteKind(next);
    setDraftName('');
    setQuery({ pageNum: 1, pageSize: query.pageSize, gatewayName: gateway.name });
  };

  const applyFilter = (event: FormEvent) => {
    event.preventDefault();
    setQuery({
      ...query,
      pageNum: 1,
      displayName: draftName.trim(),
      gatewayName: gateway.name,
    });
    setRevision((value) => value + 1);
  };

  const remove = async () => {
    if (deleting || !candidate) return;
    setDeleting(true);
    setDeleteError('');
    try {
      await deleteResource(namespace, routeKind, candidate.name);
      const deleted = candidate.name;
      const label = title(candidate);
      setCandidate(undefined);
      projectionRequest.current?.abort();
      const controller = new AbortController();
      projectionRequest.current = controller;
      setSyncing(true);
      setNoticeTone('success');
      setNotice('已删除「' + label + '」');
      const converged = await waitForProjection(
        namespace,
        routeKind,
        { deleted },
        controller.signal,
      );
      if (!controller.signal.aborted && !converged) {
        setNoticeTone('warning');
        setNotice('已删除「' + label + '」，查询视图同步较慢，请稍后刷新。');
      }
      if (!controller.signal.aborted) {
        setSyncing(false);
        setRevision((value) => value + 1);
      }
    } catch (cause) {
      setDeleteError(errorMessage(cause));
    } finally {
      setDeleting(false);
    }
  };

  const columns =
    routeKind === 'model-routes'
      ? ['路由名称', '入口网关', '模型匹配', '转发目标', '创建时间']
      : routeKind === 'http-routes'
        ? ['路由名称', '入口网关', '路径匹配', '后端服务', '创建时间']
        : ['路由名称', '入口网关', '入口路径', '上游 MCP', '创建时间'];

  return (
    <section className="detail-card">
      <header className="detail-card-head">
        <h2>已挂载路由</h2>
        <button type="button" className="button primary" onClick={() => onCreateRoute(routeKind)}>
          <Plus />
          添加{labels[routeKind]}
        </button>
      </header>
      <div className="detail-card-body">
        <Tabs
          label="已挂载路由类型"
          panelId="gateway-routes-panel"
          items={routeTabs.map((value) => ({ value, label: shortTabLabels[value] }))}
          value={routeKind}
          onChange={changeKind}
        />
        {notice && (
          <div
            className={'notice ' + noticeTone}
            role={noticeTone === 'error' ? 'alert' : 'status'}
          >
            {notice}
            <button type="button" aria-label="关闭提示" onClick={() => setNotice('')}>
              ×
            </button>
          </div>
        )}
        <form className="filter-bar single" onSubmit={applyFilter}>
          <InsetField label="路由名称">
            <input
              aria-label="筛选当前网关路由"
              placeholder="请输入路由名称"
              value={draftName}
              onChange={(event) => setDraftName(event.target.value)}
            />
          </InsetField>
          <div className="filter-actions">
            <button
              type="button"
              className="button"
              onClick={() => {
                setDraftName('');
                setQuery({ pageNum: 1, pageSize: query.pageSize, gatewayName: gateway.name });
                setRevision((value) => value + 1);
              }}
            >
              重置
            </button>
            <button type="submit" className="button primary">
              查询
            </button>
            <button
              type="button"
              className="icon-button"
              aria-label="刷新路由列表"
              disabled={result.loading || syncing}
              onClick={() => setRevision((value) => value + 1)}
            >
              <RefreshCw className={result.loading || syncing ? 'spinning' : ''} />
            </button>
          </div>
        </form>

        <div className="table-card" id="gateway-routes-panel" role="tabpanel">
          {!result.page && result.loading ? (
            <StatePanel title="正在加载挂载路由…" />
          ) : !result.page && result.error !== undefined ? (
            <StatePanel
              title="加载失败"
              message={errorMessage(result.error)}
              onRetry={() => setRevision((value) => value + 1)}
            />
          ) : !result.page?.items.length ? (
            <StatePanel
              title={query.displayName ? '没有匹配的路由' : '当前网关暂无' + labels[routeKind]}
              action={
                !query.displayName ? (
                  <button type="button" className="button" onClick={() => onCreateRoute(routeKind)}>
                    <Plus />
                    添加{labels[routeKind]}
                  </button>
                ) : undefined
              }
            />
          ) : (
            <div className={'table-scroll' + (syncing ? ' opening' : '')}>
              <table>
                <thead>
                  <tr>
                    {columns.map((column) => (
                      <th key={column}>{column}</th>
                    ))}
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {result.page.items.map((route) => (
                    <tr key={route.name}>
                      <ResourceCells
                        key={revision}
                        kind={routeKind}
                        resource={route}
                        disabled={syncing}
                        onDetail={() => navigate(detailRoute(namespace, routeKind, route.name))}
                      />
                      <td>
                        <RowActions
                          disabled={syncing}
                          onDetail={() => navigate(detailRoute(namespace, routeKind, route.name))}
                          onEdit={() =>
                            navigate(editRoute(namespace, routeKind, route.name), {
                              state: {
                                observed: route,
                                returnTo: detailRoute(namespace, 'gateways', gateway.name),
                              },
                            })
                          }
                          onDelete={() => {
                            setDeleteError('');
                            setCandidate(route);
                          }}
                        />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {result.page && (
            <footer className="pagination">
              <span>共 {result.page.total} 条</span>
              <div>
                <button
                  type="button"
                  className="button"
                  disabled={result.loading || query.pageNum === 1}
                  onClick={() => setQuery({ ...query, pageNum: query.pageNum - 1 })}
                >
                  上一页
                </button>
                <span>第 {query.pageNum} 页</span>
                <button
                  type="button"
                  className="button"
                  disabled={result.loading || query.pageNum * query.pageSize >= result.page.total}
                  onClick={() => setQuery({ ...query, pageNum: query.pageNum + 1 })}
                >
                  下一页
                </button>
              </div>
            </footer>
          )}
        </div>
      </div>

      {candidate && (
        <Confirm
          title={'删除' + labels[routeKind]}
          busy={deleting}
          error={deleteError}
          onClose={() => setCandidate(undefined)}
          onConfirm={() => void remove()}
        >
          <p>确认删除「{title(candidate)}」？</p>
          <p className="mono muted">
            {namespace} · {candidate.name}
          </p>
        </Confirm>
      )}
    </section>
  );
}

function BackendDetailBody({ backend }: { backend: Backend }) {
  return (
    <>
      <InfoStrip
        entries={[
          ['连接方式', backend.tls ? 'HTTPS · 系统 CA' : 'HTTP'],
          [
            '服务器名称（SNI）',
            backend.tls?.sni ? <span className="mono">{backend.tls.sni}</span> : '—',
          ],
          ['端点数量', `${backend.endpoints?.length ?? 0} 个`],
        ]}
      />
      <section className="detail-card">
        <header className="detail-card-head">
          <h2>上游端点</h2>
        </header>
        <div className="table-card plain">
          <table>
            <thead>
              <tr>
                <th>主机名 / IP</th>
                <th>端口</th>
                <th>权重</th>
              </tr>
            </thead>
            <tbody>
              {backend.endpoints?.map((endpoint) => (
                <tr key={endpoint.address + ':' + endpoint.port}>
                  <td className="mono">{endpoint.address}</td>
                  <td className="mono">{endpoint.port}</td>
                  <td className="mono">{endpoint.weight}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>
    </>
  );
}

function AIBackendDetailBody({ namespace, backend }: { namespace: string; backend: AIBackend }) {
  const [policies, setPolicies] = useState<BackendSecurityPolicy[]>([]);
  const [loadingPolicies, setLoadingPolicies] = useState(true);
  const [policyError, setPolicyError] = useState('');

  useEffect(() => {
    const controller = new AbortController();
    setLoadingPolicies(true);
    setPolicyError('');
    listSecurityResources(namespace, 'backend-security-policies', 200, '', controller.signal)
      .then(
        (page) => {
          if (controller.signal.aborted) return;
          setPolicies(
            page.items.filter((policy) =>
              policy.spec.targetRefs.some((target) => target.name === backend.name),
            ),
          );
        },
        (cause) => {
          if (!controller.signal.aborted) setPolicyError(errorMessage(cause));
        },
      )
      .finally(() => {
        if (!controller.signal.aborted) setLoadingPolicies(false);
      });
    return () => controller.abort();
  }, [namespace, backend.name]);

  return (
    <>
      <InfoStrip
        entries={[
          ['接口协议', backend.schema?.name ?? 'OpenAI'],
          ['API 路径前缀', <span className="mono">{backend.schema?.prefix || '/v1'}</span>],
          [
            '后端服务',
            backend.backendRef?.name ? (
              <ResourceName
                namespace={namespace}
                kind="backends"
                name={backend.backendRef.name}
                link
              />
            ) : (
              '未配置'
            ),
          ],
        ]}
      />
      <section className="detail-card">
        <header className="detail-card-head">
          <h2>上游认证策略</h2>
          <Link
            className="button"
            to={'/credentials' + namespaceSearch(namespace, { view: 'policies' })}
          >
            管理认证策略
          </Link>
        </header>
        <div className="detail-card-body">
          {loadingPolicies ? (
            <p className="muted">正在读取关联策略…</p>
          ) : policyError ? (
            <div className="notice error" role="alert">
              读取认证策略失败：{policyError}
            </div>
          ) : !policies.length ? (
            <p className="muted">当前模型服务未绑定上游 API Key 认证策略。</p>
          ) : (
            <div className="detail-list">
              {policies.map((policy) => {
                const state = policyState(policy);
                return (
                  <div className="detail-row" key={policy.name}>
                    <div>
                      <strong>
                        <CredentialName
                          namespace={namespace}
                          name={policy.spec.apiKey.secretRef.name}
                        />
                      </strong>
                      <span className="secondary mono">{policy.name}</span>
                    </div>
                    <span className={'badge ' + state.tone}>{state.label}</span>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </section>
    </>
  );
}

function RouteDetailBody({
  namespace,
  kind,
  route,
}: {
  namespace: string;
  kind: RouteKind;
  route: HTTPRoute | ModelRoute | MCPRoute;
}) {
  return (
    <>
      <section className="detail-card">
        <header className="detail-card-head">
          <h2>入口网关</h2>
        </header>
        <div className="detail-card-body">
          <div className="detail-list">
            {route.parentRefs?.map((parent) => (
              <div className="detail-row" key={parent.name + ':' + (parent.sectionName ?? '')}>
                <strong>
                  <ResourceName namespace={namespace} kind="gateways" name={parent.name} link />
                </strong>
                <span className="badge">{parent.sectionName || '全部合格入口'}</span>
              </div>
            ))}
          </div>
        </div>
      </section>

      {kind === 'http-routes' && (
        <section className="detail-card">
          <header className="detail-card-head">
            <h2>转发规则</h2>
          </header>
          <div className="table-card plain">
            <table>
              <thead>
                <tr>
                  <th>规则</th>
                  <th>请求匹配</th>
                  <th>后端服务</th>
                </tr>
              </thead>
              <tbody>
                {(route as HTTPRoute).rules?.map((rule, index) => (
                  <tr key={index}>
                    <td>{rule.name || `规则 ${index + 1}`}</td>
                    <td className="mono">
                      {rule.matches?.length
                        ? rule.matches.map((match, matchIndex) => (
                            <div key={matchIndex}>
                              {match.path?.type === 'PATH_MATCH_TYPE_EXACT' ? '精确' : '前缀'}{' '}
                              {match.path?.value || '/'}
                            </div>
                          ))
                        : '前缀 /'}
                    </td>
                    <td>
                      {rule.backendRefs?.map((backend) => (
                        <div key={backend.name}>
                          <ResourceName
                            namespace={namespace}
                            kind="backends"
                            name={backend.name}
                            link
                          />
                        </div>
                      ))}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}

      {kind === 'model-routes' && (
        <section className="detail-card">
          <header className="detail-card-head">
            <h2>模型规则（按顺序匹配）</h2>
          </header>
          <div className="table-card plain">
            <table>
              <thead>
                <tr>
                  <th>顺序 / 名称</th>
                  <th>客户端模型名</th>
                  <th>模型服务</th>
                  <th>上游模型改写</th>
                </tr>
              </thead>
              <tbody>
                {(route as ModelRoute).rules?.map((rule, index) => (
                  <tr key={index}>
                    <td>{rule.name || `规则 ${index + 1}`}</td>
                    <td className="mono">
                      {rule.matches?.length
                        ? rule.matches.map((match, matchIndex) => (
                            <div key={matchIndex}>
                              {match.headers?.length
                                ? match.headers.map((header) => header.value).join(' & ')
                                : '所有模型'}
                            </div>
                          ))
                        : '所有模型'}
                    </td>
                    <td>
                      {rule.backendRefs?.map((backend) => (
                        <div key={backend.name}>
                          <ResourceName
                            namespace={namespace}
                            kind="ai-backends"
                            name={backend.name}
                            link
                          />
                        </div>
                      ))}
                    </td>
                    <td className="mono">
                      {rule.backendRefs?.map((backend) => (
                        <div key={backend.name}>
                          {backend.modelNameOverride || <span className="muted">保留原名</span>}
                        </div>
                      ))}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}

      {kind === 'mcp-routes' && (
        <InfoStrip
          entries={[
            ['入口路径', <span className="mono">{(route as MCPRoute).path ?? '/mcp'}</span>],
            [
              '后端服务',
              (route as MCPRoute).backendRefs?.map((backend) => (
                <div key={backend.name}>
                  <ResourceName namespace={namespace} kind="backends" name={backend.name} link />
                </div>
              )),
            ],
            [
              '上游 MCP 路径',
              <span className="mono">
                {(route as MCPRoute).backendRefs
                  ?.map((backend) => backend.path ?? '/mcp')
                  .join(', ')}
              </span>,
            ],
          ]}
        />
      )}
    </>
  );
}
