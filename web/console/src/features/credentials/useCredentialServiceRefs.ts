import { useQuery } from '@tanstack/react-query';
import { credentialServiceRefsKey } from '../../api/securityQueries';
import { title } from '../../domain/resources';
import { listUpstreamServices } from '../../api/resources';
import { type UpstreamServiceRef } from '../SecurityDetail';

export function useCredentialServiceRefs(namespace: string, enabled: boolean) {
  return useQuery({
    queryKey: credentialServiceRefsKey(namespace),
    enabled,
    queryFn: async ({ signal }) => {
      const kinds = ['ai-backends', 'mcp-backends'] as const;
      const groups = await Promise.all(
        kinds.map((kind) => listUpstreamServices(namespace, kind, signal)),
      );
      const byCredential = new Map<string, UpstreamServiceRef[]>();
      groups.forEach((group, index) => {
        for (const service of group) {
          const credentialName = service.securityPolicy?.apiKey.secretRef.name;
          if (!credentialName) continue;
          const refs = byCredential.get(credentialName) ?? [];
          refs.push({ kind: kinds[index], name: service.name, label: title(service) });
          byCredential.set(credentialName, refs);
        }
      });
      return byCredential;
    },
  });
}
