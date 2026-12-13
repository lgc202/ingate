import { useId, useState, type FormEvent } from 'react';
import { Check, Copy } from 'lucide-react';
import { createConsumerKey, updateConsumerKey, type CreatedConsumerKey } from '../../api/security';
import { errorMessage } from '../../api/client';
import { FormDrawer } from '../../components/FormDrawer';
import { Field } from '../../components/ui';
import { useCopyToClipboard } from '../../components/useCopyToClipboard';
import { title } from '../../domain/resources';
import { consumerKeyTitle, type Consumer, type ConsumerKey } from '../../domain/security';

import { ModalDialog } from '../../components/ModalDialog';
import { toLocalDateTimeInput } from '../../domain/datetime';

export function ConsumerKeyEditor({
  consumer,
  observed,
  onClose,
  onCreated,
  onUpdated,
}: {
  consumer: Consumer;
  observed?: ConsumerKey;
  onClose: () => void;
  onCreated: (created: CreatedConsumerKey) => void;
  onUpdated: (key: ConsumerKey) => void;
}) {
  const [displayName, setDisplayName] = useState(observed?.displayName ?? '');
  const [expiresAtLocal, setExpiresAtLocal] = useState(toLocalDateTimeInput(observed?.expiresAt));
  const [disabled, setDisabled] = useState(Boolean(observed?.disabled));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;

    let expiresAt: string | null = null;
    if (expiresAtLocal) {
      const parsed = new Date(expiresAtLocal);
      if (Number.isNaN(parsed.getTime())) {
        setError('过期时间格式无效。');
        return;
      }
      expiresAt = parsed.toISOString();
    }

    setBusy(true);
    setError('');
    try {
      const spec = { displayName: displayName.trim(), disabled, expiresAt };
      if (observed) {
        onUpdated(await updateConsumerKey(consumer.namespace, observed, spec));
      } else {
        onCreated(await createConsumerKey(consumer.namespace, consumer.name, spec));
      }
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  };

  return (
    <FormDrawer
      size="compact"
      namespace={consumer.namespace}
      title={observed ? '编辑调用密钥' : '生成调用密钥'}
      busy={busy}
      error={error}
      autoComplete="off"
      submitLabel={busy ? '保存中…' : observed ? '保存修改' : '生成密钥'}
      onClose={onClose}
      onSubmit={(event) => void submit(event)}
    >
      <div className="auto-gateway-bar">
        <span>
          调用方 <strong>{title(consumer)}</strong>
        </span>
        {observed && <span className="mono">{observed.keyPrefix}…</span>}
      </div>
      <Field label="密钥名称">
        <input
          aria-label="密钥名称"
          value={displayName}
          placeholder="例如：本地开发"
          onChange={(event) => setDisplayName(event.target.value)}
        />
      </Field>
      <Field label="过期时间（可选）" help="留空表示永不过期。">
        <div className="model-picker-row">
          <input
            aria-label="过期时间"
            type="datetime-local"
            value={expiresAtLocal}
            onChange={(event) => setExpiresAtLocal(event.target.value)}
          />
          {expiresAtLocal && (
            <button type="button" className="text-button" onClick={() => setExpiresAtLocal('')}>
              清除
            </button>
          )}
        </div>
      </Field>
      <div className="setting-toggle-row">
        <strong>启用该调用密钥</strong>
        <button
          type="button"
          role="switch"
          aria-checked={!disabled}
          aria-label="启用该调用密钥"
          className={!disabled ? 'switch on' : 'switch'}
          onClick={() => setDisabled(!disabled)}
        >
          <span className="switch-thumb" />
        </button>
      </div>
    </FormDrawer>
  );
}

export function ConsumerKeySecretModal({
  created,
  onClose,
}: {
  created: CreatedConsumerKey;
  onClose: () => void;
}) {
  const id = useId();
  const { copied, copy } = useCopyToClipboard();

  return (
    <ModalDialog className="confirm-dialog" labelledBy={id} onClose={onClose}>
      <header>
        <h2 id={id}>调用密钥已生成</h2>
      </header>
      <div className="confirm-body">
        <div className="notice error" role="status">
          该明文密钥<strong>仅展示这一次</strong>
          ，关闭弹窗后服务端与界面均无法再次查看，请立即复制并妥善保存。
        </div>
        <p className="muted">
          名称：{consumerKeyTitle(created.consumerKey)}（前缀{' '}
          <span className="mono">{created.consumerKey.keyPrefix}</span>）
        </p>
        <pre className="curl-code" style={{ userSelect: 'all', wordBreak: 'break-all' }}>
          <code>{created.plaintextKey}</code>
        </pre>
        <p className="muted">
          调用开启鉴权的模型路由时，请附加请求头：
          <code className="mono"> Authorization: Bearer &lt;密钥&gt;</code>
        </p>
      </div>
      <footer>
        <button type="button" className="button" onClick={() => void copy(created.plaintextKey)}>
          {copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
          {copied ? '已复制密钥' : '复制密钥'}
        </button>
        <button type="button" className="button primary" onClick={onClose} autoFocus>
          我已保存，关闭
        </button>
      </footer>
    </ModalDialog>
  );
}
