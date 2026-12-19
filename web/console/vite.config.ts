import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { developmentGateway } from './src/domain/curl';

const validProxyHost = /^[a-z\d.-]{1,253}(?::\d{1,5})?$/i;

function isJSON(contentType: string | undefined): boolean {
  return contentType?.split(';', 1)[0].trim().toLowerCase() === 'application/json';
}

export default defineConfig({
  plugins: [react()],
  server: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    // 保留浏览器 Host，使 Admin API 能严格校验同源 Origin；不依赖转发身份头。
    proxy: {
      '/api/admin/v1': { target: 'http://127.0.0.1:8000', changeOrigin: false },
      [`^${developmentGateway.proxyPath}/v1/(chat/completions|responses|messages)$`]: {
        // 只转发到本机 Compose 公开的 Envoy 入口。
        target: developmentGateway.origin,
        changeOrigin: true,
        rewrite: (path) => path.slice(developmentGateway.proxyPath.length),
        bypass(request) {
          const host = request.headers[developmentGateway.hostHeader];
          if (
            request.method !== 'POST' ||
            request.headers.origin !== `http://${request.headers.host}` ||
            !isJSON(request.headers['content-type']) ||
            (host !== undefined && (typeof host !== 'string' || !validProxyHost.test(host)))
          ) {
            return false;
          }
          return undefined;
        },
        configure(proxy) {
          proxy.on('proxyReq', (upstream, request) => {
            const host = request.headers[developmentGateway.hostHeader];
            if (typeof host === 'string') upstream.setHeader('Host', host);
            upstream.removeHeader(developmentGateway.hostHeader);
            upstream.removeHeader('Cookie');
          });
          proxy.on('proxyRes', (response) => {
            delete response.headers['set-cookie'];
          });
        },
      },
      [`^${developmentGateway.mcpProxyPath}/`]: {
        target: developmentGateway.origin,
        changeOrigin: true,
        rewrite: (path) => path.slice(developmentGateway.mcpProxyPath.length),
        bypass(request) {
          const host = request.headers[developmentGateway.mcpHostHeader];
          const method = request.headers['mcp-method'];
          const path = request.url?.slice(developmentGateway.mcpProxyPath.length) ?? '';
          if (
            request.method !== 'POST' ||
            request.headers.origin !== `http://${request.headers.host}` ||
            !isJSON(request.headers['content-type']) ||
            (method !== 'server/discover' && method !== 'tools/list' && method !== 'tools/call') ||
            !path.startsWith('/') ||
            path.startsWith('//') ||
            /[?#\\]/.test(path) ||
            (host !== undefined && (typeof host !== 'string' || !validProxyHost.test(host)))
          ) {
            return false;
          }
          return undefined;
        },
        configure(proxy) {
          proxy.on('proxyReq', (upstream, request) => {
            const host = request.headers[developmentGateway.mcpHostHeader];
            if (typeof host === 'string') upstream.setHeader('Host', host);
            // 浏览器的 Origin 已通过同源检查，换成 Envoy 收到的 Host。
            upstream.setHeader('Origin', `http://${upstream.getHeader('Host')}`);
            upstream.removeHeader(developmentGateway.mcpHostHeader);
            upstream.removeHeader('Cookie');
          });
          proxy.on('proxyRes', (response) => {
            delete response.headers['set-cookie'];
          });
        },
      },
    },
  },
});
