import { queryOptions, useQueries } from '@tanstack/react-query';
import { useMemo } from 'react';
import type { Gateway, Kind, ParentRef } from '../domain/resources';
import { errorMessage } from './client';
import {
  discoverAIBackendModels,
  discoverMCPBackendTools,
  getResource,
  listMCPRoutes,
  listModelRoutes,
  listResources,
  type ListQuery,
} from './resources';

export function resourceKey(namespace: string, kind: Kind) {
  return ['resources', namespace, kind] as const;
}

export function resourcePageQuery<K extends Kind>(namespace: string, kind: K, query: ListQuery) {
  return queryOptions({
    queryKey: [...resourceKey(namespace, kind), 'page', query],
    queryFn: ({ signal }) => listResources(namespace, kind, query, signal),
  });
}

export function resourceDetailQuery<K extends Kind>(
  namespace: string,
  kind: K,
  name: string,
  includeObservation = false,
) {
  return queryOptions({
    queryKey: [...resourceKey(namespace, kind), 'detail', name, includeObservation],
    queryFn: ({ signal }) => getResource(namespace, kind, name, signal, includeObservation),
    enabled: Boolean(namespace && name),
  });
}

export function allModelRoutesQuery(namespace: string) {
  return queryOptions({
    queryKey: [...resourceKey(namespace, 'model-routes'), 'all'],
    queryFn: ({ signal }) => listModelRoutes(namespace, signal),
    enabled: Boolean(namespace),
  });
}

export function allMCPRoutesQuery(namespace: string) {
  return queryOptions({
    queryKey: [...resourceKey(namespace, 'mcp-routes'), 'all'],
    queryFn: ({ signal }) => listMCPRoutes(namespace, signal),
    enabled: Boolean(namespace),
  });
}

export function aiBackendModelsQuery(namespace: string, name: string, version?: string) {
  return queryOptions({
    queryKey: [...resourceKey(namespace, 'ai-backends'), 'models', name, version ?? ''],
    queryFn: ({ signal }) => discoverAIBackendModels(namespace, name, signal),
    enabled: Boolean(namespace && name),
  });
}

export function mcpBackendToolsQuery(namespace: string, name: string, version?: string) {
  return queryOptions({
    queryKey: [...resourceKey(namespace, 'mcp-backends'), 'tools', name, version ?? ''],
    queryFn: ({ signal }) => discoverMCPBackendTools(namespace, name, signal),
    enabled: Boolean(namespace && name),
  });
}

export function useRouteGateways(namespace: string, parentRefs?: ParentRef[]) {
  const names = useMemo(
    () => [...new Set((parentRefs ?? []).map((parent) => parent.name).filter(Boolean))],
    [parentRefs],
  );
  const results = useQueries({
    queries: names.map((name) => resourceDetailQuery(namespace, 'gateways', name)),
  });

  const gateways = useMemo(
    () => results.flatMap((result) => (result.data ? [result.data as Gateway] : [])),
    [results],
  );
  const settled = results.every((result) => !result.isPending);
  const failure = results.find((result) => result.isError)?.error;

  return {
    gateways,
    settled,
    error: failure ? errorMessage(failure) : undefined,
  };
}
