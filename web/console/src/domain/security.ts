import type { Resource } from './resources.ts';

// 凭据查询只包含元数据，原始密钥只作为写入参数传递。
export type Credential = Resource;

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
  'backend-security-policies': BackendSecurityPolicy;
}

export type SecurityKind = keyof SecurityResources;
export type SecurityResource = SecurityResources[SecurityKind];

export function credentialTitle(credential: Credential): string {
  return credential.displayName || '未命名凭据';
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
