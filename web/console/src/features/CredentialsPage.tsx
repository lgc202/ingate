import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { KeyRound, Plus, RefreshCw } from 'lucide-react';
import { errorMessage } from '../api/client';
import { deleteSecurityResource, getSecurityResource } from '../api/security';
import { useSecurityPage } from '../api/useSecurityPage';
import { Confirm, StatePanel } from '../components/ui';
import { RowActions } from '../components/RowActions';
import { ResourceName } from '../components/ResourceName';
import { CredentialName } from '../components/CredentialPicker';
import {
  credentialTitle,
  policyState,
  type Credential,
  type BackendSecurityPolicy,
  type SecurityKind,
  type SecurityResource,
} from '../domain/security';
import { timestamp } from '../domain/resources';
import { CredentialEditor } from './CredentialEditor';
import { PolicyEditor } from './PolicyEditor';
import { SecurityDetail } from './SecurityDetail';

export function CredentialsPage({ namespace }: { namespace: string }) {
  const [params, setParams] = useSearchParams();
  const focusTab = useRef(false);
  const kind: SecurityKind =
    params.get('view') === 'policies' ? 'backend-security-policies' : 'credentials';

  useLayoutEffect(() => {
    if (!focusTab.current) return;

    document.getElementById('security-' + kind)?.focus();
    focusTab.current = false;
  }, [kind]);

  return (
    <SecurityCollection
      key={namespace + kind}
      namespace={namespace}
      kind={kind}
      onKindChange={(next) => {
        if (next === kind) return;
        focusTab.current = true;
        setParams({
          namespace,
          ...(next === 'backend-security-policies' ? { view: 'policies' } : {}),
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
  const openingRequest = useRef<AbortController | undefined>(undefined);
  const result = useSecurityPage(namespace, kind, pageSize, tokens[pageIndex], revision);
  const label = kind === 'credentials' ? '凭据' : '认证策略';

  useEffect(() => () => openingRequest.current?.abort(), []);
  useEffect(() => {
    if (!notice || noticeTone !== 'success') return;
    const timer = setTimeout(() => setNotice(''), 5000);
    return () => clearTimeout(timer);
  }, [notice, noticeTone]);

  // Kubernetes continue 指向旧快照；写入或手动刷新后从空游标获取新快照。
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
        ? '已保存「' + credentialTitle(resource as Credential) + '」'
        : '认证策略已保存',
    );
    refresh();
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

  return (
    <>
      <header className="page-heading">
        <h1>凭据</h1>
        <button
          className="button primary"
          disabled={opening || deleting}
          onClick={() => {
            setNotice('');
            setEditor({});
          }}
        >
          <Plus />
          创建{label}
        </button>
      </header>
      <div className="security-tabs" role="tablist" aria-label="凭据管理">
        {(['credentials', 'backend-security-policies'] as const).map((tab) => (
          <button
            key={tab}
            id={'security-' + tab}
            type="button"
            role="tab"
            aria-controls="security-content"
            aria-selected={kind === tab}
            tabIndex={kind === tab ? 0 : -1}
            onClick={() => onKindChange(tab)}
            onKeyDown={(event) => {
              if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return;
              event.preventDefault();
              const next = tab === 'credentials' ? 'backend-security-policies' : 'credentials';
              onKindChange(next);
            }}
          >
            {tab === 'credentials' ? 'API Key' : '认证策略'}
          </button>
        ))}
      </div>
      <div id="security-content" role="tabpanel" aria-labelledby={'security-' + kind}>
        {notice && (
          <div
            className={'notice ' + noticeTone}
            role={noticeTone === 'error' ? 'alert' : 'status'}
          >
            {notice}
            <button aria-label="关闭提示" onClick={() => setNotice('')}>
              ×
            </button>
          </div>
        )}
        <section className="panel">
          <header className="list-heading">
            <strong>{label}列表</strong>
            <div className="list-tools">
              {result.loading && result.page && (
                <span className="refresh-status" role="status">
                  正在更新列表…
                </span>
              )}
              <button
                className="icon-button"
                aria-label="刷新列表"
                disabled={result.loading || opening || deleting}
                onClick={() => {
                  setNotice('');
                  refresh();
                }}
              >
                <RefreshCw className={result.loading ? 'spinning' : ''} />
              </button>
            </div>
          </header>
          {result.error !== undefined && result.page && (
            <div className="notice error" role="alert">
              列表刷新失败：{errorMessage(result.error)}
            </div>
          )}
          {!result.page && result.loading ? (
            <StatePanel title="正在加载…" />
          ) : !result.page && result.error !== undefined ? (
            <StatePanel title="加载失败" message={errorMessage(result.error)} onRetry={refresh} />
          ) : !result.page?.items.length ? (
            <StatePanel
              title={(pageIndex > 0 || result.page?.nextPageToken ? '本页暂无' : '暂无') + label}
            />
          ) : (
            <div className="table-scroll" aria-busy={result.loading || opening || deleting}>
              <table>
                <thead>
                  <tr>
                    {kind === 'credentials' ? (
                      <>
                        <th>凭据名称</th>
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
                  {result.page.items.map((resource) => (
                    <tr key={resource.name} title={resource.name}>
                      {kind === 'credentials' ? (
                        <td>
                          <button
                            className="name-button"
                            title={resource.name}
                            disabled={opening || deleting || result.loading}
                            onClick={() => void open(resource, false)}
                          >
                            <KeyRound />
                            <span>{credentialTitle(resource as Credential)}</span>
                          </button>
                        </td>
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
                          disabled={opening || deleting || result.loading}
                          onDetail={() => void open(resource, false)}
                          onEdit={() => void open(resource, true)}
                          onDelete={() => {
                            setDeleteError('');
                            setCandidate(resource);
                          }}
                        />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {result.page && (
            <footer className="pagination">
              <span>本页 {result.page.items.length} 条</span>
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
          ) : (
            <PolicyEditor
              namespace={namespace}
              observed={editor.resource as BackendSecurityPolicy | undefined}
              onClose={() => setEditor(undefined)}
              onSaved={saved}
            />
          ))}
        {detail && (
          <SecurityDetail
            namespace={namespace}
            kind={kind}
            resource={detail}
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
                ? '确认删除「' + credentialTitle(candidate as Credential) + '」？'
                : '确认删除该认证策略？'}
            </p>
            <p className="mono muted">
              {namespace} · {candidate.name}
            </p>
            <p className="muted">
              {kind === 'credentials'
                ? '依赖该凭据的模型请求将在配置更新后被拒绝。'
                : '删除将取消该策略的认证配置，其余策略继续参与裁决。'}
            </p>
          </Confirm>
        )}
      </div>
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
