import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { developmentGateway } from './src/domain/curl';

export default defineConfig({
  plugins: [react()],
  server: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    // 保留浏览器 Host，使 Admin API 能严格校验同源 Origin；不依赖转发身份头。
    proxy: {
      '/api/admin/v1': { target: 'http://127.0.0.1:8000', changeOrigin: false },
      [`^${developmentGateway.proxyPath}/v1/(chat/completions|responses)$`]: {
        // 只转发到本机 Compose 公开的 Envoy 入口。
        target: developmentGateway.origin,
        changeOrigin: true,
        rewrite: (path) => path.slice(developmentGateway.proxyPath.length),
        bypass(request) {
          const host = request.headers[developmentGateway.hostHeader];
          if (
            request.method !== 'POST' ||
            request.headers.origin !== `http://${request.headers.host}` ||
            request.headers['content-type'] !== 'application/json' ||
            (host !== undefined && (typeof host !== 'string' || !/^[a-z\d.-]{1,253}$/i.test(host)))
          ) {
            return false;
          }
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
    },
  },
});
