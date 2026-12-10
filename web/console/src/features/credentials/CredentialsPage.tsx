import { CredentialsHeader } from './CredentialsHeader';
import { useEffect, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { errorMessage } from '../../api/client';
import {
  deleteSecurityResource,
  getSecurityResource,
  updateConsumerKey,
  type CreatedConsumerKey,
} from '../../api/security';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { securityDetailQuery, securityKey, securityPageQuery } from '../../api/securityQueries';
import {
  consumerKeyTitle,
  type ConsumerKey,
  type SecurityKind,
  type SecurityResource,
} from '../../domain/security';
import { title } from '../../domain/resources';
import { CredentialsTable } from './CredentialsTable';
import { CredentialOverlays } from './CredentialOverlays';
import { useCredentialServiceRefs } from './useCredentialServiceRefs';

export function CredentialsPage({ namespace }: { namespace: string }) {
  const [params, setParams] = useSearchParams();
  const view = params.get('view');
  const consumerName = params.get('consumerName') ?? '';
  const certificateView = view === 'certificates';
  const kind: SecurityKind =
    view === 'consumer-keys' && consumerName
      ? 'consumer-keys'
      : view === 'consumers' || view === 'consumer-keys'
        ? 'consumers'
        : 'credentials';

  return (
    <SecurityCollection
      key={JSON.stringify([namespace, kind, consumerName, certificateView])}
      namespace={namespace}
      kind={kind}
      consumerName={consumerName}
      certificateView={certificateView}
      onKindChange={(next) => {
        if (next === (certificateView ? 'certificates' : kind)) return;
        const nextView = next === 'consumers' || next === 'certificates' ? next : undefined;
        setParams({ namespace, ...(nextView ? { view: nextView } : {}) });
      }}
      onOpenKeys={(name) => setParams({ namespace, view: 'consumer-keys', consumerName: name })}
    />
  );
}

const labels: Record<SecurityKind, string> = {
  credentials: '服务凭据',
  consumers: '调用方',
  'consumer-keys': '调用密钥',
};

function SecurityCollection({
  namespace,
  kind,
  consumerName,
  certificateView,
  onKindChange,
  onOpenKeys,
}: {
  namespace: string;
  kind: SecurityKind;
  consumerName: string;
  certificateView: boolean;
  onKindChange: (kind: SecurityKind | 'certificates') => void;
  onOpenKeys: (name: string) => void;
}) {
  const [tokens, setTokens] = useState(['']);
  const [pageIndex, setPageIndex] = useState(0);
  const [pageSize, setPageSize] = useState(20);
  const queryClient = useQueryClient();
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
  const openingRequest = useRef<AbortController | undefined>(undefined);
  const result = useQuery(
    securityPageQuery(
      namespace,
      kind,
      pageSize,
      tokens[pageIndex],
      consumerName,
      certificateView ? 'CREDENTIAL_TYPE_TLS_CERTIFICATE' : 'CREDENTIAL_TYPE_API_KEY',
    ),
  );
  const consumerQuery = useQuery(
    securityDetailQuery(namespace, 'consumers', kind === 'consumer-keys' ? consumerName : ''),
  );
  const consumer = consumerQuery.isError ? undefined : consumerQuery.data;
  const consumerError = consumerQuery.isError ? errorMessage(consumerQuery.error) : '';
  const label = certificateView ? 'TLS 证书' : labels[kind];
  const canCreate = kind !== 'consumer-keys' || consumer !== undefined;

  useEffect(() => () => openingRequest.current?.abort(), []);
  useEffect(() => {
    if (!notice || noticeTone !== 'success') return;
    const timer = setTimeout(() => setNotice(''), 5000);
    return () => clearTimeout(timer);
  }, [notice, noticeTone]);

  const serviceRefs = useCredentialServiceRefs(
    namespace,
    kind === 'credentials' && !certificateView,
  );

  const refresh = () => {
    setTokens(['']);
    setPageIndex(0);
    void queryClient.invalidateQueries({ queryKey: securityKey(namespace) });
  };

  const saved = (resource: SecurityResource) => {
    setEditor(undefined);
    setNoticeTone('success');
    setNotice(`已保存${label}「${title(resource)}」`);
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

  const refreshList = () => {
    setNotice('');
    refresh();
  };

  const create = () => {
    setNotice('');
    setEditor({});
  };

  return (
    <div className="list-page">
      <CredentialsHeader
        kind={kind}
        label={label}
        certificateView={certificateView}
        consumerLabel={consumer ? title(consumer) : consumerName}
        fetching={result.isFetching}
        busy={opening || deleting}
        canCreate={canCreate}
        onKindChange={onKindChange}
        onRefresh={refreshList}
        onCreate={create}
      />

      <div className="collection-body" id="security-content">
        {consumerError && (
          <div className="notice error" role="alert">
            加载调用方失败。{consumerError}
          </div>
        )}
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

        <CredentialsTable
          namespace={namespace}
          kind={kind}
          certificateView={certificateView}
          label={label}
          data={result.data}
          fetching={result.isFetching}
          error={result.error}
          services={serviceRefs.data}
          servicesError={serviceRefs.isError}
          pageIndex={pageIndex}
          pageSize={pageSize}
          busy={opening || deleting}
          toggling={Boolean(togglingName)}
          canCreate={canCreate}
          refresh={refresh}
          onCreate={create}
          onOpen={(resource, editing) => void open(resource, editing)}
          onOpenKeys={onOpenKeys}
          onDelete={(resource) => {
            setDeleteError('');
            setCandidate(resource);
          }}
          onToggle={(key) => void toggleConsumerKey(key)}
          onPageSizeChange={(size) => {
            setPageSize(size);
            refresh();
          }}
          onPrevious={() => setPageIndex((value) => value - 1)}
          onNext={() => {
            const token = result.data?.nextPageToken;
            if (!token) return;
            setTokens((previous) => [...previous.slice(0, pageIndex + 1), token]);
            setPageIndex((value) => value + 1);
          }}
        />

        <CredentialOverlays
          namespace={namespace}
          kind={kind}
          certificateView={certificateView}
          label={label}
          editor={editor}
          consumer={consumer}
          createdSecret={createdSecret}
          detail={detail}
          services={serviceRefs.data}
          servicesError={serviceRefs.isError}
          candidate={candidate}
          deleting={deleting}
          deleteError={deleteError}
          saved={saved}
          onCreated={(created) => {
            setEditor(undefined);
            setCreatedSecret(created);
            setNoticeTone('success');
            setNotice('已生成调用密钥「' + consumerKeyTitle(created.consumerKey) + '」');
            refresh();
          }}
          onCloseEditor={() => setEditor(undefined)}
          onCloseSecret={() => setCreatedSecret(undefined)}
          onCloseDetail={() => setDetail(undefined)}
          onEdit={(resource) => {
            setEditor({ resource });
            setDetail(undefined);
          }}
          onCloseConfirm={() => setCandidate(undefined)}
          onConfirm={() => void remove()}
          onOpenKeys={onOpenKeys}
        />
      </div>
    </div>
  );
}
