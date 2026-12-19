import { listenerProtocol, type Backend, type Gateway } from '../../domain/resources';
import { describeUpstreamTLS } from '../../domain/url';

export function GatewayDrawerBody({
  gateway,
  onViewRoutes,
}: {
  gateway: Gateway;
  onViewRoutes?: (gateway: Gateway) => void;
}) {
  return (
    <>
      <section className="drawer-section">
        <div className="drawer-section-head">
          <h3>监听入口</h3>
          {onViewRoutes && (
            <button type="button" className="text-button" onClick={() => onViewRoutes(gateway)}>
              查看挂载路由 →
            </button>
          )}
        </div>
        <div className="kv-list">
          {gateway.listeners?.map((listener) => (
            <div className="kv-row" key={listener.name}>
              <span>{listener.name}</span>
              <strong className="mono">
                {listenerProtocol(listener)} :{listener.port} · {listener.hostname || '全部域名'}
              </strong>
            </div>
          ))}
        </div>
      </section>
    </>
  );
}

export function BackendDrawerBody({
  backend,
  onViewRoutes,
}: {
  backend: Backend;
  onViewRoutes: (name: string) => void;
}) {
  return (
    <section className="drawer-section">
      <div className="drawer-section-head">
        <h3>服务连接</h3>
        <button type="button" className="text-button" onClick={() => onViewRoutes(backend.name)}>
          API 路由 →
        </button>
      </div>
      <div className="kv-list">
        <div className="kv-row">
          <span>连接方式</span>
          <strong>{describeUpstreamTLS(backend.tls)}</strong>
        </div>
        {backend.tls?.sni && (
          <div className="kv-row">
            <span>SNI</span>
            <strong className="mono">{backend.tls.sni}</strong>
          </div>
        )}
        {backend.endpoints?.map((ep, idx) => (
          <div className="kv-row" key={ep.address + ':' + ep.port + ':' + idx}>
            <span>节点 {idx + 1}</span>
            <strong className="mono">
              {ep.address}:{ep.port}
              {(backend.endpoints?.length ?? 0) > 1 ? ` (权重 ${ep.weight})` : ''}
            </strong>
          </div>
        ))}
      </div>
    </section>
  );
}
