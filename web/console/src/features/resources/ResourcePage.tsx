import { useCallback, useEffect, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { deleteResource, getResource } from '../../api/resources';
import { resourceKey } from '../../api/resourceQueries';
import { errorMessage } from '../../api/client';
import {
  labels,
  namespaceSearch,
  title,
  type AnyResource,
  type Gateway,
  type Kind,
  type MCPRoute,
  type ModelRoute,
} from '../../domain/resources';
import { Confirm } from '../../components/ui';
import { useNotice } from '../../components/useNotice';
import { ResourceEditor } from './ResourceEditor';
import { ResourceDetailDrawer, type RouteDetailTab } from '../detail/ResourceDetailDrawer';
import { ResourceToolbar } from './ResourceToolbar';
import { ResourceTable } from './ResourceTable';
import { ResourceHeader } from './ResourceHeader';
import { useResourceFilters } from './useResourceFilters';

type Page = 'gateways' | 'routes' | 'services';

const pageKinds: Record<Page, Kind[]> = {
  gateways: ['gateways'],
  routes: ['model-routes', 'http-routes', 'mcp-routes'],
  services: ['ai-backends', 'mcp-backends', 'backends'],
};

const pageTitles: Record<Page, string> = {
  gateways: '网关',
  routes: '路由',
  services: '服务',
};

export function ResourcePage({ namespace, page }: { namespace: string; page: Page }) {
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const kinds = pageKinds[page];
  const urlKind = params.get('kind') as Kind | null;
  const kind: Kind = urlKind && kinds.includes(urlKind) ? urlKind : kinds[0];
  const urlRouteDetail =
    kind === 'model-routes'
      ? params.get('modelRoute')
      : kind === 'mcp-routes'
        ? params.get('mcpRoute')
        : null;

  const { query, setQuery, draft, setDraft, result, apply, reset, clearFilters } =
    useResourceFilters({
      namespace,
      kind,
      defaultKind: kinds[0],
      routeFilters: page === 'routes',
      params,
      setParams,
    });
  const { notice, showSuccess, showError, clear: clearNotice } = useNotice(5000);

  const [detail, setDetail] = useState<{ resource: AnyResource; tab: RouteDetailTab }>();
  const [editor, setEditor] = useState<{ observed?: AnyResource; fromDetail?: boolean }>();
  const [opening, setOpening] = useState(false);

  const [candidate, setCandidate] = useState<AnyResource>();
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState('');

  const openController = useRef<AbortController | undefined>(undefined);

  useEffect(() => {
    return () => {
      openController.current?.abort();
    };
  }, []);

  const changeKind = (next: Kind) => {
    if (next === kind) return;
    openController.current?.abort();
    setOpening(false);
    setDetail(undefined);
    setEditor(undefined);
    clearNotice();
    clearFilters();
    setParams(
      {
        namespace,
        ...(next !== kinds[0] ? { kind: next } : {}),
      },
      { replace: true },
    );
  };

  const openResource = useCallback(
    async (name: string, action: 'edit' | 'overview' | 'access' = 'overview') => {
      openController.current?.abort();
      const controller = new AbortController();
      openController.current = controller;
      setOpening(true);
      clearNotice();
      try {
        const fresh = await getResource(namespace, kind, name, controller.signal);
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
          showError(cause);
        }
      } finally {
        if (!controller.signal.aborted) setOpening(false);
      }
    },
    [namespace, kind, clearNotice, showError],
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
      isAIRoute && (resource as ModelRoute | MCPRoute).authentication?.mode === 'required';
    setEditor(undefined);
    if (isCreate && protectedRoute) {
      setDetail({ resource, tab: 'access' });
    } else if (editor?.fromDetail) {
      setDetail({ resource, tab: 'overview' });
    }

    if (isCreate) clearFilters();
    showSuccess((isCreate ? '已创建' : '已保存') + labels[kind] + '「' + title(resource) + '」');
    void queryClient.invalidateQueries({ queryKey: resourceKey(namespace, kind) });
  };

  const remove = async () => {
    if (!candidate || deleting) return;
    setDeleting(true);
    setDeleteError('');
    const target = candidate;
    try {
      await deleteResource(namespace, kind, target.name);
      setCandidate(undefined);
      const lastItemOnPage = (result.data?.items.length ?? 0) <= 1 && query.page > 1;
      if (lastItemOnPage) setQuery((current) => ({ ...current, page: current.page - 1 }));
      showSuccess('已删除「' + title(target) + '」');
      void queryClient.invalidateQueries({ queryKey: resourceKey(namespace, kind) });
    } catch (cause) {
      setDeleteError(errorMessage(cause));
    } finally {
      setDeleting(false);
    }
  };

  const goGatewayRoutes = (gateway: Gateway) => {
    setDetail(undefined);
    navigate('/routes' + namespaceSearch(namespace, { gateway: gateway.name }));
  };

  const goServiceRoutes = (backend: string) => {
    setDetail(undefined);
    const routeKind =
      kind === 'mcp-backends' ? 'mcp-routes' : kind === 'backends' ? 'http-routes' : undefined;
    navigate('/routes' + namespaceSearch(namespace, { kind: routeKind, backend }));
  };
  const label = pageTitles[page];
  const busy = opening || deleting;
  const hasFilters = Boolean(query.q || query.gateway || query.backend);
  const detailView = detail && (
    <ResourceDetailDrawer
      key={detail.resource.name}
      namespace={namespace}
      kind={kind}
      resource={detail.resource}
      initialTab={detail.tab}
      notice={isAIRoute ? notice : undefined}
      onDismissNotice={clearNotice}
      onClose={closeDetail}
      onEdit={() => {
        closeDetail();
        setEditor({ observed: detail.resource, fromDetail: isAIRoute });
      }}
      onPermissionsSaved={(resource) => {
        setDetail((current) =>
          current?.resource.name === resource.name ? { ...current, resource } : current,
        );
        showSuccess('已保存访问权限');
        void queryClient.invalidateQueries({ queryKey: resourceKey(namespace, kind) });
      }}
      onViewGatewayRoutes={kind === 'gateways' ? goGatewayRoutes : undefined}
      onViewServiceRoutes={goServiceRoutes}
    />
  );

  if (isAIRoute && detailView) return detailView;

  return (
    <div className="list-page">
      <ResourceHeader
        kind={kind}
        kinds={kinds}
        label={label}
        busy={busy}
        notice={notice}
        changeKind={changeKind}
        onCreate={() => {
          setDetail(undefined);
          setEditor({});
        }}
        onDismissNotice={clearNotice}
      />

      <section
        className="collection-body"
        id="resource-panel"
        role="tabpanel"
        aria-label={labels[kind]}
      >
        <ResourceToolbar
          namespace={namespace}
          kind={kind}
          routeFilters={page === 'routes'}
          label={label}
          draft={draft}
          onDraftChange={setDraft}
          onApply={apply}
          onReset={reset}
          onRefresh={() => {
            clearNotice();
            void result.refetch();
          }}
          busy={busy}
          fetching={result.isFetching}
          syncing={false}
        />
        <ResourceTable
          kind={kind}
          data={result.data}
          error={result.error}
          fetching={result.isFetching}
          query={query}
          hasFilters={hasFilters}
          busy={busy}
          syncing={false}
          onQueryChange={setQuery}
          onOpen={(name, action) => void openResource(name, action)}
          onCreate={() => setEditor({})}
          onRefresh={() => void result.refetch()}
          onDelete={(resource) => {
            setDeleteError('');
            setCandidate(resource);
          }}
          goGatewayRoutes={goGatewayRoutes}
          goServiceRoutes={goServiceRoutes}
        />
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
