import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { Plus, RefreshCw } from 'lucide-react';
import { deleteResource, getResource, type ListQuery } from '../api/resources';
import { useResourcePage } from '../api/useResource';
import { waitForProjection, type SavedChange } from '../api/projection';
import { errorMessage } from '../api/client';
import {
  labels,
  namespaceSearch,
  shortTabLabels,
  title,
  type AIBackend,
  type AnyResource,
  type Backend,
  type Gateway,
  type Kind,
  type MCPRoute,
  type ModelRoute,
} from '../domain/resources';
import { Confirm, InsetField, StatePanel, Tabs } from '../components/ui';
import { ResourcePicker } from '../components/ResourcePicker';
import { RowActions } from '../components/RowActions';
import { ResourceCells } from './ResourceCells';
import { ResourceDetailDrawer, type RouteDetailTab } from './ResourceDetailDrawer';
import { ResourceEditor } from './ResourceEditor';

type Page = 'gateways' | 'routes' | 'services';

const pageKinds: Record<Page, Kind[]> = {
  gateways: ['gateways'],
  routes: ['model-routes', 'http-routes', 'mcp-routes'],
  services: ['ai-backends', 'backends'],
};

const pageTitles: Record<Page, string> = {
  gateways: '网关',
  routes: '路由',
  services: '服务',
};

const columnsByKind: Record<Kind, string[]> = {
  gateways: ['名称', '监听端口', '域名', '挂载路由', '创建时间'],
  backends: ['名称', '服务地址', '连接方式', '关联路由', '创建时间'],
  'ai-backends': ['名称', '服务地址', '服务凭据', '关联路由', '创建时间'],
  'http-routes': ['名称', '入口网关', '请求匹配', '后端服务', '创建时间'],
  'model-routes': ['名称', '入口网关', '模型映射', '模型服务', '访问权限', '创建时间'],
  'mcp-routes': ['名称', '入口网关', '入口路径', '后端服务', '访问权限', '创建时间'],
};

