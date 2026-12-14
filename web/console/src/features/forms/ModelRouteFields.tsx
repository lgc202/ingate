import { useRowKeys } from './rowKeys';
import { useMemo, useState, type Dispatch, type SetStateAction } from 'react';
import { useQueries, useQuery } from '@tanstack/react-query';
import { GitBranchPlus, Plus, Trash2 } from 'lucide-react';
import { aiBackendModelsQuery, allModelRoutesQuery } from '../../api/resourceQueries';
import { errorMessage } from '../../api/client';
import { Section } from '../../components/ui';
import { ModelCombobox } from '../../components/ModelCombobox';
import { ResourcePicker, type CreateResource } from '../../components/ResourcePicker';
import { ParentsFields } from './ParentsFields';
import { RateLimitFields } from './RateLimitFields';
import {
  defaultModelTarget,
  findModelRouteConflicts,
  formatPriorityLabel,
  maxModelBackendRefs,
  modelRowsToRules,
  rulesToModelRows,
  tierWeightPercent,
  type FlatModelRow,
  type ModelRowTarget,
} from '../../domain/modelRows';
import { title, type ModelRoute, type Spec } from '../../domain/resources';

const priorityOptions = [0, 1, 2, 3];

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
    () => [
      ...new Set(
        rows.flatMap((row) => row.targets.map((target) => target.backendName)).filter(Boolean),
      ),
    ],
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

  const updateTarget = (rowIndex: number, targetIndex: number, patch: Partial<ModelRowTarget>) => {
    const row = rows[rowIndex];
    if (!row) return;
    const nextTargets = row.targets.map((target, idx) =>
      idx === targetIndex ? { ...target, ...patch } : target,
    );
    updateRow(rowIndex, { targets: nextTargets });
  };

  const addFallbackTarget = (rowIndex: number) => {
    const row = rows[rowIndex];
    if (!row || row.targets.length >= maxModelBackendRefs) return;
    const nextPriority =
      row.targets.length === 1 ? 1 : (row.targets[row.targets.length - 1]?.priority ?? 1);
    updateRow(rowIndex, {
      targets: [...row.targets, defaultModelTarget('', nextPriority)],
    });
  };

  const removeTarget = (rowIndex: number, targetIndex: number) => {
    const row = rows[rowIndex];
    if (!row || row.targets.length <= 1) return;
    updateRow(rowIndex, {
      targets: row.targets.filter((_, idx) => idx !== targetIndex),
    });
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
            onClick={() => {
              const lastBackend = rows[rows.length - 1]?.targets[0]?.backendName ?? '';
              commitRows([
                ...rows,
                {
                  clientModel: '',
                  targets: [defaultModelTarget(lastBackend)],
                },
              ]);
            }}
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
            const firstTarget = row.targets[0] ?? defaultModelTarget();
            const isMulti = row.targets.length > 1;
            const firstDiscovery = firstTarget.backendName
              ? discoveryByBackend.get(firstTarget.backendName)
              : undefined;
            const firstModels = firstDiscovery?.data ?? [];
            const firstError = firstDiscovery?.isError
              ? errorMessage(firstDiscovery.error)
              : undefined;

            return (
              <div
                className={isMulti ? 'model-rule-group multi' : 'model-rule-group'}
                key={keyFor(row)}
              >
                {!isMulti ? (
                  <div className="model-table-row">
                    <ModelCombobox
                      label={`对外模型名 ${index + 1}`}
                      value={row.clientModel}
                      placeholder="模型名或 *"
                      models={firstModels}
                      loading={firstDiscovery?.isFetching}
                      error={firstError}
                      required
                      onRefresh={firstDiscovery ? () => void firstDiscovery.refetch() : undefined}
                      onChange={(nextClient) => updateRow(index, { clientModel: nextClient })}
                    />
                    <ResourcePicker
                      onCreate={onCreate}
                      namespace={namespace}
                      kind="ai-backends"
                      label={`模型服务 ${index + 1}`}
                      value={firstTarget.backendName}
                      onChange={(name) => updateTarget(index, 0, { backendName: name })}
                    />
                    <ModelCombobox
                      label={`实际模型名 ${index + 1}`}
                      value={firstTarget.upstreamModel}
                      placeholder="同对外模型"
                      emptyOptionLabel="与对外模型名相同"
                      models={firstModels}
                      loading={firstDiscovery?.isFetching}
                      error={firstError}
                      onRefresh={firstDiscovery ? () => void firstDiscovery.refetch() : undefined}
                      onChange={(nextUpstream) =>
                        updateTarget(index, 0, { upstreamModel: nextUpstream })
                      }
                      onSelect={(selectedUpstream) => {
                        const nextTargets = row.targets.map((target, idx) =>
                          idx === 0 ? { ...target, upstreamModel: selectedUpstream } : target,
                        );
                        const patch: Partial<FlatModelRow> = { targets: nextTargets };
                        if (!row.clientModel.trim() && selectedUpstream) {
                          patch.clientModel = selectedUpstream;
                        }
                        updateRow(index, patch);
                      }}
                    />
                    <div className="model-row-actions">
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={`添加分流或备用上游 ${index + 1}`}
                        title="添加分流 / 备用上游"
                        onClick={() => addFallbackTarget(index)}
                      >
                        <GitBranchPlus />
                      </button>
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
                  </div>
                ) : (
                  <>
                    <div className="model-group-head">
                      <ModelCombobox
                        label={`对外模型名 ${index + 1}`}
                        value={row.clientModel}
                        placeholder="模型名或 *"
                        models={firstModels}
                        loading={firstDiscovery?.isFetching}
                        error={firstError}
                        required
                        onRefresh={firstDiscovery ? () => void firstDiscovery.refetch() : undefined}
                        onChange={(nextClient) => updateRow(index, { clientModel: nextClient })}
                      />
                      <div className="model-row-actions">
                        <button
                          type="button"
                          className="button small"
                          disabled={row.targets.length >= maxModelBackendRefs}
                          onClick={() => addFallbackTarget(index)}
                        >
                          <Plus />
                          添加上游
                        </button>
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
                    </div>

                    <div className="model-targets-list">
                      {row.targets.map((target, targetIndex) => {
                        const discovery = target.backendName
                          ? discoveryByBackend.get(target.backendName)
                          : undefined;
                        const discoveredModels = discovery?.data ?? [];
                        const discoveryError = discovery?.isError
                          ? errorMessage(discovery.error)
                          : undefined;
                        const percent = tierWeightPercent(row.targets, targetIndex);
                        const choices = priorityOptions.includes(target.priority)
                          ? priorityOptions
                          : [...priorityOptions, target.priority].sort((a, b) => a - b);

                        return (
                          <div className="model-target-row" key={targetIndex}>
                            <ResourcePicker
                              onCreate={onCreate}
                              namespace={namespace}
                              kind="ai-backends"
                              label={`模型 ${index + 1} 上游服务 ${targetIndex + 1}`}
                              value={target.backendName}
                              onChange={(name) =>
                                updateTarget(index, targetIndex, { backendName: name })
                              }
                            />
                            <ModelCombobox
                              label={`模型 ${index + 1} 实际模型名 ${targetIndex + 1}`}
                              value={target.upstreamModel}
                              placeholder="同对外模型"
                              emptyOptionLabel="与对外模型名相同"
                              models={discoveredModels}
                              loading={discovery?.isFetching}
                              error={discoveryError}
                              onRefresh={discovery ? () => void discovery.refetch() : undefined}
                              onChange={(nextUpstream) =>
                                updateTarget(index, targetIndex, { upstreamModel: nextUpstream })
                              }
                            />
                            <select
                              aria-label={`模型 ${index + 1} 上游 ${targetIndex + 1} 优先级`}
                              value={target.priority}
                              onChange={(event) =>
                                updateTarget(index, targetIndex, {
                                  priority: Number(event.target.value),
                                })
                              }
                            >
                              {choices.map((level) => (
                                <option key={level} value={level}>
                                  {formatPriorityLabel(level)}
                                </option>
                              ))}
                            </select>
                            <div className="model-target-weight">
                              <input
                                type="number"
                                min={1}
                                max={1000}
                                aria-label={`模型 ${index + 1} 上游 ${targetIndex + 1} 权重`}
                                value={target.weight}
                                onChange={(event) =>
                                  updateTarget(index, targetIndex, {
                                    weight: Math.max(1, Number(event.target.value) || 1),
                                  })
                                }
                              />
                              {percent !== undefined && <span className="muted">{percent}%</span>}
                            </div>
                            <button
                              type="button"
                              className="icon-button"
                              aria-label={`移除模型 ${index + 1} 上游 ${targetIndex + 1}`}
                              disabled={row.targets.length <= 1}
                              onClick={() => removeTarget(index, targetIndex)}
                            >
                              <Trash2 />
                            </button>
                          </div>
                        );
                      })}
                    </div>
                  </>
                )}
              </div>
            );
          })}
        </div>

        <p className="model-table-hint">
          对外模型名填 <code className="mono">*</code> 可匹配全部模型；同优先级按权重分流，主层遇到
          429 / 5xx / 超时自动降级到备用优先级。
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
