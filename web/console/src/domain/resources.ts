import { safeFormatDate } from './datetime';
import type {
  Listener,
  MCPRoute,
  ModelRoute,
  ModelRouteAuthentication,
  Resource,
  UpstreamSecurityPolicy,
} from './resourceTypes';

export * from './resourceTypes';
export * from './resourceSpecs';

export function listenerProtocol(listener: Listener): 'HTTP' | 'HTTPS' {
  return listener.protocol === 'LISTENER_PROTOCOL_HTTPS' ? 'HTTPS' : 'HTTP';
}

export function formatUpstreamAuthHeader(policy?: UpstreamSecurityPolicy | null): string {
  if (!policy) return '';

  const auth = policy.apiKey;
  const authorization = !auth.header || auth.header.toLowerCase() === 'authorization';
  const header = authorization ? 'Authorization' : auth.header;
  const prefix = auth.prefix ?? (authorization ? 'Bearer ' : '');
  return `${header}: ${prefix}<key>`;
}

export function isModelRouteAuthRequired(route?: {
  authentication?: ModelRouteAuthentication | null;
}): boolean {
  return route?.authentication?.mode === 'CLIENT_AUTH_MODE_REQUIRED';
}

export function modelRouteMatchesAll(route: Pick<ModelRoute, 'rules'>): boolean {
  return (route.rules ?? []).some(
    (rule) => !rule.matches?.length || rule.matches.some((match) => !match.headers?.length),
  );
}

export function extractRouteModels(route: Pick<ModelRoute, 'rules'>): string[] {
  const models = new Set<string>();
  for (const rule of route.rules ?? []) {
    for (const match of rule.matches ?? []) {
      for (const header of match.headers ?? []) {
        if (
          header.value.trim() &&
          (!header.name || header.name.toLowerCase() === 'x-ai-eg-model')
        ) {
          models.add(header.value);
        }
      }
    }
  }

  return [...models];
}

export function isMCPRouteAuthRequired(route: Pick<MCPRoute, 'authentication'>): boolean {
  return route.authentication?.mode === 'CLIENT_AUTH_MODE_REQUIRED';
}

export function namespaceSearch(namespace: string, extra?: Record<string, string | undefined>) {
  const params = new URLSearchParams();
  if (namespace) params.set('namespace', namespace);
  if (extra) {
    for (const [key, value] of Object.entries(extra)) {
      if (value) params.set(key, value);
    }
  }
  const query = params.toString();
  return query ? '?' + query : '';
}

export function title(resource: Resource): string {
  return resource.displayName || resource.name;
}

const resourceTime = new Intl.DateTimeFormat('zh-CN', {
  dateStyle: 'short',
  timeStyle: 'short',
  hour12: false,
});

export function timestamp(value?: string): string {
  return safeFormatDate(resourceTime, value);
}
