import { queryOptions } from '@tanstack/react-query';
import type { CredentialType, SecurityKind } from '../domain/security';
import { APIError } from './client';
import { getSecurityResource, listConsumers, listSecurityResources } from './security';

export function securityKey(namespace: string, kind?: SecurityKind) {
  return kind ? (['security', namespace, kind] as const) : (['security', namespace] as const);
}

export function credentialServiceRefsKey(namespace: string) {
  return [...securityKey(namespace, 'credentials'), 'service-refs'] as const;
}

export function securityPageQuery<K extends SecurityKind>(
  namespace: string,
  kind: K,
  pageSize: number,
  pageToken: string,
  consumerName?: string,
  credentialType?: CredentialType,
) {
  return queryOptions({
    queryKey: [
      ...securityKey(namespace, kind),
      'page',
      pageSize,
      pageToken,
      consumerName,
      credentialType,
    ],
    queryFn: ({ signal }) =>
      listSecurityResources(
        namespace,
        kind,
        pageSize,
        pageToken,
        signal,
        consumerName,
        credentialType,
      ),
    enabled: Boolean(namespace),
  });
}

export function securityDetailQuery<K extends SecurityKind>(
  namespace: string,
  kind: K,
  name: string,
) {
  return queryOptions({
    queryKey: [...securityKey(namespace, kind), 'detail', name],
    queryFn: ({ signal }) => getSecurityResource(namespace, kind, name, signal),
    enabled: Boolean(namespace && name),
  });
}

export function consumersListQuery(namespace: string, enabled = true) {
  return queryOptions({
    queryKey: [...securityKey(namespace, 'consumers'), 'all'],
    queryFn: ({ signal }) => listConsumers(namespace, signal),
    enabled: enabled && Boolean(namespace),
  });
}

export function consumerNameQuery(namespace: string, name: string) {
  return queryOptions({
    queryKey: [...securityKey(namespace, 'consumers'), 'display-name', name],
    queryFn: async ({ signal }) => {
      try {
        const consumer = await getSecurityResource(namespace, 'consumers', name, signal);
        return consumer.displayName || '未命名调用方';
      } catch (cause) {
        if (cause instanceof APIError && cause.status === 404) return '历史调用方';
        throw cause;
      }
    },
    enabled: Boolean(namespace && name),
  });
}
