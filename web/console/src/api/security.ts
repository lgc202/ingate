import { request } from './client';
import {
  type Consumer,
  type ConsumerKey,
  type Credential,
  type CredentialType,
  type TLSCertificate,
  type SecurityKind,
  type SecurityResources,
} from '../domain/security';

import type {
  CreateConsumerReplyJson,
  CreateConsumerRequestJson,
  GetConsumerReplyJson,
  ListConsumersReplyJson,
  ListConsumersRequestJson,
  UpdateConsumerReplyJson,
  UpdateConsumerRequestJson,
} from './generated/admin/v1/consumer_pb';
import type {
  CreateConsumerKeyReplyJson,
  CreateConsumerKeyRequestJson,
  GetConsumerKeyReplyJson,
  ListConsumerKeysReplyJson,
  ListConsumerKeysRequestJson,
  UpdateConsumerKeyReplyJson,
  UpdateConsumerKeyRequestJson,
} from './generated/admin/v1/consumerkey_pb';
import type {
  CreateCredentialReplyJson,
  CreateCredentialRequestJson,
  GetCredentialReplyJson,
  ListCredentialsReplyJson,
  ListCredentialsRequestJson,
  UpdateCredentialReplyJson,
  UpdateCredentialRequestJson,
} from './generated/admin/v1/credential_pb';

import type { AssertWire, WireKeys } from './wireContract';

export type SecurityWireContract = [
  AssertWire<WireKeys<ListConsumersRequestJson, 'namespace' | 'pageSize' | 'pageToken'>>,
  AssertWire<
    WireKeys<ListConsumerKeysRequestJson, 'namespace' | 'pageSize' | 'pageToken' | 'consumerName'>
  >,
  AssertWire<WireKeys<ListCredentialsRequestJson, 'namespace' | 'pageSize' | 'pageToken' | 'type'>>,
  AssertWire<WireKeys<CreateConsumerReplyJson, 'consumer'>>,
  AssertWire<WireKeys<GetConsumerReplyJson, 'consumer'>>,
  AssertWire<WireKeys<UpdateConsumerReplyJson, 'consumer'>>,
  AssertWire<WireKeys<ListConsumersReplyJson, 'consumers' | 'nextPageToken'>>,
  AssertWire<WireKeys<CreateConsumerKeyReplyJson, 'consumerKey' | 'plaintextKey'>>,
  AssertWire<WireKeys<GetConsumerKeyReplyJson, 'consumerKey'>>,
  AssertWire<WireKeys<UpdateConsumerKeyReplyJson, 'consumerKey'>>,
  AssertWire<WireKeys<ListConsumerKeysReplyJson, 'consumerKeys' | 'nextPageToken'>>,
  AssertWire<WireKeys<CreateCredentialReplyJson, 'credential'>>,
  AssertWire<WireKeys<GetCredentialReplyJson, 'credential'>>,
  AssertWire<WireKeys<UpdateCredentialReplyJson, 'credential'>>,
  AssertWire<WireKeys<ListCredentialsReplyJson, 'credentials' | 'nextPageToken'>>,
  AssertWire<
    WireKeys<CreateCredentialRequestJson, 'namespace' | 'displayName' | 'apiKey' | 'tlsCertificate'>
  >,
  AssertWire<
    WireKeys<
      UpdateCredentialRequestJson,
      'namespace' | 'name' | 'version' | 'displayName' | 'apiKey' | 'tlsCertificate'
    >
  >,
];

type SecurityReply = GetCredentialReplyJson & GetConsumerReplyJson & GetConsumerKeyReplyJson;
type SecurityListReply = ListCredentialsReplyJson &
  ListConsumersReplyJson &
  ListConsumerKeysReplyJson;
type ConsumerKeyWrite<T extends { expiresAt?: string }> = Omit<T, 'expiresAt'> & {
  expiresAt: T['expiresAt'] | null;
};

export interface CursorPage<T> {
  items: T[];
  nextPageToken: string;
}

export interface ConsumerKeySpec {
  displayName: string;
  disabled: boolean;
  expiresAt: string | null;
}

export interface CreatedConsumerKey {
  consumerKey: ConsumerKey;
  plaintextKey: string;
}

const replyKeys: Record<
  SecurityKind,
  { item: keyof SecurityReply; list: Exclude<keyof SecurityListReply, 'nextPageToken'> }
> = {
  credentials: { item: 'credential', list: 'credentials' },
  consumers: { item: 'consumer', list: 'consumers' },
  'consumer-keys': { item: 'consumerKey', list: 'consumerKeys' },
};

function collectionPath(namespace: string, kind: SecurityKind): string {
  if (!namespace) throw new Error('必须指定 Namespace。');

  return `/namespaces/${encodeURIComponent(namespace)}/${kind}`;
}

function unwrap<K extends SecurityKind>(kind: K, reply: SecurityReply): SecurityResources[K] {
  return reply[replyKeys[kind].item] as SecurityResources[K];
}

