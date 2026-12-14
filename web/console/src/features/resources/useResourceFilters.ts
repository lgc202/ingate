import { useState, useEffect, type FormEvent } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { SetURLSearchParams } from 'react-router-dom';
import { resourcePageQuery } from '../../api/resourceQueries';
import type { ListQuery } from '../../api/resources';
import { isUpstreamServiceKind, type Kind } from '../../domain/resources';

export function useResourceFilters({
  namespace,
  kind,
  defaultKind,
  routeFilters,
  params,
  setParams,
}: {
  namespace: string;
  kind: Kind;
  defaultKind: Kind;
  routeFilters: boolean;
  params: URLSearchParams;
  setParams: SetURLSearchParams;
}) {
  const urlGateway = routeFilters ? (params.get('gatewayName') ?? '') : '';
  const urlBackend = routeFilters ? (params.get('backendName') ?? '') : '';
  const [query, setQuery] = useState<ListQuery>({
    pageNum: 1,
    pageSize: 20,
    gatewayName: urlGateway || undefined,
    backendName: urlBackend || undefined,
  });
  const [draft, setDraft] = useState({
    displayName: '',
    gatewayName: urlGateway,
    backendName: urlBackend,
  });

  // URL 中的 gatewayName / backendName 变化时（例如从网关或服务列表点「查看路由」），同步筛选条件。
  useEffect(() => {
    if (!routeFilters) return;
    setDraft((current) =>
      current.gatewayName === urlGateway && current.backendName === urlBackend
        ? current
        : { ...current, gatewayName: urlGateway, backendName: urlBackend },
    );
    setQuery((current) =>
      (current.gatewayName ?? '') === urlGateway && (current.backendName ?? '') === urlBackend
        ? current
        : {
            ...current,
            pageNum: 1,
            gatewayName: urlGateway || undefined,
            backendName: urlBackend || undefined,
          },
    );
  }, [routeFilters, urlGateway, urlBackend]);

  const listQuery: ListQuery = isUpstreamServiceKind(kind)
    ? { ...query, includeSummary: true }
    : query;
  const result = useQuery(resourcePageQuery(namespace, kind, listQuery));

  const clearFilters = () => {
    setDraft({ displayName: '', gatewayName: '', backendName: '' });
    setQuery({ pageNum: 1, pageSize: query.pageSize });
    if (routeFilters && (urlGateway || urlBackend)) {
      const next = new URLSearchParams(params);
      next.delete('gatewayName');
      next.delete('backendName');
      setParams(next, { replace: true });
    }
  };

  const apply = (event: FormEvent) => {
    event.preventDefault();
    const displayName = draft.displayName.trim() || undefined;
    const gatewayName = routeFilters ? draft.gatewayName || undefined : undefined;
    const backendName = routeFilters ? draft.backendName || undefined : undefined;
    setQuery({ pageNum: 1, pageSize: query.pageSize, displayName, gatewayName, backendName });
    if (routeFilters) {
      setParams(
        {
          namespace,
          ...(kind !== defaultKind ? { kind } : {}),
          ...(gatewayName ? { gatewayName } : {}),
          ...(backendName ? { backendName } : {}),
        },
        { replace: true },
      );
    }
    if (
      query.pageNum === 1 &&
      query.displayName === displayName &&
      query.gatewayName === gatewayName &&
      query.backendName === backendName
    )
      void result.refetch();
  };

  const reset = () => {
    clearFilters();
    if (query.pageNum === 1 && !query.displayName && !query.gatewayName && !query.backendName)
      void result.refetch();
  };

  return { query, setQuery, draft, setDraft, result, apply, reset, clearFilters };
}
