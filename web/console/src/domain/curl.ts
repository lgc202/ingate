import type { Gateway, ModelRoute } from './resources.ts';

export type ModelEndpointKind = 'chat-completions' | 'responses';

export interface GatewayEndpoint {
  baseURL: string;
  hostHeader?: string;
}

export function extractRouteModels(route: ModelRoute): string[] {
  const models: string[] = [];
  const seen = new Set<string>();

  for (const rule of route.rules ?? []) {
    for (const match of rule.matches ?? []) {
      for (const header of match.headers ?? []) {
        const value = header.value.trim();
        if (!value || seen.has(value)) continue;
        if (!header.name || header.name.toLowerCase() === 'x-ai-eg-model') {
          seen.add(value);
          models.push(value);
        }
      }
    }
  }

  return models;
}

export function resolveGatewayAddress(
  gateway: Gateway | undefined,
  sectionName?: string,
): GatewayEndpoint {
  const listeners = gateway?.listeners ?? [];
  const listener =
    (sectionName ? listeners.find((item) => item.name === sectionName) : undefined) ?? listeners[0];
  const port = listener?.port ?? 8080;
  const hostname = listener?.hostname?.trim() ?? '';

  if (!hostname || hostname === '*') {
    return { baseURL: `http://127.0.0.1:${port}` };
  }

  if (hostname.startsWith('*.') && hostname.length > 2) {
    return {
      baseURL: `http://127.0.0.1:${port}`,
      hostHeader: `api.${hostname.slice(2)}`,
    };
  }

  return { baseURL: `http://${hostname}:${port}` };
}

function escapeSingleQuoted(value: string): string {
  return value.replace(/'/g, "'\\''");
}

export function buildModelCurlCommand(options: {
  endpoint: ModelEndpointKind;
  baseURL: string;
  hostHeader?: string;
  model: string;
  requireAuth?: boolean;
}): string {
  const path = options.endpoint === 'responses' ? '/v1/responses' : '/v1/chat/completions';
  const payload =
    options.endpoint === 'responses'
      ? { model: options.model, input: 'Hello' }
      : { model: options.model, messages: [{ role: 'user', content: 'Hello' }] };
  const body = escapeSingleQuoted(JSON.stringify(payload, null, 2));
  const lines = [`curl -sS '${escapeSingleQuoted(options.baseURL + path)}' \\`];

  if (options.hostHeader) {
    lines.push(`  -H 'Host: ${escapeSingleQuoted(options.hostHeader)}' \\`);
  }

  if (options.requireAuth) {
    lines.push("  -H 'Authorization: Bearer <YOUR_VIRTUAL_KEY>' \\");
  }

  lines.push("  -H 'Content-Type: application/json' \\");
  lines.push(`  -d '${body}'`);

  return lines.join('\n');
}
