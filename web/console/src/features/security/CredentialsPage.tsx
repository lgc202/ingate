import { useEffect, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { errorMessage } from '../../api/client';
import {
  deleteSecurityResource,
  getSecurityResource,
  updateConsumerKey,
  type CreatedConsumerKey,
} from '../../api/security';
import { resourceKey } from '../../api/resourceQueries';
import { securityDetailQuery, securityKey, securityPageQuery } from '../../api/securityQueries';
import {
  consumerKeyTitle,
  credentialTitle,
  type Consumer,
  type ConsumerKey,
  type Credential,
  type CredentialType,
  type SecurityKind,
  type SecurityResource,
} from '../../domain/security';
import { NoticeBanner } from '../../components/ui';
import { useNotice } from '../../components/useNotice';
import { title } from '../../domain/resources';
import { CredentialsHeader, type SecurityTab } from './CredentialsHeader';
import { CredentialsTable } from './CredentialsTable';
import { CredentialOverlays } from './CredentialOverlays';

export function CredentialsPage({ namespace }: { namespace: string }) {
  const [params, setParams] = useSearchParams();
  const view = params.get('view');
  const consumer = params.get('consumer') ?? '';
  const kind: SecurityKind =
    view === 'consumer-keys' && consumer
      ? 'consumer-keys'
      : view === 'consumers' || view === 'consumer-keys'
        ? 'consumers'
        : 'credentials';
  const credentialType: CredentialType =
    view === 'certificates' || view === 'tls'
      ? 'tls'
      : view === 'ca_bundle'
        ? 'ca_bundle'
        : 'api_key';

  return (
    <SecurityCollection
      key={JSON.stringify([namespace, kind, consumer, credentialType])}
      namespace={namespace}
      kind={kind}
      consumer={consumer}
      credentialType={credentialType}
      onTabChange={(next: SecurityTab) => {
        if (next === 'consumers') {
          setParams({ namespace, view: 'consumers' });
        } else if (next === 'tls') {
          setParams({ namespace, view: 'certificates' });
        } else if (next === 'ca_bundle') {
          setParams({ namespace, view: 'ca_bundle' });
        } else {
          setParams({ namespace });
        }
      }}
      onOpenKeys={(name) => setParams({ namespace, view: 'consumer-keys', consumer: name })}
    />
  );
}

const labels: Record<SecurityKind, string> = {
  credentials: '服务凭据',
  consumers: '调用方',
  'consumer-keys': '调用密钥',
};

function credentialViewLabel(type: CredentialType): string {
  if (type === 'tls') return 'TLS 证书';
  if (type === 'ca_bundle') return '自定义 CA';
  return '服务凭据';
}

function SecurityCollection({
  namespace,
  kind,
  consumer: consumerName,
  credentialType,
  onTabChange,
  onOpenKeys,
}: {
  namespace: string;
  kind: SecurityKind;
  consumer: string;
  credentialType: CredentialType;
  onTabChange: (tab: SecurityTab) => void;
  onOpenKeys: (name: string) => void;
}) {
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const queryClient = useQueryClient();
  const { notice, showSuccess, showError, clear: clearNotice } = useNotice(5000);
  const [opening, setOpening] = useState(false);
  const [editor, setEditor] = useState<{ resource?: SecurityResource }>();
  const [detail, setDetail] = useState<SecurityResource>();
  const [candidate, setCandidate] = useState<SecurityResource>();
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState('');
  const [togglingName, setTogglingName] = useState('');
  const [createdSecret, setCreatedSecret] = useState<CreatedConsumerKey>();
  const openingRequest = useRef<AbortController | undefined>(undefined);
  const toggleRequest = useRef<AbortController | undefined>(undefined);
  const mounted = useRef(true);

  const result = useQuery(
    securityPageQuery(
      namespace,
      kind,
      page,
      pageSize,
      kind === 'consumer-keys' ? consumerName : undefined,
      kind === 'credentials' ? credentialType : undefined,
    ),
  );
  const consumerQuery = useQuery(
    securityDetailQuery(namespace, 'consumers', kind === 'consumer-keys' ? consumerName : ''),
  );
  const consumer = consumerQuery.isError ? undefined : consumerQuery.data;
  const consumerError = consumerQuery.isError ? errorMessage(consumerQuery.error) : '';
  const label = kind === 'credentials' ? credentialViewLabel(credentialType) : labels[kind];
  const canCreate = kind !== 'consumer-keys' || consumer !== undefined;

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      openingRequest.current?.abort();
      toggleRequest.current?.abort();
    };
  }, []);

  const refresh = () => {
    setPage(1);
    void queryClient.invalidateQueries({ queryKey: securityKey(namespace) });
  };

  const invalidateRelatedServices = () => {
    if (kind !== 'credentials') return;
    void queryClient.invalidateQueries({ queryKey: resourceKey(namespace, 'ai-backends') });
    void queryClient.invalidateQueries({ queryKey: resourceKey(namespace, 'mcp-backends') });
  };

  const saved = (resource: SecurityResource) => {
    setEditor(undefined);
    const resourceTitle =
      kind === 'credentials'
        ? credentialTitle(resource as Credential)
        : kind === 'consumer-keys'
          ? consumerKeyTitle(resource as ConsumerKey)
          : title(resource as Consumer);
    showSuccess(`已保存${label}「${resourceTitle}」`);
    invalidateRelatedServices();
    refresh();
  };

  const toggleConsumerKey = async (key: ConsumerKey) => {
    if (togglingName || opening || deleting) return;
    toggleRequest.current?.abort();
    const controller = new AbortController();
    toggleRequest.current = controller;
    setTogglingName(key.name);
    clearNotice();
    try {
      const current = await getSecurityResource(
        namespace,
        'consumer-keys',
        key.name,
        controller.signal,
      );
      if (controller.signal.aborted || !mounted.current) return;
      const nextEnabled = !current.enabled;
      await updateConsumerKey(namespace, current, {
        displayName: current.displayName,
        enabled: nextEnabled,
        expiresAt: current.expiresAt ?? null,
      });
      if (controller.signal.aborted || !mounted.current) return;
      showSuccess(
        (nextEnabled ? '已启用调用密钥「' : '已停用调用密钥「') + consumerKeyTitle(current) + '」',
      );
      refresh();
    } catch (cause) {
      if (!controller.signal.aborted && mounted.current) {
        showError(cause);
      }
    } finally {
      if (!controller.signal.aborted && mounted.current) {
        setTogglingName('');
      }
    }
  };

  const open = async (resource: SecurityResource, editing: boolean) => {
    openingRequest.current?.abort();
    const controller = new AbortController();
    openingRequest.current = controller;
    setOpening(true);
    clearNotice();

    try {
      const current = await getSecurityResource(namespace, kind, resource.name, controller.signal);
      if (controller.signal.aborted) return;
      if (editing) setEditor({ resource: current });
      else setDetail(current);
    } catch (cause) {
      if (!controller.signal.aborted) {
        showError(cause);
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
      showSuccess(label + '已删除');
      invalidateRelatedServices();
      refresh();
    } catch (cause) {
      setDeleteError(errorMessage(cause));
    } finally {
      setDeleting(false);
    }
  };

  const refreshList = () => {
    clearNotice();
    refresh();
  };

  const create = () => {
    clearNotice();
    setEditor({});
  };

  return (
    <div className="list-page">
      <CredentialsHeader
        kind={kind}
        label={label}
        credentialType={credentialType}
        consumerLabel={consumer ? title(consumer) : consumerName}
        fetching={result.isFetching}
        busy={opening || deleting}
        canCreate={canCreate}
        onTabChange={onTabChange}
        onRefresh={refreshList}
        onCreate={create}
      />

      <div className="collection-body" id="security-content">
        {consumerError && (
          <div className="notice error" role="alert">
            加载调用方失败。{consumerError}
          </div>
        )}
        <NoticeBanner notice={notice} onClose={clearNotice} />

        <CredentialsTable
          namespace={namespace}
          kind={kind}
          credentialType={credentialType}
          label={label}
          data={result.data}
          fetching={result.isFetching}
          error={result.error}
          page={page}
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
          onPrevious={() => setPage((value) => Math.max(1, value - 1))}
          onNext={() => setPage((value) => value + 1)}
        />

        <CredentialOverlays
          namespace={namespace}
          kind={kind}
          credentialType={credentialType}
          label={label}
          editor={editor}
          consumer={consumer}
          createdSecret={createdSecret}
          detail={detail}
          candidate={candidate}
          deleting={deleting}
          deleteError={deleteError}
          saved={saved}
          onCreated={(created) => {
            setEditor(undefined);
            setCreatedSecret(created);
            showSuccess('已生成调用密钥「' + consumerKeyTitle(created) + '」');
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
