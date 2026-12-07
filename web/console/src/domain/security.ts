import { type MCPRoute, type ModelRoute, type Resource } from './resources.ts';

// 凭据查询只包含元数据，原始密钥只作为写入参数传递。
export type CredentialType = 'CREDENTIAL_TYPE_API_KEY' | 'CREDENTIAL_TYPE_TLS_CERTIFICATE';
export type Credential = Resource & { type?: CredentialType };
export type TLSCertificate = { certificate: string; privateKey: string };

export type Consumer = Resource;

// 下游调用密钥引用所属调用方，明文仅在生成响应返回一次。
export interface ConsumerKey extends Resource {
  keyPrefix: string;
  disabled?: boolean;
  consumerName: string;
  expiresAt?: string | null;
}

export interface BackendSecurityPolicySpec {
  targetRefs: { group: 'gateway.ingate.io'; kind: 'AIBackend'; name: string }[];
  type: 'APIKey';
  apiKey: { secretRef: { name: string } };
}

export interface PolicyCondition {
  type: string;
  status: 'True' | 'False' | 'Unknown';
  observedGeneration?: string;
  lastTransitionTime?: string;
  reason: string;
  message: string;
}

export interface BackendSecurityPolicy extends Omit<Resource, 'displayName'> {
  generation: string;
  spec: BackendSecurityPolicySpec;
  conditions?: PolicyCondition[];
}

export interface SecurityResources {
  credentials: Credential;
  consumers: Consumer;
  'consumer-keys': ConsumerKey;
  'backend-security-policies': BackendSecurityPolicy;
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
    route.authentication?.mode === 'CLIENT_AUTH_MODE_REQUIRED' &&
    (route.authentication?.grants ?? []).some((grant) => grant.consumerName === consumer.name)
  );
}

export function policyState(policy: BackendSecurityPolicy): {
  label: string;
  tone: 'success' | 'warning' | 'error';
} {
  const current = policy.conditions?.filter(
    (condition) => condition.observedGeneration === policy.generation,
  );
  const accepted = current?.find((condition) => condition.type === 'Accepted');
  const references = current?.find((condition) => condition.type === 'ResolvedRefs');
  if (accepted?.status === 'False') {
    return { label: accepted.reason === 'Conflicted' ? '策略冲突' : '未接受', tone: 'error' };
  }
  if (references?.status === 'False') return { label: '引用异常', tone: 'error' };
  if (accepted?.status === 'True' && references?.status === 'True') {
    return { label: '引用已解析', tone: 'success' };
  }

  return { label: '待协调', tone: 'warning' };
}

export function credentialSummaryState(status?: string): {
  label: string;
  shortLabel: string;
  tone: 'success' | 'warning' | 'error';
} {
  switch (status) {
    case 'RESOLVED':
      return { label: '引用已解析', shortLabel: '正常', tone: 'success' };
    case 'CONFLICTED':
      return { label: '策略冲突', shortLabel: '异常', tone: 'error' };
    case 'REJECTED':
      return { label: '未接受', shortLabel: '异常', tone: 'error' };
    case 'INVALID_REF':
      return { label: '引用异常', shortLabel: '异常', tone: 'error' };
    default:
      return { label: '待协调', shortLabel: '待协调', tone: 'warning' };
  }
}
