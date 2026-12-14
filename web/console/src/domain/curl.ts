import { listenerProtocol, type Gateway, type Listener, type ParentRef } from './resources';

export type ModelEndpointKind = 'chat-completions' | 'responses' | 'messages';

export interface GatewayEndpoint {
  baseURL: string;
  hostHeader?: string;
}

export const developmentGateway = {
  listenerPort: 8080,
  origin: 'http://127.0.0.1:18088',
  proxyPath: '/__ingate/model-test',
  hostHeader: 'x-ingate-model-test-host',
  mcpProxyPath: '/__ingate/mcp-test',
  mcpHostHeader: 'x-ingate-mcp-test-host',
};

const developmentHTTPS = { listenerPort: 8443, publishedPort: 18444 };

export function gatewayRouteListeners(gateways: Gateway[], parentRefs: ParentRef[] = []) {
  return gateways.flatMap((gateway) =>
    (gateway.listeners ?? [])
      .filter((listener) =>
        parentRefs.some(
          (parent) =>
            parent.name === gateway.name &&
            (!parent.sectionName || parent.sectionName === listener.name),
        ),
      )
      .map((listener) => ({ id: `${gateway.name}/${listener.name}`, gateway, listener })),
  );
}

export function resolveGatewayAddress(
  listener: Listener,
  localDevelopment = false,
): GatewayEndpoint | undefined {
  const { port } = listener;
  const scheme = listenerProtocol(listener).toLowerCase();
  const hostname = listener.hostname?.trim() ?? '';
  const host = hostname.startsWith('*.') ? `api.${hostname.slice(2)}` : hostname;
  if (localDevelopment && scheme === 'http' && port === developmentGateway.listenerPort) {
    return {
      baseURL: developmentGateway.origin,
      hostHeader: host && host !== '*' ? host : undefined,
    };
  }

  if (!hostname || hostname === '*') {
    return localDevelopment && scheme === 'http'
      ? { baseURL: `http://127.0.0.1:${port}` }
      : undefined;
  }

  const publicPort =
    localDevelopment && scheme === 'https' && port === developmentHTTPS.listenerPort
      ? developmentHTTPS.publishedPort
      : port;
  return { baseURL: `${scheme}://${host}:${publicPort}` };
}

export function modelCallPath(endpoint: ModelEndpointKind): string {
  switch (endpoint) {
    case 'responses':
      return '/v1/responses';
    case 'messages':
      return '/v1/messages';
    default:
      return '/v1/chat/completions';
  }
}

export function modelCallBody(endpoint: ModelEndpointKind, model: string, prompt: string) {
  switch (endpoint) {
    case 'responses':
      return { model, input: prompt };
    case 'messages':
      return { model, max_tokens: 1024, messages: [{ role: 'user', content: prompt }] };
    default:
      return { model, messages: [{ role: 'user', content: prompt }] };
  }
}

export function gatewayOrigin(value: string): string | undefined {
  try {
    const url = new URL(value);
    if (
      (url.protocol === 'http:' || url.protocol === 'https:') &&
      !url.username &&
      !url.password &&
      url.pathname === '/' &&
      !url.search &&
      !url.hash
    ) {
      return url.origin;
    }
  } catch {
    return undefined;
  }
  return undefined;
}

function escapeSingleQuoted(value: string): string {
  return value.replace(/'/g, "'\\''");
}

export function buildModelCurlCommand(options: {
  endpoint: ModelEndpointKind;
  baseURL: string;
  hostHeader?: string;
  model: string;
  prompt?: string;
  requireAuth?: boolean;
}): string {
  const path = modelCallPath(options.endpoint);
  const payload = modelCallBody(options.endpoint, options.model, options.prompt ?? 'Hello');
  const body = escapeSingleQuoted(JSON.stringify(payload, null, 2));
  const lines = [`curl -sS '${escapeSingleQuoted(options.baseURL + path)}' \\`];

  if (options.hostHeader) {
    lines.push(`  -H 'Host: ${escapeSingleQuoted(options.hostHeader)}' \\`);
  }

  if (options.requireAuth) {
    lines.push(
      options.endpoint === 'messages'
        ? "  -H 'x-api-key: <YOUR_VIRTUAL_KEY>' \\"
        : "  -H 'Authorization: Bearer <YOUR_VIRTUAL_KEY>' \\",
    );
  }

  if (options.endpoint === 'messages') {
    lines.push("  -H 'anthropic-version: 2023-06-01' \\");
  }

  lines.push("  -H 'Content-Type: application/json' \\");
  lines.push(`  -d '${body}'`);

  return lines.join('\n');
}
