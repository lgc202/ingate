import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { Check, Copy, Plus, X } from 'lucide-react';
import { createConsumerKey, updateConsumerKey, type CreatedConsumerKey } from '../api/security';
import { listResources } from '../api/resources';
import { errorMessage } from '../api/client';
import { Drawer, Field } from '../components/ui';
import { extractRouteModels } from '../domain/curl';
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
  const [selectedModels, setSelectedModels] = useState<string[]>(observed?.allowedModels ?? []);
  const [customModel, setCustomModel] = useState('');
  const [routeModels, setRouteModels] = useState<string[]>([]);
  const [loadingModels, setLoadingModels] = useState(false);
  const [expiresAtLocal, setExpiresAtLocal] = useState(toLocalDateTimeInput(observed?.expiresAt));
  const [disabled, setDisabled] = useState(Boolean(observed?.disabled));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const formID = useId();
  const close = () => {
    if (!busy) onClose();
  };

  // 自动从当前命名空间的模型路由收集客户端模型名，减少手打和拼写错误。
  useEffect(() => {
    const controller = new AbortController();
    setLoadingModels(true);
    listResources(namespace, 'model-routes', { pageSize: 200, pageNum: 1 }, controller.signal)
      .then((page) => {
        if (controller.signal.aborted) return;
        const collected: string[] = [];
        const seen = new Set<string>();
        for (const route of page.items) {
          for (const model of extractRouteModels(route)) {
            if (seen.has(model)) continue;
            seen.add(model);
            collected.push(model);
          }
        }
        setRouteModels(collected);
      })
      .catch(() => {
        if (!controller.signal.aborted) setRouteModels([]);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoadingModels(false);
      });

    return () => controller.abort();
  }, [namespace]);

  const toggleModel = (model: string) => {
    setSelectedModels((prev) =>
      prev.includes(model) ? prev.filter((item) => item !== model) : [...prev, model],
    );
  };

  const addCustomModel = () => {
    const trimmed = customModel.trim();
    if (!trimmed) return;
    setSelectedModels((prev) => (prev.includes(trimmed) ? prev : [...prev, trimmed]));
    setCustomModel('');
  };

  const customOnlyModels = selectedModels.filter((model) => !routeModels.includes(model));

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

    const pendingCustom = customModel.trim();
    const finalModels =
      pendingCustom && !selectedModels.includes(pendingCustom)
        ? [...selectedModels, pendingCustom]
        : selectedModels;

    setBusy(true);
    setError('');

    try {
      const input = {
        displayName: displayName.trim(),
        disabled,
        allowedModels: finalModels,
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
            help="勾选后仅允许该密钥访问选中的模型；全部不选表示允许调用同命名空间内所有受保护模型路由。"
          >
            <div className="model-checklist-card">
              <div className="model-chip-head">
                <span>
                  {loadingModels
                    ? '正在读取当前命名空间的模型路由…'
                    : selectedModels.length > 0
                      ? `已限定 ${selectedModels.length} 个模型`
                      : '不限模型（可访问同空间全部受保护路由）'}
                </span>
                {selectedModels.length > 0 && (
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => setSelectedModels([])}
                  >
                    清空
                  </button>
                )}
              </div>

              {(routeModels.length > 0 || customOnlyModels.length > 0) && (
                <div className="model-checklist">
                  {routeModels.map((model) => {
                    const active = selectedModels.includes(model);
                    return (
                      <label
                        key={model}
                        className={active ? 'model-check-item active' : 'model-check-item'}
                      >
                        <input
                          type="checkbox"
                          checked={active}
                          onChange={() => toggleModel(model)}
                        />
                        <span className="mono">{model}</span>
                      </label>
                    );
                  })}
                  {customOnlyModels.map((model) => (
                    <div key={model} className="model-check-item active">
                      <span className="mono">{model}</span>
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={`移除 ${model}`}
                        onClick={() => toggleModel(model)}
                      >
                        <X />
                      </button>
                    </div>
                  ))}
                </div>
              )}

              <div className="model-picker-row">
                <input
                  aria-label="补充自定义模型名"
                  value={customModel}
                  placeholder="补充其他模型名，回车添加"
                  onChange={(event) => setCustomModel(event.target.value)}
                  onKeyDown={(event) => {
                    if (event.key === 'Enter') {
                      event.preventDefault();
                      addCustomModel();
                    }
                  }}
                />
                <button
                  type="button"
                  className="button"
                  disabled={!customModel.trim()}
                  onClick={addCustomModel}
                >
                  <Plus aria-hidden="true" />
                  添加
                </button>
              </div>
            </div>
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
          <div className="setting-toggle-row">
            <div className="setting-toggle-copy">
              <strong>启用该调用密钥</strong>
              <span>关闭后数据面将立即撤销该密钥，使用它的请求返回 401。</span>
            </div>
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
