import {
  type MCPRoute,
  type ModelRoute,
  type RateLimitConfig,
  type Resource,
  type UpstreamCredentialSummary,
} from './resources';

// 凭据查询只包含元数据，原始密钥只作为写入参数传递。
export type CredentialType = 'CREDENTIAL_TYPE_API_KEY' | 'CREDENTIAL_TYPE_TLS_CERTIFICATE';

export interface TLSCertificate {
  certificate: string;
  privateKey: string;
}

export interface Credential extends Resource {
  type?: CredentialType | 'CREDENTIAL_TYPE_UNSPECIFIED';
}

export interface Consumer extends Resource {
  rateLimit?: RateLimitConfig | null;
}

// 下游调用密钥引用所属调用方，明文仅在生成响应返回一次。
export interface ConsumerKey extends Resource {
  keyPrefix: string;
  disabled?: boolean;
  consumerName: string;
  expiresAt?: string | null;
}

export interface SecurityResources {
  credentials: Credential;
  consumers: Consumer;
  'consumer-keys': ConsumerKey;
}

export type SecurityKind = keyof SecurityResources;
export type SecurityResource = SecurityResources[SecurityKind];

export function credentialTitle(credential: Credential): string {
  return credential.displayName || '未命名凭据';
}

export function consumerKeyTitle(key: ConsumerKey): string {
  return key.displayName || '未命名调用密钥';
}

export function consumerKeyState(
  key: ConsumerKey,
  now = new Date(),
): {
  label: string;
  tone: 'success' | 'warning' | 'error';
} {
  if (key.disabled) return { label: '已停用', tone: 'warning' };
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
    route.authentication?.mode === 'Required' &&
    (route.authentication?.grants ?? []).some((grant) => grant.consumerName === consumer.name)
  );
}

export function credentialSummaryState(status?: UpstreamCredentialSummary['status']): {
  label: string;
  shortLabel: string;
  tone: 'success' | 'warning' | 'error';
} {
  switch (status) {
    case 'RESOLVED':
      return { label: '引用已解析', shortLabel: '正常', tone: 'success' };
    case 'INVALID_REF':
      return { label: '引用异常', shortLabel: '异常', tone: 'error' };
    default:
      return { label: '待协调', shortLabel: '待协调', tone: 'warning' };
  }
}
