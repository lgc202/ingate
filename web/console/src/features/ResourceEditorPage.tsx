import { useEffect, useState } from 'react';
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom';
import { getResource } from '../api/resources';
import { errorMessage } from '../api/client';
import {
  collectionRoute,
  detailRoute,
  isResourceKind,
  labels,
  title,
  type AnyResource,
  type Kind,
  type ResourceSpec,
} from '../domain/resources';
import { StatePanel, type BreadcrumbItem } from '../components/ui';
import { ResourceEditor } from './ResourceEditor';

interface EditorNavigationState {
  observed?: AnyResource;
  initial?: ResourceSpec;
  returnTo?: string;
  returnCrumb?: BreadcrumbItem;
}

export function ResourceEditorPage({
  namespace,
  fixedKind,
}: {
  namespace: string;
  fixedKind?: Kind;
}) {
  const params = useParams<{ kind?: string; name?: string }>();
  const navigate = useNavigate();
  const location = useLocation();
  const navState = (location.state ?? undefined) as EditorNavigationState | undefined;
  const resolvedKind =
    fixedKind ?? (params.kind && isResourceKind(params.kind) ? params.kind : undefined);
  const name = params.name;
  const editing = Boolean(name);

  const [observed, setObserved] = useState<AnyResource | undefined>(
    editing && navState?.observed?.name === name ? navState?.observed : undefined,
  );
  const [loading, setLoading] = useState(editing && !observed);
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    if (!editing || !resolvedKind || !name) return;
    const controller = new AbortController();
    setLoading(true);
    setError('');
    getResource(namespace, resolvedKind, name, controller.signal)
      .then(
        (resource) => {
          if (!controller.signal.aborted) setObserved(resource);
        },
        (cause) => {
          if (!controller.signal.aborted) setError(errorMessage(cause));
        },
      )
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [namespace, resolvedKind, name, editing, revision]);

  if (!resolvedKind) {
    return <StatePanel title="无效的资源类型" message="请从左侧导航重新进入。" />;
  }

  const listPath = collectionRoute(namespace, resolvedKind);
  const fallbackReturn =
    navState?.returnTo || (editing && name ? detailRoute(namespace, resolvedKind, name) : listPath);

  if (loading && !observed) {
    return <StatePanel title={'正在加载' + labels[resolvedKind] + '…'} />;
  }

  if (error && !observed) {
    return (
      <StatePanel
        title="无法加载编辑数据"
        message={error}
        onRetry={() => setRevision((value) => value + 1)}
        action={
          <Link className="button" to={fallbackReturn}>
            返回
          </Link>
        }
      />
    );
  }

  const rootLabel =
    resolvedKind === 'gateways'
      ? '网关'
      : resolvedKind === 'backends' || resolvedKind === 'ai-backends'
        ? '服务'
        : '路由';

  const breadcrumbs: BreadcrumbItem[] = [
    { label: rootLabel, to: listPath },
    ...(navState?.returnCrumb ? [navState.returnCrumb] : []),
    ...(editing && observed
      ? [
          {
            label: title(observed),
            to: detailRoute(namespace, resolvedKind, observed.name),
          },
          { label: '编辑' },
        ]
      : [{ label: '新建' + labels[resolvedKind] }]),
  ];

  return (
    <ResourceEditor
      key={resolvedKind + ':' + (observed?.name ?? 'new') + ':' + (observed?.version ?? '')}
      mode="page"
      breadcrumbs={breadcrumbs}
      namespace={namespace}
      kind={resolvedKind}
      observed={observed}
      initial={navState?.initial}
      onClose={() => navigate(fallbackReturn)}
      onSaved={(resource) => {
        const target = navState?.returnTo || detailRoute(namespace, resolvedKind, resource.name);
        navigate(target, {
          replace: true,
          state: {
            savedResource: resource,
            change: { saved: resource },
            notice: (editing ? '已保存「' : '已创建「') + title(resource) + '」',
          },
        });
      }}
    />
  );
}
