import { queryOptions } from '@tanstack/react-query';
import type { Kind } from '../domain/resources';
import { getResource, listResources, type ListQuery } from './resources';

export function resourceKey(namespace: string, kind: Kind) {
  return ['resources', namespace, kind] as const;
}

export function resourcePageQuery<K extends Kind>(namespace: string, kind: K, query: ListQuery) {
  return queryOptions({
    queryKey: [...resourceKey(namespace, kind), 'page', query],
    queryFn: ({ signal }) => listResources(namespace, kind, query, signal),
  });
}

export function resourceDetailQuery<K extends Kind>(namespace: string, kind: K, name: string) {
  return queryOptions({
    queryKey: [...resourceKey(namespace, kind), 'detail', name],
    queryFn: ({ signal }) => getResource(namespace, kind, name, signal),
    enabled: Boolean(name),
  });
}
