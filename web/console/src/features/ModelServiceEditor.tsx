import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { saveResource } from '../api/resources';
import { saveBackendSecurityPolicy, saveCredential } from '../api/security';
import { APIError, errorMessage } from '../api/client';
import { CredentialPicker } from '../components/CredentialPicker';
import { ResourcePicker } from '../components/ResourcePicker';
import { EditorSurface, Field, Section, type BreadcrumbItem } from '../components/ui';
import { title, type AIBackend, type Backend, type Spec } from '../domain/resources';
import type { BackendSecurityPolicy, Credential } from '../domain/security';
import { BackendFields } from './forms/ServiceFields';

interface SavedResources {
  backend?: Backend;
  credential?: Credential;
  model?: AIBackend;
  policy?: BackendSecurityPolicy;
}

export function ModelServiceEditor({
  namespace,
  mode = 'drawer',
  breadcrumbs,
  active = true,
  returnLabel,
  configureAuthentication = true,
  onClose,
  onSaved,
}: {
  namespace: string;
  mode?: 'page' | 'drawer';
  breadcrumbs?: BreadcrumbItem[];
  active?: boolean;
  returnLabel?: string;
  configureAuthentication?: boolean;
  onClose: () => void;
  onSaved: (resource: AIBackend) => void;
}) {
  const [displayName, setDisplayName] = useState('');
  const [provider, setProvider] = useState('custom');
  const [prefix, setPrefix] = useState('/v1');
  const [showConnection, setShowConnection] = useState(true);
  const [connection, setConnection] = useState<'existing' | 'new'>('existing');
  const [backendName, setBackendName] = useState('');
  const [backend, setBackend] = useState<Spec<Backend>>({
    displayName: '',
    endpoints: [{ address: '', port: 8080, weight: 1 }],
    tls: null,
  });
  const [authentication, setAuthentication] = useState<'none' | 'existing' | 'new'>('none');
  const [credentialName, setCredentialName] = useState('');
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

  const started = Boolean(saved.backend || saved.credential || saved.model);
  const savedEntries = [
    { label: '后端服务', resource: saved.backend },
    { label: '上游凭据', resource: saved.credential },
    { label: '模型服务', resource: saved.model },
    { label: '认证策略', resource: saved.policy },
  ];

  const close = () => {
    if (!saving.current) onClose();
  };

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (saving.current || unconfirmed) return;

    saving.current = true;
    setBusy(true);
    setError('');

    // 成功响应中的身份是后续写入依据；后续步骤失败时不重建已保存对象。
    const completed = { ...saved };
    let currentPhase = '';
    try {
      if (connection === 'new' && !completed.backend) {
        currentPhase = '后端服务';
        setPhase(currentPhase);
        completed.backend = await saveResource(namespace, 'backends', {
          ...backend,
          displayName: backend.displayName || (displayName ? displayName + ' 后端' : '模型后端'),
        });
        if (!mounted.current) return;
        setSaved({ ...completed });
      }

      if (configureAuthentication && authentication === 'new' && !completed.credential) {
        currentPhase = '上游凭据';
        setPhase(currentPhase);
        completed.credential = await saveCredential(
          namespace,
          displayName ? displayName + ' 凭据' : '模型凭据',
          apiKey,
        );
        if (!mounted.current) return;
        setAPIKey('');
        setSaved({ ...completed });
      }

      if (!completed.model) {
        currentPhase = '模型服务';
        setPhase(currentPhase);
        completed.model = await saveResource(namespace, 'ai-backends', {
          displayName,
          backendRef: { name: completed.backend?.name || backendName },
          schema: { name: 'OpenAI', prefix },
        });
        if (!mounted.current) return;
        setSaved({ ...completed });
      }

      if (configureAuthentication && authentication !== 'none' && !completed.policy) {
        currentPhase = '认证策略';
        setPhase(currentPhase);
        completed.policy = await saveBackendSecurityPolicy(namespace, {
          type: 'APIKey',
          targetRefs: [
            { group: 'gateway.ingate.io', kind: 'AIBackend', name: completed.model.name },
          ],
          apiKey: { secretRef: { name: completed.credential?.name || credentialName } },
        });
        if (!mounted.current) return;
        setSaved({ ...completed });
      }

      onSaved(completed.model);
    } catch (cause) {
      if (!mounted.current) return;
      setShowConnection(true);
      setError(currentPhase + '保存失败，' + errorMessage(cause));
      // 网络中断、服务端故障或响应不可解析时，创建结果可能已生效，交由用户核对。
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
    <EditorSurface
      mode={mode}
      breadcrumbs={breadcrumbs}
      namespace={namespace}
      title="接入模型服务"
      subtitle="一次完成上游地址、API Key 凭据、模型服务与认证策略配置"
      active={active}
      onClose={close}
      footer={
        <>
          <button className="button" disabled={busy} onClick={close}>
            {returnLabel || '取消'}
          </button>
          <button
            className="button primary"
            form={formID}
            type="submit"
            disabled={busy || unconfirmed}
          >
            {busy
              ? '正在保存' + phase + '…'
              : started
                ? '继续保存'
                : returnLabel
                  ? '保存服务并继续'
                  : '创建模型服务'}
          </button>
        </>
      }
    >
      {returnLabel && (
        <div className="workflow-steps" aria-label="接入阶段">
          <strong>连接服务</strong>
          <span>→</span>
          <span>{returnLabel.replace(/^返回/, '')}</span>
        </div>
      )}
      {started && (
        <div className="saved-resources" role="status">
          <p>以下资源已保存，结束当前流程后可继续复用。</p>
          <ul>
            {savedEntries.map(
              ({ label, resource }) =>
                resource && (
                  <li key={label + resource.name}>
                    {label} · {'displayName' in resource ? title(resource) : resource.name}
                    <small className="mono">{resource.name}</small>
                  </li>
                ),
            )}
          </ul>
        </div>
      )}
      <form
        id={formID}
        autoComplete="off"
        onSubmit={(event) => void submit(event)}
        onInvalidCapture={(event) => {
          const disclosure = (event.target as HTMLElement).closest<HTMLDetailsElement>(
            '.model-connection',
          );
          if (disclosure) {
            // 同步展开，使浏览器能聚焦折叠区域内的无效控件。
            disclosure.open = true;
            setShowConnection(true);
          }
        }}
      >
        {error && (
          <div className="notice error" role="alert">
            {error}
          </div>
        )}
        {unconfirmed && (
          <p className="notice warning" role="status">
            当前步骤的创建结果待确认。请在对应列表核对资源，再继续配置已有对象。
          </p>
        )}
        <fieldset className="editor-fields" disabled={busy || unconfirmed || Boolean(saved.model)}>
          <Field label="名称">
            <input
              aria-label="资源名称"
              value={displayName}
              onChange={(event) => setDisplayName(event.target.value)}
              placeholder="便于辨认的展示名称"
            />
          </Field>
          <Field label="接入预设">
            <select
              aria-label="接入预设"
              value={provider}
              disabled={started}
              onChange={(event) => {
                setProvider(event.target.value);
                setAPIKey('');
                setCredentialName('');
                setShowConnection(event.target.value !== 'deepseek');
                if (event.target.value === 'deepseek') {
                  setConnection('new');
                  setPrefix('/');
                  if (configureAuthentication) setAuthentication('new');
                  setBackend({
                    displayName: '',
                    endpoints: [{ address: 'api.deepseek.com', port: 443, weight: 1 }],
                    tls: { sni: 'api.deepseek.com', wellKnownCaCertificates: 'System' },
                  });
                }
              }}
            >
              <option value="custom">自定义 OpenAI 兼容服务</option>
              <option value="deepseek">DeepSeek</option>
            </select>
          </Field>
        </fieldset>
        {configureAuthentication ? (
          <fieldset
            className="editor-fields"
            disabled={busy || unconfirmed || Boolean(saved.credential || saved.model)}
          >
            <Section title="上游认证">
              <Field label="认证方式">
                <select
                  aria-label="认证方式"
                  value={authentication}
                  onChange={(event) => {
                    setAuthentication(event.target.value as 'none' | 'existing' | 'new');
                    setAPIKey('');
                  }}
                >
                  <option value="none">不配置 API Key</option>
                  <option value="existing">使用已有凭据</option>
                  <option value="new">新建 API Key 凭据</option>
                </select>
              </Field>
              {saved.credential ? (
                <div className="readonly-control">{title(saved.credential)}</div>
              ) : authentication === 'existing' ? (
                <Field label="上游凭据">
                  <CredentialPicker
                    namespace={namespace}
                    value={credentialName}
                    onChange={setCredentialName}
                    onCreate={() => setAuthentication('new')}
                  />
                </Field>
              ) : authentication === 'new' ? (
                <Field label="API Key">
                  <input
                    aria-label="API Key"
                    name="upstream-api-key"
                    type="password"
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    required
                    value={apiKey}
                    onChange={(event) => setAPIKey(event.target.value)}
                  />
                </Field>
              ) : null}
            </Section>
          </fieldset>
        ) : (
          <p className="notice">凭据将使用当前认证策略的设置。</p>
        )}
        <details
          className="model-connection"
          open={showConnection}
          onToggle={(event) => setShowConnection(event.currentTarget.open)}
        >
          <summary>网络连接与 API 路径</summary>
          <div className="model-connection-body">
            <fieldset
              className="editor-fields"
              disabled={busy || unconfirmed || Boolean(saved.model)}
            >
              <Field label="API 路径前缀">
                <input
                  aria-label="API 路径前缀"
                  value={prefix}
                  placeholder="/v1"
                  onChange={(event) => setPrefix(event.target.value)}
                />
              </Field>
            </fieldset>
            <fieldset
              className="editor-fields"
              disabled={busy || unconfirmed || Boolean(saved.backend || saved.model)}
            >
              <Field label="后端服务来源">
                <select
                  aria-label="后端服务来源"
                  value={connection}
                  onChange={(event) => setConnection(event.target.value as 'existing' | 'new')}
                >
                  <option value="existing">使用已有后端服务</option>
                  <option value="new">新建后端服务</option>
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
                <BackendFields value={backend} onChange={setBackend} />
              )}
            </fieldset>
          </div>
        </details>
      </form>
    </EditorSurface>
  );
}