export function ResourcePage({ namespace, page }: { namespace: string; page: Page }) {
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const kinds = pageKinds[page];
  const urlKind = params.get('kind') as Kind | null;
  const kind: Kind = urlKind && kinds.includes(urlKind) ? urlKind : kinds[0];
  const urlGateway = page === 'routes' ? (params.get('gatewayName') ?? '') : '';
  const urlBackend = page === 'routes' ? (params.get('backendName') ?? '') : '';
  const urlRouteDetail =
    kind === 'model-routes'
      ? params.get('modelRoute')
      : kind === 'mcp-routes'
        ? params.get('mcpRoute')
        : null;

  const [query, setQuery] = useState<ListQuery>({
    pageNum: 1,
    pageSize: 20,
    gatewayName: urlGateway || undefined,
    backendName: urlBackend || undefined,
  });
  const [draft, setDraft] = useState({
    displayName: '',
    gatewayName: urlGateway,
    backendName: urlBackend,
  });
  const [revision, setRevision] = useState(0);
  const [notice, setNotice] = useState('');
  const [noticeTone, setNoticeTone] = useState<'success' | 'warning' | 'error'>('success');
  const [syncing, setSyncing] = useState(false);

  const [detail, setDetail] = useState<{ resource: AnyResource; tab: RouteDetailTab }>();
  const [editor, setEditor] = useState<{ observed?: AnyResource; fromDetail?: boolean }>();
  const [opening, setOpening] = useState(false);

  const [candidate, setCandidate] = useState<AnyResource>();
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState('');

  const syncController = useRef<AbortController | undefined>(undefined);
  const openController = useRef<AbortController | undefined>(undefined);

  // URL 中的 gatewayName / backendName 变化时（例如从网关或服务列表点「查看路由」），同步筛选条件。
  useEffect(() => {
    if (page !== 'routes') return;
    setDraft((current) =>
      current.gatewayName === urlGateway && current.backendName === urlBackend
        ? current
        : { ...current, gatewayName: urlGateway, backendName: urlBackend },
    );
    setQuery((current) =>
      (current.gatewayName ?? '') === urlGateway && (current.backendName ?? '') === urlBackend
        ? current
        : {
            ...current,
            pageNum: 1,
            gatewayName: urlGateway || undefined,
            backendName: urlBackend || undefined,
          },
    );
  }, [page, urlGateway, urlBackend]);

  useEffect(() => {
    return () => {
      syncController.current?.abort();
      openController.current?.abort();
    };
  }, []);

  useEffect(() => {
    if (!notice || noticeTone !== 'success') return;
    const timer = setTimeout(() => setNotice(''), 5000);
    return () => clearTimeout(timer);
  }, [notice, noticeTone]);

  const listQuery: ListQuery = kind === 'ai-backends' ? { ...query, includeSummary: true } : query;
  const result = useResourcePage(namespace, kind, listQuery, revision);

  const changeKind = (next: Kind) => {
    if (next === kind) return;
    syncController.current?.abort();
    openController.current?.abort();
    setSyncing(false);
    setOpening(false);
    setDetail(undefined);
    setEditor(undefined);
    setNotice('');
    setDraft({ displayName: '', gatewayName: '', backendName: '' });
    setQuery({ pageNum: 1, pageSize: query.pageSize });
    setParams(
      {
        namespace,
        ...(next !== kinds[0] ? { kind: next } : {}),
      },
      { replace: true },
    );
  };

  const apply = (event: FormEvent) => {
    event.preventDefault();
    const displayName = draft.displayName.trim() || undefined;
    const gatewayName = page === 'routes' ? draft.gatewayName || undefined : undefined;
    const backendName = page === 'routes' ? draft.backendName || undefined : undefined;
    setQuery({ pageNum: 1, pageSize: query.pageSize, displayName, gatewayName, backendName });
    if (page === 'routes') {
      setParams(
        {
          namespace,
          ...(kind !== kinds[0] ? { kind } : {}),
          ...(gatewayName ? { gatewayName } : {}),
          ...(backendName ? { backendName } : {}),
        },
        { replace: true },
      );
    }
    setRevision((value) => value + 1);
  };

  const reset = () => {
    setDraft({ displayName: '', gatewayName: '', backendName: '' });
    setQuery({ pageNum: 1, pageSize: query.pageSize });
    if (page === 'routes' && (urlGateway || urlBackend)) {
      setParams(
        {
          namespace,
          ...(kind !== kinds[0] ? { kind } : {}),
        },
        { replace: true },
      );
    }
    setRevision((value) => value + 1);
  };

  const syncAfterChange = async (change: SavedChange, message: string, resetFilters = false) => {
    syncController.current?.abort();
    const controller = new AbortController();
    syncController.current = controller;
    setSyncing(true);
    setNoticeTone('success');
    setNotice(message);

    try {
      const converged = await waitForProjection(namespace, kind, change, controller.signal);
      if (controller.signal.aborted) return;
      if (!converged) {
        setNoticeTone('warning');
        setNotice(message + '，查询视图同步较慢，请稍后刷新。');
      }
      if (resetFilters) {
        setDraft({ displayName: '', gatewayName: '', backendName: '' });
        setQuery({ pageNum: 1, pageSize: query.pageSize });
      }
      setRevision((value) => value + 1);
    } catch (cause) {
      if (!controller.signal.aborted) {
        setNoticeTone('warning');
        setNotice(message + '，但刷新列表失败：' + errorMessage(cause));
      }
    } finally {
      if (!controller.signal.aborted) setSyncing(false);
    }
  };

  const openResource = useCallback(
    async (name: string, action: 'edit' | 'overview' | 'access' = 'overview') => {
      openController.current?.abort();
      const controller = new AbortController();
      openController.current = controller;
      setOpening(true);
      setNotice('');
      try {
        const fresh = await getResource(
          namespace,
          kind,
          name,
          controller.signal,
          kind === 'ai-backends' && action !== 'edit',
        );
        if (controller.signal.aborted) return;
        if (action === 'edit') {
          setDetail(undefined);
          setEditor({ observed: fresh });
        } else {
          setEditor(undefined);
          setDetail({ resource: fresh, tab: action });
        }
      } catch (cause) {
        if (!controller.signal.aborted) {
          setNoticeTone('error');
          setNotice(errorMessage(cause));
        }
      } finally {
        if (!controller.signal.aborted) setOpening(false);
      }
    },
    [namespace, kind],
  );

  useEffect(() => {
    if (urlRouteDetail) void openResource(urlRouteDetail);
  }, [urlRouteDetail, openResource]);

  const closeDetail = () => {
    setDetail(undefined);
    if (urlRouteDetail) {
      const next = new URLSearchParams(params);
      next.delete('modelRoute');
      next.delete('mcpRoute');
      setParams(next, { replace: true });
    }
  };

  const isAIRoute = kind === 'model-routes' || kind === 'mcp-routes';
  const handleSaved = (resource: AnyResource) => {
    const isCreate = !editor?.observed;
    const protectedRoute =
      isAIRoute &&
      (resource as ModelRoute | MCPRoute).authentication?.mode === 'CLIENT_AUTH_MODE_REQUIRED';
    setEditor(undefined);
    if (isCreate && protectedRoute) {
      setDetail({ resource, tab: 'access' });
    } else if (editor?.fromDetail) {
      setDetail({ resource, tab: 'overview' });
    }

    void syncAfterChange(
      { saved: resource },
      (isCreate ? '已创建' : '已保存') + labels[kind] + '「' + title(resource) + '」',
      isCreate,
    );
  };

  const remove = async () => {
    if (!candidate || deleting) return;
    setDeleting(true);
    setDeleteError('');
    const target = candidate;
    try {
      await deleteResource(namespace, kind, target.name);
      setCandidate(undefined);
      const lastItemOnPage = (result.page?.items.length ?? 0) <= 1 && query.pageNum > 1;
      if (lastItemOnPage) setQuery((current) => ({ ...current, pageNum: current.pageNum - 1 }));
      void syncAfterChange({ deleted: target.name }, '已删除「' + title(target) + '」');
    } catch (cause) {
      setDeleteError(errorMessage(cause));
    } finally {
      setDeleting(false);
    }
  };

  const goGatewayRoutes = (gateway: Gateway) => {
    setDetail(undefined);
    navigate('/routes' + namespaceSearch(namespace, { gatewayName: gateway.name }));
  };

  const goAIBackendRoutes = (model: AIBackend) => {
    setDetail(undefined);
    navigate('/routes' + namespaceSearch(namespace, { backendName: model.name }));
  };

  const goBackendRoutes = (backend: Backend, targetKind: 'http-routes' | 'mcp-routes') => {
    setDetail(undefined);
    navigate(
      '/routes' + namespaceSearch(namespace, { kind: targetKind, backendName: backend.name }),
    );
  };

  const columns = columnsByKind[kind];
  const label = pageTitles[page];
  const createButtonLabel = '新建' + labels[kind];
  const busy = syncing || opening || deleting;
  const hasFilters = Boolean(query.displayName || query.gatewayName || query.backendName);
  const routeServiceKind = kind === 'model-routes' ? 'ai-backends' : 'backends';
  const routeServiceLabel = kind === 'model-routes' ? '模型服务' : '后端服务';
  const detailView = detail && (
    <ResourceDetailDrawer
      key={detail.resource.name}
      namespace={namespace}
      kind={kind}
      resource={detail.resource}
      initialTab={detail.tab}
      onClose={closeDetail}
      onEdit={() => {
        closeDetail();
        setEditor({ observed: detail.resource, fromDetail: isAIRoute });
      }}
      onPermissionsSaved={(resource) => {
        setDetail((current) =>
          current?.resource.name === resource.name ? { ...current, resource } : current,
        );
        void syncAfterChange({ saved: resource }, '已保存访问权限');
      }}
      onViewGatewayRoutes={kind === 'gateways' ? goGatewayRoutes : undefined}
      onViewAIBackendRoutes={kind === 'ai-backends' ? goAIBackendRoutes : undefined}
      onViewBackendRoutes={kind === 'backends' ? goBackendRoutes : undefined}
    />
  );

  if (isAIRoute && detailView) return detailView;

  return (
    <div className="list-page">
      <header className="page-heading">
        <h1>{label}</h1>
        <button
          type="button"
          className="button primary"
          disabled={busy}
          onClick={() => {
            setDetail(undefined);
            setEditor({});
          }}
        >
          <Plus />
          {createButtonLabel}
        </button>
      </header>

      {notice && (
        <div className={'notice ' + noticeTone} role={noticeTone === 'error' ? 'alert' : 'status'}>
          {notice}
          <button type="button" aria-label="关闭提示" onClick={() => setNotice('')}>
            ×
          </button>
        </div>
      )}

      {kinds.length > 1 && (
        <Tabs
          label={label + '类型'}
          panelId="resource-panel"
          items={kinds.map((value) => ({ value, label: shortTabLabels[value] }))}
          value={kind}
          onChange={changeKind}
        />
      )}

      <section
        className="collection-body"
        id="resource-panel"
        role="tabpanel"
        aria-label={labels[kind]}
      >
        <form
          className={'filter-bar' + (page === 'routes' ? ' routes' : ' single')}
          onSubmit={apply}
        >
          <InsetField label={label + '名称'}>
            <input
              aria-label={label + '名称查询'}
              placeholder={'请输入' + label + '名称'}
              value={draft.displayName}
              onChange={(event) => setDraft({ ...draft, displayName: event.target.value })}
            />
          </InsetField>
          {page === 'routes' && (
            <>
              <InsetField label="入口网关" className="inset-picker">
                <ResourcePicker
                  namespace={namespace}
                  kind="gateways"
                  label="入口网关"
                  required={false}
                  value={draft.gatewayName}
                  onChange={(gatewayName) => setDraft({ ...draft, gatewayName })}
                />
              </InsetField>
              <InsetField label={routeServiceLabel} className="inset-picker">
                <ResourcePicker
                  key={routeServiceKind}
                  namespace={namespace}
                  kind={routeServiceKind}
                  label={routeServiceLabel}
                  required={false}
                  value={draft.backendName}
                  onChange={(backendName) => setDraft({ ...draft, backendName })}
                />
              </InsetField>
            </>
          )}
          <div className="filter-actions">
            <button type="button" className="button" onClick={reset}>
              重置
            </button>
            <button type="submit" className="button primary">
              查询
            </button>
            <button
              type="button"
              className="icon-button"
              aria-label="刷新列表"
              title="刷新列表"
              disabled={result.loading || busy}
              onClick={() => {
                setNotice('');
                setRevision((value) => value + 1);
              }}
            >
              <RefreshCw className={result.loading || syncing ? 'spinning' : ''} />
            </button>
          </div>
        </form>

        {result.error !== undefined && result.page && (
          <div className="notice error" role="alert">
            刷新失败：{errorMessage(result.error)}
          </div>
        )}

        <div className="table-card">
          {!result.page && result.loading ? (
            <StatePanel title="正在加载…" />
          ) : !result.page && result.error !== undefined ? (
            <StatePanel
              title="加载失败"
              message={errorMessage(result.error)}
              onRetry={() => setRevision((value) => value + 1)}
            />
          ) : !result.page?.items.length ? (
            <StatePanel
              title={hasFilters ? '没有匹配的资源' : '暂无' + labels[kind]}
              action={
                !hasFilters ? (
                  <button type="button" className="button primary" onClick={() => setEditor({})}>
                    <Plus />
                    {createButtonLabel}
                  </button>
                ) : undefined
              }
            />
          ) : (
            <div className={'table-scroll' + (busy ? ' opening' : '')} aria-busy={busy}>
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
                  {result.page.items.map((resource) => (
                    <tr key={resource.name}>
                      <ResourceCells
                        key={revision}
                        kind={kind}
                        resource={resource}
                        disabled={busy}
                        onDetail={() => void openResource(resource.name)}
                        onViewGatewayRoutes={kind === 'gateways' ? goGatewayRoutes : undefined}
                        onViewAIBackendRoutes={
                          kind === 'ai-backends' ? goAIBackendRoutes : undefined
                        }
                        onViewBackendRoutes={kind === 'backends' ? goBackendRoutes : undefined}
                      />
                      <td>
                        <RowActions
                          disabled={busy}
                          onDetail={() => void openResource(resource.name)}
                          onEdit={() => void openResource(resource.name, 'edit')}
                          extra={
                            isAIRoute ? (
                              <button
                                type="button"
                                className="text-button"
                                disabled={busy}
                                onClick={() => void openResource(resource.name, 'access')}
                              >
                                访问权限
                              </button>
                            ) : undefined
                          }
                          onDelete={() => {
                            setDeleteError('');
                            setCandidate(resource);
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
              <span>
                共 {result.page.total} 条
                {syncing || (result.loading && result.page) ? ' · 正在同步…' : ''}
              </span>
              <div>
                <label>
                  每页{' '}
                  <select
                    aria-label="每页数量"
                    value={query.pageSize}
                    onChange={(event) =>
                      setQuery({
                        ...query,
                        pageNum: 1,
                        pageSize: Number(event.target.value),
                      })
                    }
                  >
                    {[20, 50, 100].map((size) => (
                      <option key={size}>{size}</option>
                    ))}
                  </select>{' '}
                  条
                </label>
                <button
                  type="button"
                  className="button"
                  disabled={result.loading || query.pageNum === 1}
                  onClick={() => setQuery({ ...query, pageNum: query.pageNum - 1 })}
                >
                  上一页
                </button>
                <span>{query.pageNum}</span>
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
      </section>

      {detailView}

      {editor && (
        <ResourceEditor
          namespace={namespace}
          kind={kind}
          observed={editor.observed}
          returnLabel={editor.fromDetail ? '返回路由详情' : undefined}
          onClose={() => {
            if (editor.fromDetail && editor.observed) {
              setDetail({ resource: editor.observed, tab: 'overview' });
            }
            setEditor(undefined);
          }}
          onSaved={handleSaved}
        />
      )}

      {candidate && (
        <Confirm
          title={'删除' + labels[kind]}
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
    </div>
  );
}
