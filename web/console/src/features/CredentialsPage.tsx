import { useEffect, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { Plus, RefreshCw } from 'lucide-react';
import { errorMessage } from '../api/client';
import {
  deleteSecurityResource,
  getSecurityResource,
  listSecurityResources,
  updateConsumerKey,
  type CreatedConsumerKey,
} from '../api/security';
import { useSecurityPage } from '../api/useSecurityPage';
import { Breadcrumb, Confirm, StatePanel, Tabs } from '../components/ui';
import { RowActions } from '../components/RowActions';
import { ResourceName } from '../components/ResourceName';
import { CredentialName } from '../components/CredentialPicker';
import {
  consumerKeyState,
  consumerKeyTitle,
  credentialTitle,
  policyState,
  type BackendSecurityPolicy,
  type ConsumerKey,
  type Credential,
  type SecurityKind,
  type SecurityResource,
} from '../domain/security';
import { timestamp } from '../domain/resources';
import { ConsumerKeyEditor, ConsumerKeySecretModal } from './ConsumerKeyEditor';
import { CredentialEditor } from './CredentialEditor';
import { PolicyEditor } from './PolicyEditor';
import { SecurityDetail } from './SecurityDetail';

export function CredentialsPage({ namespace }: { namespace: string }) {
  const [params, setParams] = useSearchParams();
  // 认证策略仅作为底层排障视图保留直达 URL（?view=policies），常规界面展示上游凭据与调用密钥。
  const view = params.get('view');
  const kind: SecurityKind =
    view === 'policies'
      ? 'backend-security-policies'
      : view === 'consumer-keys'
        ? 'consumer-keys'
        : 'credentials';

  return (
    <SecurityCollection
      key={namespace + kind}
      namespace={namespace}
      kind={kind}
      onKindChange={(next) => {
        if (next === kind) return;
        const nextView =
          next === 'backend-security-policies'
            ? 'policies'
            : next === 'consumer-keys'
              ? 'consumer-keys'
              : undefined;
        setParams({
          namespace,
          ...(nextView ? { view: nextView } : {}),
        });
      }}
    />
  );
}

function SecurityCollection({
  namespace,
  kind,
  onKindChange,
}: {
  namespace: string;
  kind: SecurityKind;
  onKindChange: (kind: SecurityKind) => void;
}) {
  const [tokens, setTokens] = useState(['']);
  const [pageIndex, setPageIndex] = useState(0);
  const [pageSize, setPageSize] = useState(20);
  const [revision, setRevision] = useState(0);
  const [notice, setNotice] = useState('');
  const [noticeTone, setNoticeTone] = useState<'success' | 'error'>('success');
  const [opening, setOpening] = useState(false);
  const [editor, setEditor] = useState<{ resource?: SecurityResource }>();
  const [detail, setDetail] = useState<SecurityResource>();
  const [candidate, setCandidate] = useState<SecurityResource>();
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState('');
  const [togglingName, setTogglingName] = useState('');
  const [createdSecret, setCreatedSecret] = useState<CreatedConsumerKey>();
  const [policies, setPolicies] = useState<BackendSecurityPolicy[]>([]);
  const openingRequest = useRef<AbortController | undefined>(undefined);
  const result = useSecurityPage(namespace, kind, pageSize, tokens[pageIndex], revision);
  const label =
    kind === 'credentials' ? '上游凭据' : kind === 'consumer-keys' ? '调用密钥' : '认证策略';

  useEffect(() => () => openingRequest.current?.abort(), []);
  useEffect(() => {
    if (!notice || noticeTone !== 'success') return;
    const timer = setTimeout(() => setNotice(''), 5000);
    return () => clearTimeout(timer);
  }, [notice, noticeTone]);

  // 凭据列表自动反查被哪些模型服务引用，避免用户去单独查策略表。
  useEffect(() => {
    if (kind !== 'credentials') {
      setPolicies([]);
      return;
    }
    const controller = new AbortController();
    listSecurityResources(namespace, 'backend-security-policies', 200, '', controller.signal).then(
      (res) => {
        if (!controller.signal.aborted) setPolicies(res.items);
      },
      () => {
        if (!controller.signal.aborted) setPolicies([]);
      },
    );
    return () => controller.abort();
  }, [namespace, kind, revision]);

  const refresh = () => {
    setTokens(['']);
    setPageIndex(0);
    setRevision((value) => value + 1);
  };

  const saved = (resource: SecurityResource) => {
    setEditor(undefined);
    setNoticeTone('success');
    setNotice(
      kind === 'credentials'
        ? '已保存上游凭据「' + credentialTitle(resource as Credential) + '」'
        : kind === 'consumer-keys'
          ? '已保存调用密钥「' + consumerKeyTitle(resource as ConsumerKey) + '」'
          : '认证策略已保存',
    );
    refresh();
  };

  const toggleConsumerKey = async (key: ConsumerKey) => {
    if (togglingName || opening || deleting) return;
    setTogglingName(key.name);
    setNotice('');
    try {
      const current = await getSecurityResource(namespace, 'consumer-keys', key.name);
      const nextDisabled = !current.disabled;
      await updateConsumerKey(namespace, current, {
        displayName: current.displayName,
        disabled: nextDisabled,
        allowedModels: current.allowedModels ?? [],
        expiresAt: current.expiresAt ?? null,
      });
      setNoticeTone('success');
      setNotice(
        (nextDisabled ? '已停用调用密钥「' : '已启用调用密钥「') + consumerKeyTitle(current) + '」',
      );
      refresh();
    } catch (cause) {
      setNoticeTone('error');
      setNotice(errorMessage(cause));
    } finally {
      setTogglingName('');
    }
  };

  const open = async (resource: SecurityResource, editing: boolean) => {
    openingRequest.current?.abort();
    const controller = new AbortController();
    openingRequest.current = controller;
    setOpening(true);
    setNotice('');

    try {
      const current = await getSecurityResource(namespace, kind, resource.name, controller.signal);
      if (controller.signal.aborted) return;
      if (editing) setEditor({ resource: current });
      else setDetail(current);
    } catch (cause) {
      if (!controller.signal.aborted) {
        setNoticeTone('error');
        setNotice(errorMessage(cause));
      }
    } finally {
      if (!controller.signal.aborted) setOpening(false);
    }
  };

  const remove = async () => {
    if (deleting || !candidate) return;

    setDeleting(true);
    setDeleteError('');

    try {
      await deleteSecurityResource(namespace, kind, candidate.name);
      setCandidate(undefined);
      setNoticeTone('success');
      setNotice(label + '已删除');
      refresh();
    } catch (cause) {
      setDeleteError(errorMessage(cause));
    } finally {
      setDeleting(false);
    }
  };

  const relatedModels = (credentialName: string) => {
    const names = new Set<string>();
    for (const policy of policies) {
      if (policy.spec.apiKey.secretRef.name !== credentialName) continue;
      for (const target of policy.spec.targetRefs) names.add(target.name);
    }
    return [...names];
  };

  return (
    <div className="list-page">
      <div className="head-stack">
        {kind === 'backend-security-policies' && (
          <Breadcrumb
            items={[
              { label: '凭据', onClick: () => onKindChange('credentials') },
              { label: '认证策略（底层排障）' },
            ]}
          />
        )}
        <header className="page-heading">
          <h1>{kind === 'backend-security-policies' ? '认证策略' : '凭据与密钥'}</h1>
          <div className="page-actions">
            {kind === 'backend-security-policies' && (
              <button
                type="button"
                className="button"
                disabled={opening || deleting}
                onClick={() => onKindChange('credentials')}
              >
                返回凭据
              </button>
            )}
            <button
              type="button"
              className="icon-button"
              aria-label="刷新列表"
              title="刷新列表"
              disabled={result.loading || opening || deleting}
              onClick={() => {
                setNotice('');
                refresh();
              }}
            >
              <RefreshCw className={result.loading ? 'spinning' : ''} />
            </button>
            <button
              type="button"
              className="button primary"
              disabled={opening || deleting}
              onClick={() => {
                setNotice('');
                setEditor({});
              }}
            >
              <Plus />
              新建{label}
            </button>
          </div>
        </header>
        {kind !== 'backend-security-policies' && (
          <Tabs
            label="凭据分类"
            panelId="security-content"
            value={kind}
            onChange={onKindChange}
            items={[
              { value: 'credentials', label: '上游凭据' },
              { value: 'consumer-keys', label: '调用密钥' },
            ]}
          />
        )}
      </div>

      <div className="collection-body" id="security-content">
        {notice && (
          <div
            className={'notice ' + noticeTone}
            role={noticeTone === 'error' ? 'alert' : 'status'}
          >
            {notice}
            <button type="button" aria-label="关闭提示" onClick={() => setNotice('')}>
              ×
            </button>
          </div>
        )}
        {result.error !== undefined && result.page && (
          <div className="notice error" role="alert">
            列表刷新失败：{errorMessage(result.error)}
          </div>
        )}

        <section className="table-card">
          {!result.page && result.loading ? (
            <StatePanel title="正在加载…" />
          ) : !result.page && result.error !== undefined ? (
            <StatePanel title="加载失败" message={errorMessage(result.error)} onRetry={refresh} />
          ) : !result.page?.items.length ? (
            <StatePanel
              title={(pageIndex > 0 || result.page?.nextPageToken ? '本页暂无' : '暂无') + label}
              action={
                pageIndex === 0 ? (
                  <button
                    type="button"
                    className="button primary"
                    onClick={() => {
                      setNotice('');
                      setEditor({});
                    }}
                  >
                    <Plus />
                    新建{label}
                  </button>
                ) : undefined
              }
            />
          ) : (
            <div className="table-scroll" aria-busy={result.loading || opening || deleting}>
              <table>
                <thead>
                  <tr>
                    {kind === 'credentials' ? (
                      <>
                        <th>凭据名称</th>
                        <th>关联模型服务</th>
                        <th>创建时间</th>
                      </>
                    ) : kind === 'consumer-keys' ? (
                      <>
                        <th>密钥</th>
                        <th>状态</th>
                        <th>模型权限</th>
                        <th>过期时间</th>
                        <th>创建时间</th>
                      </>
                    ) : (
                      <>
                        <th>模型服务</th>
                        <th>上游凭据</th>
                        <th>引用状态</th>
                        <th>创建时间</th>
                      </>
                    )}
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {result.page.items.map((resource) => {
                    const models = kind === 'credentials' ? relatedModels(resource.name) : [];
                    return (
                      <tr key={resource.name} title={resource.name}>
                        {kind === 'credentials' ? (
                          <>
                            <td>
                              <button
                                type="button"
                                className="name-button"
                                title={resource.name}
                                disabled={opening || deleting || result.loading}
                                onClick={() => void open(resource, false)}
                              >
                                <span>{credentialTitle(resource as Credential)}</span>
                              </button>
                            </td>
                            <td>
                              {models.length > 0 ? (
                                <div className="cell-models">
                                  {models.map((modelName) => (
                                    <div key={modelName}>
                                      <ResourceName
                                        namespace={namespace}
                                        kind="ai-backends"
                                        name={modelName}
                                      />
                                    </div>
                                  ))}
                                </div>
                              ) : (
                                <span className="muted">暂未绑定</span>
                              )}
                            </td>
                          </>
                        ) : kind === 'consumer-keys' ? (
                          <ConsumerKeyCells
                            key={resource.version}
                            consumerKey={resource as ConsumerKey}
                            disabled={
                              opening || deleting || result.loading || Boolean(togglingName)
                            }
                            onDetail={() => void open(resource, false)}
                          />
                        ) : (
                          <PolicyCells
                            key={revision}
                            namespace={namespace}
                            policy={resource as BackendSecurityPolicy}
                          />
                        )}
                        <td className="timestamp">{timestamp(resource.createTime)}</td>
                        <td>
                          <RowActions
                            disabled={
                              opening || deleting || result.loading || Boolean(togglingName)
                            }
                            extra={
                              kind === 'consumer-keys' ? (
                                <button
                                  type="button"
                                  className="text-button"
                                  disabled={
                                    opening || deleting || result.loading || Boolean(togglingName)
                                  }
                                  onClick={() => void toggleConsumerKey(resource as ConsumerKey)}
                                >
                                  {(resource as ConsumerKey).disabled ? '启用' : '停用'}
                                </button>
                              ) : undefined
                            }
                            onDetail={() => void open(resource, false)}
                            onEdit={() => void open(resource, true)}
                            onDelete={() => {
                              setDeleteError('');
                              setCandidate(resource);
                            }}
                          />
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
          {result.page && (
            <footer className="pagination">
              <span>
                本页 {result.page.items.length} 条
                {result.loading && result.page ? ' · 正在刷新…' : ''}
              </span>
              <div>
                <label>
                  每页{' '}
                  <select
                    aria-label="每页数量"
                    disabled={result.loading || opening || deleting}
                    value={pageSize}
                    onChange={(event) => {
                      setPageSize(Number(event.target.value));
                      refresh();
                    }}
                  >
                    {[20, 50, 100].map((size) => (
                      <option key={size}>{size}</option>
                    ))}
                  </select>{' '}
                  条
                </label>
                <button
                  className="button"
                  disabled={result.loading || opening || deleting || pageIndex === 0}
                  onClick={() => setPageIndex((value) => value - 1)}
                >
                  上一页
                </button>
                <span>第 {pageIndex + 1} 页</span>
                <button
                  className="button"
                  disabled={result.loading || opening || deleting || !result.page.nextPageToken}
                  onClick={() => {
                    setTokens((previous) => [
                      ...previous.slice(0, pageIndex + 1),
                      result.page!.nextPageToken,
                    ]);
                    setPageIndex((value) => value + 1);
                  }}
                >
                  下一页
                </button>
              </div>
            </footer>
          )}
        </section>

        {editor &&
          (kind === 'credentials' ? (
            <CredentialEditor
              namespace={namespace}
              observed={editor.resource as Credential | undefined}
              onClose={() => setEditor(undefined)}
              onSaved={saved}
            />
          ) : kind === 'consumer-keys' ? (
            <ConsumerKeyEditor
              namespace={namespace}
              observed={editor.resource as ConsumerKey | undefined}
              onClose={() => setEditor(undefined)}
              onCreated={(created) => {
                setEditor(undefined);
                setCreatedSecret(created);
                setNoticeTone('success');
                setNotice('已生成调用密钥「' + consumerKeyTitle(created.consumerKey) + '」');
                refresh();
              }}
              onUpdated={saved}
            />
          ) : (
            <PolicyEditor
              namespace={namespace}
              observed={editor.resource as BackendSecurityPolicy | undefined}
              onClose={() => setEditor(undefined)}
              onSaved={saved}
            />
          ))}

        {createdSecret && (
          <ConsumerKeySecretModal
            created={createdSecret}
            onClose={() => setCreatedSecret(undefined)}
          />
        )}

        {detail && (
          <SecurityDetail
            namespace={namespace}
            kind={kind}
            resource={detail}
            relatedModels={kind === 'credentials' ? relatedModels(detail.name) : []}
            onClose={() => setDetail(undefined)}
            onEdit={() => {
              setEditor({ resource: detail });
              setDetail(undefined);
            }}
          />
        )}

        {candidate && (
          <Confirm
            title={'删除' + label}
            busy={deleting}
            error={deleteError}
            onClose={() => setCandidate(undefined)}
            onConfirm={() => void remove()}
          >
            <p>
              {kind === 'credentials'
                ? '确认删除上游凭据「' + credentialTitle(candidate as Credential) + '」？'
                : kind === 'consumer-keys'
                  ? '确认删除调用密钥「' + consumerKeyTitle(candidate as ConsumerKey) + '」？'
                  : '确认删除该认证策略？'}
            </p>
            <p className="mono muted">
              {namespace} · {candidate.name}
            </p>
            <p className="muted">
              {kind === 'credentials'
                ? relatedModels(candidate.name).length > 0
                  ? `当前仍有 ${relatedModels(candidate.name).length} 个模型服务在使用此凭据，删除后相关模型请求将被拒绝。`
                  : '删除后不可恢复。'
                : kind === 'consumer-keys'
                  ? '删除后数据面将立即撤销该调用密钥，使用该密钥的请求将返回 401。'
                  : '删除将取消该策略的认证配置。'}
            </p>
          </Confirm>
        )}
      </div>
    </div>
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
  const models = consumerKey.allowedModels ?? [];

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
      <td>
        {models.length > 0 ? (
          <span className="mono">{models.join(', ')}</span>
        ) : (
          <span className="muted">全部受保护模型</span>
        )}
      </td>
      <td className="timestamp">
        {consumerKey.expiresAt ? timestamp(consumerKey.expiresAt) : '永不过期'}
      </td>
    </>
  );
}

function PolicyCells({ namespace, policy }: { namespace: string; policy: BackendSecurityPolicy }) {
  const state = policyState(policy);
  return (
    <>
      <td>
        {policy.spec.targetRefs.map((target) => (
          <div key={target.name}>
            <ResourceName namespace={namespace} kind="ai-backends" name={target.name} />
          </div>
        ))}
      </td>
      <td>
        <CredentialName namespace={namespace} name={policy.spec.apiKey.secretRef.name} />
      </td>
      <td>
        <span className={'badge ' + state.tone}>{state.label}</span>
      </td>
    </>
  );
}
