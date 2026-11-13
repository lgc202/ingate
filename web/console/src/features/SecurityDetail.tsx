import { Drawer, Section } from '../components/ui';
import { ResourceName } from '../components/ResourceName';
import { CredentialName } from '../components/CredentialPicker';
import { timestamp } from '../domain/resources';
import {
  credentialTitle,
  policyState,
  type Credential,
  type BackendSecurityPolicy,
  type SecurityKind,
  type SecurityResource,
} from '../domain/security';

export function SecurityDetail({
  namespace,
  kind,
  resource,
  onClose,
  onEdit,
}: {
  namespace: string;
  kind: SecurityKind;
  resource: SecurityResource;
  onClose: () => void;
  onEdit: () => void;
}) {
  const policy =
    kind === 'backend-security-policies' ? (resource as BackendSecurityPolicy) : undefined;
  const state = policy ? policyState(policy) : undefined;

  return (
    <Drawer
      namespace={namespace}
      title={policy ? '认证策略详情' : '凭据详情'}
      onClose={onClose}
      footer={
        <button className="button primary" onClick={onEdit}>
          {policy ? '编辑认证策略' : '编辑凭据'}
        </button>
      }
    >
      {policy ? (
        <>
          <Section title="上游凭据">
            <CredentialName namespace={namespace} name={policy.spec.apiKey.secretRef.name} />
          </Section>
          <Section title="模型服务">
            <div className="detail-list">
              {policy.spec.targetRefs.map((target) => (
                <div key={target.name} className="detail-row">
                  <ResourceName namespace={namespace} kind="ai-backends" name={target.name} />
                </div>
              ))}
            </div>
          </Section>
          <Section title="引用状态">
            <span className={'badge ' + state!.tone}>{state!.label}</span>
            <div className="detail-list condition-list">
              {policy.conditions?.map((condition) => (
                <div className="condition-row" key={condition.type}>
                  <div>
                    <strong>{condition.type}</strong>
                    <span className="badge">{condition.status}</span>
                  </div>
                  <p>
                    {condition.reason} · {condition.message}
                  </p>
                  <span className="muted">
                    观测代数 {condition.observedGeneration ?? '0'} / 当前代数 {policy.generation} ·{' '}
                    {timestamp(condition.lastTransitionTime)}
                  </span>
                </div>
              ))}
            </div>
          </Section>
        </>
      ) : (
        <div className="detail-hero">
          <strong>{credentialTitle(resource as Credential)}</strong>
          <span className="badge">API Key</span>
        </div>
      )}
      <Section title="资源信息">
        <div className="detail-grid">
          <div>
            <span>创建时间</span>
            <strong>{timestamp(resource.createTime)}</strong>
          </div>
        </div>
      </Section>
      <details className="technical">
        <summary>技术标识</summary>
        <dl>
          <dt>name</dt>
          <dd>{resource.name}</dd>
          <dt>version</dt>
          <dd>{resource.version}</dd>
        </dl>
      </details>
    </Drawer>
  );
}
