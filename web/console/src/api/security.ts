import { request } from './client';
import type { Page } from './resources';
import { rateLimitSpec, type RateLimitConfig } from '../domain/resources';
import {
  type Consumer,
  type ConsumerKey,
  type Credential,
  type CredentialType,
  type SecurityKind,
  type SecurityResources,
} from '../domain/security';

export interface CreatedConsumerKey extends ConsumerKey {
  plaintextKey: string;
}

export interface CredentialWriteInput {
  displayName: string;
  type: CredentialType;
  apiKey?: string;
  certificatePem?: string;
  privateKeyPem?: string;
  caBundlePem?: string;
}

function collectionPath(namespace: string, kind: SecurityKind): string {
  if (!namespace) throw new Error('必须指定 Namespace。');

  return `/namespaces/${encodeURIComponent(namespace)}/${kind}`;
}

export async function listSecurityResources<K extends SecurityKind>(
  namespace: string,
  kind: K,
  page: number,
  pageSize: number,
  signal?: AbortSignal,
  options?: {
    q?: string;
    consumer?: string;
    credentialType?: CredentialType;
  },
): Promise<Page<SecurityResources[K]>> {
  const params = new URLSearchParams({
    page: String(page),
    pageSize: String(pageSize),
  });
  if (options?.q) params.set('q', options.q);
  if (kind === 'consumer-keys' && options?.consumer) params.set('consumer', options.consumer);
  if (kind === 'credentials' && options?.credentialType) params.set('type', options.credentialType);

  const reply = await request<Partial<Page<SecurityResources[K]>>>(
    `${collectionPath(namespace, kind)}?${params}`,
    { signal },
  );
  const items = reply.items ?? [];
  const total = Number(reply.total ?? items.length);

  return {
    items,
    total: Number.isSafeInteger(total) && total >= 0 ? total : items.length,
    page: reply.page ?? page,
    pageSize: reply.pageSize ?? pageSize,
  };
}

export async function listConsumers(namespace: string, signal: AbortSignal): Promise<Consumer[]> {
  const pageSize = 200;
  const first = await listSecurityResources(namespace, 'consumers', 1, pageSize, signal);
  const consumers = [...first.items];

  for (let page = 2; (page - 1) * pageSize < first.total && page <= 50; page += 1) {
    const next = await listSecurityResources(namespace, 'consumers', page, pageSize, signal);
    consumers.push(...next.items);
  }

  return consumers;
}

export async function saveConsumer(
  namespace: string,
  displayName: string,
  observed?: Consumer,
  rateLimit?: RateLimitConfig | null,
): Promise<Consumer> {
  const path = collectionPath(namespace, 'consumers');
  const normalizedRateLimit = rateLimitSpec(rateLimit);
  const fields = {
    displayName,
    ...(normalizedRateLimit ? { rateLimit: normalizedRateLimit } : {}),
  };
  const body = observed ? { ...fields, version: observed.version } : fields;

  return request<Consumer>(observed ? path + '/' + encodeURIComponent(observed.name) : path, {
    method: observed ? 'PUT' : 'POST',
    body: JSON.stringify(body),
  });
}

export async function getSecurityResource<K extends SecurityKind>(
  namespace: string,
  kind: K,
  name: string,
  signal?: AbortSignal,
): Promise<SecurityResources[K]> {
  return request<SecurityResources[K]>(
    `${collectionPath(namespace, kind)}/${encodeURIComponent(name)}`,
    { signal },
  );
}

export async function saveCredential(
  namespace: string,
  input: CredentialWriteInput,
  observed?: Credential,
): Promise<Credential> {
  const path = collectionPath(namespace, 'credentials');
  if (observed) {
    const body: Record<string, unknown> = {
      version: observed.version,
      displayName: input.displayName,
    };
    if (input.apiKey !== undefined && input.apiKey !== '') body.apiKey = input.apiKey;
    if (input.certificatePem !== undefined && input.certificatePem !== '')
      body.certificatePem = input.certificatePem;
    if (input.privateKeyPem !== undefined && input.privateKeyPem !== '')
      body.privateKeyPem = input.privateKeyPem;
    if (input.caBundlePem !== undefined && input.caBundlePem !== '')
      body.caBundlePem = input.caBundlePem;

    return request<Credential>(`${path}/${encodeURIComponent(observed.name)}`, {
      method: 'PUT',
      body: JSON.stringify(body),
    });
  }

  const body: Record<string, unknown> = {
    displayName: input.displayName,
    type: input.type,
  };
  if (input.type === 'api_key') {
    body.apiKey = input.apiKey ?? '';
  } else if (input.type === 'tls') {
    body.certificatePem = input.certificatePem ?? '';
    body.privateKeyPem = input.privateKeyPem ?? '';
  } else if (input.type === 'ca_bundle') {
    body.caBundlePem = input.caBundlePem ?? '';
  }

  return request<Credential>(path, {
    method: 'POST',
    body: JSON.stringify(body),
  });
}

interface ConsumerKeySpec {
  displayName: string;
  enabled: boolean;
  expiresAt: string | null;
}

export async function createConsumerKey(
  namespace: string,
  consumer: string,
  spec: ConsumerKeySpec,
): Promise<CreatedConsumerKey> {
  const path = collectionPath(namespace, 'consumer-keys');
  return request<CreatedConsumerKey>(path, {
    method: 'POST',
    body: JSON.stringify({
      displayName: spec.displayName,
      consumer,
      enabled: spec.enabled,
      expiresAt: spec.expiresAt,
    }),
  });
}

export async function updateConsumerKey(
  namespace: string,
  observed: ConsumerKey,
  spec: ConsumerKeySpec,
): Promise<ConsumerKey> {
  const path = collectionPath(namespace, 'consumer-keys');
  return request<ConsumerKey>(`${path}/${encodeURIComponent(observed.name)}`, {
    method: 'PUT',
    body: JSON.stringify({
      version: observed.version,
      displayName: spec.displayName,
      enabled: spec.enabled,
      expiresAt: spec.expiresAt,
    }),
  });
}

export async function deleteSecurityResource(
  namespace: string,
  kind: SecurityKind,
  name: string,
): Promise<void> {
  await request(`${collectionPath(namespace, kind)}/${encodeURIComponent(name)}`, {
    method: 'DELETE',
  });
}
