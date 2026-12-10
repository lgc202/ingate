import { Link } from 'react-router-dom';
import { Plus } from 'lucide-react';
import { errorMessage } from '../../api/client';
import { StatePanel } from '../../components/ui';
import { RowActions } from '../../components/RowActions';
import {
  consumerKeyState,
  consumerKeyTitle,
  credentialTitle,
  type ConsumerKey,
  type Credential,
  type SecurityKind,
  type SecurityResource,
} from '../../domain/security';
import { timestamp, title } from '../../domain/resources';
import { type UpstreamServiceRef } from '../SecurityDetail';
import type { CursorPage } from '../../api/security';

export function CredentialsTable({
  namespace,
  kind,
  certificateView,
  label,
  data,
  fetching,
  error,
  services,
  servicesError,
  pageIndex,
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
  certificateView: boolean;
  label: string;
  data?: CursorPage<SecurityResource>;
  fetching: boolean;
  error: unknown;
  services?: ReadonlyMap<string, UpstreamServiceRef[]>;
  servicesError: boolean;
  pageIndex: number;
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
            title={(pageIndex > 0 || data?.nextPageToken ? '本页暂无' : '暂无') + label}
            action={
              pageIndex === 0 && canCreate ? (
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
                      {!certificateView && <th>关联服务</th>}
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
                {data.items.map((resource) => {
                  const refs = services?.get(resource.name) ?? [];
                  return (
                    <tr key={resource.name} title={resource.name}>
                      {kind === 'credentials' ? (
                        <>
                          <td>
                            <button
                              type="button"
                              className="name-button"
                              title={resource.name}
                              disabled={unavailable}
                              onClick={() => onOpen(resource, false)}
                            >
                              <span>{credentialTitle(resource as Credential)}</span>
                            </button>
                          </td>
                          {!certificateView && (
                            <td>
                              {refs.length > 0 ? (
                                <div className="cell-models">
                                  {refs.map(({ kind: serviceKind, name, label }) => (
                                    <div key={serviceKind + ':' + name}>
                                      <span title={name}>{label}</span>
                                    </div>
                                  ))}
                                </div>
                              ) : (
                                <span className="muted">
                                  {servicesError ? '加载失败' : services ? '暂未绑定' : '加载中…'}
                                </span>
                              )}
                            </td>
                          )}
                        </>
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
                      <td className="timestamp">{timestamp(resource.createTime)}</td>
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
                                {(resource as ConsumerKey).disabled ? '启用' : '停用'}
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
                                      consumerName: resource.name,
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
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        {data && (
          <footer className="pagination">
            <span>
              本页 {data.items.length} 条{fetching && data ? ' · 正在刷新…' : ''}
            </span>
            <div>
              <label>
                每页{' '}
                <select
                  aria-label="每页数量"
                  disabled={unavailable}
                  value={pageSize}
                  onChange={(event) => onPageSizeChange(Number(event.target.value))}
                >
                  {[20, 50, 100].map((size) => (
                    <option key={size}>{size}</option>
                  ))}
                </select>{' '}
                条
              </label>
              <button
                className="button"
                disabled={unavailable || pageIndex === 0}
                onClick={onPrevious}
              >
                上一页
              </button>
              <span>第 {pageIndex + 1} 页</span>
              <button
                className="button"
                disabled={unavailable || !data.nextPageToken}
                onClick={onNext}
              >
                下一页
              </button>
            </div>
          </footer>
        )}
      </section>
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
