import { type MCPRoute, type ModelRoute, type RateLimitConfig, type Resource } from './resources';

// 凭据查询只包含元数据，原始密钥只作为写入参数传递。
export type CredentialType = 'api_key' | 'tls' | 'ca_bundle';

export interface TLSMeta {
  subjects?: string[];
  issuer?: string;
  notBefore?: string;
  notAfter?: string;
}

export interface Credential extends Resource {
  type: CredentialType;
  keyPrefix?: string;
  tlsMeta?: TLSMeta | null;
}

export interface Consumer extends Resource {
  uid?: string;
  rateLimit?: RateLimitConfig | null;
}

// 下游调用密钥引用所属调用方，明文仅在生成响应返回一次。
export interface ConsumerKey extends Resource {
  keyPrefix: string;
  enabled: boolean;
  consumer: string;
  expiresAt?: string | null;
}

export interface SecurityResources {
  credentials: Credential;
  consumers: Consumer;
  'consumer-keys': ConsumerKey;
}

export type SecurityKind = keyof SecurityResources;
export type SecurityResource = SecurityResources[SecurityKind];

export const credentialTypeLabels: Record<CredentialType, string> = {
  api_key: 'API Key',
  tls: 'TLS 证书',
  ca_bundle: '自定义 CA',
};

export function credentialTitle(credential: Credential): string {
  return credential.displayName || credential.name || '未命名凭据';
}

export function consumerKeyTitle(key: ConsumerKey): string {
  return key.displayName || key.name || '未命名调用密钥';
}

export function consumerKeyState(
  key: ConsumerKey,
  now = new Date(),
): {
  label: string;
  tone: 'success' | 'warning' | 'error';
} {
  if (!key.enabled) return { label: '已停用', tone: 'warning' };
  if (key.expiresAt) {
    const expiry = new Date(key.expiresAt);
    if (!Number.isNaN(expiry.getTime()) && expiry.getTime() <= now.getTime()) {
      return { label: '已过期', tone: 'error' };
    }
  }

  return { label: '启用中', tone: 'success' };
}

export function consumerHasRouteGrant(consumer: Consumer, route: ModelRoute | MCPRoute): boolean {
  return (
    consumer.namespace === route.namespace &&
    route.authentication?.mode === 'required' &&
    (route.authentication?.grants ?? []).some((grant) => grant.consumer === consumer.name)
  );
}
