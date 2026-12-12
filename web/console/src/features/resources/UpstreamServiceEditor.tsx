import { useQueryClient } from '@tanstack/react-query';
import { resourceKey } from '../../api/resourceQueries';
import { securityKey } from '../../api/securityQueries';
import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { APIError, errorMessage } from '../../api/client';
import { saveResource } from '../../api/resources';
import { saveCredential } from '../../api/security';
import { ResourcePicker } from '../../components/ResourcePicker';
import { Drawer, Field } from '../../components/ui';
import {
  labels,
  newSpec,
  title,
  type AIBackend,
  type Backend,
  type MCPBackend,
  type Spec,
} from '../../domain/resources';
import {
  applyBaseURLToBackend,
  formatBaseURL,
  isMCPServicePath,
  needsAdvancedBackend,
  parseBaseURL,
  parseMCPServiceURL,
} from '../../domain/url';
import type { Credential } from '../../domain/security';
import { BackendAdvancedFields } from '../forms/ServiceFields';
import {
  newUpstreamAuthDraft,
  upstreamAuthError,
  upstreamSecurityPolicy,
  UpstreamAuthFields,
} from '../forms/UpstreamAuthFields';

interface UpstreamEditorProps<T extends AIBackend | MCPBackend> {
  namespace: string;
  observed?: T;
  active?: boolean;
  returnLabel?: string;
  onClose: () => void;
  onSaved: (resource: T) => void;
}

type ServiceEditorProps =
  | ({ kind: 'ai-backends' } & UpstreamEditorProps<AIBackend>)
  | ({ kind: 'mcp-backends' } & UpstreamEditorProps<MCPBackend>);

const presetURLs: Record<string, string> = {
  deepseek: 'https://api.deepseek.com/',
  openai: 'https://api.openai.com/v1',
};

