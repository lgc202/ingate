import type { Client } from '@modelcontextprotocol/client';
import { developmentGateway, type GatewayEndpoint } from '../domain/curl.ts';

export type MCPTool = Awaited<ReturnType<Client['listTools']>>['tools'][number];

export type MCPTestTarget = {
  publicURL: string;
  testURL?: URL;
  hostHeader?: string;
};

export const mcpProtocolVersion = '2026-07-28';
const timeoutMs = 30000;
const maxResponseBytes = 1024 * 1024;

export function mcpTestTarget(
  address: GatewayEndpoint | undefined,
  path: string,
  consoleOrigin: string,
  localDevelopment: boolean,
): MCPTestTarget | undefined {
  if (!address || !path.startsWith('/') || path.startsWith('//') || /[?#\\]/.test(path)) {
    return;
  }

  const url = new URL(address.baseURL + path);
  // 浏览器会归一化点路径。测试须保留路由配置的路径语义。
  if (url.pathname !== path) return;

  const local = localDevelopment && url.origin === developmentGateway.origin;

  return {
    publicURL: url.href,
    testURL: local
      ? new URL(developmentGateway.mcpProxyPath + path, consoleOrigin)
      : url.origin === consoleOrigin
        ? url
        : undefined,
    hostHeader: local ? address.hostHeader : undefined,
  };
}

export async function createMCPTestClient(url: URL, hostHeader?: string, callerKey?: string) {
  const { Client, StreamableHTTPClientTransport } = await import('@modelcontextprotocol/client');
  const client = new Client(
    { name: 'Ingate Console', version: '0.1.0' },
    {
      versionNegotiation: { mode: { pin: mcpProtocolVersion } },
      inputRequired: { autoFulfill: false },
    },
  );
  const lifetime = new AbortController();
  let operation: AbortSignal | undefined;
  let status: number | undefined;
  let requestID: string | null = null;
  const headers = new Headers();
  if (hostHeader) headers.set(developmentGateway.mcpHostHeader, hostHeader);
  if (callerKey) headers.set('Authorization', `Bearer ${callerKey}`);

  const transport = new StreamableHTTPClientTransport(url, {
    requestInit: {
      headers,
      cache: 'no-store',
      credentials: 'omit',
      redirect: 'error',
    },
    fetch: async (target, init) => {
      const active = operation;
      const signals = [lifetime.signal];
      if (active) signals.push(active);
      if (init?.signal) signals.push(init.signal);
      const response = await fetch(target, { ...init, signal: AbortSignal.any(signals) });
      if (active === operation) {
        status = response.status;
        requestID = response.headers.get('x-request-id');
      }

      return limitResponse(response);
    },
  });

  return {
    close() {
      lifetime.abort();

      return client.close();
    },
    async listTools(signal: AbortSignal) {
      const deadline = AbortSignal.any([signal, AbortSignal.timeout(timeoutMs)]);
      operation = deadline;
      let stage = '服务发现';
      try {
        await client.connect(transport, { signal: deadline });
        stage = '读取工具列表';
        status = undefined;
        const { tools } = await client.listTools(undefined, { signal: deadline });

        return tools;
      } catch (error) {
        if (signal.aborted) throw signal.reason;
        const httpStatus = status === undefined ? '' : ` · HTTP ${status}`;
        throw new Error(`${stage}${httpStatus} · ${mcpTestError(error, deadline)}`, {
          cause: error,
        });
      }
    },
    async callTool(name: string, args: Record<string, unknown>, signal: AbortSignal) {
      status = undefined;
      requestID = null;
      const start = performance.now();
      const deadline = AbortSignal.any([signal, AbortSignal.timeout(timeoutMs)]);
      operation = deadline;
      let result;
      let error = '';
      try {
        result = await client.callTool({ name, arguments: args }, { signal: deadline });
      } catch (cause) {
        if (signal.aborted) throw cause;
        error = mcpTestError(cause, deadline);
      }

      return {
        status,
        requestID,
        durationMs: Math.round(performance.now() - start),
        result,
        error,
      };
    },
  };
}

export function mcpTestError(error: unknown, signal?: AbortSignal): string {
  if (signal?.aborted && signal.reason?.name === 'TimeoutError') return '等待 MCP 响应超时。';
  if (error instanceof DOMException && error.name === 'TimeoutError') return '等待 MCP 响应超时。';
  if (error instanceof TypeError) return '无法连接 MCP 入口，请检查地址和网关状态。';

  return error instanceof Error ? error.message.slice(0, 800) : 'MCP 请求失败。';
}

function limitResponse(response: Response): Response {
  if (!response.body) return response;
  let size = 0;
  const body = response.body.pipeThrough(
    new TransformStream<Uint8Array, Uint8Array>({
      transform(chunk, controller) {
        size += chunk.byteLength;
        if (size > maxResponseBytes) {
          controller.error(new Error('MCP 响应超过 1 MiB。'));
        } else {
          controller.enqueue(chunk);
        }
      },
    }),
  );

  return new Response(body, response);
}
