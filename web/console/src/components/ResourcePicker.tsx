import { useCallback, useState } from 'react';
import { APIError, errorMessage } from '../api/client';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { resourceDetailQuery, resourceKey, resourcePageQuery } from '../api/resourceQueries';
import { aiProviderLabels, normalizeAIProvider } from '../domain/aiProviders';
import {
  labels,
  title,
  type Kind,
  type AnyResource,
  type Gateway,
  type Backend,
  type AIBackend,
  type MCPBackend,
} from '../domain/resources';
import { ResourceSelect } from './ResourceSelect';

export type CreateResource = (kind: Kind, onCreated: (resource: AnyResource) => void) => void;

export function ResourcePicker({
  namespace,
  kind,
  label,
  value,
  required = true,
  onChange,
  onCreate,
}: {
  namespace: string;
  kind: Kind;
  label: string;
  value: string;
  required?: boolean;
  onChange: (value: string) => void;
  onCreate?: CreateResource;
}) {
  const [search, setSearch] = useState('');
  const [page, setPage] = useState(1);
  const queryClient = useQueryClient();
  const [created, setCreated] = useState<AnyResource>();
  const result = useQuery(resourcePageQuery(namespace, kind, { page, pageSize: 20, q: search }));
  const detail = useQuery(resourceDetailQuery(namespace, kind, value));
  const selected =
    detail.data ??
    (created?.name === value && created.namespace === namespace ? created : undefined);
  const lookup = useCallback((query: string) => {
    setSearch(query);
    setPage(1);
  }, []);

  const items = result.data?.items ?? [];
  const option = (resource: AnyResource) => ({
    value: resource.name,
    label: title(resource),
    detail:
      describeResource(kind, resource) +
      (items.filter((item) => title(item) === title(resource)).length > 1
        ? ' · ' + resource.name.slice(-8)
        : ''),
  });

  return (
    <ResourceSelect
      label={label}
      value={value}
      required={required}
      options={items.map(option)}
      selected={selected?.name === value ? option(selected) : undefined}
      loading={result.isFetching}
      error={!result.isError ? undefined : errorMessage(result.error)}
      onSearch={lookup}
      onChange={onChange}
      onRetry={() => void result.refetch()}
      createLabel={'新建' + labels[kind]}
      onCreate={
        onCreate
          ? () =>
              onCreate(kind, (resource) => {
                setCreated(resource);
                setSearch('');
                setPage(1);
                void queryClient.invalidateQueries({ queryKey: resourceKey(namespace, kind) });
                onChange(resource.name);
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

export function ListenerPicker({
  namespace,
  gatewayName,
  value,
  onChange,
  created,
}: {
  namespace: string;
  gatewayName: string;
  created?: Gateway;
  value: string;
  onChange: (value: string) => void;
}) {
  const detail = useQuery(resourceDetailQuery(namespace, 'gateways', gatewayName));
  // 新建响应已经包含有效 Listener，查询投影尚未出现时先据此展示。
  const gateway = detail.data ?? (created?.name === gatewayName ? created : undefined);
  const error =
    detail.isError && !(created && detail.error instanceof APIError && detail.error.status === 404)
      ? detail.error
      : undefined;

  return (
    <div>
      <select
        aria-label="监听入口"
        value={value}
        disabled={!gatewayName}
        onChange={(event) => onChange(event.target.value)}
      >
        <option value="">{gatewayName ? '全部合格入口' : '请先选择网关'}</option>
        {value && !gateway?.listeners?.some((listener) => listener.name === value) && (
          <option value={value}>{value} · 未在当前网关中找到</option>
        )}
        {gateway?.listeners?.map((listener) => (
          <option key={listener.name} value={listener.name}>
            {listener.name} · :{listener.port} · {listener.hostname || '全部主机名'}
          </option>
        ))}
      </select>
      {error !== undefined && <p className="error">{errorMessage(error)}</p>}
    </div>
  );
}

function describeResource(kind: Kind, resource: AnyResource): string {
  if (kind === 'gateways')
    return (
      (resource as Gateway).listeners
        ?.map((listener) => ':' + listener.port + ' · ' + (listener.hostname || '全部主机名'))
        .join(' / ') || '尚无监听入口'
    );
  if (kind === 'backends') {
    const backend = resource as Backend;
    return (
      (backend.tls ? 'HTTPS' : 'HTTP') +
      ' · ' +
      (backend.endpoints?.map((endpoint) => endpoint.address + ':' + endpoint.port).join(', ') ||
        '尚无服务地址')
    );
  }
  if (kind === 'ai-backends') {
    const ai = resource as AIBackend;
    return `${aiProviderLabels[normalizeAIProvider(ai.provider)]} · ${ai.basePath || '/v1'}`;
  }
  if (kind === 'mcp-backends') return (resource as MCPBackend).path || '/mcp';
  return resource.name.slice(-8);
}