export async function listSecurityResources<K extends SecurityKind>(
  namespace: string,
  kind: K,
  pageSize: number,
  pageToken: string,
  signal?: AbortSignal,
  consumerName?: string,
  credentialType?: CredentialType,
): Promise<CursorPage<SecurityResources[K]>> {
  const params = new URLSearchParams({ pageSize: String(pageSize) });
  if (pageToken) params.set('pageToken', pageToken);
  if (kind === 'consumer-keys' && consumerName) params.set('consumerName', consumerName);
  if (kind === 'credentials' && credentialType) params.set('type', credentialType);
  const reply = await request<SecurityListReply>(`${collectionPath(namespace, kind)}?${params}`, {
    signal,
  });
  const items = reply[replyKeys[kind].list] ?? [];
  const nextPageToken = reply.nextPageToken ?? '';

  return { items: items as SecurityResources[K][], nextPageToken };
}

export async function listConsumers(namespace: string, signal: AbortSignal): Promise<Consumer[]> {
  const consumers: Consumer[] = [];
  let token = '';
  do {
    const page = await listSecurityResources(namespace, 'consumers', 200, token, signal);
    consumers.push(...page.items);
    token = page.nextPageToken;
  } while (token);

  return consumers;
}

export async function saveConsumer(
  namespace: string,
  displayName: string,
  observed?: Consumer,
): Promise<Consumer> {
  const path = collectionPath(namespace, 'consumers');
  const body = observed
    ? ({ displayName, version: observed.version } satisfies Required<
        Omit<UpdateConsumerRequestJson, 'namespace' | 'name'>
      >)
    : ({ displayName } satisfies Required<Omit<CreateConsumerRequestJson, 'namespace'>>);
  const reply = await request<CreateConsumerReplyJson | UpdateConsumerReplyJson>(
    observed ? path + '/' + encodeURIComponent(observed.name) : path,
    { method: observed ? 'PUT' : 'POST', body: JSON.stringify(body) },
  );

  return unwrap('consumers', reply);
}

export async function getSecurityResource<K extends SecurityKind>(
  namespace: string,
  kind: K,
  name: string,
  signal?: AbortSignal,
): Promise<SecurityResources[K]> {
  const reply = await request<SecurityReply>(
    `${collectionPath(namespace, kind)}/${encodeURIComponent(name)}`,
    { signal },
  );

  return unwrap(kind, reply);
}

export async function saveCredential(
  namespace: string,
  displayName: string,
  material: string | TLSCertificate | undefined,
  observed?: Credential,
): Promise<Credential> {
  const path = collectionPath(namespace, 'credentials');
  const fields = {
    displayName,
    ...(typeof material === 'string' ? { apiKey: material } : { tlsCertificate: material }),
  };
  const body = observed
    ? ({ ...fields, version: observed.version } satisfies Omit<
        UpdateCredentialRequestJson,
        'namespace' | 'name'
      >)
    : (fields satisfies Omit<CreateCredentialRequestJson, 'namespace'>);
  const reply = await request<CreateCredentialReplyJson | UpdateCredentialReplyJson>(
    path + (observed ? '/' + encodeURIComponent(observed.name) : ''),
    { method: observed ? 'PUT' : 'POST', body: JSON.stringify(body) },
  );

  return unwrap('credentials', reply);
}

export async function createConsumerKey(
  namespace: string,
  consumerName: string,
  spec: ConsumerKeySpec,
): Promise<CreatedConsumerKey> {
  const path = collectionPath(namespace, 'consumer-keys');
  const reply = await request<CreateConsumerKeyReplyJson>(path, {
    method: 'POST',
    body: JSON.stringify({
      displayName: spec.displayName,
      disabled: spec.disabled,
      consumerName,
      expiresAt: spec.expiresAt,
    } satisfies ConsumerKeyWrite<Required<Omit<CreateConsumerKeyRequestJson, 'namespace'>>>),
  });
  return { consumerKey: unwrap('consumer-keys', reply), plaintextKey: reply.plaintextKey! };
}

export async function updateConsumerKey(
  namespace: string,
  observed: ConsumerKey,
  spec: ConsumerKeySpec,
): Promise<ConsumerKey> {
  const path = collectionPath(namespace, 'consumer-keys');
  const reply = await request<UpdateConsumerKeyReplyJson>(
    `${path}/${encodeURIComponent(observed.name)}`,
    {
      method: 'PUT',
      body: JSON.stringify({
        version: observed.version,
        displayName: spec.displayName,
        disabled: spec.disabled,
        expiresAt: spec.expiresAt,
      } satisfies ConsumerKeyWrite<
        Required<Omit<UpdateConsumerKeyRequestJson, 'namespace' | 'name'>>
      >),
    },
  );

  return unwrap('consumer-keys', reply);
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
