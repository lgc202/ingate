import { CredentialPicker } from '../../components/CredentialPicker';
import { Field } from '../../components/ui';
import { formatUpstreamAuthHeader, type UpstreamSecurityPolicy } from '../../domain/resources';
import { credentialTitle, type Credential } from '../../domain/security';

const authModes = [
  { value: 'none', label: '无需认证' },
  { value: 'existing', label: '选择已有凭据' },
  { value: 'new', label: '新建 API Key 凭据' },
] as const;

export interface UpstreamAuthDraft {
  mode: (typeof authModes)[number]['value'];
  credentialName: string;
  newCredentialName: string;
  apiKey: string;
  injection: 'bearer' | 'custom';
  header: string;
  prefix: string;
}

export function newUpstreamAuthDraft(policy?: UpstreamSecurityPolicy | null): UpstreamAuthDraft {
  const auth = policy?.apiKey;
  const defaultBearer =
    (!auth?.header || auth.header.toLowerCase() === 'authorization') &&
    (auth?.prefix === undefined || auth.prefix === 'Bearer ');

  return {
    mode: auth ? 'existing' : 'none',
    credentialName: auth?.secretRef.name ?? '',
    newCredentialName: '',
    apiKey: '',
    injection: defaultBearer ? 'bearer' : 'custom',
    header: auth?.header || (defaultBearer ? '' : 'Authorization'),
    prefix: auth?.prefix ?? '',
  };
}

export function upstreamSecurityPolicy(
  draft: UpstreamAuthDraft,
  credentialName: string,
): UpstreamSecurityPolicy | undefined {
  if (draft.mode === 'none') return undefined;

  return {
    type: 'APIKey',
    apiKey: {
      secretRef: { name: credentialName },
      ...(draft.injection === 'custom'
        ? { header: draft.header.trim(), prefix: draft.prefix }
        : {}),
    },
  };
}

export function upstreamAuthError(draft: UpstreamAuthDraft, savedCredential?: Credential): string {
  if (draft.mode === 'none') return '';
  if (draft.mode === 'existing' && !draft.credentialName) return '请选择要使用的 API Key 凭据。';
  if (draft.mode === 'new' && !savedCredential && !draft.apiKey.trim()) return '请输入 API Key。';
  if (draft.injection === 'custom') {
    if (!/^[!#$%&'*+.^_`|~0-9A-Za-z-]{1,128}$/.test(draft.header.trim()))
      return '请输入有效的 HTTP 请求头名称，最多 128 个字符。';
    if (!/^[ -~]{0,64}$/.test(draft.prefix))
      return '凭据前缀最多 64 个字符，仅支持可打印 ASCII 字符。';
  }
  return '';
}

export function UpstreamAuthFields({
  namespace,
  value,
  savedCredential,
  onChange,
}: {
  namespace: string;
  value: UpstreamAuthDraft;
  savedCredential?: Credential;
  onChange: (value: UpstreamAuthDraft) => void;
}) {
  const preview = formatUpstreamAuthHeader(upstreamSecurityPolicy(value, value.credentialName));

  return (
    <>
      <Field label="认证方式">
        <select
          aria-label="认证方式"
          value={value.mode}
          disabled={Boolean(savedCredential)}
          onChange={(event) =>
            onChange({
              ...value,
              mode: event.target.value as UpstreamAuthDraft['mode'],
              apiKey: '',
            })
          }
        >
          {authModes.map((mode) => (
            <option key={mode.value} value={mode.value}>
              {mode.label}
            </option>
          ))}
        </select>
        {savedCredential ? (
          <div className="readonly-control">{credentialTitle(savedCredential)}</div>
        ) : value.mode === 'existing' ? (
          <CredentialPicker
            namespace={namespace}
            value={value.credentialName}
            credentialType="CREDENTIAL_TYPE_API_KEY"
            onChange={(credentialName) => onChange({ ...value, credentialName })}
            onCreate={() => onChange({ ...value, mode: 'new' })}
          />
        ) : value.mode === 'new' ? (
          <div className="inline-key-fields">
            <input
              aria-label="凭据名称"
              value={value.newCredentialName}
              placeholder="凭据名称（可留空自动命名）"
              onChange={(event) => onChange({ ...value, newCredentialName: event.target.value })}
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
              value={value.apiKey}
              onChange={(event) => onChange({ ...value, apiKey: event.target.value })}
            />
          </div>
        ) : null}
      </Field>
      {value.mode !== 'none' && (
        <>
          <Field label="凭据注入方式">
            <select
              aria-label="凭据注入方式"
              value={value.injection}
              onChange={(event) =>
                onChange({
                  ...value,
                  injection: event.target.value as UpstreamAuthDraft['injection'],
                })
              }
            >
              <option value="bearer">Authorization: Bearer（默认）</option>
              <option value="custom">自定义请求头</option>
            </select>
          </Field>
          {value.injection === 'custom' && (
            <>
              <Field label="请求头名称">
                <input
                  aria-label="请求头名称"
                  className="mono"
                  required
                  maxLength={128}
                  value={value.header}
                  placeholder="X-API-Key"
                  onChange={(event) => onChange({ ...value, header: event.target.value })}
                />
              </Field>
              <Field
                label="凭据前缀"
                help="前缀原样拼接在密钥前。需要空格时，请在前缀末尾输入空格。"
              >
                <input
                  aria-label="凭据前缀"
                  className="mono"
                  maxLength={64}
                  value={value.prefix}
                  placeholder="可留空，直接注入密钥"
                  onChange={(event) => onChange({ ...value, prefix: event.target.value })}
                />
              </Field>
              {value.header.trim() && <div className="url-preview mono">{preview}</div>}
            </>
          )}
        </>
      )}
    </>
  );
}
