import { Plus } from 'lucide-react';
import { type ListQuery } from '../../api/resources';
import { errorMessage } from '../../api/client';
import { labels, type AnyResource, type Gateway, type Kind } from '../../domain/resources';
import { StatePanel } from '../../components/ui';
import { RowActions } from '../../components/RowActions';
import { ResourceCells } from '../ResourceCells';
import type { Page as ResourceList } from '../../api/resources';
const columnsByKind: Record<Kind, string[]> = {
  gateways: ['名称', '监听端口', '域名', '挂载路由', '创建时间'],
  backends: ['名称', '服务地址', '连接方式', '关联路由', '创建时间'],
  'ai-backends': ['名称', '服务地址', '服务凭据', '关联路由', '创建时间'],
  'mcp-backends': ['名称', '服务地址', '服务凭据', '关联路由', '创建时间'],
  'http-routes': ['名称', '入口网关', '请求匹配', '后端服务', '创建时间'],
  'model-routes': ['名称', '入口网关', '模型映射', '模型服务', '访问权限', '创建时间'],
  'mcp-routes': ['名称', '入口网关', '入口路径', 'MCP 服务', '访问权限', '创建时间'],
};

export function ResourceTable({
  kind,
  data,
  error,
  fetching,
  query,
  hasFilters,
  busy,
  syncing,
  onQueryChange,
  onOpen,
  onCreate,
  onRefresh,
  onDelete,
  goGatewayRoutes,
  goServiceRoutes,
}: {
  kind: Kind;
  data?: ResourceList<AnyResource>;
  error: unknown;
  fetching: boolean;
  query: ListQuery;
  hasFilters: boolean;
  busy: boolean;
  syncing: boolean;
  onQueryChange: (query: ListQuery) => void;
  onOpen: (name: string, action?: 'edit' | 'overview' | 'access') => void;
  onCreate: () => void;
  onRefresh: () => void;
  onDelete: (resource: AnyResource) => void;
  goGatewayRoutes: (gateway: Gateway) => void;
  goServiceRoutes: (name: string) => void;
}) {
  const columns = columnsByKind[kind];
  const createButtonLabel = '新建' + labels[kind];
  const isAIRoute = kind === 'model-routes' || kind === 'mcp-routes';

  return (
    <>
      {error && data && (
        <div className="notice error" role="alert">
          刷新失败：{errorMessage(error)}
        </div>
      )}

      <div className="table-card">
        {!data && fetching ? (
          <StatePanel title="正在加载…" />
        ) : !data && error ? (
          <StatePanel title="加载失败" message={errorMessage(error)} onRetry={onRefresh} />
        ) : !data?.items.length ? (
          <StatePanel
            title={hasFilters ? '没有匹配的资源' : '暂无' + labels[kind]}
            action={
              !hasFilters ? (
                <button type="button" className="button primary" onClick={onCreate}>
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
                {data.items.map((resource) => (
                  <tr key={resource.name}>
                    <ResourceCells
                      kind={kind}
                      resource={resource}
                      disabled={busy}
                      onDetail={() => onOpen(resource.name)}
                      onViewGatewayRoutes={kind === 'gateways' ? goGatewayRoutes : undefined}
                      onViewServiceRoutes={goServiceRoutes}
                    />
                    <td>
                      <RowActions
                        disabled={busy}
                        onDetail={() => onOpen(resource.name)}
                        onEdit={() => onOpen(resource.name, 'edit')}
                        extra={
                          isAIRoute ? (
                            <button
                              type="button"
                              className="text-button"
                              disabled={busy}
                              onClick={() => onOpen(resource.name, 'access')}
                            >
                              访问权限
                            </button>
                          ) : undefined
                        }
                        onDelete={() => onDelete(resource)}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}

        {data && (
          <footer className="pagination">
            <span>
              共 {data.total} 条{syncing || (fetching && data) ? ' · 正在同步…' : ''}
            </span>
            <div>
              <label>
                每页{' '}
                <select
                  aria-label="每页数量"
                  value={query.pageSize}
                  onChange={(event) =>
                    onQueryChange({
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
                disabled={fetching || query.pageNum === 1}
                onClick={() => onQueryChange({ ...query, pageNum: query.pageNum - 1 })}
              >
                上一页
              </button>
              <span>{query.pageNum}</span>
              <button
                type="button"
                className="button"
                disabled={fetching || query.pageNum * query.pageSize >= data.total}
                onClick={() => onQueryChange({ ...query, pageNum: query.pageNum + 1 })}
              >
                下一页
              </button>
            </div>
          </footer>
        )}
      </div>
    </>
  );
}
