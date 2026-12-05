import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useLocation, useNavigate, useSearchParams } from 'react-router-dom';
import { Plus, RefreshCw } from 'lucide-react';
import { waitForProjection, type SavedChange } from '../api/projection';
import { useResourcePage } from '../api/useResource';
import { deleteResource, type ListQuery } from '../api/resources';
import { errorMessage } from '../api/client';
import {
  detailRoute,
  editRoute,
  labels,
  shortTabLabels,
  title,
  type Kind,
  type AnyResource,
} from '../domain/resources';
import { Confirm, InsetField, StatePanel, Tabs } from '../components/ui';
import { RowActions } from '../components/RowActions';
import { ResourcePicker } from '../components/ResourcePicker';
import { ResourceCells } from './ResourceCells';

const pageLabels = { gateways: '网关', routes: '路由', services: '服务' };
const pageKinds: Record<keyof typeof pageLabels, Kind[]> = {
  gateways: ['gateways'],
  routes: ['model-routes', 'http-routes', 'mcp-routes'],
  services: ['ai-backends', 'backends'],
};

interface ListNavigationState {
  change?: SavedChange;
  notice?: string;
}

export function ResourcePage({
  namespace,
  page,
}: {
  namespace: string;
  page: keyof typeof pageLabels;
}) {
  const navigate = useNavigate();
  const location = useLocation();
  const [params, setParams] = useSearchParams();
  const kinds = pageKinds[page];
  const paramKind = params.get('kind') as Kind | null;
  const kind: Kind = paramKind && kinds.includes(paramKind) ? paramKind : kinds[0];

  const [draft, setDraft] = useState({ displayName: '', gatewayName: '' });
  const [query, setQuery] = useState<ListQuery>({ pageNum: 1, pageSize: 20 });
  const [revision, setRevision] = useState(0);
  const [notice, setNotice] = useState('');
  const [noticeTone, setNoticeTone] = useState<'success' | 'warning' | 'error'>('success');
  const [syncing, setSyncing] = useState(false);
  const [candidate, setCandidate] = useState<AnyResource>();
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState('');
  const projectionRequest = useRef<AbortController | undefined>(undefined);
  const result = useResourcePage(namespace, kind, query, revision);
  const label = pageLabels[page];

  useEffect(
    () => () => {
      projectionRequest.current?.abort();
    },
    [],
  );

  useEffect(() => {
    const state = (location.state ?? undefined) as ListNavigationState | undefined;
    if (!state?.change && !state?.notice) return;
    navigate(location.pathname + location.search, { replace: true, state: null });
    if (state.change) {
      void refreshAfterChange(state.change, state.notice || '操作已保存');
    } else if (state.notice) {
      setNoticeTone('success');
      setNotice(state.notice);
    }
  }, [location.state]);

  useEffect(() => {
    if (!notice || noticeTone !== 'success' || syncing) return;
    const timer = setTimeout(() => setNotice(''), 5000);
    return () => clearTimeout(timer);
  }, [notice, noticeTone, syncing]);

  const refreshAfterChange = async (change: SavedChange, message: string) => {
    projectionRequest.current?.abort();
    const controller = new AbortController();
    projectionRequest.current = controller;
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
    } catch (cause) {
      if (controller.signal.aborted) return;
      setNoticeTone('warning');
      setNotice(message + '，列表刷新失败：' + errorMessage(cause));
    } finally {
      if (!controller.signal.aborted) {
        setSyncing(false);
        setRevision((value) => value + 1);
      }
    }
  };

  const apply = (event: FormEvent) => {
    event.preventDefault();
    setQuery({
      ...query,
      pageNum: 1,
      displayName: draft.displayName.trim(),
      gatewayName: page === 'routes' ? draft.gatewayName : undefined,
    });
    setRevision((value) => value + 1);
  };

  const changeKind = (next: Kind) => {
    if (next === kind) return;
    projectionRequest.current?.abort();
    setSyncing(false);
    setNotice('');
    setQuery({ pageNum: 1, pageSize: query.pageSize });
    setDraft({ displayName: '', gatewayName: '' });
    const nextParams = new URLSearchParams(params);
    nextParams.set('namespace', namespace);
    nextParams.set('kind', next);
    setParams(nextParams);
  };

  const remove = async () => {
    if (deleting || !candidate) return;
    setDeleting(true);
    setDeleteError('');
    try {
      await deleteResource(namespace, kind, candidate.name);
      const deleted = candidate.name;
      const targetTitle = title(candidate);
      setCandidate(undefined);
      if (result.page?.items.length === 1 && query.pageNum > 1) {
        setQuery((current) => ({ ...current, pageNum: current.pageNum - 1 }));
      }
      void refreshAfterChange({ deleted }, '已删除「' + targetTitle + '」');
    } catch (error) {
      setDeleteError(errorMessage(error));
    } finally {
      setDeleting(false);
    }
  };

  const columns =
    page === 'gateways'
      ? ['网关名称', '监听入口', '主机名', '创建时间']
      : page === 'services'
        ? ['服务名称', kind === 'backends' ? '服务地址' : '后端服务', '连接 / 协议', '创建时间']
        : kind === 'model-routes'
          ? ['路由名称', '入口网关', '模型匹配', '转发目标', '创建时间']
          : kind === 'http-routes'
            ? ['路由名称', '入口网关', '路径匹配', '后端服务', '创建时间']
            : ['路由名称', '入口网关', '入口路径', '上游 MCP', '创建时间'];

  const createButtonLabel = kind === 'ai-backends' ? '接入模型服务' : '新建' + labels[kind];

  return (
    <div className="list-page">
      <header className="page-heading">
        <h1>{label}</h1>
        <button
          type="button"
          className="button primary"
          disabled={syncing}
          onClick={() => navigate(editRoute(namespace, kind))}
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
        <form className={'filter-bar' + (page === 'routes' ? '' : ' single')} onSubmit={apply}>
          <InsetField label={label + '名称'}>
            <input
              aria-label={label + '名称查询'}
              placeholder={'请输入' + label + '名称'}
              value={draft.displayName}
              onChange={(event) => setDraft({ ...draft, displayName: event.target.value })}
            />
          </InsetField>
          {page === 'routes' && (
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
          )}
          <div className="filter-actions">
            <button
              type="button"
              className="button"
              onClick={() => {
                setDraft({ displayName: '', gatewayName: '' });
                setQuery({ pageNum: 1, pageSize: query.pageSize });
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
              aria-label="刷新列表"
              disabled={result.loading || syncing}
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
              title={
                query.displayName || query.gatewayName ? '没有匹配的资源' : '暂无' + labels[kind]
              }
              action={
                !query.displayName && !query.gatewayName ? (
                  <button
                    type="button"
                    className="button primary"
                    onClick={() => navigate(editRoute(namespace, kind))}
                  >
                    <Plus />
                    {createButtonLabel}
                  </button>
                ) : undefined
              }
            />
          ) : (
            <div
              className={'table-scroll' + (syncing ? ' opening' : '')}
              aria-busy={syncing || result.loading}
            >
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
                        disabled={syncing}
                        onDetail={() => navigate(detailRoute(namespace, kind, resource.name))}
                      />
                      <td>
                        <RowActions
                          disabled={syncing}
                          onDetail={() => navigate(detailRoute(namespace, kind, resource.name))}
                          onEdit={() =>
                            navigate(editRoute(namespace, kind, resource.name), {
                              state: { observed: resource },
                            })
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
          <p className="muted">只删除当前资源，不会自动级联删除其他资源。</p>
        </Confirm>
      )}
    </div>
  );
}
