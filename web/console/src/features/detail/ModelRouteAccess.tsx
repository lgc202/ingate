import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { errorMessage } from '../../api/client';
import { consumersListQuery } from '../../api/securityQueries';
import { ResourceSelect } from '../../components/ResourceSelect';
import { Field } from '../../components/ui';
import {
  extractRouteModels,
  modelRouteMatchesAll,
  title,
  type ModelRoute,
  type ModelRouteGrant,
} from '../../domain/resources';

const maxGrants = 128;

interface GrantDraft {
  consumerName: string;
  originalConsumer?: string;
  allModels: boolean;
  models: string[];
  extraModels: string;
}

export function ModelRouteAccess({
  route,
  onSave,
}: {
  route: Pick<ModelRoute, 'namespace' | 'rules' | 'authentication'>;
  onSave: (grants: ModelRouteGrant[]) => Promise<boolean>;
}) {
  const [draft, setDraft] = useState<GrantDraft>();
  const grants = route.authentication?.grants ?? [];
  const grantLimitReached = grants.length >= maxGrants;
  const loadConsumers = grants.length > 0 || draft !== undefined;
  const consumersQuery = useQuery(consumersListQuery(route.namespace, loadConsumers));

  const consumers = consumersQuery.data ?? [];
  const consumersByName = new Map(consumers.map((consumer) => [consumer.name, consumer]));
  const modelOptions = extractRouteModels(route);
  const matchesAll = modelRouteMatchesAll(route);
  const openGrant = (grant?: ModelRouteGrant) => {
    const models = grant?.models ?? [];
    setDraft({
      consumerName: grant?.consumerName ?? '',
      originalConsumer: grant?.consumerName,
      allModels: Boolean(grant && !models.length),
      models: models.filter((model) => modelOptions.includes(model) || !matchesAll),
      extraModels: matchesAll
        ? models.filter((model) => !modelOptions.includes(model)).join('\n')
        : '',
    });
  };

  const extraModels =
    draft?.extraModels
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean) ?? [];
  const selectedModels = [...new Set([...(draft?.models ?? []), ...extraModels])];
  const tooManyModels = selectedModels.length > 128;
  const selectedModelsValid = selectedModels.length > 0 && !tooManyModels;
  const saveGrant = async () => {
    if (!draft?.consumerName || (!draft.allModels && !selectedModelsValid)) return;
    const models = draft.allModels ? [] : selectedModels;
    const grant = { consumerName: draft.consumerName, models };
    const saved = await onSave(
      draft.originalConsumer
        ? grants.map((current) =>
            current.consumerName === draft.originalConsumer ? grant : current,
          )
        : [...grants, grant],
    );
    if (saved) setDraft(undefined);
  };

  return (
    <div className="route-access">
      <div className="drawer-section-head">
        <strong>已授权的调用方</strong>
        {!draft &&
          (grantLimitReached ? (
            <span className="muted">已达 {maxGrants} 个调用方上限</span>
          ) : (
            <button type="button" className="button small primary" onClick={() => openGrant()}>
              添加授权
            </button>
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
            const consumer = consumersByName.get(grant.consumerName);
            return (
              <li key={grant.consumerName}>
                <strong>{consumer ? title(consumer) : grant.consumerName}</strong>
                <span>{grant.models?.length ? grant.models.join('、') : '此路由的全部模型'}</span>
                {!draft && (
                  <div className="route-access-actions">
                    <button type="button" className="text-button" onClick={() => openGrant(grant)}>
                      编辑
                    </button>
                    <button
                      type="button"
                      className="text-button danger"
                      onClick={() =>
                        void onSave(
                          grants.filter((item) => item.consumerName !== grant.consumerName),
                        )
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
          {draft.originalConsumer ? (
            <strong>
              {consumersByName.get(draft.consumerName)?.displayName || draft.consumerName}
            </strong>
          ) : (
            <Field label="调用方">
              <ResourceSelect
                label="调用方"
                value={draft.consumerName}
                options={consumers
                  .filter(
                    (consumer) => !grants.some((grant) => grant.consumerName === consumer.name),
                  )
                  .map((consumer) => ({
                    value: consumer.name,
                    label: title(consumer),
                    detail: consumer.name,
                  }))}
                loading={consumersQuery.isPending}
                onChange={(consumerName) => setDraft({ ...draft, consumerName })}
                searchPlaceholder="搜索调用方"
              />
            </Field>
          )}
          <Field label="模型范围">
            <select
              aria-label="模型授权范围"
              value={draft.allModels ? 'all' : 'models'}
              onChange={(event) => setDraft({ ...draft, allModels: event.target.value === 'all' })}
            >
              <option value="all">全部模型</option>
              <option value="models">指定模型</option>
            </select>
          </Field>
          {!draft.allModels && (
            <Field label="允许调用的模型">
              <div className="model-checklist">
                {[...new Set([...modelOptions, ...draft.models])].map((model) => (
                  <label className="model-check-item" key={model}>
                    <input
                      type="checkbox"
                      checked={draft.models.includes(model)}
                      onChange={(event) =>
                        setDraft({
                          ...draft,
                          models: event.target.checked
                            ? [...draft.models, model]
                            : draft.models.filter((item) => item !== model),
                        })
                      }
                    />
                    <span className="mono">{model}</span>
                  </label>
                ))}
                {matchesAll && (
                  <textarea
                    aria-label="补充对外模型名"
                    placeholder="补充对外模型名，每行一个"
                    value={draft.extraModels}
                    onChange={(event) => setDraft({ ...draft, extraModels: event.target.value })}
                  />
                )}
              </div>
              {tooManyModels && (
                <p className="notice error" role="alert">
                  最多只能授权 128 个模型，当前已选 {selectedModels.length} 个。
                </p>
              )}
            </Field>
          )}
          <div className="route-access-actions">
            <button type="button" className="button small" onClick={() => setDraft(undefined)}>
              取消
            </button>
            <button
              type="button"
              className="button small primary"
              disabled={!draft.consumerName || (!draft.allModels && !selectedModelsValid)}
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
