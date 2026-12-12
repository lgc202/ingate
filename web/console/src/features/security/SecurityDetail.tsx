import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { errorMessage } from '../../api/client';
import { listMCPRoutes, listModelRoutes } from '../../api/resources';
import { Drawer } from '../../components/ui';
import {
  labels,
  namespaceSearch,
  timestamp,
  title,
  type MCPRoute,
  type ModelRoute,
  type UpstreamServiceKind,
} from '../../domain/resources';
import {
  consumerHasRouteGrant,
  consumerKeyState,
  consumerKeyTitle,
  credentialTitle,
  type Consumer,
  type ConsumerKey,
  type Credential,
  type SecurityKind,
  type SecurityResource,
} from '../../domain/security';

export type UpstreamServiceRef = { kind: UpstreamServiceKind; name: string; label: string };

export function SecurityDetail({
  namespace,
  kind,
  resource,
  relatedServices,
  servicesError,
  consumer,
  onOpenKeys,
  onClose,
  onEdit,
}: {
  namespace: string;
  kind: SecurityKind;
  resource: SecurityResource;
  relatedServices?: UpstreamServiceRef[];
  servicesError: boolean;
  consumer?: Consumer;
  onOpenKeys: (name: string) => void;
  onClose: () => void;
  onEdit: () => void;
}) {
  const consumerKey = kind === 'consumer-keys' ? (resource as ConsumerKey) : undefined;
  const caller = kind === 'consumers' ? (resource as Consumer) : undefined;
  const certificate =
    kind === 'credentials' && (resource as Credential).type === 'CREDENTIAL_TYPE_TLS_CERTIFICATE';
  const keyState = consumerKey ? consumerKeyState(consumerKey) : undefined;

  return (
    <Drawer
      size="compact"
      namespace={namespace}
      title={
        consumerKey
          ? consumerKeyTitle(consumerKey)
          : caller
            ? title(caller)
            : credentialTitle(resource as Credential)
      }
      onClose={onClose}
      footer={
        <>
          <button type="button" className="button" onClick={onClose}>
            关闭
          </button>
          {caller && (
            <button type="button" className="button" onClick={() => onOpenKeys(caller.name)}>
              管理密钥
            </button>
          )}
          <button type="button" className="button primary" onClick={onEdit}>
            {consumerKey
              ? '编辑调用密钥'
              : caller
                ? '编辑调用方'
                : certificate
                  ? '编辑 / 轮换证书'
                  : '编辑 / 轮转密钥'}
          </button>
        </>
      }
    >
      <div className="drawer-detail">
        {consumerKey ? (
          <>
            <div className="kv-list">
              <div className="kv-row">
                <span>密钥名称</span>
                <strong>{consumerKeyTitle(consumerKey)}</strong>
              </div>
              <div className="kv-row">
                <span>密钥前缀</span>
                <strong className="mono">{consumerKey.keyPrefix}…（明文仅创建时展示一次）</strong>
              </div>
              <div className="kv-row">
                <span>状态</span>
                <strong>
                  <span className={'badge ' + keyState!.tone}>{keyState!.label}</span>
                </strong>
              </div>
              <div className="kv-row">
                <span>过期时间</span>
                <strong className="mono">
                  {consumerKey.expiresAt ? timestamp(consumerKey.expiresAt) : '永不过期'}
                </strong>
              </div>
              <div className="kv-row">
                <span>创建时间</span>
                <strong className="mono">{timestamp(consumerKey.createTime)}</strong>
              </div>
              <div className="kv-row">
                <span>所属调用方</span>
                <strong>{consumer ? title(consumer) : consumerKey.consumerName}</strong>
              </div>
            </div>
          </>
        ) : caller ? (
          <>
            <div className="kv-list">
              <div className="kv-row">
                <span>调用方名称</span>
                <strong>{title(caller)}</strong>
              </div>
              <div className="kv-row">
                <span>创建时间</span>
                <strong>{timestamp(caller.createTime)}</strong>
              </div>
            </div>
            <ConsumerRouteLinks consumer={caller} />
          </>
        ) : (
          <>
            <div className="kv-list">
              <div className="kv-row">
                <span>凭据名称</span>
                <strong>{credentialTitle(resource as Credential)}</strong>
              </div>
              <div className="kv-row">
                <span>类型</span>
                <strong>{certificate ? 'TLS 证书' : 'API Key（密钥不回显）'}</strong>
              </div>
              <div className="kv-row">
                <span>创建时间</span>
                <strong className="mono">{timestamp(resource.createTime)}</strong>
              </div>
            </div>
            {!certificate && (
              <section className="drawer-section">
                <h3>关联服务</h3>
                {relatedServices?.length ? (
                  <div className="kv-list">
                    {relatedServices.map(({ kind: serviceKind, name, label }) => (
                      <div className="kv-row" key={name}>
                        <span>{labels[serviceKind]}</span>
                        <strong title={name}>{label}</strong>
                      </div>
                    ))}
                  </div>
                ) : (
                  <p className="muted">
                    {servicesError
                      ? '关联服务加载失败。'
                      : relatedServices
                        ? '暂未绑定服务。'
                        : '正在加载关联服务…'}
                  </p>
                )}
              </section>
            )}
          </>
        )}

        <details className="technical">
          <summary>技术标识</summary>
          <dl>
            <dt>稳定标识</dt>
            <dd>{resource.name}</dd>
            <dt>版本</dt>
            <dd>{resource.version}</dd>
          </dl>
        </details>
      </div>
    </Drawer>
  );
}

