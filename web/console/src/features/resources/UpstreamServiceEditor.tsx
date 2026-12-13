import { useState, type FormEvent } from 'react';
import { FormDrawer } from '../../components/FormDrawer';
import { ResourcePicker } from '../../components/ResourcePicker';
import { Field } from '../../components/ui';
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
import { BackendAdvancedFields } from '../forms/ServiceFields';
import { newUpstreamAuthDraft, UpstreamAuthFields } from '../forms/UpstreamAuthFields';
import { useSaveUpstreamService } from './useSaveUpstreamService';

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
  const { savedBackend, savedCredential, busy, error, unconfirmed, save } = useSaveUpstreamService(
    namespace,
    props,
  );
  const parsed = parseURL(baseURL);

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

  function submit(event: FormEvent) {
    event.preventDefault();
    void save({
      displayName,
      connection,
      showAdvanced,
      baseURL,
      path,
      backendName,
      backend,
      auth,
      onClearAPIKey: () => setAuth((current) => ({ ...current, apiKey: '' })),
    });
  }

  const submitLabel = busy
    ? '保存中…'
    : savedBackend || savedCredential
      ? '继续保存'
      : observed
        ? '保存修改'
        : returnLabel
          ? '保存并继续'
          : '创建' + label;

  const banner =
    savedBackend || savedCredential || unconfirmed ? (
      <>
        {(savedBackend || savedCredential) && (
          <div className="saved-resources" role="status">
            <p>再次保存时会复用已创建的资源。</p>
            <ul>
              {savedBackend && <li>后端服务 · {title(savedBackend)}</li>}
              {savedCredential && <li>服务凭据 · {title(savedCredential)}</li>}
            </ul>
          </div>
        )}
        {unconfirmed && (
          <p className="notice warning" role="status">
            请刷新相应列表，核对写入结果。
          </p>
        )}
      </>
    ) : undefined;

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
      submitDisabled={unconfirmed}
      banner={banner}
      onClose={onClose}
      onSubmit={submit}
    >
      <fieldset className="editor-fields" disabled={unconfirmed}>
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
                    setBaseURL(address ? address + (path.startsWith('/') ? path : '/' + path) : '');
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
                placeholder={isModel ? 'https://api.openai.com/v1' : 'https://mcp.example.com/mcp'}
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
    </FormDrawer>
  );
}
