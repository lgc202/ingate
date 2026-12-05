import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { KeyRound } from 'lucide-react';
import { errorMessage } from '../api/client';
import { listConsumerKeys } from '../api/security';
import {
  isModelRouteAuthRequired,
  namespaceSearch,
  type ModelRouteAccessScope,
} from '../domain/resources';
import { consumerKeyTitle, modelRouteKeyGrants, type ConsumerKey } from '../domain/security';

export function ModelRouteAccess({
  route,
  revision,
  onCreateKey,
  onGrantKey,
  inEditor = false,
}: {
  route: ModelRouteAccessScope;
  revision: number;
  onCreateKey: () => void;
  onGrantKey?: (keys: ConsumerKey[]) => void;
  inEditor?: boolean;
}) {
  const namespace = route.namespace;
  const protectedRoute = isModelRouteAuthRequired(route);
  const [result, setResult] = useState<{ keys: ConsumerKey[] } | { error: string }>();
  const [retry, setRetry] = useState(0);

  useEffect(() => {
    if (!protectedRoute) return;

    const controller = new AbortController();
    setResult(undefined);
    listConsumerKeys(namespace, controller.signal).then(
      (keys) => {
        if (!controller.signal.aborted) setResult({ keys });
      },
      (cause) => {
        if (!controller.signal.aborted) setResult({ error: errorMessage(cause) });
      },
    );

    return () => controller.abort();
  }, [namespace, protectedRoute, revision, retry]);

  const keys = result && 'keys' in result ? result.keys : [];
  const grants = result && 'keys' in result ? modelRouteKeyGrants(route, keys) : undefined;

  return (
    <section className="drawer-section" aria-label={inEditor ? '可用调用密钥' : '访问权限'}>
      {!inEditor && (
        <div className="drawer-section-head model-access-heading">
          <div>
            <h3>访问权限</h3>
            <span className={protectedRoute ? 'badge success' : 'badge'}>
              {protectedRoute ? '需要调用密钥' : '公开访问'}
            </span>
          </div>
          {protectedRoute && (
            <button type="button" className="button small" onClick={onCreateKey}>
              <KeyRound aria-hidden="true" />
              为这些模型生成密钥
            </button>
          )}
        </div>
      )}

      {protectedRoute && (
        <div className="model-access">
          <div className="model-access-caption">
            <span>{inEditor ? '这些模型的密钥授权' : '按当前配置可用的密钥'}</span>
            {inEditor ? (
              <ModelRouteKeyActions
                onGrantKey={keys.length && onGrantKey ? () => onGrantKey(keys) : undefined}
                onCreateKey={onCreateKey}
              />
            ) : (
              <Link
                className="text-button"
                to={'/credentials' + namespaceSearch(namespace, { view: 'consumer-keys' })}
              >
                管理调用密钥
              </Link>
            )}
          </div>

          {!result && <p role="status">正在加载密钥权限…</p>}
          {result && 'error' in result && (
            <div className="model-access-caption">
              <span role="alert">加载密钥权限失败。{result.error}</span>
              <button type="button" className="text-button" onClick={() => setRetry(retry + 1)}>
                重试
              </button>
            </div>
          )}
          {grants && (
            <>
              {grants.all.length > 0 && (
                <details className="model-access-group" open>
                  <summary>
                    <span>全部受保护模型</span>
                    <span>{grants.all.length} 把</span>
                  </summary>
                  <KeyList keys={grants.all} />
                </details>
              )}
              {[...grants.byModel].map(([model, keys]) => (
                <details className="model-access-group" key={model}>
                  <summary>
                    <span className="mono">{model}</span>
                    <span>{keys.length + grants.all.length} 把</span>
                  </summary>
                  {keys.length > 0 && <KeyList keys={keys} />}
                  {grants.all.length > 0 && (
                    <p>另有 {grants.all.length} 把密钥授权全部受保护模型。</p>
                  )}
                  {keys.length === 0 && grants.all.length === 0 && <p>暂无可用密钥。</p>}
                </details>
              ))}
              {grants.matchesAll && (
                <p>此路由还匹配其他模型名。未单独列出的模型可使用授权全部受保护模型的密钥。</p>
              )}
              {!grants.all.length && !grants.byModel.size && <p>暂无可用密钥。</p>}
            </>
          )}
        </div>
      )}
    </section>
  );
}

function ModelRouteKeyActions({
  onGrantKey,
  onCreateKey,
}: {
  onGrantKey?: () => void;
  onCreateKey: () => void;
}) {
  return (
    <div className="model-access-actions">
      <button type="button" className="button small" disabled={!onGrantKey} onClick={onGrantKey}>
        授权已有密钥
      </button>
      <button type="button" className="button small" onClick={onCreateKey}>
        <KeyRound aria-hidden="true" />
        为这些模型生成密钥
      </button>
    </div>
  );
}

function KeyList({ keys }: { keys: ConsumerKey[] }) {
  return (
    <ul className="model-access-keys">
      {keys.map((key) => (
        <li key={key.name}>
          <strong>{consumerKeyTitle(key)}</strong>
          <span className="mono">{key.keyPrefix}…</span>
        </li>
      ))}
    </ul>
  );
}
