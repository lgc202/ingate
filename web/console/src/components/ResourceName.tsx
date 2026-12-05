import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { getResource } from '../api/resources';
import { detailRoute, title, type Kind } from '../domain/resources';

export function ResourceName({
  namespace,
  kind,
  name,
  link = false,
}: {
  namespace: string;
  kind: Kind;
  name: string;
  link?: boolean;
}) {
  const key = JSON.stringify([namespace, kind, name]);
  const [resolved, setResolved] = useState<{ key: string; label: string }>();

  useEffect(() => {
    setResolved(undefined);
    if (!name) return;
    const controller = new AbortController();
    getResource(namespace, kind, name, controller.signal).then(
      (resource) => {
        if (!controller.signal.aborted) setResolved({ key, label: title(resource) });
      },
      () => {
        /* 不把无法解析的引用伪装成已解析；保留标识供人工辨认。 */
      },
    );

    return () => controller.abort();
  }, [namespace, kind, name, key]);

  const text = resolved?.key === key ? resolved.label : name || '未配置引用';

  if (link && name) {
    return (
      <Link className="resource-link" to={detailRoute(namespace, kind, name)} title={name}>
        {text}
      </Link>
    );
  }

  return <span title={name}>{text}</span>;
}
