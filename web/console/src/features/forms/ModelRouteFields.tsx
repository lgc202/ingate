import { useEffect, useRef, useState } from 'react';
import { Plus, Trash2 } from 'lucide-react';
import {
  discoverAIBackendModels,
  listModelRoutes,
  type DiscoveredModel,
} from '../../api/resources';
import { errorMessage } from '../../api/client';
import { Section } from '../../components/ui';
import { ModelCombobox } from '../../components/ModelCombobox';
import { ResourcePicker, type CreateResource } from '../../components/ResourcePicker';
import { ParentsFields } from './ParentsFields';
import { ModelRouteAccess } from '../ModelRouteAccess';
import {
  findModelRouteConflicts,
  modelRowsToRules,
  rulesToModelRows,
  type FlatModelRow,
} from '../../domain/modelRows';
import {
  isModelRouteAuthRequired,
  title,
  type ModelRoute,
  type Spec,
} from '../../domain/resources';

interface DiscoveryState {
  loading: boolean;
  models?: DiscoveredModel[];
  error?: string;
}

export function ModelRouteFields({
  namespace,
  value,
  savedRoute,
  onChange,
  onCreate,
  onGrantEditingChange,
}: {
  namespace: string;
  value: Spec<ModelRoute>;
  savedRoute?: ModelRoute;
  onChange: (value: Spec<ModelRoute>) => void;
  onCreate?: CreateResource;
  onGrantEditingChange: (editing: boolean) => void;
}) {
  const [rows, setRows] = useState<FlatModelRow[]>(() => rulesToModelRows(value.rules ?? []));
  const [discoveries, setDiscoveries] = useState<Record<string, DiscoveryState>>({});
  const [routes, setRoutes] = useState<ModelRoute[]>([]);
  const [routeCheckFailed, setRouteCheckFailed] = useState(false);
  const requestedBackends = useRef(new Set<string>());
  const draft = { ...value, namespace, name: savedRoute?.name };
  const requireAuth = isModelRouteAuthRequired(value);
  const authHint = requireAuth
    ? isModelRouteAuthRequired(savedRoute)
      ? '仅允许已授权的调用方使用有效密钥访问。'
      : '保存后，仅允许已授权的调用方使用有效密钥访问。'
    : '公开访问。开启后可指定允许访问的调用方。';
  const conflicts = findModelRouteConflicts(draft, routes);

  useEffect(() => {
    const controller = new AbortController();
    listModelRoutes(namespace, controller.signal).then(
      (list) => {
        if (!controller.signal.aborted) setRoutes(list);
      },
      () => {
        if (!controller.signal.aborted) setRouteCheckFailed(true);
      },
    );

    return () => controller.abort();
  }, [namespace]);

  const commitRows = (nextRows: FlatModelRow[]) => {
    setRows(nextRows);
    onChange({
      ...value,
      rules: modelRowsToRules(nextRows),
    });
  };

  const updateRow = (index: number, patch: Partial<FlatModelRow>) => {
    commitRows(rows.map((row, current) => (current === index ? { ...row, ...patch } : row)));
  };

  const discover = async (backendName: string) => {
    if (!backendName) return;
    requestedBackends.current.add(backendName);
    setDiscoveries((prev) => ({
      ...prev,
      [backendName]: { ...prev[backendName], loading: true, error: undefined },
    }));
    try {
      const models = await discoverAIBackendModels(namespace, backendName);
      setDiscoveries((prev) => ({
        ...prev,
        [backendName]: { loading: false, models },
      }));
    } catch (cause) {
      setDiscoveries((prev) => ({
        ...prev,
        [backendName]: {
          loading: false,
          models: prev[backendName]?.models,
          error: errorMessage(cause),
        },
      }));
    }
  };

  const backendKey = [...new Set(rows.map((row) => row.backendName).filter(Boolean))].join(',');
  useEffect(() => {
    for (const name of backendKey.split(',').filter(Boolean)) {
      if (!requestedBackends.current.has(name)) {
        void discover(name);
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [namespace, backendKey]);

  return (
    <>
      <ParentsFields
        onCreate={onCreate}
        namespace={namespace}
        parents={value.parentRefs ?? []}
        onChange={(parentRefs) => onChange({ ...value, parentRefs })}
      />

      <Section title="访问权限">
        <div className="setting-toggle-row">
          <div className="setting-toggle-copy">
            <strong>要求调用密钥</strong>
            <span>{authHint}</span>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={requireAuth}
            aria-label="要求调用密钥"
            className={requireAuth ? 'switch on' : 'switch'}
            onClick={() => {
              if (requireAuth) onGrantEditingChange(false);
              onChange({
                ...value,
                authentication: {
                  ...value.authentication,
                  mode: requireAuth ? 'CLIENT_AUTH_MODE_NONE' : 'CLIENT_AUTH_MODE_REQUIRED',
                },
              });
            }}
          >
            <span className="switch-thumb" />
          </button>
        </div>
        {requireAuth && (
          <ModelRouteAccess
            route={draft}
            onEditingChange={onGrantEditingChange}
            onChange={(grants) =>
              onChange({
                ...value,
                authentication: { mode: 'CLIENT_AUTH_MODE_REQUIRED', grants },
              })
            }
          />
        )}
      </Section>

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
        {routeCheckFailed && (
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
            const discovery = row.backendName ? discoveries[row.backendName] : undefined;
            const discoveredModels = discovery?.models ?? [];

            return (
              <div className="model-table-row" key={index}>
                <ModelCombobox
                  label={`对外模型名 ${index + 1}`}
                  value={row.clientModel}
                  placeholder="模型名或 *"
                  models={discoveredModels}
                  loading={discovery?.loading}
                  error={discovery?.error}
                  required
                  onRefresh={row.backendName ? () => void discover(row.backendName) : undefined}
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
                  loading={discovery?.loading}
                  error={discovery?.error}
                  onRefresh={row.backendName ? () => void discover(row.backendName) : undefined}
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
    </>
  );
}
