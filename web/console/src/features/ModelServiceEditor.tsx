import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { getResource, saveResource } from '../api/resources';
import {
  deleteSecurityResource,
  listSecurityResources,
  saveBackendSecurityPolicy,
  saveCredential,
} from '../api/security';
import { APIError, errorMessage } from '../api/client';
import { CredentialName, CredentialPicker } from '../components/CredentialPicker';
import { ResourcePicker } from '../components/ResourcePicker';
import { Drawer, Field } from '../components/ui';
import {
  namespaceSearch,
  resourceSpec,
  title,
  type AIBackend,
  type Backend,
  type Spec,
} from '../domain/resources';
import { policyState, type BackendSecurityPolicy, type Credential } from '../domain/security';
import {
  applyBaseURLToBackend,
  formatBaseURL,
  needsAdvancedBackend,
  parseBaseURL,
} from '../domain/url';
import { BackendAdvancedFields } from './forms/ServiceFields';

interface SavedResources {
  backend?: Backend;
  credential?: Credential;
  model?: AIBackend;
  policy?: BackendSecurityPolicy;
  policyDeleted?: boolean;
}

const presetURLs: Record<string, string> = {
  deepseek: 'https://api.deepseek.com/',
  openai: 'https://api.openai.com/v1',
};

export function ModelServiceEditor({
  namespace,
  observed,
  active = true,
  returnLabel,
  configureAuthentication = true,
  onClose,
  onSaved,
}: {
  namespace: string;
  observed?: AIBackend;
  active?: boolean;
  returnLabel?: string;
  configureAuthentication?: boolean;
  onClose: () => void;
  onSaved: (resource: AIBackend) => void;
}) {
  const editing = Boolean(observed);
  const [loadingObserved, setLoadingObserved] = useState(editing);
  const [loadError, setLoadError] = useState('');
  const [observedBackend, setObservedBackend] = useState<Backend>();
  const [policies, setPolicies] = useState<BackendSecurityPolicy[]>([]);

  const [displayName, setDisplayName] = useState(observed?.displayName ?? '');
  const [preset, setPreset] = useState('custom');
  const [baseURL, setBaseURL] = useState('');
  const [prefix, setPrefix] = useState(observed?.schema?.prefix || '/v1');
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [connection, setConnection] = useState<'new' | 'existing'>('new');
  const [backendName, setBackendName] = useState(observed?.backendRef?.name ?? '');
  const [backend, setBackend] = useState<Spec<Backend>>({
    displayName: '',
    endpoints: [{ address: '', port: 8080, weight: 1 }],
    tls: null,
  });

  const [authentication, setAuthentication] = useState<'none' | 'existing' | 'new'>('none');
  const [credentialName, setCredentialName] = useState('');
  const [newCredentialName, setNewCredentialName] = useState('');
  const [apiKey, setAPIKey] = useState('');

  const [saved, setSaved] = useState<SavedResources>({});
  const [busy, setBusy] = useState(false);
  const [phase, setPhase] = useState('');
  const [error, setError] = useState('');
  const [unconfirmed, setUnconfirmed] = useState(false);
  const saving = useRef(false);
  const mounted = useRef(true);
  const formID = useId();

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  useEffect(() => {
    if (!observed) return;
    const controller = new AbortController();
    setLoadingObserved(true);
    setLoadError('');

    const backendReq = observed.backendRef?.name
      ? getResource(namespace, 'backends', observed.backendRef.name, controller.signal).catch(
          () => undefined,
        )
      : Promise.resolve(undefined);
    const policiesReq = configureAuthentication
      ? listSecurityResources(namespace, 'backend-security-policies', 200, '', controller.signal)
          .then((page) =>
            page.items.filter((policy) =>
              policy.spec.targetRefs.some((target) => target.name === observed.name),
            ),
          )
          .catch(() => [] as BackendSecurityPolicy[])
      : Promise.resolve([] as BackendSecurityPolicy[]);

    Promise.all([backendReq, policiesReq])
      .then(([foundBackend, foundPolicies]) => {
        if (controller.signal.aborted) return;
        setObservedBackend(foundBackend);
        setPolicies(foundPolicies);

        const initialPrefix = observed.schema?.prefix || '/v1';
        setPrefix(initialPrefix);
        if (foundBackend) {
          const spec = resourceSpec('backends', foundBackend);
          setBackend(spec);
          setBackendName(foundBackend.name);
          setConnection('new');
          setBaseURL(formatBaseURL(foundBackend, initialPrefix));
          if (needsAdvancedBackend(foundBackend)) setShowAdvanced(true);
        } else if (observed.backendRef?.name) {
          setConnection('existing');
          setBackendName(observed.backendRef.name);
          setShowAdvanced(true);
        }

        const dedicated =
          foundPolicies.length === 1 && foundPolicies[0].spec.targetRefs.length === 1
            ? foundPolicies[0]
            : undefined;
        if (dedicated) {
          setAuthentication('existing');
          setCredentialName(dedicated.spec.apiKey.secretRef.name);
        } else {
          setAuthentication('none');
          setCredentialName('');
        }
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setLoadError(errorMessage(cause));
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoadingObserved(false);
      });

    return () => controller.abort();
  }, [namespace, observed, configureAuthentication]);

  const dedicatedPolicy =
    policies.length === 1 && policies[0].spec.targetRefs.length === 1 ? policies[0] : undefined;
  const complexPolicies = policies.length > 0 && !dedicatedPolicy;

  const isMultiEndpoint = (backend.endpoints?.length ?? 0) > 1;
  const canReturnSimple =
    connection === 'new' && !isMultiEndpoint && !needsAdvancedBackend(backend);
  const parsed = parseBaseURL(baseURL);
  const started = Boolean(saved.backend || saved.credential || saved.model);
  const savedEntries = [
    { label: '上游连接', resource: saved.backend },
    { label: 'API Key 凭据', resource: saved.credential },
    { label: '模型服务', resource: saved.model },
    { label: '鉴权绑定', resource: saved.policy },
  ];

  const handleURLChange = (nextRaw: string) => {
    setBaseURL(nextRaw);
    const result = parseBaseURL(nextRaw);
    if (result.ok) {
      setPrefix(result.prefix);
      if (!isMultiEndpoint) {
        setBackend((current) => applyBaseURLToBackend(result, current));
      }
    }
  };

  const applyPreset = (value: string) => {
    setPreset(value);
    const url = presetURLs[value];
    if (!url) return;
    setConnection('new');
    handleURLChange(url);
    if (configureAuthentication && !complexPolicies && authentication === 'none') {
      setAuthentication('new');
    }
  };

  const close = () => {
    if (!saving.current) onClose();
  };

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (saving.current || unconfirmed || loadingObserved) return;

    let nextBackendSpec = backend;
    let nextPrefix = prefix.trim() || '/v1';
    if (!showAdvanced) {
      const result = parseBaseURL(baseURL);
      if (!result.ok) {
        setError(result.error);
        return;
      }
      nextBackendSpec = applyBaseURLToBackend(result, backend);
      nextPrefix = result.prefix;
    }

    if (showAdvanced && connection === 'existing' && !backendName) {
      setError('请选择要复用的后端服务，或切换回独立连接。');
      return;
    }

    if (
      configureAuthentication &&
      !complexPolicies &&
      authentication === 'existing' &&
      !credentialName
    ) {
      setError('请选择一个已有 API Key 凭据，或切换到「填新 Key / 不配置」。');
      return;
    }

    saving.current = true;
    setBusy(true);
    setError('');

    const completed = { ...saved };
    let currentPhase = '';
    try {
      let targetBackendRef = backendName;

      if (!showAdvanced || connection === 'new') {
        const backendPayload: Spec<Backend> = {
          ...nextBackendSpec,
          displayName:
            nextBackendSpec.displayName || (displayName ? displayName + ' 连接' : '模型上游连接'),
        };
        const shouldSaveBackend =
          !completed.backend &&
          (!editing ||
            !observedBackend ||
            JSON.stringify(resourceSpec('backends', observedBackend)) !==
              JSON.stringify(backendPayload));

        if (shouldSaveBackend) {
          currentPhase = '上游连接';
          setPhase(currentPhase);
          completed.backend = await saveResource(
            namespace,
            'backends',
            backendPayload,
            editing ? observedBackend : undefined,
          );
          if (!mounted.current) return;
          setSaved({ ...completed });
        }
        targetBackendRef = completed.backend?.name || observedBackend?.name || backendName;
      }

      if (
        configureAuthentication &&
        !complexPolicies &&
        authentication === 'new' &&
        !completed.credential
      ) {
        currentPhase = 'API Key 凭据';
        setPhase(currentPhase);
        completed.credential = await saveCredential(
          namespace,
          newCredentialName.trim() || (displayName ? displayName + ' 凭据' : '模型凭据'),
          apiKey,
        );
        if (!mounted.current) return;
        setAPIKey('');
        setSaved({ ...completed });
      }

      const modelSpec: Spec<AIBackend> = {
        displayName,
        backendRef: { name: targetBackendRef },
        schema: { name: 'OpenAI', prefix: nextPrefix },
      };
      const modelChanged =
        !editing ||
        !observed ||
        JSON.stringify(resourceSpec('ai-backends', observed)) !== JSON.stringify(modelSpec);

      if (!completed.model) {
        if (modelChanged) {
          currentPhase = '模型服务';
          setPhase(currentPhase);
          completed.model = await saveResource(namespace, 'ai-backends', modelSpec, observed);
          if (!mounted.current) return;
          setSaved({ ...completed });
        } else if (observed) {
          completed.model = observed;
        }
      }

      if (configureAuthentication && !complexPolicies && completed.model) {
        const nextSecretName =
          authentication === 'none' ? '' : completed.credential?.name || credentialName;
        const prevSecretName = dedicatedPolicy?.spec.apiKey.secretRef.name ?? '';

        if (authentication === 'none') {
          if (dedicatedPolicy && !completed.policyDeleted) {
            currentPhase = '移除鉴权绑定';
            setPhase(currentPhase);
            await deleteSecurityResource(
              namespace,
              'backend-security-policies',
              dedicatedPolicy.name,
            );
            if (!mounted.current) return;
            completed.policyDeleted = true;
            setSaved({ ...completed });
          }
        } else if (
          nextSecretName &&
          (nextSecretName !== prevSecretName || !dedicatedPolicy) &&
          !completed.policy
        ) {
          currentPhase = '鉴权绑定';
          setPhase(currentPhase);
          completed.policy = await saveBackendSecurityPolicy(
            namespace,
            {
              type: 'APIKey',
              targetRefs: [
                { group: 'gateway.ingate.io', kind: 'AIBackend', name: completed.model.name },
              ],
              apiKey: { secretRef: { name: nextSecretName } },
            },
            dedicatedPolicy,
          );
          if (!mounted.current) return;
          setSaved({ ...completed });
        }
      }

      onSaved(completed.model!);
    } catch (cause) {
      if (!mounted.current) return;
      setError(currentPhase + '保存失败，' + errorMessage(cause));
      setUnconfirmed(
        !(cause instanceof APIError) ||
          cause.status === 0 ||
          cause.status === 408 ||
          cause.status >= 500 ||
          cause.reason === 'INVALID_RESPONSE',
      );
    } finally {
      saving.current = false;
      if (mounted.current) {
        setBusy(false);
        setPhase('');
      }
    }
  };

  return (
    <Drawer
      namespace={namespace}
      title={editing ? '编辑模型服务' : '新建模型服务'}
      active={active}
      onClose={close}
      footer={
        <>
          <button type="button" className="button" disabled={busy} onClick={close}>
            {returnLabel || '取消'}
          </button>
          <button
            className="button primary"
            form={formID}
            type="submit"
            disabled={busy || unconfirmed || loadingObserved}
          >
            {busy
              ? '正在保存' + phase + '…'
              : started
                ? '继续保存'
                : editing
                  ? '保存修改'
                  : returnLabel
                    ? '保存并继续'
                    : '创建模型服务'}
          </button>
        </>
      }
    >
      {returnLabel && (
        <div className="workflow-steps" aria-label="接入阶段">
          <strong>新建模型服务</strong>
          <span>→</span>
          <span>{returnLabel.replace(/^返回/, '')}</span>
        </div>
      )}
      {loadingObserved ? (
        <p className="muted">正在读取模型服务的连接与鉴权配置…</p>
      ) : loadError ? (
        <div className="notice error" role="alert">
          读取配置失败：{loadError}
        </div>
      ) : (
        <form id={formID} autoComplete="off" onSubmit={(event) => void submit(event)}>
          {started && (
            <div className="saved-resources" role="status">
              <p>以下内容已保存，重试将自动跳过已完成项：</p>
              <ul>
                {savedEntries.map(
                  ({ label, resource }) =>
                    resource && (
                      <li key={label + resource.name}>
                        {label} · {'displayName' in resource ? title(resource) : resource.name}
                      </li>
                    ),
                )}
              </ul>
            </div>
          )}
          {error && (
            <div className="notice error" role="alert">
              {error}
            </div>
          )}
          {unconfirmed && (
            <p className="notice warning" role="status">
              当前步骤写入结果待确认，请先刷新列表核对后再继续。
            </p>
          )}

          <fieldset className="editor-fields" disabled={busy || unconfirmed}>
            <Field label="服务名称">
              <input
                aria-label="资源名称"
                value={displayName}
                onChange={(event) => setDisplayName(event.target.value)}
                placeholder="例如：DeepSeek 官方"
              />
            </Field>

            {!editing && (
              <Field label="接入预设">
                <select
                  aria-label="接入预设"
                  value={preset}
                  disabled={started}
                  onChange={(event) => applyPreset(event.target.value)}
                >
                  <option value="custom">自定义 OpenAI 兼容服务</option>
                  <option value="deepseek">DeepSeek</option>
                  <option value="openai">OpenAI 官方</option>
                </select>
              </Field>
            )}

            {!showAdvanced ? (
              <div className="field">
                <div className="field-label mode-switch-row">
                  <span>上游地址（Base URL）</span>
                  <button
                    type="button"
                    className="text-button muted"
                    onClick={() => setShowAdvanced(true)}
                  >
                    高级连接（多节点 / SNI / 复用后端）
                  </button>
                </div>
                <div className="field-control">
                  <input
                    aria-label="上游地址"
                    className="mono"
                    required
                    value={baseURL}
                    placeholder="https://api.deepseek.com 或 http://10.0.12.8:8000/v1"
                    onChange={(event) => handleURLChange(event.target.value)}
                  />
                  {baseURL.trim() && (
                    <div className={'url-preview' + (parsed.ok ? '' : ' invalid')}>
                      {parsed.ok ? (
                        <>
                          <span>{parsed.tls ? 'HTTPS · 系统 CA' : 'HTTP'}</span>
                          <span className="mono">
                            {parsed.address}:{parsed.port}
                          </span>
                          <span className="mono">路径前缀 {parsed.prefix}</span>
                        </>
                      ) : (
                        <span>{parsed.error}</span>
                      )}
                    </div>
                  )}
                </div>
              </div>
            ) : (
              <div className="advanced-panel">
                <div className="advanced-panel-head">
                  <strong>高级连接设置</strong>
                  {canReturnSimple && (
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => {
                        if (backend.endpoints?.[0]?.address) {
                          setBaseURL(formatBaseURL(backend, prefix));
                        }
                        setShowAdvanced(false);
                      }}
                    >
                      切回单地址（Base URL）
                    </button>
                  )}
                </div>
                <Field label="API 路径前缀">
                  <input
                    aria-label="API 路径前缀"
                    className="mono"
                    value={prefix}
                    placeholder="/v1"
                    onChange={(event) => setPrefix(event.target.value)}
                  />
                </Field>
                <Field label="连接模式">
                  <select
                    aria-label="后端服务来源"
                    value={connection}
                    disabled={Boolean(saved.backend)}
                    onChange={(event) => setConnection(event.target.value as 'new' | 'existing')}
                  >
                    <option value="new">独立上游地址（推荐）</option>
                    <option value="existing">复用已有后端服务</option>
                  </select>
                </Field>
                {connection === 'existing' ? (
                  <Field label="后端服务">
                    <ResourcePicker
                      namespace={namespace}
                      kind="backends"
                      label="后端服务"
                      value={backendName}
                      onChange={setBackendName}
                      onCreate={() => setConnection('new')}
                    />
                  </Field>
                ) : (
                  <BackendAdvancedFields
                    value={backend}
                    onChange={(next) => {
                      setBackend(next);
                      if ((next.endpoints?.length ?? 0) === 1 && next.endpoints?.[0]?.address) {
                        setBaseURL(formatBaseURL(next, prefix));
                      }
                    }}
                  />
                )}
              </div>
            )}

            {configureAuthentication ? (
              complexPolicies ? (
                <div className="notice warning" role="status">
                  当前服务关联了共享或多条认证策略（
                  {policies.map((policy) => (
                    <span key={policy.name} className="inline-policy-chip">
                      <CredentialName
                        namespace={namespace}
                        name={policy.spec.apiKey.secretRef.name}
                      />
                      （{policyState(policy).label}）
                    </span>
                  ))}
                  ），为避免误影响其他模型，请前往{' '}
                  <Link
                    to={'/credentials' + namespaceSearch(namespace, { view: 'policies' })}
                    onClick={close}
                  >
                    凭据 → 高级策略
                  </Link>{' '}
                  调整。
                </div>
              ) : (
                <Field label="上游 API Key">
                  <div className="segmented-control" role="radiogroup" aria-label="认证方式">
                    {[
                      { value: 'none', label: '不配置' },
                      { value: 'existing', label: '已有凭据' },
                      { value: 'new', label: '填新 Key' },
                    ].map((option) => (
                      <button
                        key={option.value}
                        type="button"
                        className={authentication === option.value ? 'active' : ''}
                        disabled={Boolean(saved.credential)}
                        onClick={() => {
                          setAuthentication(option.value as 'none' | 'existing' | 'new');
                          setAPIKey('');
                        }}
                      >
                        {option.label}
                      </button>
                    ))}
                  </div>
                  {saved.credential ? (
                    <div className="readonly-control">{title(saved.credential)}</div>
                  ) : authentication === 'existing' ? (
                    <CredentialPicker
                      namespace={namespace}
                      value={credentialName}
                      onChange={setCredentialName}
                      onCreate={() => setAuthentication('new')}
                    />
                  ) : authentication === 'new' ? (
                    <div className="inline-key-fields">
                      <input
                        aria-label="凭据名称"
                        value={newCredentialName}
                        placeholder="凭据名称（可留空自动命名）"
                        onChange={(event) => setNewCredentialName(event.target.value)}
                      />
                      <input
                        aria-label="API Key"
                        name="upstream-api-key"
                        type="password"
                        autoComplete="off"
                        autoCapitalize="none"
                        spellCheck={false}
                        required
                        placeholder="sk-..."
                        value={apiKey}
                        onChange={(event) => setAPIKey(event.target.value)}
                      />
                    </div>
                  ) : null}
                </Field>
              )
            ) : (
              <p className="notice">凭据由当前认证策略统一管理。</p>
            )}
          </fieldset>
        </form>
      )}
    </Drawer>
  );
}
