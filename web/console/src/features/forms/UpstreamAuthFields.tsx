import { CredentialPicker } from '../../components/CredentialPicker';
import { Field } from '../../components/ui';
import { formatUpstreamAuthHeader, type UpstreamAuth } from '../../domain/resources';

export interface UpstreamAuthDraft {
  mode: 'none' | 'existing' | 'inline';
  credential: string;
  inlineApiKey: string;
  injection: 'bearer' | 'custom';
  header: string;
  prefix: string;
}

export function newUpstreamAuthDraft(auth?: UpstreamAuth | null): UpstreamAuthDraft {
  const defaultBearer =
    (!auth?.header || auth.header.toLowerCase() === 'authorization') &&
    (auth?.prefix === undefined || auth.prefix === 'Bearer ');

  return {
    mode: auth?.credential ? 'existing' : 'none',
    credential: auth?.credential ?? '',
    inlineApiKey: '',
    injection: defaultBearer ? 'bearer' : 'custom',
    header: auth?.header || (defaultBearer ? '' : 'Authorization'),
    prefix: auth?.prefix ?? '',
  };
}

export function buildUpstreamAuth(
  draft: UpstreamAuthDraft,
  allowInline: boolean,
): UpstreamAuth | undefined {
  if (draft.mode === 'none') return undefined;

  const customHeaders =
    draft.injection === 'custom' ? { header: draft.header.trim(), prefix: draft.prefix } : {};

  if (draft.mode === 'inline' && allowInline) {
    return {
      type: 'api_key',
      inlineApiKey: draft.inlineApiKey.trim(),
      ...customHeaders,
    };
  }

  return {
    type: 'api_key',
    credential: draft.credential,
    ...customHeaders,
  };
}

export function upstreamAuthError(draft: UpstreamAuthDraft, allowInline: boolean): string {
  if (draft.mode === 'none') return '';
  if (draft.mode === 'existing' && !draft.credential) return '请选择要使用的 API Key 凭据。';
  if (draft.mode === 'inline') {
    if (!allowInline) return '编辑服务时请通过「凭据与密钥」轮换 API Key，或选择已有凭据。';
    if (!draft.inlineApiKey.trim()) return '请输入 API Key。';
  }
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
  allowInline = true,
  onChange,
}: {
  namespace: string;
  value: UpstreamAuthDraft;
  allowInline?: boolean;
  onChange: (value: UpstreamAuthDraft) => void;
}) {
  const preview = formatUpstreamAuthHeader(buildUpstreamAuth(value, allowInline));

  return (
    <>
      <Field label="认证方式">
        <select
          aria-label="认证方式"
          value={value.mode}
          onChange={(event) =>
            onChange({
              ...value,
              mode: event.target.value as UpstreamAuthDraft['mode'],
              inlineApiKey: '',
            })
          }
        >
          <option value="none">无需认证</option>
          <option value="existing">选择已有凭据</option>
          {allowInline && <option value="inline">直接输入 API Key（自动创建受管凭据）</option>}
        </select>
        {value.mode === 'existing' ? (
          <CredentialPicker
            namespace={namespace}
            value={value.credential}
            credentialType="api_key"
            onChange={(credential) => onChange({ ...value, credential })}
            onCreate={allowInline ? () => onChange({ ...value, mode: 'inline' }) : undefined}
          />
        ) : value.mode === 'inline' && allowInline ? (
          <div className="inline-key-fields">
            <input
              aria-label="API Key"
              name="upstream-api-key"
              type="password"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              required
              placeholder="sk-..."
              value={value.inlineApiKey}
              onChange={(event) => onChange({ ...value, inlineApiKey: event.target.value })}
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
                  placeholder="x-api-key"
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
