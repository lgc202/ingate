import { queryOptions, useQueries } from '@tanstack/react-query';
import { useMemo } from 'react';
import type { Gateway, GatewayRef, Kind } from '../domain/resources';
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

export function resourceDetailQuery<K extends Kind>(namespace: string, kind: K, name: string) {
  return queryOptions({
    queryKey: [...resourceKey(namespace, kind), 'detail', name],
    queryFn: ({ signal }) => getResource(namespace, kind, name, signal),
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

export function aiBackendModelsQuery(namespace: string, name: string, version?: number) {
  return queryOptions({
    queryKey: [...resourceKey(namespace, 'ai-backends'), 'models', name, version ?? 0],
    queryFn: ({ signal }) => discoverAIBackendModels(namespace, name, signal),
    enabled: Boolean(namespace && name),
  });
}

export function mcpBackendToolsQuery(namespace: string, name: string, version?: number) {
  return queryOptions({
    queryKey: [...resourceKey(namespace, 'mcp-backends'), 'tools', name, version ?? 0],
    queryFn: ({ signal }) => discoverMCPBackendTools(namespace, name, signal),
    enabled: Boolean(namespace && name),
  });
}

export function useRouteGateways(namespace: string, gatewayRefs?: GatewayRef[]) {
  const names = useMemo(
    () => [...new Set((gatewayRefs ?? []).map((ref) => ref.gateway).filter(Boolean))],
    [gatewayRefs],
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
