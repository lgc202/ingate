import { useId, useState, type FormEvent } from 'react';
import { saveCredential } from '../../api/security';
import { errorMessage } from '../../api/client';
import { Drawer, Field } from '../../components/ui';
import type { Credential } from '../../domain/security';

export function CredentialEditor({
  namespace,
  observed,
  onClose,
  onSaved,
  returnLabel,
  tls = false,
}: {
  namespace: string;
  observed?: Credential;
  onClose: () => void;
  onSaved: (credential: Credential) => void;
  returnLabel?: string;
  tls?: boolean;
}) {
  const [displayName, setDisplayName] = useState(observed?.displayName ?? '');
  const [apiKey, setAPIKey] = useState('');
  const [certificate, setCertificate] = useState('');
  const [privateKey, setPrivateKey] = useState('');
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
      const material = tls
        ? certificate || privateKey || !observed
          ? { certificate, privateKey }
          : undefined
        : apiKey || undefined;
      const credential = await saveCredential(namespace, displayName, material, observed);
      setAPIKey('');
      setCertificate('');
      setPrivateKey('');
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
      title={(observed ? '编辑' : '新建') + (tls ? ' TLS 证书' : '服务凭据')}
      onClose={close}
      footer={
        <>
          <button type="button" className="button" disabled={busy} onClick={close}>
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
          <Field label="凭据名称">
            <input
              aria-label="凭据名称"
              value={displayName}
              placeholder="例如：deepseek-prod"
              onChange={(event) => setDisplayName(event.target.value)}
            />
          </Field>
          {tls ? (
            <>
              <Field
                label="证书链 PEM"
                help={observed ? '轮换时同时填写新证书和私钥。' : '首张证书应对应网关主机名。'}
              >
                <textarea
                  aria-label="证书链 PEM"
                  required={!observed || Boolean(privateKey)}
                  spellCheck={false}
                  value={certificate}
                  onChange={(event) => setCertificate(event.target.value)}
                />
              </Field>
              <Field label="私钥 PEM">
                <textarea
                  aria-label="私钥 PEM"
                  required={!observed || Boolean(certificate)}
                  spellCheck={false}
                  value={privateKey}
                  onChange={(event) => setPrivateKey(event.target.value)}
                />
              </Field>
            </>
          ) : (
            <Field
              label={observed ? '新的 API Key（留空保持不变）' : 'API Key'}
              help="填写模型服务提供的 API Key，保存后无法查看明文。"
            >
              <input
                aria-label="API Key"
                name="upstream-api-key"
                type="password"
                required={!observed}
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                value={apiKey}
                placeholder={observed ? '如需轮转密钥请在此输入新 Key' : 'sk-...'}
                onChange={(event) => setAPIKey(event.target.value)}
              />
            </Field>
          )}
        </fieldset>
      </form>
    </Drawer>
  );
}
