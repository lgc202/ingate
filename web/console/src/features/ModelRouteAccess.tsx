import { useEffect, useState } from 'react';
import { errorMessage } from '../api/client';
import { listConsumers } from '../api/security';
import { ResourceSelect } from '../components/ResourceSelect';
import { Field } from '../components/ui';
import {
  extractRouteModels,
  modelRouteMatchesAll,
  title,
  type ModelRoute,
  type ModelRouteGrant,
} from '../domain/resources';
import type { Consumer } from '../domain/security';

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
  onChange,
  onEditingChange,
}: {
  route: Pick<ModelRoute, 'namespace' | 'rules' | 'authentication'>;
  onChange?: (grants: ModelRouteGrant[]) => void;
  onEditingChange?: (editing: boolean) => void;
}) {
  const [result, setResult] = useState<{ consumers: Consumer[] } | { error: string }>();
  const [revision, setRevision] = useState(0);
  const [draft, setDraft] = useState<GrantDraft>();
  const grants = route.authentication?.grants ?? [];
  const grantLimitReached = grants.length >= maxGrants;
  const loadConsumers = grants.length > 0 || draft !== undefined;

  useEffect(() => {
    if (!loadConsumers) return;
    const controller = new AbortController();
    listConsumers(route.namespace, controller.signal).then(
      (consumers) => {
        if (!controller.signal.aborted) setResult({ consumers });
      },
      (cause) => {
        if (!controller.signal.aborted) setResult({ error: errorMessage(cause) });
      },
    );
    return () => controller.abort();
  }, [loadConsumers, route.namespace, revision]);

  const consumers = result && 'consumers' in result ? result.consumers : [];
  const consumersByName = new Map(consumers.map((consumer) => [consumer.name, consumer]));
  const modelOptions = extractRouteModels(route);
  const matchesAll = modelRouteMatchesAll(route);
  const openGrant = (grant?: ModelRouteGrant) => {
    onEditingChange?.(true);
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

  const closeGrant = () => {
    setDraft(undefined);
    onEditingChange?.(false);
  };

  const extraModels = draft?.extraModels.split('\n').filter((model) => model.trim() !== '') ?? [];
  const selectedModels = [...new Set([...(draft?.models ?? []), ...extraModels])];
  const selectedModelsValid = selectedModels.length > 0 && selectedModels.length <= 128;
  const applyGrant = () => {
    if (!draft?.consumerName || !onChange || (!draft.allModels && !selectedModelsValid)) return;
    const models = draft.allModels ? [] : selectedModels;
    const grant = { consumerName: draft.consumerName, models };
    onChange(
      draft.originalConsumer
        ? grants.map((current) =>
            current.consumerName === draft.originalConsumer ? grant : current,
          )
        : [...grants, grant],
    );
    closeGrant();
  };

  return (
    <div className="model-access">
      <div className="drawer-section-head">
        <strong>已授权的调用方</strong>
        {onChange &&
          !draft &&
          (grantLimitReached ? (
            <span className="muted">已达 {maxGrants} 个调用方上限</span>
          ) : (
            <button type="button" className="button small" onClick={() => openGrant()}>
              添加授权
            </button>
          ))}
      </div>
      {result && 'error' in result && (
        <div className="drawer-section-head">
          <span role="alert">加载调用方失败。{result.error}</span>
          <button type="button" className="text-button" onClick={() => setRevision(revision + 1)}>
            重试
          </button>
        </div>
      )}
      {grants.length === 0 ? (
        <p>暂无授权。此路由会拒绝未获授权的请求。</p>
      ) : (
        <ul className="model-access-grants">
          {grants.map((grant) => {
            const consumer = consumersByName.get(grant.consumerName);
            return (
              <li key={grant.consumerName}>
                <strong>{consumer ? title(consumer) : grant.consumerName}</strong>
                <span>{grant.models?.length ? grant.models.join('、') : '此路由的全部模型'}</span>
                {onChange && !draft && (
                  <div className="model-access-actions">
                    <button type="button" className="text-button" onClick={() => openGrant(grant)}>
                      编辑
                    </button>
                    <button
                      type="button"
                      className="text-button danger"
                      onClick={() =>
                        onChange(grants.filter((item) => item.consumerName !== grant.consumerName))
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
          {!draft.originalConsumer && (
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
                loading={!result}
                onChange={(consumerName) => setDraft({ ...draft, consumerName })}
                searchPlaceholder="搜索调用方"
              />
            </Field>
          )}
          <label className="model-check-item">
            <input
              type="checkbox"
              checked={draft.allModels}
              onChange={(event) => setDraft({ ...draft, allModels: event.target.checked })}
            />
            <span>允许调用此路由的全部模型</span>
          </label>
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
            </Field>
          )}
          <div className="model-access-actions">
            <span className="muted">结束授权编辑后可保存路由。</span>
            <button type="button" className="button small" onClick={closeGrant}>
              取消
            </button>
            <button
              type="button"
              className="button small"
              disabled={!draft.consumerName || (!draft.allModels && !selectedModelsValid)}
              onClick={applyGrant}
            >
              {draft.originalConsumer ? '应用更改' : '加入授权'}
            </button>
          </div>
        </>
      )}
    </div>
  );
}