function ConsumerRouteLinks({ consumer }: { consumer: Consumer }) {
  const [result, setResult] = useState<
    { modelRoutes: ModelRoute[]; mcpRoutes: MCPRoute[] } | { error: string }
  >();
  const [retry, setRetry] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    setResult(undefined);
    Promise.all([
      listModelRoutes(consumer.namespace, controller.signal),
      listMCPRoutes(consumer.namespace, controller.signal),
    ]).then(
      ([modelRoutes, mcpRoutes]) => {
        if (!controller.signal.aborted) setResult({ modelRoutes, mcpRoutes });
      },
      (cause) => {
        if (!controller.signal.aborted) setResult({ error: errorMessage(cause) });
      },
    );

    return () => controller.abort();
  }, [consumer.namespace, retry]);

  const modelRoutes =
    result && 'modelRoutes' in result
      ? result.modelRoutes.filter((route) => consumerHasRouteGrant(consumer, route))
      : undefined;
  const mcpRoutes =
    result && 'mcpRoutes' in result
      ? result.mcpRoutes.filter((route) => consumerHasRouteGrant(consumer, route))
      : undefined;
  const hasRoutes = Boolean(modelRoutes?.length || mcpRoutes?.length);

  return (
    <section className="drawer-section" aria-label="授权涉及的路由">
      <h3>授权涉及的路由</h3>
      {!result && <span role="status">正在加载路由…</span>}
      {result && 'error' in result && (
        <div className="drawer-section-head">
          <span role="alert">加载路由失败。{result.error}</span>
          <button type="button" className="text-button" onClick={() => setRetry(retry + 1)}>
            重试
          </button>
        </div>
      )}
      {modelRoutes &&
        mcpRoutes &&
        (hasRoutes ? (
          <ul className="model-route-links">
            {modelRoutes.map((route) => (
              <li key={'model:' + route.name}>
                <span className="badge">模型</span>
                <Link
                  className="resource-link"
                  title={route.name}
                  to={'/routes' + namespaceSearch(route.namespace, { modelRoute: route.name })}
                >
                  {title(route)}
                </Link>
                <span className="muted">
                  {route.authentication?.grants
                    ?.find((grant) => grant.consumerName === consumer.name)
                    ?.models?.join('、') || '此路由的全部模型'}
                </span>
              </li>
            ))}
            {mcpRoutes.map((route) => (
              <li key={'mcp:' + route.name}>
                <span className="badge">MCP</span>
                <Link
                  className="resource-link"
                  title={route.name}
                  to={
                    '/routes' +
                    namespaceSearch(route.namespace, { kind: 'mcp-routes', mcpRoute: route.name })
                  }
                >
                  {title(route)}
                </Link>
                <span className="muted">
                  {route.authentication?.grants
                    ?.find((grant) => grant.consumerName === consumer.name)
                    ?.tools?.join('、') || '整条路由'}
                </span>
              </li>
            ))}
          </ul>
        ) : (
          <span className="muted">当前没有符合授权范围的受保护路由。</span>
        ))}
    </section>
  );
}
