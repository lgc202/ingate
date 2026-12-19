import { Link } from 'react-router-dom';
import { Plus } from 'lucide-react';
import { errorMessage } from '../../api/client';
import type { Page } from '../../api/resources';
import { PaginationBar } from '../../components/PaginationBar';
import { StatePanel } from '../../components/ui';
import { RowActions } from '../../components/RowActions';
import {
  consumerKeyState,
  consumerKeyTitle,
  credentialTitle,
  type ConsumerKey,
  type Credential,
  type CredentialType,
  type SecurityKind,
  type SecurityResource,
} from '../../domain/security';
import { timestamp, title } from '../../domain/resources';

export function CredentialsTable({
  namespace,
  kind,
  credentialType,
  label,
  data,
  fetching,
  error,
  page,
  pageSize,
  busy,
  toggling,
  canCreate,
  onCreate,
  onOpen,
  onOpenKeys,
  onDelete,
  onToggle,
  onPageSizeChange,
  onPrevious,
  onNext,
  refresh,
}: {
  namespace: string;
  kind: SecurityKind;
  credentialType: CredentialType;
  label: string;
  data?: Page<SecurityResource>;
  fetching: boolean;
  error: unknown;
  page: number;
  pageSize: number;
  busy: boolean;
  toggling: boolean;
  canCreate: boolean;
  onCreate: () => void;
  onOpen: (resource: SecurityResource, editing: boolean) => void;
  onOpenKeys: (name: string) => void;
  onDelete: (resource: SecurityResource) => void;
  onToggle: (key: ConsumerKey) => void;
  onPageSizeChange: (size: number) => void;
  onPrevious: () => void;
  onNext: () => void;
  refresh: () => void;
}) {
  const unavailable = fetching || busy;
  const rowActionsDisabled = unavailable || toggling;

  return (
    <>
      {error && data && (
        <div className="notice error" role="alert">
          列表刷新失败：{errorMessage(error)}
        </div>
      )}

      <section className="table-card">
        {!data && fetching ? (
          <StatePanel title="正在加载…" />
        ) : !data && error ? (
          <StatePanel title="加载失败" message={errorMessage(error)} onRetry={refresh} />
        ) : !data?.items.length ? (
          <StatePanel
            title={(page > 1 ? '本页暂无' : '暂无') + label}
            action={
              page === 1 && canCreate ? (
                <button type="button" className="button primary" onClick={onCreate}>
                  <Plus />
                  {kind === 'consumer-keys' ? '生成密钥' : '新建' + label}
                </button>
              ) : undefined
            }
          />
        ) : (
          <div className="table-scroll" aria-busy={unavailable}>
            <table>
              <thead>
                <tr>
                  {kind === 'credentials' ? (
                    <>
                      <th>凭据名称</th>
                      <th>{credentialType === 'api_key' ? '密钥前缀' : '证书摘要'}</th>
                      <th>创建时间</th>
                    </>
                  ) : kind === 'consumer-keys' ? (
                    <>
                      <th>密钥</th>
                      <th>状态</th>
                      <th>过期时间</th>
                      <th>创建时间</th>
                    </>
                  ) : (
                    <>
                      <th>调用方名称</th>
                      <th>创建时间</th>
                    </>
                  )}
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {data.items.map((resource) => (
                  <tr key={resource.name} title={resource.name}>
                    {kind === 'credentials' ? (
                      <CredentialCells
                        credential={resource as Credential}
                        disabled={unavailable}
                        onDetail={() => onOpen(resource, false)}
                      />
                    ) : kind === 'consumer-keys' ? (
                      <ConsumerKeyCells
                        key={resource.version}
                        consumerKey={resource as ConsumerKey}
                        disabled={rowActionsDisabled}
                        onDetail={() => onOpen(resource, false)}
                      />
                    ) : (
                      <td>
                        <button
                          type="button"
                          className="name-button"
                          disabled={unavailable}
                          onClick={() => onOpen(resource, false)}
                        >
                          {title(resource)}
                        </button>
                      </td>
                    )}
                    <td className="timestamp">{timestamp(resource.createdAt)}</td>
                    <td>
                      <RowActions
                        disabled={rowActionsDisabled}
                        extra={
                          kind === 'consumer-keys' ? (
                            <button
                              type="button"
                              className="text-button"
                              disabled={rowActionsDisabled}
                              onClick={() => onToggle(resource as ConsumerKey)}
                            >
                              {(resource as ConsumerKey).enabled ? '停用' : '启用'}
                            </button>
                          ) : kind === 'consumers' ? (
                            <>
                              <button
                                type="button"
                                className="text-button"
                                disabled={unavailable}
                                onClick={() => onOpenKeys(resource.name)}
                              >
                                管理密钥
                              </button>
                              <Link
                                className="text-button"
                                to={
                                  '/observability/requests?' +
                                  new URLSearchParams({
                                    namespace,
                                    consumer: resource.name,
                                  })
                                }
                              >
                                请求日志
                              </Link>
                            </>
                          ) : undefined
                        }
                        onDetail={() => onOpen(resource, false)}
                        onEdit={() => onOpen(resource, true)}
                        onDelete={() => onDelete(resource)}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {data && (
          <PaginationBar
            summary={
              <>
                共 {data.total} 条{fetching && data ? ' · 正在刷新…' : ''}
              </>
            }
            pageSize={pageSize}
            pageLabel={`第 ${page} 页`}
            selectDisabled={unavailable}
            prevDisabled={unavailable || page <= 1}
            nextDisabled={unavailable || page * pageSize >= data.total}
            onPageSizeChange={onPageSizeChange}
            onPrevious={onPrevious}
            onNext={onNext}
          />
        )}
      </section>
    </>
  );
}

function CredentialCells({
  credential,
  disabled,
  onDetail,
}: {
  credential: Credential;
  disabled: boolean;
  onDetail: () => void;
}) {
  return (
    <>
      <td>
        <button
          type="button"
          className="name-button"
          title={credential.name}
          disabled={disabled}
          onClick={onDetail}
        >
          <span>{credentialTitle(credential)}</span>
        </button>
      </td>
      <td className="mono muted">
        {credential.type === 'api_key'
          ? credential.keyPrefix
            ? `${credential.keyPrefix}…`
            : '—'
          : credential.tlsMeta?.subjects?.join(', ') || credential.tlsMeta?.issuer || '—'}
      </td>
    </>
  );
}

function ConsumerKeyCells({
  consumerKey,
  disabled,
  onDetail,
}: {
  consumerKey: ConsumerKey;
  disabled: boolean;
  onDetail: () => void;
}) {
  const state = consumerKeyState(consumerKey);

  return (
    <>
      <td>
        <button
          type="button"
          className="name-button"
          title={consumerKey.name}
          disabled={disabled}
          onClick={onDetail}
        >
          <span className="key-name-stack">
            <span>{consumerKeyTitle(consumerKey)}</span>
            <small className="mono muted">{consumerKey.keyPrefix}…</small>
          </span>
        </button>
      </td>
      <td>
        <span className={'badge ' + state.tone}>{state.label}</span>
      </td>
      <td className="timestamp">
        {consumerKey.expiresAt ? timestamp(consumerKey.expiresAt) : '永不过期'}
      </td>
    </>
  );
}
