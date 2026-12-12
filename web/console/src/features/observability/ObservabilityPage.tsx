import { NavLink, Outlet } from 'react-router-dom';

export function ObservabilityPage({ namespace }: { namespace: string }) {
  const search = new URLSearchParams({ namespace }).toString();

  return (
    <div className="list-page observability-page">
      <header className="page-heading">
        <h1>可观测性</h1>
      </header>
      <nav className="resource-tabs" aria-label="可观测性">
        <NavLink end to={{ pathname: '/observability', search }}>
          网关流量
        </NavLink>
        <NavLink to={{ pathname: '/observability/models', search }}>模型用量</NavLink>
        <NavLink to={{ pathname: '/observability/mcp', search }}>MCP 用量</NavLink>
        <NavLink to={{ pathname: '/observability/requests', search }}>请求日志</NavLink>
      </nav>
      <Outlet />
    </div>
  );
}
