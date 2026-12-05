import { useId, useState, type FormEvent } from 'react';
import { saveCredential } from '../api/security';
import { errorMessage } from '../api/client';
import { Drawer, Field, Section } from '../components/ui';
import type { Credential } from '../domain/security';

export function CredentialEditor({
  namespace,
  observed,
  onClose,
  onSaved,
  returnLabel,
}: {
  namespace: string;
  observed?: Credential;
  onClose: () => void;
  onSaved: (credential: Credential) => void;
  returnLabel?: string;
}) {
  const [displayName, setDisplayName] = useState(observed?.displayName ?? '');
  const [replaceKey, setReplaceKey] = useState(!observed);
  const [apiKey, setAPIKey] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const formID = useId();
  const close = () => {
    if (!busy) onClose();
  };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;

    setBusy(true);
    setError('');

    try {
      const credential = await saveCredential(
        namespace,
        displayName,
        replaceKey ? apiKey : undefined,
        observed,
      );
      setAPIKey('');
      onSaved(credential);
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Drawer
      size="compact"
      namespace={namespace}
      title={observed ? '编辑凭据' : '创建凭据'}
      onClose={close}
      footer={
        <>
          <button className="button" disabled={busy} onClick={close}>
            {returnLabel || '取消'}
          </button>
          <button className="button primary" form={formID} type="submit" disabled={busy}>
            {busy ? '保存中…' : observed ? '保存修改' : returnLabel ? '保存凭据并继续' : '创建凭据'}
          </button>
        </>
      }
    >
      <form id={formID} autoComplete="off" onSubmit={(event) => void submit(event)}>
        <fieldset className="editor-fields" disabled={busy}>
          {error && (
            <div className="notice error" role="alert">
              {error}
            </div>
          )}
          <Section title="凭据信息">
            <Field label="名称">
              <input
                aria-label="凭据名称"
                value={displayName}
                placeholder="便于辨认的展示名称"
                onChange={(event) => setDisplayName(event.target.value)}
              />
            </Field>
            {observed && (
              <label className="check-label">
                <input
                  type="checkbox"
                  checked={replaceKey}
                  onChange={(event) => {
                    setReplaceKey(event.target.checked);
                    setAPIKey('');
                  }}
                />
                替换 API Key
              </label>
            )}
            {replaceKey && (
              <Field
                label={observed ? '新的 API Key' : 'API Key'}
                help="密钥保存到原生 Secret。轮转传播期间，在途请求可能沿用旧密钥。"
              >
                <input
                  aria-label="API Key"
                  name="upstream-api-key"
                  type="password"
                  required
                  autoComplete="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  value={apiKey}
                  placeholder="输入提供商 API Key"
                  onChange={(event) => setAPIKey(event.target.value)}
                />
              </Field>
            )}
          </Section>
        </fieldset>
      </form>
    </Drawer>
  );
}
