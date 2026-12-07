import { useEffect, useState } from 'react';
import { errorMessage } from '../api/client';
import { listConsumers } from '../api/security';
import { ResourceSelect } from '../components/ResourceSelect';
import { title, type MCPRouteGrant } from '../domain/resources';
import type { Consumer } from '../domain/security';

const maxGrants = 128;

export function MCPRouteAccess({
  namespace,
  grants,
  onChange,
}: {
  namespace: string;
  grants: MCPRouteGrant[];
  onChange?: (grants: MCPRouteGrant[]) => void;
}) {
  const [consumers, setConsumers] = useState<Consumer[]>();
  const [error, setError] = useState('');
  const [attempt, setAttempt] = useState(0);
  const hasRoom = grants.length < maxGrants;
  const loadConsumers = Boolean(onChange) || grants.length > 0;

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

  const consumersByName = new Map(consumers?.map((consumer) => [consumer.name, consumer]));
  const authorized = new Set(grants.map((grant) => grant.consumerName));
  const options = (consumers ?? [])
    .filter((consumer) => !authorized.has(consumer.name))
    .map((consumer) => ({ value: consumer.name, label: title(consumer), detail: consumer.name }));

  return (
    <div className="route-access">
      <strong>已授权的调用方</strong>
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
          {grants.map(({ consumerName }) => {
            const consumer = consumersByName.get(consumerName);
            const name = consumer ? title(consumer) : consumerName;
            return (
              <li key={consumerName}>
                <span>{name}</span>
                {onChange && (
                  <button
                    type="button"
                    className="text-button danger"
                    aria-label={`移除 ${name} 的授权`}
                    onClick={() =>
                      onChange(grants.filter((item) => item.consumerName !== consumerName))
                    }
                  >
                    移除
                  </button>
                )}
              </li>
            );
          })}
        </ul>
      )}
      {onChange && !hasRoom && <p>已达 {maxGrants} 个调用方上限。</p>}
      {onChange && hasRoom && !error && (
        <ResourceSelect
          label="调用方"
          value=""
          options={options}
          loading={!consumers}
          required={false}
          clearable={false}
          onChange={(consumerName) => onChange([...grants, { consumerName }])}
          searchPlaceholder="搜索并添加调用方"
        />
      )}
    </div>
  );
}
