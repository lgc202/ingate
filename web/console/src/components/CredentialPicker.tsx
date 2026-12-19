import { useCallback, useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { securityDetailQuery, securityKey, securityPageQuery } from '../api/securityQueries';
import { APIError, errorMessage } from '../api/client';
import {
  credentialTitle,
  credentialTypeLabels,
  type Credential,
  type CredentialType,
} from '../domain/security';
import { ResourceSelect } from './ResourceSelect';

export function CredentialPicker({
  namespace,
  value,
  onChange,
  onCreate,
  credentialType,
  required = true,
}: {
  namespace: string;
  value: string;
  onChange: (value: string) => void;
  onCreate?: (select: (credential: Credential) => void) => void;
  credentialType?: CredentialType;
  required?: boolean;
}) {
  const [search, setSearch] = useState('');
  const [page, setPage] = useState(1);
  const queryClient = useQueryClient();
  const [created, setCreated] = useState<Credential>();

  useEffect(() => {
    setPage(1);
    setSearch('');
  }, [namespace, credentialType]);

  const lookup = useCallback((q: string) => {
    setSearch(q);
    setPage(1);
  }, []);

  const result = useQuery(
    securityPageQuery(namespace, 'credentials', page, 20, undefined, credentialType, search),
  );
  const detail = useQuery(securityDetailQuery(namespace, 'credentials', value));
  const selected =
    detail.data ??
    (created?.name === value && created.namespace === namespace ? created : undefined);
  const selectionError =
    detail.error && !(detail.error instanceof APIError && detail.error.status === 404)
      ? errorMessage(detail.error)
      : '';
  const items = result.data?.items ?? [];

  const option = (credential: Credential) => ({
    value: credential.name,
    label: credentialTitle(credential),
    detail:
      items.filter((item) => credentialTitle(item) === credentialTitle(credential)).length > 1
        ? credential.name
        : (credentialTypeLabels[credential.type] ?? credential.type),
  });

  const label =
    credentialType === 'tls'
      ? 'TLS 证书'
      : credentialType === 'ca_bundle'
        ? '自定义 CA 证书束'
        : '服务凭据';

  return (
    <ResourceSelect
      label={label}
      value={value}
      required={required}
      options={items.map(option)}
      selected={selected?.name === value ? option(selected) : undefined}
      loading={result.isFetching}
      error={!result.isError ? selectionError : errorMessage(result.error)}
      onSearch={lookup}
      onChange={onChange}
      onRetry={() => {
        setPage(1);
        void queryClient.invalidateQueries({ queryKey: securityKey(namespace, 'credentials') });
      }}
      searchPlaceholder="搜索凭据…"
      createLabel="新建凭据"
      onCreate={
        onCreate
          ? () =>
              onCreate((credential) => {
                setCreated(credential);
                setPage(1);
                void queryClient.invalidateQueries({
                  queryKey: securityKey(namespace, 'credentials'),
                });
                onChange(credential.name);
              })
          : undefined
      }
    >
      {(page > 1 || (result.data?.total ?? 0) > 20) && (
        <div className="picker-pages">
          <button
            type="button"
            disabled={result.isFetching || page <= 1}
            onClick={() => setPage((current) => current - 1)}
          >
            上一页
          </button>
          <span>第 {page} 页</span>
          <button
            type="button"
            disabled={result.isFetching || page * 20 >= (result.data?.total ?? 0)}
            onClick={() => setPage((current) => current + 1)}
          >
            下一页
          </button>
        </div>
      )}
    </ResourceSelect>
  );
}
