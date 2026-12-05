import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { Check, Copy, Plus, X } from 'lucide-react';
import { createConsumerKey, updateConsumerKey, type CreatedConsumerKey } from '../api/security';
import { listModelRoutes } from '../api/resources';
import { errorMessage } from '../api/client';
import { Drawer, Field } from '../components/ui';
import {
  extractRouteModels,
  isModelRouteAuthRequired,
  modelRouteMatchesAll,
  title,
  type ModelRouteAccessScope,
} from '../domain/resources';
import { consumerKeyTitle, maxConsumerKeyModels, type ConsumerKey } from '../domain/security';

interface RouteModelOption {
  model: string;
  routeTitle: string;
  authRequired: boolean;
  routeCount: number;
}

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
  sourceRoute,
  returnLabel = '取消',
  onClose,
  onCreated,
  onUpdated,
}: {
  namespace: string;
  observed?: ConsumerKey;
  sourceRoute?: ModelRouteAccessScope;
  returnLabel?: string;
  onClose: () => void;
  onCreated: (created: CreatedConsumerKey) => void;
  onUpdated?: (key: ConsumerKey) => void;
}) {
  const sourceModels = sourceRoute ? extractRouteModels(sourceRoute) : [];
  const sourceMatchesAll = sourceRoute ? modelRouteMatchesAll(sourceRoute) : false;
  const sourceTitle = sourceRoute?.displayName || sourceRoute?.name || '未命名模型路由';
  const [displayName, setDisplayName] = useState(observed?.displayName ?? '');
  const [scope, setScope] = useState<'all' | 'selected'>(
    sourceRoute || observed?.allowedModels?.length ? 'selected' : 'all',
  );
  const [selectedModels, setSelectedModels] = useState<string[]>(
    () =>
      observed?.allowedModels ?? (sourceModels.length <= maxConsumerKeyModels ? sourceModels : []),
  );
  const [scopeExpanded, setScopeExpanded] = useState(!observed);
  const [showCustomInput, setShowCustomInput] = useState(false);
  const [customModel, setCustomModel] = useState('');
  const [routeModels, setRouteModels] = useState<RouteModelOption[]>([]);
  const [loadingModels, setLoadingModels] = useState(false);
  const [modelLoadError, setModelLoadError] = useState('');
  const [modelRevision, setModelRevision] = useState(0);
  const [expiresAtLocal, setExpiresAtLocal] = useState(toLocalDateTimeInput(observed?.expiresAt));
  const [disabled, setDisabled] = useState(Boolean(observed?.disabled));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const formID = useId();
  const scopePanelID = useId();
  const close = () => {
    if (!busy) onClose();
  };

  // 凭据页汇总命名空间内的模型。路由详情发起时直接使用已打开的路由。
  useEffect(() => {
    if (!scopeExpanded || sourceRoute || scope !== 'selected') return;
    const controller = new AbortController();
    setLoadingModels(true);
    setModelLoadError('');

    listModelRoutes(namespace, controller.signal)
      .then((routes) => {
        if (controller.signal.aborted) return;
        const byModel = new Map<string, RouteModelOption>();
        for (const route of routes) {
          const authRequired = isModelRouteAuthRequired(route);
          const routeName = title(route);
          for (const model of extractRouteModels(route)) {
            const existing = byModel.get(model);
            const routeCount = (existing?.routeCount ?? 0) + 1;
            byModel.set(
              model,
              existing && (existing.authRequired || !authRequired)
                ? { ...existing, routeCount }
                : { model, routeTitle: routeName, authRequired, routeCount },
            );
          }
        }
        setRouteModels([...byModel.values()]);
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setModelLoadError(errorMessage(cause));
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoadingModels(false);
      });

    return () => controller.abort();
  }, [namespace, sourceRoute, scope, scopeExpanded, modelRevision]);

  const toggleModel = (model: string) => {
    setError('');
    setSelectedModels((prev) =>
      prev.includes(model) ? prev.filter((item) => item !== model) : [...prev, model],
    );
  };

  const addCustomModel = () => {
    const trimmed = customModel.trim();
    if (!trimmed) return;
    setError('');
    setSelectedModels((prev) => (prev.includes(trimmed) ? prev : [...prev, trimmed]));
    setCustomModel('');
  };

  const options = sourceRoute
    ? sourceModels.map((model) => ({
        model,
        routeTitle: sourceTitle,
        authRequired: true,
        routeCount: 1,
      }))
    : routeModels;
  const routeModelNames = new Set(options.map((item) => item.model));
  const customOnlyModels = selectedModels.filter((model) => !routeModelNames.has(model));
  const canAddModel = !sourceRoute || sourceMatchesAll;
  const pendingModel = customModel.trim();
  const allowedModels =
    pendingModel && !selectedModels.includes(pendingModel)
      ? [...selectedModels, pendingModel]
      : selectedModels;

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

    if (scope === 'selected') {
      if (allowedModels.length === 0) {
        setScopeExpanded(true);
        setError(
          sourceMatchesAll && sourceModels.length === 0
            ? '请输入至少一个对外模型名。'
            : '请至少选择一个允许调用的模型。',
        );
        return;
      }
      if (allowedModels.length > maxConsumerKeyModels) {
        setScopeExpanded(true);
        setError(`每把密钥最多授权 ${maxConsumerKeyModels} 个模型。`);
        return;
      }
    }

    setBusy(true);
    setError('');

    try {
      const spec = {
        displayName: displayName.trim(),
        disabled,
        allowedModels: scope === 'selected' ? allowedModels : [],
        expiresAt,
      };
      if (observed) {
        const updated = await updateConsumerKey(namespace, observed, spec);
        onUpdated?.(updated);
      } else {
        const created = await createConsumerKey(namespace, spec);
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
      size={sourceRoute ? 'standard' : 'compact'}
      namespace={namespace}
      title={observed ? '编辑调用密钥' : '新建调用密钥'}
      onClose={close}
      footer={
        <>
          <button type="button" className="button" disabled={busy} onClick={close}>
            {returnLabel}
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
          {observed && (
            <div className="auto-gateway-bar">
              <span>
                <span className="muted">密钥前缀：</span>
                <strong className="mono">{observed.keyPrefix}…</strong>
              </span>
              <span className="muted">明文不可再次查看</span>
            </div>
          )}
          {sourceRoute && (
            <div className="auto-gateway-bar">
              <span>来源路由</span>
              <strong>{sourceTitle}</strong>
            </div>
          )}
          <Field label="密钥名称" help="便于辨认调用方，例如：研发测试客户端、客服机器人。">
            <input
              aria-label="密钥名称"
              value={displayName}
              placeholder="例如：研发测试客户端"
              onChange={(event) => setDisplayName(event.target.value)}
            />
          </Field>

          <Field
            label={observed ? '模型权限' : '可访问的对外模型'}
            help={
              sourceRoute || !scopeExpanded
                ? undefined
                : '同一命名空间内，所有启用鉴权且暴露同名模型的路由均适用。'
            }
          >
            {observed && (
              <div className="key-scope-summary">
                {scope === 'all' ? (
                  <span>全部受保护模型（含以后新增）</span>
                ) : allowedModels.length > 0 ? (
                  <span className="mono">{allowedModels.join('、')}</span>
                ) : (
                  <span className="muted">尚未选择模型</span>
                )}
                <button
                  type="button"
                  className="text-button"
                  aria-controls={scopePanelID}
                  aria-expanded={scopeExpanded}
                  onClick={() => setScopeExpanded(!scopeExpanded)}
                >
                  {scopeExpanded ? '收起' : '更改模型权限'}
                </button>
              </div>
            )}
            <div className="key-scope-block" id={scopePanelID} hidden={!scopeExpanded}>
              <div className="segmented-control" role="tablist" aria-label="模型访问范围">
                <button
                  type="button"
                  role="tab"
                  aria-selected={scope === 'all'}
                  className={scope === 'all' ? 'active' : ''}
                  onClick={() => {
                    setScope('all');
                    setError('');
                  }}
                >
                  全部受保护模型
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={scope === 'selected'}
                  className={scope === 'selected' ? 'active' : ''}
                  onClick={() => {
                    setScope('selected');
                    setError('');
                  }}
                >
                  仅指定模型
                </button>
              </div>

              {scope === 'all' ? (
                <p className="key-scope-hint">
                  授权当前命名空间内全部受保护模型，包括之后添加的模型。
                </p>
              ) : (
                <div className="model-checklist-card">
                  {sourceRoute && (
                    <p className="key-scope-hint">
                      生成即保存密钥。同一命名空间的受保护同名模型共享这项授权。
                    </p>
                  )}
                  {loadingModels && <span role="status">正在加载对外模型…</span>}
                  {modelLoadError && (
                    <div className="drawer-section-head">
                      <span role="alert">加载对外模型失败。{modelLoadError}</span>
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => setModelRevision((current) => current + 1)}
                      >
                        重试
                      </button>
                    </div>
                  )}
                  {sourceModels.length > maxConsumerKeyModels && (
                    <p className="key-scope-hint">请选择至多 {maxConsumerKeyModels} 个模型。</p>
                  )}
                  {options.length > 0 || customOnlyModels.length > 0 ? (
                    <div className="model-checklist">
                      {options.map((item) => {
                        const active = selectedModels.includes(item.model);
                        return (
                          <label
                            key={item.model}
                            className={active ? 'model-check-item active' : 'model-check-item'}
                          >
                            <input
                              type="checkbox"
                              aria-label={item.model}
                              checked={active}
                              onChange={() => toggleModel(item.model)}
                            />
                            <span className="mono">{item.model}</span>
                            {!sourceRoute && (
                              <small
                                className={
                                  item.authRequired ? 'model-route-meta auth' : 'model-route-meta'
                                }
                              >
                                {item.routeTitle}
                                {item.routeCount > 1 ? ` 等 ${item.routeCount} 条路由` : ''}
                                {' · '}
                                {item.authRequired ? '有鉴权' : '公开访问'}
                              </small>
                            )}
                          </label>
                        );
                      })}
                      {customOnlyModels.map((model) => (
                        <div key={model} className="model-check-item active">
                          <span className="mono">{model}</span>
                          <small className="model-route-meta">自定义</small>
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
                  ) : !loadingModels && !modelLoadError && !sourceRoute ? (
                    <span className="muted">当前命名空间没有具名模型，可手动输入。</span>
                  ) : null}

                  {canAddModel && (showCustomInput || options.length === 0) && (
                    <div className="model-picker-row">
                      <input
                        aria-label="补充对外模型名"
                        value={customModel}
                        placeholder="输入客户端请求中的模型名"
                        onChange={(event) => {
                          setError('');
                          setCustomModel(event.target.value);
                        }}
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
                  )}
                  {canAddModel && !showCustomInput && options.length > 0 && (
                    <button
                      type="button"
                      className="text-button"
                      style={{ justifySelf: 'start', fontSize: '12.5px' }}
                      onClick={() => setShowCustomInput(true)}
                    >
                      + 手动补充模型名（用于通配路由）
                    </button>
                  )}
                </div>
              )}
            </div>
          </Field>

          <Field label="过期时间（可选）" help="留空表示永不过期；到期后数据面立即拒绝该密钥。">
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
            <div className="setting-toggle-copy">
              <strong>启用该调用密钥</strong>
              <span>关闭后立即失效，使用该密钥的请求将返回 401。</span>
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

export function RouteConsumerKeyEditor({
  route,
  returnLabel,
  onClose,
  onCreated,
}: {
  route: ModelRouteAccessScope;
  returnLabel: string;
  onClose: () => void;
  onCreated: () => void;
}) {
  const [created, setCreated] = useState<CreatedConsumerKey>();

  return created ? (
    <ConsumerKeySecretModal created={created} closeLabel="我已保存，返回路由" onClose={onClose} />
  ) : (
    <ConsumerKeyEditor
      namespace={route.namespace}
      sourceRoute={route}
      returnLabel={returnLabel}
      onClose={onClose}
      onCreated={(result) => {
        setCreated(result);
        onCreated();
      }}
    />
  );
}

export function ConsumerKeySecretModal({
  created,
  onClose,
  closeLabel = '我已保存，关闭',
}: {
  created: CreatedConsumerKey;
  onClose: () => void;
  closeLabel?: string;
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
          {closeLabel}
        </button>
      </footer>
    </dialog>
  );
}
