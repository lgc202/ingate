import { useState, type FormEvent } from 'react';
import { errorMessage } from '../../api/client';
import { saveResource } from '../../api/resources';
import { FormDrawer } from '../../components/FormDrawer';
import { Field } from '../../components/ui';
import {
  aiProviderLabels,
  aiProviderPresets,
  findAIProviderPreset,
  normalizeAIProvider,
  type AIProvider,
} from '../../domain/aiProviders';
import { labels, type AIBackend, type MCPBackend, type Spec } from '../../domain/resources';
import {
  applyBaseURLToNetwork,
  describeUpstreamTLS,
  formatBaseURL,
  isMCPServicePath,
  needsAdvancedNetwork,
  parseBaseURL,
  parseMCPServiceURL,
  type NetworkConfig,
} from '../../domain/url';
import { BackendAdvancedFields } from '../forms/ServiceFields';
import {
  buildUpstreamAuth,
  newUpstreamAuthDraft,
  upstreamAuthError,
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

export function UpstreamServiceEditor(props: ServiceEditorProps) {
  const { kind, namespace, observed, active, returnLabel, onClose } = props;
  const isModel = kind === 'ai-backends';
  const label = labels[kind];
  const defaultPath = isModel ? '/v1' : '/mcp';
  const pathLabel = isModel ? 'API 路径前缀' : '上游 MCP 路径';
  const parseURL = isModel ? parseBaseURL : parseMCPServiceURL;

  const [displayName, setDisplayName] = useState(observed?.displayName ?? '');
  const [provider, setProvider] = useState<AIProvider>(() =>
    normalizeAIProvider(props.kind === 'ai-backends' ? props.observed?.provider : undefined),
  );
  const [preset, setPreset] = useState('custom');
  const initialPath =
    (props.kind === 'ai-backends' ? props.observed?.basePath : props.observed?.path) || defaultPath;
  const [path, setPath] = useState(initialPath);
  const [network, setNetwork] = useState<NetworkConfig>(() =>
    observed
      ? {
          endpoints: observed.endpoints ?? [{ address: '', port: 443, weight: 1 }],
          tls: observed.tls ?? null,
        }
      : {
          endpoints: [{ address: '', port: 443, weight: 1 }],
          tls: null,
        },
  );
  const [showAdvanced, setShowAdvanced] = useState(() => needsAdvancedNetwork(observed));
  const [baseURL, setBaseURL] = useState(() =>
    observed ? formatBaseURL(observed, initialPath) : '',
  );
  const [auth, setAuth] = useState(() => newUpstreamAuthDraft(observed?.auth));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const parsed = parseURL(baseURL);
  const allowInline = !observed;

  function changeURL(value: string) {
    setBaseURL(value);
    const result = parseURL(value);
    if (result.ok) {
      setPath(result.prefix);
      setNetwork((current) => applyBaseURLToNetwork(result, current));
    }
  }

  function changePath(value: string) {
    setPath(value);
    if (!isModel && !showAdvanced && parsed.ok && isMCPServicePath(value)) {
      setBaseURL(formatBaseURL(network) + value);
    }
  }

  function changeProvider(next: AIProvider) {
    setProvider(next);
    setAuth((current) => {
      if (next === 'anthropic' && current.injection === 'bearer') {
        return { ...current, injection: 'custom', header: 'x-api-key', prefix: '' };
      }

      if (
        next === 'openai' &&
        current.injection === 'custom' &&
        current.header.toLowerCase() === 'x-api-key' &&
        current.prefix === ''
      ) {
        return { ...current, injection: 'bearer', header: '', prefix: '' };
      }

      return current;
    });
  }

  function applyPreset(value: string) {
    setPreset(value);
    const item = findAIProviderPreset(value);
    if (!item) return;

    setProvider(item.provider);
    setShowAdvanced(false);
    changeURL(item.baseURL);
    setAuth((current) => ({
      ...current,
      mode: current.mode === 'none' && allowInline ? 'inline' : current.mode,
      injection: item.authHeader ? 'custom' : 'bearer',
      header: item.authHeader ?? '',
      prefix: item.authPrefix ?? '',
    }));
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy) return;

    let finalNetwork = network;
    let finalPath = path.trim();
    if (!showAdvanced) {
      const result = parseURL(baseURL);
      if (!result.ok) {
        setError(result.error);
        return;
      }

      finalNetwork = applyBaseURLToNetwork(result, network);
      finalPath = result.prefix;
    }

    const authErr = upstreamAuthError(auth, allowInline);
    if (authErr) {
      setError(authErr);
      return;
    }

    setBusy(true);
    setError('');
    try {
      const builtAuth = buildUpstreamAuth(auth, allowInline);
      if (props.kind === 'ai-backends') {
        const spec: Spec<AIBackend> = {
          displayName: displayName.trim(),
          provider,
          basePath: finalPath,
          endpoints: finalNetwork.endpoints ?? [],
          tls: finalNetwork.tls ?? null,
          auth: builtAuth,
        };
        const saved = await saveResource(namespace, 'ai-backends', spec, props.observed);
        setAuth((current) => ({ ...current, inlineApiKey: '' }));
        props.onSaved(saved);
      } else {
        const spec: Spec<MCPBackend> = {
          displayName: displayName.trim(),
          path: finalPath || '/mcp',
          endpoints: finalNetwork.endpoints ?? [],
          tls: finalNetwork.tls ?? null,
          auth: builtAuth,
        };
        const saved = await saveResource(namespace, 'mcp-backends', spec, props.observed);
        setAuth((current) => ({ ...current, inlineApiKey: '' }));
        props.onSaved(saved);
      }
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  const submitLabel = busy
    ? '保存中…'
    : observed
      ? '保存修改'
      : returnLabel
        ? '保存并继续'
        : '创建' + label;

  return (
    <FormDrawer
      namespace={namespace}
      title={(observed ? '编辑' : '新建') + label}
      active={active}
      busy={busy}
      error={error}
      autoComplete="off"
      cancelLabel={returnLabel || '取消'}
      submitLabel={submitLabel}
      onClose={onClose}
      onSubmit={(event) => void submit(event)}
    >
      <fieldset className="editor-fields">
        <Field label="服务名称">
          <input
            aria-label="资源名称"
            value={displayName}
            onChange={(event) => setDisplayName(event.target.value)}
            placeholder={isModel ? '例如：DeepSeek 官方' : '例如：文档搜索'}
          />
        </Field>
        {isModel && !observed && (
          <Field label="厂商预设">
            <select
              value={preset}
              aria-label="厂商预设"
              onChange={(event) => applyPreset(event.target.value)}
            >
              <option value="custom">自定义服务</option>
              {aiProviderPresets.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.label}
                </option>
              ))}
            </select>
          </Field>
        )}
        {isModel && (
          <Field label="接口协议">
            <select
              value={provider}
              aria-label="接口协议"
              onChange={(event) => changeProvider(event.target.value as AIProvider)}
            >
              {(['openai', 'anthropic'] as const).map((name) => (
                <option key={name} value={name}>
                  {aiProviderLabels[name]}
                </option>
              ))}
            </select>
          </Field>
        )}
        {showAdvanced ? (
          <div className="advanced-panel">
            <div className="advanced-panel-head">
              <strong>高级连接设置</strong>
              {!needsAdvancedNetwork(network) && (
                <button
                  type="button"
                  className="text-button"
                  onClick={() => {
                    const address = formatBaseURL(network);
                    setBaseURL(address ? address + (path.startsWith('/') ? path : '/' + path) : '');
                    setShowAdvanced(false);
                  }}
                >
                  切回单地址（Base URL）
                </button>
              )}
            </div>
            <BackendAdvancedFields namespace={namespace} value={network} onChange={setNetwork} />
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
                高级连接（多节点 / SNI / 自定义 CA）
              </button>
            </div>
            <div className="field-control">
              <input
                aria-label="服务地址"
                className="mono"
                required
                value={baseURL}
                placeholder={
                  isModel
                    ? provider === 'anthropic'
                      ? 'https://api.anthropic.com/v1'
                      : 'https://api.openai.com/v1'
                    : 'https://mcp.example.com/mcp'
                }
                onChange={(event) => changeURL(event.target.value)}
              />
              {baseURL.trim() && (
                <div className={'url-preview' + (parsed.ok ? '' : ' invalid')}>
                  {parsed.ok ? (
                    <>
                      <span>{describeUpstreamTLS(parsed.tls ? { sni: parsed.sni } : null)}</span>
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
        {(!isModel || showAdvanced) && (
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
          allowInline={allowInline}
          onChange={setAuth}
        />
      </fieldset>
    </FormDrawer>
  );
}
