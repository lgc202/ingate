import { useState } from 'react';
import { useQueries, useQuery } from '@tanstack/react-query';
import { errorMessage } from '../../api/client';
import { mcpBackendToolsQuery } from '../../api/resourceQueries';
import { consumersListQuery } from '../../api/securityQueries';
import { ResourceSelect } from '../../components/ResourceSelect';
import { Field } from '../../components/ui';
import { exposedMCPToolName, isMCPToolName } from '../../domain/mcpRoute';
import { title, type MCPRouteGrant, type MCPTarget } from '../../domain/resources';
import { MCPToolPicker } from '../forms/MCPToolPicker';

const maxGrants = 128;

interface GrantDraft {
  consumer: string;
  scope: 'all' | 'tools';
  tools: string[];
}

function exposedCatalog(toolPrefix: string, names: string[]) {
  return names
    .filter(isMCPToolName)
    .map((tool) => exposedMCPToolName(toolPrefix, tool))
    .filter(isMCPToolName);
}

export function MCPRouteAccess({
  namespace,
  targets,
  grants,
  onSave,
}: {
  namespace: string;
  targets: MCPTarget[];
  grants: MCPRouteGrant[];
  onSave: (grants: MCPRouteGrant[]) => Promise<boolean>;
}) {
  const [draft, setDraft] = useState<GrantDraft>();
  const hasRoom = grants.length < maxGrants;
  const loadConsumers = grants.length > 0 || draft !== undefined;
  const consumersQuery = useQuery(consumersListQuery(namespace, loadConsumers));

  const canLoadCatalog = targets.some(({ backend }) => Boolean(backend));
  const canRefreshCatalog = targets.some(({ backend, tools }) => backend && !tools?.length);
  const shouldDiscover = Boolean(draft?.consumer) && draft?.scope === 'tools' && canLoadCatalog;

  const toolQueries = useQueries({
    queries: targets.map(({ backend, toolPrefix, tools }) => ({
      ...mcpBackendToolsQuery(namespace, backend),
      enabled: shouldDiscover && Boolean(backend) && Boolean(toolPrefix) && !tools?.length,
    })),
  });

  const catalogNames: string[] = [];
  const catalogErrors: string[] = [];
  let catalogLoading = false;

  if (shouldDiscover) {
    targets.forEach(({ backend, toolPrefix, tools }, index) => {
      if (!toolPrefix) {
        catalogErrors.push('请先为此 MCP 服务配置工具前缀。');
        return;
      }
      if (tools?.length || !backend) {
        catalogNames.push(...exposedCatalog(toolPrefix, tools ?? []));
        return;
      }
      const query = toolQueries[index];
      if (query.isFetching) catalogLoading = true;
      if (query.data) catalogNames.push(...exposedCatalog(toolPrefix, query.data));
      if (query.isError) {
        catalogErrors.push(`无法发现 MCP 服务 ${backend} 的工具。${errorMessage(query.error)}`);
      }
    });
  }

  const refreshCatalog = () => {
    targets.forEach(({ backend, toolPrefix, tools }, index) => {
      if (backend && toolPrefix && !tools?.length) {
        void toolQueries[index]?.refetch();
      }
    });
  };

  const consumers = consumersQuery.data ?? [];
  const consumersByName = new Map(consumers.map((consumer) => [consumer.name, consumer]));
  const authorized = new Set(grants.map((grant) => grant.consumer));
  const options = consumers
    .filter((consumer) => !authorized.has(consumer.name))
    .map((consumer) => ({ value: consumer.name, label: title(consumer), detail: consumer.name }));

  function editGrant(grant?: MCPRouteGrant) {
    setDraft({
      consumer: grant?.consumer ?? '',
      scope: grant && !grant.tools?.length ? 'all' : 'tools',
      tools: grant?.tools ?? [],
    });
  }

  async function saveGrant() {
    if (!draft?.consumer || (draft.scope === 'tools' && !draft.tools.length)) return;

    const grant = {
      consumer: draft.consumer,
      tools: draft.scope === 'tools' ? draft.tools : [],
    };
    const saved = await onSave(
      authorized.has(grant.consumer)
        ? grants.map((current) => (current.consumer === grant.consumer ? grant : current))
        : [...grants, grant],
    );
    if (saved) setDraft(undefined);
  }

  return (
    <div className="route-access">
      <div className="drawer-section-head">
        <strong>已授权的调用方</strong>
        {!draft &&
          (hasRoom ? (
            <button type="button" className="button small primary" onClick={() => editGrant()}>
              添加授权
            </button>
          ) : (
            <span className="muted">已达 {maxGrants} 个调用方上限</span>
          ))}
      </div>
      {consumersQuery.isError && (
        <div className="drawer-section-head">
          <span role="alert">加载调用方失败。{errorMessage(consumersQuery.error)}</span>
          <button
            type="button"
            className="text-button"
            onClick={() => void consumersQuery.refetch()}
          >
            重试
          </button>
        </div>
      )}
      {grants.length === 0 ? (
        <p>暂无授权。此路由会拒绝所有调用方。</p>
      ) : (
        <ul className="route-access-grants">
          {grants.map((grant) => {
            const { consumer: consumerID, tools } = grant;
            const consumer = consumersByName.get(consumerID);
            const name = consumer ? title(consumer) : consumerID;
            return (
              <li key={consumerID}>
                <strong>{name}</strong>
                <span>{tools?.length ? tools.join('、') : '整条路由'}</span>
                {!draft && (
                  <div className="route-access-actions">
                    <button type="button" className="text-button" onClick={() => editGrant(grant)}>
                      编辑
                    </button>
                    <button
                      type="button"
                      className="text-button danger"
                      aria-label={`移除 ${name} 的授权`}
                      onClick={() =>
                        void onSave(grants.filter((item) => item.consumer !== consumerID))
                      }
                    >
                      移除
                    </button>
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}
      {draft && (
        <>
          {authorized.has(draft.consumer) ? (
            <strong>{consumersByName.get(draft.consumer)?.displayName || draft.consumer}</strong>
          ) : (
            <Field label="调用方">
              <ResourceSelect
                label="调用方"
                value={draft.consumer}
                options={options}
                loading={consumersQuery.isPending}
                clearable={false}
                onChange={(consumer) => setDraft({ ...draft, consumer })}
                searchPlaceholder="搜索调用方"
              />
            </Field>
          )}
          <Field label="授权范围">
            <select
              aria-label="授权范围"
              value={draft.scope}
              onChange={(event) =>
                setDraft({ ...draft, scope: event.target.value as GrantDraft['scope'] })
              }
            >
              <option value="all">整条路由</option>
              <option value="tools">指定工具</option>
            </select>
          </Field>
          {draft.consumer && draft.scope === 'tools' && (
            <MCPToolPicker
              names={catalogNames}
              selected={draft.tools}
              loading={catalogLoading}
              errors={catalogErrors}
              canLoad={canLoadCatalog}
              emptyMessage="此路由未关联 MCP 服务。"
              onRefresh={canRefreshCatalog ? refreshCatalog : undefined}
              onChange={(tools) => setDraft({ ...draft, tools })}
            />
          )}
          <div className="route-access-actions">
            <button type="button" className="button small" onClick={() => setDraft(undefined)}>
              取消
            </button>
            <button
              type="button"
              className="button small primary"
              disabled={!draft.consumer || (draft.scope === 'tools' && !draft.tools.length)}
              onClick={() => void saveGrant()}
            >
              保存授权
            </button>
          </div>
        </>
      )}
    </div>
  );
}
