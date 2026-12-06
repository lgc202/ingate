import { useEffect, useState } from 'react';
import { getSecurityResource } from '../api/security';
import { useSecurityPage } from '../api/useSecurityPage';
import { APIError, errorMessage } from '../api/client';
import { credentialTitle, type Credential, type CredentialType } from '../domain/security';
import { ResourceSelect } from './ResourceSelect';

export function CredentialPicker({
  namespace,
  value,
  onChange,
  onCreate,
  credentialType,
}: {
  namespace: string;
  value: string;
  onChange: (value: string) => void;
  onCreate?: (select: (credential: Credential) => void) => void;
  credentialType?: CredentialType;
}) {
  const [tokens, setTokens] = useState(['']);
  const [pageIndex, setPageIndex] = useState(0);
  const [revision, setRevision] = useState(0);
  const [selected, setSelected] = useState<Credential>();
  const [selectionError, setSelectionError] = useState('');
  const result = useSecurityPage(
    namespace,
    'credentials',
    20,
    tokens[pageIndex],
    revision,
    undefined,
    credentialType,
  );
  const isTLS = credentialType === 'CREDENTIAL_TYPE_TLS_CERTIFICATE';
  const items = result.page?.items ?? [];

  useEffect(() => {
    setSelected((current) =>
      current?.name === value && current.namespace === namespace ? current : undefined,
    );
    setSelectionError('');
    if (!value) return;
    const controller = new AbortController();
    getSecurityResource(namespace, 'credentials', value, controller.signal).then(
      (credential) => {
        if (!controller.signal.aborted) setSelected(credential);
      },
      (cause) => {
        // 原生策略也可引用未纳入凭据管理的 Secret，保留其引用标识。
        if (cause instanceof APIError && cause.status === 404) return;
        if (!controller.signal.aborted) setSelectionError(errorMessage(cause));
      },
    );

    return () => controller.abort();
  }, [namespace, value, revision]);

  const option = (credential: Credential) => ({
    value: credential.name,
    label: credentialTitle(credential),
    detail:
      items.filter((item) => credentialTitle(item) === credentialTitle(credential)).length > 1
        ? credential.name
        : isTLS
          ? 'TLS 证书'
          : 'API Key',
  });

  return (
    <ResourceSelect
      label={isTLS ? 'TLS 证书' : '服务凭据'}
      value={value}
      options={items.map(option)}
      selected={selected?.name === value ? option(selected) : undefined}
      loading={result.loading}
      error={result.error === undefined ? selectionError : errorMessage(result.error)}
      onChange={onChange}
      onRetry={() => {
        setTokens(['']);
        setPageIndex(0);
        setRevision((current) => current + 1);
      }}
      searchPlaceholder="搜索本页凭据…"
      createLabel="新建凭据"
      onCreate={
        onCreate
          ? () =>
              onCreate((credential) => {
                setSelected(credential);
                setTokens(['']);
                setPageIndex(0);
                setRevision((current) => current + 1);
                onChange(credential.name);
              })
          : undefined
      }
    >
      {(pageIndex > 0 || result.page?.nextPageToken) && (
        <div className="picker-pages">
          <button
            type="button"
            disabled={result.loading || pageIndex === 0}
            onClick={() => setPageIndex((index) => index - 1)}
          >
            上一页
          </button>
          <span>第 {pageIndex + 1} 页</span>
          <button
            type="button"
            disabled={result.loading || !result.page?.nextPageToken}
            onClick={() => {
              setTokens((previous) => [
                ...previous.slice(0, pageIndex + 1),
                result.page!.nextPageToken,
              ]);
              setPageIndex((index) => index + 1);
            }}
          >
            下一页
          </button>
        </div>
      )}
    </ResourceSelect>
  );
}

export function CredentialName({ namespace, name }: { namespace: string; name: string }) {
  const key = JSON.stringify([namespace, name]);
  const [resolved, setResolved] = useState<{ key: string; label: string }>();

  useEffect(() => {
    const controller = new AbortController();
    getSecurityResource(namespace, 'credentials', name, controller.signal).then(
      (credential) => {
        if (!controller.signal.aborted) setResolved({ key, label: credentialTitle(credential) });
      },
      () => {
        /* 原生策略可引用外部维护的 Secret，详情保留实际引用名称。 */
      },
    );

    return () => controller.abort();
  }, [namespace, name, key]);

  return <span title={name}>{resolved?.key === key ? resolved.label : name}</span>;
}