export function UpstreamServiceEditor(props: ServiceEditorProps) {
  const queryClient = useQueryClient();
  const { kind, namespace, observed, active, returnLabel, onClose } = props;
  const isModel = kind === 'ai-backends';
  const label = labels[kind];
  const defaultPath = isModel ? '/v1' : '/mcp';
  const pathLabel = isModel ? 'API 路径前缀' : '上游 MCP 路径';
  const parseURL = isModel ? parseBaseURL : parseMCPServiceURL;
  const [displayName, setDisplayName] = useState(observed?.displayName ?? '');
  const [preset, setPreset] = useState('custom');
  const [baseURL, setBaseURL] = useState('');
  const [path, setPath] = useState(
    (props.kind === 'ai-backends' ? props.observed?.schema?.prefix : props.observed?.path) ||
      defaultPath,
  );
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [connection, setConnection] = useState<'new' | 'existing'>(
    observed?.backendRef?.name ? 'existing' : 'new',
  );
  const [backendName, setBackendName] = useState(observed?.backendRef?.name ?? '');
  const [backend, setBackend] = useState(newSpec('backends') as Spec<Backend>);
  const [auth, setAuth] = useState(() => newUpstreamAuthDraft(observed?.securityPolicy));
  const [savedBackend, setSavedBackend] = useState<Backend>();
  const [savedCredential, setSavedCredential] = useState<Credential>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [unconfirmed, setUnconfirmed] = useState(false);
  const saving = useRef(false);
  const mounted = useRef(false);
  const formID = useId();
  const parsed = parseURL(baseURL);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  function changeURL(value: string) {
    setBaseURL(value);
    const result = parseURL(value);
    if (result.ok) {
      setPath(result.prefix);
      setBackend((current) => applyBaseURLToBackend(result, current));
    }
  }

  function changePath(value: string) {
    setPath(value);
    if (!isModel && !showAdvanced && parsed.ok && isMCPServicePath(value)) {
      setBaseURL(formatBaseURL(backend) + value);
    }
  }

  function applyPreset(value: string) {
    setPreset(value);
    const url = presetURLs[value];
    if (!url) return;

    setShowAdvanced(false);
    setConnection('new');
    changeURL(url);
    setAuth((current) => (current.mode === 'none' ? { ...current, mode: 'new' } : current));
  }

  function close() {
    if (!saving.current) onClose();
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (saving.current || unconfirmed) return;

    let nextBackend = backend;
    let nextPath = isModel ? path.trim() || defaultPath : path;
    if (connection === 'new' && !showAdvanced && !savedBackend) {
      if (!parsed.ok) {
        setError(parsed.error);
        return;
      }
      nextBackend = applyBaseURLToBackend(parsed, backend);
      if (isModel) nextPath = parsed.prefix;
    }
    if (connection === 'existing' && !backendName) {
      setError('请选择要使用的后端服务。');
      return;
    }
    if (!isModel && !isMCPServicePath(nextPath)) {
      setError('请输入有效的绝对 MCP 路径，例如 /mcp。路径最多 1024 个字符。');
      return;
    }
    const validationError = upstreamAuthError(auth, savedCredential);
    if (validationError) {
      setError(validationError);
      return;
    }

    saving.current = true;
    setBusy(true);
    setError('');

    let phase = '服务连接';
    try {
      let target = savedBackend?.name ?? backendName;
      if (connection === 'new' && !savedBackend) {
        const created = await saveResource(namespace, 'backends', {
          ...nextBackend,
          displayName: displayName ? displayName + ' 连接' : label + '连接',
        });
        void queryClient.invalidateQueries({ queryKey: resourceKey(namespace, 'backends') });
        if (!mounted.current) return;
        setSavedBackend(created);
        target = created.name;
      }

      phase = 'API Key 凭据';
      let secret = savedCredential?.name ?? auth.credentialName;
      if (auth.mode === 'new' && !savedCredential) {
        const created = await saveCredential(
          namespace,
          auth.newCredentialName.trim() || (displayName || label) + ' 凭据',
          auth.apiKey,
        );
        void queryClient.invalidateQueries({ queryKey: securityKey(namespace, 'credentials') });
        if (!mounted.current) return;
        setSavedCredential(created);
        setAuth({ ...auth, apiKey: '' });
        secret = created.name;
      }

      phase = label;
      const spec = {
        displayName,
        backendRef: { name: target },
        securityPolicy: upstreamSecurityPolicy(auth, secret),
      };
      if (props.kind === 'ai-backends') {
        const saved = await saveResource(
          namespace,
          props.kind,
          { ...spec, schema: { name: 'OpenAI', prefix: nextPath } },
          props.observed,
        );
        if (mounted.current) props.onSaved(saved);
      } else {
        const saved = await saveResource(
          namespace,
          props.kind,
          { ...spec, path: nextPath },
          props.observed,
        );
        if (mounted.current) props.onSaved(saved);
      }
    } catch (cause) {
      if (!mounted.current) return;
      // 创建返回不明确时，禁止直接重放，避免重复创建后端或凭据。
      setUnconfirmed(
        !(cause instanceof APIError) ||
          cause.status === 0 ||
          cause.status === 408 ||
          cause.status >= 500 ||
          cause.reason === 'INVALID_RESPONSE',
      );
      setError(phase + '保存失败，' + errorMessage(cause));
    } finally {
      saving.current = false;
      if (mounted.current) setBusy(false);
    }
  }

  return (
    <Drawer
      namespace={namespace}
      title={(observed ? '编辑' : '新建') + label}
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
            disabled={busy || unconfirmed}
          >
            {busy
              ? '保存中…'
              : savedBackend || savedCredential
                ? '继续保存'
                : observed
                  ? '保存修改'
                  : returnLabel
                    ? '保存并继续'
                    : '创建' + label}
          </button>
        </>
      }
    >
      <form id={formID} autoComplete="off" onSubmit={(event) => void submit(event)}>
        {(savedBackend || savedCredential) && (
          <div className="saved-resources" role="status">
            <p>再次保存时会复用已创建的资源。</p>
            <ul>
              {savedBackend && <li>后端服务 · {title(savedBackend)}</li>}
              {savedCredential && <li>服务凭据 · {title(savedCredential)}</li>}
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
            请刷新相应列表，核对写入结果。
          </p>
        )}
        <fieldset className="editor-fields" disabled={busy || unconfirmed}>
          <Field label="服务名称">
            <input
              aria-label="资源名称"
              value={displayName}
              onChange={(event) => setDisplayName(event.target.value)}
              placeholder={isModel ? '例如：DeepSeek 官方' : '例如：文档搜索'}
            />
          </Field>
          {isModel && !observed && !savedBackend && !savedCredential && (
            <Field label="接入预设">
              <select
                value={preset}
                aria-label="接入预设"
                onChange={(event) => applyPreset(event.target.value)}
              >
                <option value="custom">自定义 OpenAI 兼容服务</option>
                <option value="deepseek">DeepSeek</option>
                <option value="openai">OpenAI 官方</option>
              </select>
            </Field>
          )}
          <Field label="连接模式">
            <select
              aria-label="连接模式"
              value={connection}
              disabled={Boolean(savedBackend)}
              onChange={(event) => setConnection(event.target.value as 'new' | 'existing')}
            >
              <option value="new">新建网络后端</option>
              <option value="existing">选择已有网络后端</option>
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
          ) : savedBackend ? (
            <Field label="后端服务">
              <div className="readonly-control">{title(savedBackend)}</div>
            </Field>
          ) : showAdvanced ? (
            <div className="advanced-panel">
              <div className="advanced-panel-head">
                <strong>高级连接设置</strong>
                {!needsAdvancedBackend(backend) && (
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => {
                      const address = formatBaseURL(backend);
                      setBaseURL(
                        address ? address + (path.startsWith('/') ? path : '/' + path) : '',
                      );
                      setShowAdvanced(false);
                    }}
                  >
                    切回单地址（Base URL）
                  </button>
                )}
              </div>
              <BackendAdvancedFields value={backend} onChange={setBackend} />
            </div>
          ) : (
            <div className="field">
              <div className="field-label mode-switch-row">
                <span>服务地址（Base URL）</span>
                <button
                  type="button"
                  className="text-button muted"
                  onClick={() => setShowAdvanced(true)}
                >
                  高级连接（多节点 / SNI）
                </button>
              </div>
              <div className="field-control">
                <input
                  aria-label="服务地址"
                  className="mono"
                  required
                  value={baseURL}
                  placeholder={
                    isModel ? 'https://api.openai.com/v1' : 'https://mcp.example.com/mcp'
                  }
                  onChange={(event) => changeURL(event.target.value)}
                />
                {baseURL.trim() && (
                  <div className={'url-preview' + (parsed.ok ? '' : ' invalid')}>
                    {parsed.ok ? (
                      <>
                        <span>{parsed.tls ? 'HTTPS · 系统 CA' : 'HTTP'}</span>
                        <span className="mono">
                          {parsed.address}:{parsed.port}
                        </span>
                        {isModel && <span className="mono">路径前缀 {parsed.prefix}</span>}
                      </>
                    ) : (
                      <span>{parsed.error}</span>
                    )}
                  </div>
                )}
              </div>
            </div>
          )}
          {(!isModel || connection === 'existing' || showAdvanced || savedBackend) && (
            <Field label={pathLabel}>
              <input
                aria-label={pathLabel}
                className="mono"
                required={!isModel}
                placeholder={defaultPath}
                value={path}
                onChange={(event) => changePath(event.target.value)}
              />
            </Field>
          )}
          <UpstreamAuthFields
            namespace={namespace}
            value={auth}
            savedCredential={savedCredential}
            onChange={setAuth}
          />
        </fieldset>
      </form>
    </Drawer>
  );
}
