import { useEffect, useState } from 'react';
import { listSecurityResources, type CursorPage } from './security';
import type { CredentialType, SecurityKind, SecurityResources } from '../domain/security';

export function useSecurityPage<K extends SecurityKind>(
  namespace: string,
  kind: K,
  pageSize: number,
  pageToken: string,
  revision: number,
  consumerName?: string,
  credentialType?: CredentialType,
) {
  const key = JSON.stringify([namespace, kind, pageSize, pageToken, consumerName, credentialType]);
  const [state, setState] = useState<{
    key?: string;
    page?: CursorPage<SecurityResources[K]>;
    loading: boolean;
    error?: unknown;
  }>({ loading: true });

  useEffect(() => {
    const controller = new AbortController();
    setState((previous) => ({
      key,
      page: previous.key === key ? previous.page : undefined,
      loading: true,
    }));

    listSecurityResources(
      namespace,
      kind,
      pageSize,
      pageToken,
      controller.signal,
      consumerName,
      credentialType,
    ).then(
      (page) => {
        if (!controller.signal.aborted) setState({ key, page, loading: false });
      },
      (error) => {
        if (!controller.signal.aborted) {
          setState((previous) => ({
            key,
            page: previous.key === key ? previous.page : undefined,
            loading: false,
            error,
          }));
        }
      },
    );

    return () => controller.abort();
  }, [namespace, kind, pageSize, pageToken, revision, key, consumerName, credentialType]);

  return state.key === key ? state : { loading: true };
}
