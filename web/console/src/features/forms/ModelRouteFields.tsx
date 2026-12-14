import { useRowKeys } from './rowKeys';
import { useMemo, useState, type Dispatch, type SetStateAction } from 'react';
import { useQueries, useQuery } from '@tanstack/react-query';
import { Plus, Trash2 } from 'lucide-react';
import { aiBackendModelsQuery, allModelRoutesQuery } from '../../api/resourceQueries';
import { errorMessage } from '../../api/client';
import { Section } from '../../components/ui';
import { ModelCombobox } from '../../components/ModelCombobox';
import { ResourcePicker, type CreateResource } from '../../components/ResourcePicker';
import { ParentsFields } from './ParentsFields';
import { RateLimitFields } from './RateLimitFields';
import {
  findModelRouteConflicts,
  modelRowsToRules,
  rulesToModelRows,
  type FlatModelRow,
} from '../../domain/modelRows';
import { title, type ModelRoute, type Spec } from '../../domain/resources';

export function ModelRouteFields({
  namespace,
  value,
  savedRoute,
  onChange,
  onCreate,
}: {
  namespace: string;
  value: Spec<ModelRoute>;
  savedRoute?: ModelRoute;
  onChange: Dispatch<SetStateAction<Spec<ModelRoute>>>;
  onCreate?: CreateResource;
}) {
  const { keyFor, replace } = useRowKeys();
  const [rows, setRows] = useState<FlatModelRow[]>(() => rulesToModelRows(value.rules ?? []));
  const routesQuery = useQuery(allModelRoutesQuery(namespace));
  const draft = { ...value, namespace, name: savedRoute?.name };
  const conflicts = findModelRouteConflicts(draft, routesQuery.data ?? []);

  const backendNames = useMemo(
    () => [...new Set(rows.map((row) => row.backendName).filter(Boolean))],
    [rows],
  );
  const discoveryResults = useQueries({
    queries: backendNames.map((name) => aiBackendModelsQuery(namespace, name)),
  });
  const discoveryByBackend = new Map(
    backendNames.map((name, index) => [name, discoveryResults[index]] as const),
  );

  const commitRows = (nextRows: FlatModelRow[]) => {
    setRows(nextRows);
    onChange((current) => ({
      ...current,
      rules: modelRowsToRules(nextRows),
    }));
  };

  const updateRow = (index: number, patch: Partial<FlatModelRow>) => {
    commitRows(
      rows.map((row, current) => (current === index ? replace(row, { ...row, ...patch }) : row)),
    );
  };

  return (
    <>
      <ParentsFields
        onCreate={onCreate}
        namespace={namespace}
        parents={value.parentRefs ?? []}
        onChange={(nextParents) =>
          onChange((current) => ({
            ...current,
            parentRefs:
              typeof nextParents === 'function'
                ? nextParents(current.parentRefs ?? [])
                : nextParents,
          }))
        }
      />

      <Section
        title="模型映射"
        action={
          <button
            type="button"
            className="button small"
            onClick={() =>
              commitRows([
                ...rows,
                {
                  clientModel: '',
                  backendName: rows[rows.length - 1]?.backendName ?? '',
                  upstreamModel: '',
                },
              ])
            }
          >
            <Plus />
            添加模型
          </button>
        }
      >
        {conflicts.length > 0 && (
          <div className="notice warning model-route-conflict" role="status">
            <div>
              <ul>
                {conflicts.map(({ route, models }) => (
                  <li key={route.name} title={route.name}>
                    当前入口的对外模型名 <code className="mono">{models.join('、')}</code> 已被「
                    {title(route)}」使用。
                  </li>
                ))}
              </ul>
              <span>请求这些模型时，网关会选先创建的路由。</span>
            </div>
          </div>
        )}
        {routesQuery.isError && (
          <p className="key-scope-hint" role="status">
            暂时无法检查当前入口的对外模型名是否已被其他路由使用。
          </p>
        )}
        <div className="model-table-head">
          <span>对外模型名</span>
          <span>模型服务</span>
          <span>实际模型名</span>
          <span />
        </div>

        <div className="model-table-body">
          {rows.map((row, index) => {
            const discovery = row.backendName ? discoveryByBackend.get(row.backendName) : undefined;
            const discoveredModels = discovery?.data ?? [];
            const discoveryError = discovery?.isError ? errorMessage(discovery.error) : undefined;

            return (
              <div className="model-table-row" key={keyFor(row)}>
                <ModelCombobox
                  label={`对外模型名 ${index + 1}`}
                  value={row.clientModel}
                  placeholder="模型名或 *"
                  models={discoveredModels}
                  loading={discovery?.isFetching}
                  error={discoveryError}
                  required
                  onRefresh={discovery ? () => void discovery.refetch() : undefined}
                  onChange={(nextClient) => updateRow(index, { clientModel: nextClient })}
                />
                <ResourcePicker
                  onCreate={onCreate}
                  namespace={namespace}
                  kind="ai-backends"
                  label={`模型服务 ${index + 1}`}
                  value={row.backendName}
                  onChange={(name) => updateRow(index, { backendName: name })}
                />
                <ModelCombobox
                  label={`实际模型名 ${index + 1}`}
                  value={row.upstreamModel}
                  placeholder="同对外模型"
                  emptyOptionLabel="与对外模型名相同"
                  models={discoveredModels}
                  loading={discovery?.isFetching}
                  error={discoveryError}
                  onRefresh={discovery ? () => void discovery.refetch() : undefined}
                  onChange={(nextUpstream) => updateRow(index, { upstreamModel: nextUpstream })}
                  onSelect={(selectedUpstream) => {
                    const patch: Partial<FlatModelRow> = { upstreamModel: selectedUpstream };
                    // 在空行从下拉点选上游模型时自动回填对外模型名，只需点一次。
                    if (!row.clientModel.trim() && selectedUpstream) {
                      patch.clientModel = selectedUpstream;
                    }
                    updateRow(index, patch);
                  }}
                />
                <button
                  type="button"
                  className="icon-button"
                  aria-label={`删除模型行 ${index + 1}`}
                  disabled={rows.length <= 1}
                  onClick={() => commitRows(rows.filter((_, current) => current !== index))}
                >
                  <Trash2 />
                </button>
              </div>
            );
          })}
        </div>

        <p className="model-table-hint">
          对外模型名填 <code className="mono">*</code>{' '}
          可匹配全部模型；实际模型名留空时，将请求中的对外模型名原样转发给服务。
        </p>
      </Section>

      <RateLimitFields
        allowTokens
        rateLimit={value.rateLimit}
        onChange={(rateLimit) => onChange((current) => ({ ...current, rateLimit }))}
      />
    </>
  );
}
