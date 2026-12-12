import type { ReactNode } from 'react';
import { Navigate, Route, Routes } from 'react-router-dom';
import { AccessLogsPage } from '../features/observability/accesslogs/AccessLogsPage';
import { CredentialsPage } from '../features/security/CredentialsPage';
import { ResourcePage } from '../features/resources/ResourcePage';
import { ObservabilityMetrics } from '../features/observability/ObservabilityMetrics';
import { ObservabilityPage } from '../features/observability/ObservabilityPage';
import { StatePanel } from '../components/ui';

export function WorkspaceRoutes({
  namespace,
  search,
  params,
}: {
  namespace: string;
  search: string;
  params: URLSearchParams;
}) {
  const requireNamespace = (element: ReactNode) =>
    namespace ? (
      element
    ) : (
      <StatePanel title="选择命名空间" message="在左侧顶部选择或输入要管理的命名空间。" />
    );

  return (
    <Routes>
      <Route
        path="/gateways"
        element={requireNamespace(
          <ResourcePage key={namespace + '/gateways'} namespace={namespace} page="gateways" />,
        )}
      />
      <Route
        path="/routes"
        element={requireNamespace(
          <ResourcePage key={namespace + '/routes'} namespace={namespace} page="routes" />,
        )}
      />
      <Route
        path="/services"
        element={requireNamespace(
          <ResourcePage key={namespace + '/services'} namespace={namespace} page="services" />,
        )}
      />
      <Route
        path="/credentials"
        element={requireNamespace(<CredentialsPage namespace={namespace} key={namespace} />)}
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
            <ObservabilityMetrics namespace={namespace} view="models" key={namespace + '/models'} />
          }
        />
        <Route
          path="mcp"
          element={
            <ObservabilityMetrics namespace={namespace} view="mcp" key={namespace + '/mcp'} />
          }
        />
        <Route path="requests" element={<AccessLogsPage namespace={namespace} key={namespace} />} />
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
  );
}
