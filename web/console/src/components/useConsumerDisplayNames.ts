import { useQueries } from '@tanstack/react-query';
import { consumerNameQuery } from '../api/securityQueries';

export function useConsumerDisplayNames(namespace: string, names: string[]) {
  const unique = [...new Set(names.filter(Boolean))];
  const results = useQueries({ queries: unique.map((name) => consumerNameQuery(namespace, name)) });
  return new Map(
    results.flatMap(({ data }, index) =>
      data === undefined ? [] : [[unique[index], data] as const],
    ),
  );
}
