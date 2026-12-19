import { useState, type FormEvent } from 'react';
import { saveCredential } from '../../api/security';
import { errorMessage } from '../../api/client';
import { FormDrawer } from '../../components/FormDrawer';
import { Field } from '../../components/ui';
import { credentialTypeLabels, type Credential, type CredentialType } from '../../domain/security';

export function CredentialEditor({
  namespace,
  observed,
  onClose,
  onSaved,
  credentialType = 'api_key',
}: {
  namespace: string;
  observed?: Credential;
  onClose: () => void;
  onSaved: (credential: Credential) => void;
  credentialType?: CredentialType;
}) {
  const effectiveType = observed?.type ?? credentialType;
  const [displayName, setDisplayName] = useState(observed?.displayName ?? '');
  const [apiKey, setAPIKey] = useState('');
  const [certificatePem, setCertificatePem] = useState('');
  const [privateKeyPem, setPrivateKeyPem] = useState('');
  const [caBundlePem, setCABundlePem] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;

    setBusy(true);
    setError('');

    try {
      const credential = await saveCredential(
        namespace,
        {
          displayName,
          type: effectiveType,
          ...(effectiveType === 'api_key' && apiKey ? { apiKey } : {}),
          ...(effectiveType === 'tls' && (certificatePem || privateKeyPem)
            ? { certificatePem, privateKeyPem }
            : {}),
          ...(effectiveType === 'ca_bundle' && caBundlePem ? { caBundlePem } : {}),
        },
        observed,
      );
      setAPIKey('');
      setCertificatePem('');
      setPrivateKeyPem('');
      setCABundlePem('');
      onSaved(credential);
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  };

  return (
    <FormDrawer
      size="compact"
      namespace={namespace}
      title={(observed ? '编辑' : '新建') + credentialTypeLabels[effectiveType]}
      busy={busy}
      error={error}
      autoComplete="off"
      cancelLabel="取消"
      submitLabel={busy ? '保存中…' : observed ? '保存修改' : '创建凭据'}
      onClose={onClose}
      onSubmit={(event) => void submit(event)}
    >
      <Field label="凭据名称">
        <input
          aria-label="凭据名称"
          value={displayName}
          placeholder="例如：deepseek-prod"
          onChange={(event) => setDisplayName(event.target.value)}
        />
      </Field>
      {effectiveType === 'tls' ? (
        <>
          <Field
            label="证书链 PEM"
            help={observed ? '轮换时同时填写新证书和私钥。' : '首张证书应对应网关主机名。'}
          >
            <textarea
              aria-label="证书链 PEM"
              required={!observed || Boolean(privateKeyPem)}
              spellCheck={false}
              value={certificatePem}
              onChange={(event) => setCertificatePem(event.target.value)}
            />
          </Field>
          <Field label="私钥 PEM">
            <textarea
              aria-label="私钥 PEM"
              required={!observed || Boolean(certificatePem)}
              spellCheck={false}
              value={privateKeyPem}
              onChange={(event) => setPrivateKeyPem(event.target.value)}
            />
          </Field>
        </>
      ) : effectiveType === 'ca_bundle' ? (
        <Field
          label={observed ? '新的 CA 证书束 PEM（留空保持不变）' : 'CA 证书束 PEM'}
          help="支持 PEM 格式的一张或多张根/中间 CA 证书，用于校验自签或私网 HTTPS 上游。"
        >
          <textarea
            aria-label="CA 证书束 PEM"
            required={!observed}
            spellCheck={false}
            value={caBundlePem}
            onChange={(event) => setCABundlePem(event.target.value)}
          />
        </Field>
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
    </FormDrawer>
  );
}
