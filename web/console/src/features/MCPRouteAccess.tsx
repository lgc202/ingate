import { useEffect, useState } from 'react';
import { errorMessage } from '../api/client';
import { listConsumers } from '../api/security';
import { ResourceSelect } from '../components/ResourceSelect';
import { Field } from '../components/ui';
import { discoverMCPTools } from '../api/resources';
import { title, type MCPBackendRef, type MCPRouteGrant } from '../domain/resources';
import type { Consumer } from '../domain/security';
import { MCPToolPicker } from './MCPToolPicker';

const maxGrants = 128;
interface GrantDraft {
  consumerName: string;
  scope: 'all' | 'tools';
  tools: string[];
}

interface ToolCatalog {
  key: string;
  names: string[];
  error?: string;
}

export function MCPRouteAccess({
  namespace,
  backend,
  grants,
  onSave,
}: {
  namespace: string;
  backend?: MCPBackendRef;
  grants: MCPRouteGrant[];
  onSave: (grants: MCPRouteGrant[]) => Promise<boolean>;
}) {
  const [consumers, setConsumers] = useState<Consumer[]>();
  const [error, setError] = useState('');
  const [attempt, setAttempt] = useState(0);
  const [draft, setDraft] = useState<GrantDraft>();
  const [catalog, setCatalog] = useState<ToolCatalog>();
  const [catalogAttempt, setCatalogAttempt] = useState(0);
  const hasRoom = grants.length < maxGrants;
  const loadConsumers = grants.length > 0 || draft !== undefined;
  const backendName = backend?.name ?? '';
  const backendPath = backend?.path ?? '/mcp';
  const catalogKey = JSON.stringify([namespace, backendName, backendPath, catalogAttempt]);
  const toolCatalog = catalog?.key === catalogKey ? catalog : undefined;
  const canLoadCatalog = Boolean(
    backendName && backendPath.startsWith('/') && !backendPath.startsWith('//'),
  );
  const loadCatalog =
    !!draft?.consumerName && draft.scope === 'tools' && canLoadCatalog && !toolCatalog;

  useEffect(() => {
    if (!loadConsumers) return;

    const controller = new AbortController();
    void listConsumers(namespace, controller.signal).then(
      (result) => {
        if (!controller.signal.aborted) setConsumers(result);
      },
      (cause) => {
        if (!controller.signal.aborted) setError(errorMessage(cause));
      },
    );

    return () => controller.abort();
  }, [attempt, loadConsumers, namespace]);

  useEffect(() => {
    if (!loadCatalog) return;

    const controller = new AbortController();
    void discoverMCPTools(namespace, backendName, backendPath, controller.signal).then(
      (names) => {
        if (!controller.signal.aborted) setCatalog({ key: catalogKey, names });
      },
      (cause) => {
        if (!controller.signal.aborted) {
          setCatalog({ key: catalogKey, names: [], error: errorMessage(cause) });
        }
      },
    );

    return () => controller.abort();
  }, [loadCatalog, catalogKey, namespace, backendName, backendPath]);

  const consumersByName = new Map(consumers?.map((consumer) => [consumer.name, consumer]));
  const authorized = new Set(grants.map((grant) => grant.consumerName));
  const options = (consumers ?? [])
    .filter((consumer) => !authorized.has(consumer.name))
    .map((consumer) => ({ value: consumer.name, label: title(consumer), detail: consumer.name }));
  function editGrant(grant?: MCPRouteGrant) {
    setDraft({
      consumerName: grant?.consumerName ?? '',
      scope: grant && !grant.tools?.length ? 'all' : 'tools',
      tools: grant?.tools ?? [],
    });
  }

  async function saveGrant() {
    if (!draft?.consumerName || (draft.scope === 'tools' && !draft.tools.length)) return;

    const grant = {
      consumerName: draft.consumerName,
      tools: draft.scope === 'tools' ? draft.tools : [],
    };
    const saved = await onSave(
      authorized.has(grant.consumerName)
        ? grants.map((current) => (current.consumerName === grant.consumerName ? grant : current))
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
      {error && (
        <div className="drawer-section-head">
          <span role="alert">加载调用方失败。{error}</span>
          <button
            type="button"
            className="text-button"
            onClick={() => {
              setError('');
              setAttempt(attempt + 1);
            }}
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
            const { consumerName, tools } = grant;
            const consumer = consumersByName.get(consumerName);
            const name = consumer ? title(consumer) : consumerName;
            return (
              <li key={consumerName}>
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
                        void onSave(grants.filter((item) => item.consumerName !== consumerName))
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
          {authorized.has(draft.consumerName) ? (
            <strong>
              {consumersByName.get(draft.consumerName)?.displayName || draft.consumerName}
            </strong>
          ) : (
            <Field label="调用方">
              <ResourceSelect
                label="调用方"
                value={draft.consumerName}
                options={options}
                loading={!consumers && !error}
                clearable={false}
                onChange={(consumerName) => setDraft({ ...draft, consumerName })}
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
          {draft.consumerName && draft.scope === 'tools' && (
            <MCPToolPicker
              names={toolCatalog?.names ?? []}
              selected={draft.tools}
              loading={loadCatalog}
              error={toolCatalog?.error}
              canLoad={canLoadCatalog}
              onRefresh={() => setCatalogAttempt((attempt) => attempt + 1)}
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
              disabled={!draft.consumerName || (draft.scope === 'tools' && !draft.tools.length)}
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
