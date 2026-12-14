import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { securityDetailQuery, securityKey, securityPageQuery } from '../api/securityQueries';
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
  const queryClient = useQueryClient();
  const [created, setCreated] = useState<Credential>();

  useEffect(() => {
    setTokens(['']);
    setPageIndex(0);
  }, [namespace, credentialType]);

  const result = useQuery(
    securityPageQuery(
      namespace,
      'credentials',
      20,
      tokens[pageIndex] ?? '',
      undefined,
      credentialType,
    ),
  );
  const detail = useQuery(securityDetailQuery(namespace, 'credentials', value));
  const selected =
    detail.data ??
    (created?.name === value && created.namespace === namespace ? created : undefined);
  // 上游服务也可引用未纳入凭据管理的 Secret，保留其引用标识。
  const selectionError =
    detail.error && !(detail.error instanceof APIError && detail.error.status === 404)
      ? errorMessage(detail.error)
      : '';
  const isTLSFilter = credentialType === 'CREDENTIAL_TYPE_TLS_CERTIFICATE';
  const items = result.data?.items ?? [];

  const option = (credential: Credential) => ({
    value: credential.name,
    label: credentialTitle(credential),
    detail:
      items.filter((item) => credentialTitle(item) === credentialTitle(credential)).length > 1
        ? credential.name
        : credential.type === 'CREDENTIAL_TYPE_TLS_CERTIFICATE'
          ? 'TLS 证书'
          : 'API Key',
  });

  return (
    <ResourceSelect
      label={isTLSFilter ? 'TLS 证书' : '服务凭据'}
      value={value}
      options={items.map(option)}
      selected={selected?.name === value ? option(selected) : undefined}
      loading={result.isFetching}
      error={!result.isError ? selectionError : errorMessage(result.error)}
      onChange={onChange}
      onRetry={() => {
        setTokens(['']);
        setPageIndex(0);
        void queryClient.invalidateQueries({ queryKey: securityKey(namespace, 'credentials') });
      }}
      searchPlaceholder="搜索本页凭据…"
      createLabel="新建凭据"
      onCreate={
        onCreate
          ? () =>
              onCreate((credential) => {
                setCreated(credential);
                setTokens(['']);
                setPageIndex(0);
                void queryClient.invalidateQueries({
                  queryKey: securityKey(namespace, 'credentials'),
                });
                onChange(credential.name);
              })
          : undefined
      }
    >
      {(pageIndex > 0 || result.data?.nextPageToken) && (
        <div className="picker-pages">
          <button
            type="button"
            disabled={result.isFetching || pageIndex === 0}
            onClick={() => setPageIndex((index) => index - 1)}
          >
            上一页
          </button>
          <span>第 {pageIndex + 1} 页</span>
          <button
            type="button"
            disabled={result.isFetching || !result.data?.nextPageToken}
            onClick={() => {
              setTokens((previous) => [
                ...previous.slice(0, pageIndex + 1),
                result.data!.nextPageToken,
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
