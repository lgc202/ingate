import { useQuery } from '@tanstack/react-query';
import { resourceDetailQuery } from '../api/resourceQueries';
import { title, type Kind } from '../domain/resources';

export function ResourceName({
  namespace,
  kind,
  name,
}: {
  namespace: string;
  kind: Kind;
  name: string;
}) {
  const { data } = useQuery(resourceDetailQuery(namespace, kind, name));
  return <span title={name}>{data ? title(data) : name || '未配置引用'}</span>;
}
