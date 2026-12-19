import { Suspense, lazy, type ReactNode } from 'react';
import { Navigate, Route, Routes } from 'react-router-dom';
import { StatePanel } from '../components/ui';

const AccessLogsPage = lazy(() =>
  import('../features/observability/accesslogs/AccessLogsPage').then((module) => ({
    default: module.AccessLogsPage,
  })),
);
const CredentialsPage = lazy(() =>
  import('../features/security/CredentialsPage').then((module) => ({
    default: module.CredentialsPage,
  })),
);
const ResourcePage = lazy(() =>
  import('../features/resources/ResourcePage').then((module) => ({
    default: module.ResourcePage,
  })),
);
const ObservabilityMetrics = lazy(() =>
  import('../features/observability/ObservabilityMetrics').then((module) => ({
    default: module.ObservabilityMetrics,
  })),
);
const ObservabilityPage = lazy(() =>
  import('../features/observability/ObservabilityPage').then((module) => ({
    default: module.ObservabilityPage,
  })),
);
const SecurityGovernancePage = lazy(() =>
  import('../features/governance/SecurityGovernancePage').then((module) => ({
    default: module.SecurityGovernancePage,
  })),
);
const FinOpsPage = lazy(() =>
  import('../features/governance/FinOpsPage').then((module) => ({
    default: module.FinOpsPage,
  })),
);

export function WorkspaceRoutes({
  namespace,
  search,
  params,
}: {
  namespace: string;
  search: string;
  params: URLSearchParams;
}) {
  const kindKey = params.get('kind') ?? '';
  const requireNamespace = (element: ReactNode) =>
    namespace ? (
      element
    ) : (
      <StatePanel title="选择命名空间" message="在左侧顶部选择或输入要管理的命名空间。" />
    );

  return (
    <Suspense fallback={<StatePanel title="正在加载页面…" />}>
      <Routes>
        <Route
          path="/gateways"
          element={requireNamespace(
            <ResourcePage key={`${namespace}/gateways`} namespace={namespace} page="gateways" />,
          )}
        />
        <Route
          path="/routes"
          element={requireNamespace(
            <ResourcePage
              key={`${namespace}/routes/${kindKey}`}
              namespace={namespace}
              page="routes"
            />,
          )}
        />
        <Route
          path="/services"
          element={requireNamespace(
            <ResourcePage
              key={`${namespace}/services/${kindKey}`}
              namespace={namespace}
              page="services"
            />,
          )}
        />
        <Route
          path="/credentials"
          element={requireNamespace(<CredentialsPage namespace={namespace} key={namespace} />)}
        />
        <Route
          path="/security"
          element={requireNamespace(
            <SecurityGovernancePage namespace={namespace} key={namespace} />,
          )}
        />
        <Route
          path="/finops"
          element={requireNamespace(<FinOpsPage namespace={namespace} key={namespace} />)}
        />
        <Route
          path="/observability"
          element={requireNamespace(<ObservabilityPage namespace={namespace} />)}
        >
          <Route
            index
            element={
              <ObservabilityMetrics
                namespace={namespace}
                view="traffic"
                key={namespace + '/traffic'}
              />
            }
          />
          <Route
            path="models"
            element={
              <ObservabilityMetrics
                namespace={namespace}
                view="models"
                key={namespace + '/models'}
              />
            }
          />
          <Route
            path="mcp"
            element={
              <ObservabilityMetrics namespace={namespace} view="mcp" key={namespace + '/mcp'} />
            }
          />
          <Route
            path="requests"
            element={<AccessLogsPage namespace={namespace} key={namespace} />}
          />
        </Route>
        <Route
          path="/access-logs"
          element={
            <Navigate
              replace
              to={{ pathname: '/observability/requests', search: params.toString() }}
            />
          }
        />
        <Route path="*" element={<Navigate replace to={'/gateways' + search} />} />
      </Routes>
    </Suspense>
  );
}
