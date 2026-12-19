import { safeFormatDate } from './datetime';
import type {
  Listener,
  MCPRoute,
  ModelRoute,
  ModelRouteAuthentication,
  Resource,
  UpstreamAuth,
} from './resourceTypes';

export * from './resourceTypes';
export * from './resourceSpecs';

export function listenerProtocol(listener: Listener): 'HTTP' | 'HTTPS' {
  return listener.protocol === 'https' ? 'HTTPS' : 'HTTP';
}

export function formatUpstreamAuthHeader(auth?: UpstreamAuth | null): string {
  if (!auth) return '';

  const authorization = !auth.header || auth.header.toLowerCase() === 'authorization';
  const header = authorization ? 'Authorization' : auth.header;
  const prefix = auth.prefix ?? (authorization ? 'Bearer ' : '');
  return `${header}: ${prefix}<key>`;
}

export function isModelRouteAuthRequired(route?: {
  authentication?: ModelRouteAuthentication | null;
}): boolean {
  return route?.authentication?.mode === 'required';
}

export function modelRouteMatchesAll(route: Pick<ModelRoute, 'rules'>): boolean {
  return (route.rules ?? []).some(
    (rule) => !rule.models?.length || rule.models.some((m) => m.trim() === '*'),
  );
}

export function extractRouteModels(route: Pick<ModelRoute, 'rules'>): string[] {
  const models = new Set<string>();
  for (const rule of route.rules ?? []) {
    for (const raw of rule.models ?? []) {
      const trimmed = raw.trim();
      if (trimmed && trimmed !== '*') {
        models.add(trimmed);
      }
    }
  }

  return [...models];
}

export function isMCPRouteAuthRequired(route: Pick<MCPRoute, 'authentication'>): boolean {
  return route.authentication?.mode === 'required';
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
