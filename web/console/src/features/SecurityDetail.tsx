import { Drawer } from '../components/ui';
import { ResourceName } from '../components/ResourceName';
import { CredentialName } from '../components/CredentialPicker';
import { timestamp } from '../domain/resources';
import {
  consumerKeyState,
  consumerKeyTitle,
  credentialTitle,
  policyState,
  type BackendSecurityPolicy,
  type ConsumerKey,
  type Credential,
  type SecurityKind,
  type SecurityResource,
} from '../domain/security';

export function SecurityDetail({
  namespace,
  kind,
  resource,
  relatedModels = [],
  onClose,
  onEdit,
}: {
  namespace: string;
  kind: SecurityKind;
  resource: SecurityResource;
  relatedModels?: string[];
  onClose: () => void;
  onEdit: () => void;
}) {
  const policy =
    kind === 'backend-security-policies' ? (resource as BackendSecurityPolicy) : undefined;
  const consumerKey = kind === 'consumer-keys' ? (resource as ConsumerKey) : undefined;
  const state = policy ? policyState(policy) : undefined;
  const keyState = consumerKey ? consumerKeyState(consumerKey) : undefined;

  return (
    <Drawer
      size="compact"
      namespace={namespace}
      title={
        policy
          ? '认证策略详情'
          : consumerKey
            ? consumerKeyTitle(consumerKey)
            : credentialTitle(resource as Credential)
      }
      onClose={onClose}
      footer={
        <>
          <button type="button" className="button" onClick={onClose}>
            关闭
          </button>
          <button type="button" className="button primary" onClick={onEdit}>
            {policy ? '编辑策略' : consumerKey ? '编辑调用密钥' : '编辑 / 轮转密钥'}
          </button>
        </>
      }
    >
      <div className="drawer-detail">
        {policy ? (
          <>
            <div className="kv-list">
              <div className="kv-row">
                <span>上游凭据</span>
                <strong>
                  <CredentialName namespace={namespace} name={policy.spec.apiKey.secretRef.name} />
                </strong>
              </div>
              <div className="kv-row">
                <span>同步状态</span>
                <strong>
                  <span className={'badge ' + state!.tone}>{state!.label}</span>
                </strong>
              </div>
              <div className="kv-row">
                <span>创建时间</span>
                <strong className="mono">{timestamp(resource.createTime)}</strong>
              </div>
            </div>
            <section className="drawer-section">
              <h3>绑定的模型服务</h3>
              <div className="kv-list">
                {policy.spec.targetRefs.map((target) => (
                  <div key={target.name} className="kv-row">
                    <span>模型服务</span>
                    <strong>
                      <ResourceName namespace={namespace} kind="ai-backends" name={target.name} />
                    </strong>
                  </div>
                ))}
              </div>
            </section>
            {policy.conditions && policy.conditions.length > 0 && (
              <section className="drawer-section">
                <h3>控制器状态明细</h3>
                <div className="detail-list condition-list">
                  {policy.conditions.map((condition) => (
                    <div className="condition-row" key={condition.type}>
                      <div>
                        <strong>{condition.type}</strong>
                        <span className="badge">{condition.status}</span>
                      </div>
                      <p>
                        {condition.reason} · {condition.message}
                      </p>
                      <span className="muted">
                        观测代数 {condition.observedGeneration ?? '0'} / 当前代数{' '}
                        {policy.generation} · {timestamp(condition.lastTransitionTime)}
                      </span>
                    </div>
                  ))}
                </div>
              </section>
            )}
          </>
        ) : consumerKey ? (
          <>
            <div className="kv-list">
              <div className="kv-row">
                <span>密钥名称</span>
                <strong>{consumerKeyTitle(consumerKey)}</strong>
              </div>
              <div className="kv-row">
                <span>密钥前缀</span>
                <strong className="mono">{consumerKey.keyPrefix}…（明文仅创建时展示一次）</strong>
              </div>
              <div className="kv-row">
                <span>状态</span>
                <strong>
                  <span className={'badge ' + keyState!.tone}>{keyState!.label}</span>
                </strong>
              </div>
              <div className="kv-row">
                <span>过期时间</span>
                <strong className="mono">
                  {consumerKey.expiresAt ? timestamp(consumerKey.expiresAt) : '永不过期'}
                </strong>
              </div>
              <div className="kv-row">
                <span>创建时间</span>
                <strong className="mono">{timestamp(consumerKey.createTime)}</strong>
              </div>
            </div>
            <section className="drawer-section">
              <h3>允许调用的模型</h3>
              {consumerKey.allowedModels && consumerKey.allowedModels.length > 0 ? (
                <div className="kv-list">
                  {consumerKey.allowedModels.map((model) => (
                    <div className="kv-row" key={model}>
                      <span>模型名</span>
                      <strong className="mono">{model}</strong>
                    </div>
                  ))}
                </div>
              ) : (
                <p className="muted">不限制模型，可访问同命名空间内所有开启鉴权的模型路由。</p>
              )}
            </section>
          </>
        ) : (
          <>
            <div className="kv-list">
              <div className="kv-row">
                <span>凭据名称</span>
                <strong>{credentialTitle(resource as Credential)}</strong>
              </div>
              <div className="kv-row">
                <span>类型</span>
                <strong>API Key（密钥不回显）</strong>
              </div>
              <div className="kv-row">
                <span>创建时间</span>
                <strong className="mono">{timestamp(resource.createTime)}</strong>
              </div>
            </div>
            <section className="drawer-section">
              <h3>关联的模型服务</h3>
              {relatedModels.length > 0 ? (
                <div className="kv-list">
                  {relatedModels.map((name) => (
                    <div className="kv-row" key={name}>
                      <span>模型服务</span>
                      <strong>
                        <ResourceName namespace={namespace} kind="ai-backends" name={name} />
                      </strong>
                    </div>
                  ))}
                </div>
              ) : (
                <p className="muted">
                  暂未绑定任何模型服务，可在「服务 → 模型服务」中直接选择此凭据。
                </p>
              )}
            </section>
          </>
        )}

        <details className="technical">
          <summary>技术标识</summary>
          <dl>
            <dt>稳定标识</dt>
            <dd>{resource.name}</dd>
            <dt>版本</dt>
            <dd>{resource.version}</dd>
          </dl>
        </details>
      </div>
    </Drawer>
  );
}
