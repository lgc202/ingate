import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { Check, Copy } from 'lucide-react';
import { createConsumerKey, updateConsumerKey, type CreatedConsumerKey } from '../api/security';
import { errorMessage } from '../api/client';
import { Drawer, Field } from '../components/ui';
import { consumerKeyTitle, type ConsumerKey } from '../domain/security';

function toLocalDateTimeInput(value?: string | null): string {
  if (!value) return '';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';

  const pad = (n: number) => String(n).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(
    date.getHours(),
  )}:${pad(date.getMinutes())}`;
}

function parseAllowedModels(raw: string): string[] {
  const seen = new Set<string>();
  const models: string[] = [];
  for (const line of raw.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    models.push(trimmed);
  }
  return models;
}

export function ConsumerKeyEditor({
  namespace,
  observed,
  onClose,
  onCreated,
  onUpdated,
}: {
  namespace: string;
  observed?: ConsumerKey;
  onClose: () => void;
  onCreated: (created: CreatedConsumerKey) => void;
  onUpdated: (key: ConsumerKey) => void;
}) {
  const [displayName, setDisplayName] = useState(observed?.displayName ?? '');
  const [modelsText, setModelsText] = useState((observed?.allowedModels ?? []).join('\n'));
  const [expiresAtLocal, setExpiresAtLocal] = useState(toLocalDateTimeInput(observed?.expiresAt));
  const [disabled, setDisabled] = useState(Boolean(observed?.disabled));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const formID = useId();
  const close = () => {
    if (!busy) onClose();
  };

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
      const input = {
        displayName: displayName.trim(),
        disabled,
        allowedModels: parseAllowedModels(modelsText),
        expiresAt,
      };
      if (observed) {
        const updated = await updateConsumerKey(namespace, observed, input);
        onUpdated(updated);
      } else {
        const created = await createConsumerKey(namespace, input);
        onCreated(created);
      }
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
      title={observed ? '编辑调用密钥' : '新建调用密钥'}
      onClose={close}
      footer={
        <>
          <button type="button" className="button" disabled={busy} onClick={close}>
            取消
          </button>
          <button className="button primary" form={formID} type="submit" disabled={busy}>
            {busy ? '保存中…' : observed ? '保存修改' : '生成调用密钥'}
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
          <Field label="密钥名称" help="便于识别调用方或用途，例如：研发测试客户端、客服机器人。">
            <input
              aria-label="密钥名称"
              value={displayName}
              placeholder="例如：研发测试客户端"
              onChange={(event) => setDisplayName(event.target.value)}
            />
          </Field>
          {observed && (
            <Field label="密钥前缀">
              <input
                aria-label="密钥前缀"
                className="mono"
                value={observed.keyPrefix + '…'}
                readOnly
                disabled
              />
            </Field>
          )}
          <Field
            label="允许调用的模型（可选）"
            help="每行填写一个客户端请求体中的 model 名称；留空表示允许调用同命名空间内全部受保护模型路由。"
          >
            <textarea
              aria-label="允许调用的模型"
              rows={4}
              value={modelsText}
              placeholder={'留空表示不限制模型\n例如：\ndeepseek-chat\ndeepseek-reasoner'}
              onChange={(event) => setModelsText(event.target.value)}
            />
          </Field>
          <Field label="过期时间（可选）" help="留空表示永不过期；到期后数据面立即拒绝该密钥。">
            <div className="inline-actions">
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
          <label className="checkbox">
            <input
              type="checkbox"
              checked={!disabled}
              onChange={(event) => setDisabled(!event.target.checked)}
            />
            启用该调用密钥（取消勾选将立即从数据面撤回）
          </label>
        </fieldset>
      </form>
    </Drawer>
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
  const dialog = useRef<HTMLDialogElement>(null);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    const element = dialog.current;
    if (element && !element.open) element.showModal();
  }, []);

  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), 2000);
    return () => clearTimeout(timer);
  }, [copied]);

  const copyKey = async () => {
    try {
      await navigator.clipboard.writeText(created.plaintextKey);
      setCopied(true);
    } catch {
      /* clipboard may be unavailable outside secure context */
    }
  };

  return (
    <dialog
      ref={dialog}
      className="confirm-dialog"
      aria-labelledby={id}
      onCancel={(event) => {
        event.preventDefault();
        onClose();
      }}
    >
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
        <button type="button" className="button" onClick={() => void copyKey()}>
          {copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
          {copied ? '已复制密钥' : '复制密钥'}
        </button>
        <button type="button" className="button primary" onClick={onClose} autoFocus>
          我已保存，关闭
        </button>
      </footer>
    </dialog>
  );
}
