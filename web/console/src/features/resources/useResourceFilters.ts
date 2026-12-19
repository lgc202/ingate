import { useState, useEffect, type FormEvent } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { SetURLSearchParams } from 'react-router-dom';
import { resourcePageQuery } from '../../api/resourceQueries';
import type { ListQuery } from '../../api/resources';
import type { Kind } from '../../domain/resources';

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
  const urlGateway = routeFilters ? (params.get('gateway') ?? '') : '';
  const urlBackend = routeFilters ? (params.get('backend') ?? '') : '';
  const [query, setQuery] = useState<ListQuery>({
    page: 1,
    pageSize: 20,
    gateway: urlGateway || undefined,
    backend: urlBackend || undefined,
  });
  const [draft, setDraft] = useState({
    q: '',
    gateway: urlGateway,
    backend: urlBackend,
  });

  useEffect(() => {
    if (!routeFilters) return;
    setDraft((current) =>
      current.gateway === urlGateway && current.backend === urlBackend
        ? current
        : { ...current, gateway: urlGateway, backend: urlBackend },
    );
    setQuery((current) =>
      (current.gateway ?? '') === urlGateway && (current.backend ?? '') === urlBackend
        ? current
        : {
            ...current,
            page: 1,
            gateway: urlGateway || undefined,
            backend: urlBackend || undefined,
          },
    );
  }, [routeFilters, urlGateway, urlBackend]);

  const result = useQuery(resourcePageQuery(namespace, kind, query));

  const clearFilters = () => {
    setDraft({ q: '', gateway: '', backend: '' });
    setQuery({ page: 1, pageSize: query.pageSize });
    if (routeFilters && (urlGateway || urlBackend)) {
      const next = new URLSearchParams(params);
      next.delete('gateway');
      next.delete('backend');
      setParams(next, { replace: true });
    }
  };

  const apply = (event: FormEvent) => {
    event.preventDefault();
    const q = draft.q.trim() || undefined;
    const gateway = routeFilters ? draft.gateway || undefined : undefined;
    const backend = routeFilters ? draft.backend || undefined : undefined;
    setQuery({ page: 1, pageSize: query.pageSize, q, gateway, backend });
    if (routeFilters) {
      setParams(
        {
          namespace,
          ...(kind !== defaultKind ? { kind } : {}),
          ...(gateway ? { gateway } : {}),
          ...(backend ? { backend } : {}),
        },
        { replace: true },
      );
    }
    if (query.page === 1 && query.q === q && query.gateway === gateway && query.backend === backend)
      void result.refetch();
  };

  const reset = () => {
    clearFilters();
    if (query.page === 1 && !query.q && !query.gateway && !query.backend) void result.refetch();
  };

  return { query, setQuery, draft, setDraft, result, apply, reset, clearFilters };
}
