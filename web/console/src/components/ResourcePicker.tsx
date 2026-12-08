import { useCallback, useEffect, useState } from 'react';
import { getResource } from '../api/resources';
import { APIError, errorMessage } from '../api/client';
import { useResourcePage } from '../api/useResource';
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
  const [pageNum, setPageNum] = useState(1);
  const [revision, setRevision] = useState(0);
  const [selected, setSelected] = useState<AnyResource>();
  const result = useResourcePage(
    namespace,
    kind,
    { pageNum, pageSize: 20, displayName: search },
    revision,
  );
  const lookup = useCallback((query: string) => {
    setSearch(query);
    setPageNum(1);
  }, []);

  useEffect(() => {
    // 刚创建的资源可先使用写入响应展示，避免等待异步查询投影时丢失名称。
    setSelected((current) =>
      current?.name === value && current.namespace === namespace ? current : undefined,
    );
    if (!value) return;
    const controller = new AbortController();
    getResource(namespace, kind, value, controller.signal)
      .then((resource) => {
        if (!controller.signal.aborted) setSelected(resource);
      })
      .catch(() => {
        /* 保留缺失引用，交由资源状态报告，不能自动替换选择。 */
      });
    return () => controller.abort();
  }, [namespace, kind, value, revision]);

  const items = result.page?.items ?? [];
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
      loading={result.loading}
      error={result.error === undefined ? undefined : errorMessage(result.error)}
      onSearch={lookup}
      onChange={onChange}
      onRetry={() => setRevision((current) => current + 1)}
      createLabel={'新建' + labels[kind]}
      onCreate={
        onCreate
          ? () =>
              onCreate(kind, (resource) => {
                setSelected(resource);
                setSearch('');
                setPageNum(1);
                setRevision((current) => current + 1);
                onChange(resource.name);
              })
          : undefined
      }
    >
      {(pageNum > 1 || (result.page?.total ?? 0) > 20) && (
        <div className="picker-pages">
          <button
            type="button"
            disabled={result.loading || pageNum <= 1}
            onClick={() => setPageNum((current) => current - 1)}
          >
            上一页
          </button>
          <span>第 {pageNum} 页</span>
          <button
            type="button"
            disabled={result.loading || pageNum * 20 >= (result.page?.total ?? 0)}
            onClick={() => setPageNum((current) => current + 1)}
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
  const [gateway, setGateway] = useState<Gateway>();
  const [error, setError] = useState<unknown>();
  useEffect(() => {
    // 新建响应已经包含有效 Listener，查询投影尚未出现时先据此展示。
    setGateway(created);
    setError(undefined);
    if (!gatewayName) return;
    const controller = new AbortController();
    getResource(namespace, 'gateways', gatewayName, controller.signal).then(
      (resource) => {
        if (!controller.signal.aborted) setGateway(resource);
      },
      (cause) => {
        if (created && cause instanceof APIError && cause.status === 404) return;
        if (!controller.signal.aborted) setError(cause);
      },
    );
    return () => controller.abort();
  }, [namespace, gatewayName, created]);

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
  if (kind === 'ai-backends')
    return 'OpenAI · ' + ((resource as AIBackend).schema?.prefix || '/v1');
  if (kind === 'mcp-backends') return (resource as MCPBackend).path || '/mcp';
  return resource.name.slice(-8);
}
