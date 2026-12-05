import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { Check, Copy, Play } from 'lucide-react';
import { testModelRoute, type ModelTestResult } from '../api/model-test';
import { getResource } from '../api/resources';
import { Field } from '../components/ui';
import {
  buildModelCurlCommand,
  gatewayOrigin,
  resolveGatewayAddress,
  type ModelEndpointKind,
} from '../domain/curl';
import {
  extractRouteModels,
  isModelRouteAuthRequired,
  modelRouteMatchesAll,
  title,
  type Gateway,
  type Listener,
  type ModelRoute,
} from '../domain/resources';

export function ModelRouteTest({
  namespace,
  route,
  testing,
  onTest,
}: {
  namespace: string;
  route: ModelRoute;
  testing: boolean;
  onTest: () => void;
}) {
  const models = extractRouteModels(route);
  const requireAuth = isModelRouteAuthRequired(route);
  const parentRefs = route.parentRefs;
  const [gateways, setGateways] = useState<Gateway[]>();
  const [entryID, setEntryID] = useState('');
  const [customAddress, setCustomAddress] = useState<string>();
  const [endpoint, setEndpoint] = useState<ModelEndpointKind>('chat-completions');
  const [model, setModel] = useState(models[0] ?? '');
  const [prompt, setPrompt] = useState('请只回复 OK');
  const [key, setKey] = useState('');
  const [result, setResult] = useState<ModelTestResult>();
  const [error, setError] = useState('');
  const [running, setRunning] = useState(false);
  const [copiedCommand, setCopiedCommand] = useState('');
  const request = useRef<AbortController | null>(null);
  const form = useRef<HTMLFormElement>(null);
  const testButton = useRef<HTMLButtonElement>(null);
  const openedTest = useRef(false);
  const modelOptions = useId();

  useEffect(() => {
    const controller = new AbortController();
    const names = new Set((parentRefs ?? []).map((parent) => parent.name));
    void Promise.allSettled(
      [...names].map((name) => getResource(namespace, 'gateways', name, controller.signal)),
    ).then((results) => {
      if (!controller.signal.aborted) {
        setGateways(results.flatMap((item) => (item.status === 'fulfilled' ? [item.value] : [])));
      }
    });
    return () => controller.abort();
  }, [namespace, parentRefs]);

  useEffect(() => {
    if (!testing) {
      if (openedTest.current) testButton.current?.focus();
      setKey('');
      setResult(undefined);
      setError('');
      setRunning(false);
      return;
    }

    openedTest.current = true;
    form.current?.focus();
    return () => {
      const current = request.current;
      request.current = null;
      current?.abort();
    };
  }, [testing]);

  useEffect(() => {
    if (!copiedCommand) return;
    const timer = setTimeout(() => setCopiedCommand(''), 2000);
    return () => clearTimeout(timer);
  }, [copiedCommand]);

  const entries = (gateways ?? []).flatMap((gateway) =>
    (gateway.listeners ?? [])
      .filter((listener) =>
        parentRefs?.some(
          (parent) =>
            parent.name === gateway.name &&
            (!parent.sectionName || parent.sectionName === listener.name),
        ),
      )
      .map((listener) => ({ id: `${gateway.name}/${listener.name}`, gateway, listener })),
  );
  const entry = entries.find((item) => item.id === entryID) ?? entries[0];
  const localDevelopment = import.meta.env.DEV;
  const address = entry ? resolveGatewayAddress(entry.listener, localDevelopment) : undefined;
  const rawAddress = customAddress ?? address?.baseURL ?? '';
  const origin = gatewayOrigin(rawAddress);
  const hostHeader = origin === address?.baseURL ? address?.hostHeader : undefined;
  const modelName = model.trim();
  const exampleModel = modelName || (testing ? '' : 'your-model');
  const message = prompt.trim();
  const callerKey = key.trim();
  const curl =
    origin && exampleModel && message
      ? buildModelCurlCommand({
          endpoint,
          baseURL: origin,
          hostHeader,
          model: exampleModel,
          prompt: message,
          requireAuth,
        })
      : '';
  const copied = curl !== '' && copiedCommand === curl;

  async function send(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (request.current || !origin || !modelName || !message || (requireAuth && !callerKey)) return;

    const controller = new AbortController();
    request.current = controller;
    setRunning(true);
    setError('');
    setResult(undefined);
    try {
      const response = await testModelRoute({
        origin,
        hostHeader,
        endpoint,
        model: modelName,
        prompt: message,
        key: requireAuth ? callerKey : '',
        localDevelopment,
        signal: controller.signal,
      });
      if (request.current === controller) setResult(response);
    } catch (cause) {
      if (request.current !== controller) return;
      if (controller.signal.aborted) {
        setError('测试已取消。');
      } else if (cause instanceof DOMException && cause.name === 'TimeoutError') {
        setError('等待网关响应超过 30 秒。');
      } else {
        setError(
          cause instanceof TypeError
            ? '无法读取网关响应。请检查网关地址和浏览器跨域权限，或复制 curl 在终端测试。'
            : cause instanceof Error
              ? cause.message
              : '测试调用失败。',
        );
      }
    } finally {
      if (request.current === controller) {
        request.current = null;
        setRunning(false);
      }
    }
  }

  async function copyCurl() {
    try {
      await navigator.clipboard.writeText(curl);
      setCopiedCommand(curl);
    } catch {
      setError(
        testing ? '剪贴板不可用，请展开调用示例手动复制。' : '剪贴板不可用，请手动复制下方示例。',
      );
    }
  }

  const copyButton = (
    <button type="button" className="button small" disabled={!curl} onClick={() => void copyCurl()}>
      {copied ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
      {copied ? '已复制' : '复制 curl'}
    </button>
  );

  if (!testing) {
    return (
      <section className="drawer-section">
        <div className="drawer-section-head call-example-head">
          <h3>调用示例</h3>
          <div className="curl-controls">
            <div className="segmented compact" role="group" aria-label="接口格式">
              <button
                type="button"
                aria-pressed={endpoint === 'chat-completions'}
                className={endpoint === 'chat-completions' ? 'active' : ''}
                onClick={() => setEndpoint('chat-completions')}
              >
                Chat
              </button>
              <button
                type="button"
                aria-pressed={endpoint === 'responses'}
                className={endpoint === 'responses' ? 'active' : ''}
                onClick={() => setEndpoint('responses')}
              >
                Responses
              </button>
            </div>
            {copyButton}
            <button ref={testButton} type="button" className="button small" onClick={onTest}>
              测试调用
            </button>
          </div>
        </div>
        {models.length > 1 && (
          <div className="curl-model-chips">
            {models.map((item) => (
              <button
                key={item}
                type="button"
                aria-pressed={model === item}
                className={model === item ? 'ns-chip active' : 'ns-chip'}
                onClick={() => setModel(item)}
              >
                {item}
              </button>
            ))}
          </div>
        )}
        {curl ? (
          <pre className="code-snippet">
            <code>{curl}</code>
          </pre>
        ) : gateways !== undefined && !origin ? (
          <p className="field-hint">在测试调用中填写网关地址后可生成示例。</p>
        ) : null}
        {error && (
          <p className="notice error" role="alert">
            {error}
          </p>
        )}
      </section>
    );
  }

  return (
    <section className="drawer-section">
      <form
        ref={form}
        tabIndex={-1}
        className="model-test-form"
        autoComplete="off"
        onSubmit={(event) => void send(event)}
        onChange={() => {
          setResult(undefined);
          setError('');
        }}
      >
        <fieldset className="editor-fields" disabled={running}>
          {entries.length > 1 && (
            <Field label="入口">
              <select
                aria-label="入口"
                value={entry?.id ?? ''}
                onChange={(event) => {
                  setEntryID(event.target.value);
                  setCustomAddress(undefined);
                  setKey('');
                }}
              >
                {entries.map(({ id, gateway, listener }) => (
                  <option key={id} value={id}>
                    {listenerLabel(gateway, listener)}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <Field label="网关地址">
            <input
              aria-label="网关地址"
              type="url"
              value={rawAddress}
              placeholder={
                gateways === undefined ? '正在读取网关入口…' : '例如：https://ai.example.com'
              }
              onChange={(event) => setCustomAddress(event.target.value)}
              required
            />
            {rawAddress && !origin && (
              <p className="field-hint">请输入 HTTP 或 HTTPS 地址，接口路径会自动添加。</p>
            )}
          </Field>
          <div className="grid-two model-test-options">
            <Field label="接口">
              <select
                aria-label="接口"
                value={endpoint}
                onChange={(event) => setEndpoint(event.target.value as ModelEndpointKind)}
              >
                <option value="chat-completions">Chat Completions</option>
                <option value="responses">Responses</option>
              </select>
            </Field>
            <Field label="对外模型">
              {modelRouteMatchesAll(route) || models.length === 0 ? (
                <>
                  <input
                    aria-label="对外模型"
                    list={modelOptions}
                    value={model}
                    onChange={(event) => setModel(event.target.value)}
                    required
                  />
                  <datalist id={modelOptions}>
                    {models.map((item) => (
                      <option key={item} value={item} />
                    ))}
                  </datalist>
                </>
              ) : (
                <select
                  aria-label="对外模型"
                  value={model}
                  onChange={(event) => setModel(event.target.value)}
                >
                  {models.map((item) => (
                    <option key={item}>{item}</option>
                  ))}
                </select>
              )}
            </Field>
          </div>
          {requireAuth && (
            <Field label="调用密钥">
              <input
                aria-label="调用密钥"
                name="ingate-caller-key"
                type="password"
                autoComplete="off"
                spellCheck={false}
                autoCapitalize="none"
                value={key}
                placeholder="粘贴调用方密钥"
                onChange={(event) => setKey(event.target.value)}
                required
              />
            </Field>
          )}
          <Field label="提示词">
            <textarea
              aria-label="提示词"
              rows={2}
              value={prompt}
              onChange={(event) => setPrompt(event.target.value)}
              required
            />
          </Field>
        </fieldset>
        <div className="model-test-actions">
          <button
            type="submit"
            className="button primary"
            disabled={running || !curl || (requireAuth && !callerKey)}
          >
            <Play aria-hidden="true" />
            {running ? '请求中…' : '发送测试'}
          </button>
          {running && (
            <button type="button" className="button" onClick={() => request.current?.abort()}>
              取消
            </button>
          )}
        </div>
      </form>
      {error && (
        <p className="notice error" role="alert">
          {error}
        </p>
      )}
      {result && (
        <div className="model-test-result" role="status">
          <div className="model-test-summary">
            <strong>HTTP {result.status}</strong>
            <span>{result.durationMs} ms</span>
            {result.inputTokens !== undefined && <span>输入 {result.inputTokens} Token</span>}
            {result.outputTokens !== undefined && <span>输出 {result.outputTokens} Token</span>}
          </div>
          <pre className="code-snippet">{result.message}</pre>
        </div>
      )}
      {curl && (
        <details className="technical">
          <summary>调用示例</summary>
          {copyButton}
          <pre className="code-snippet">
            <code>{curl}</code>
          </pre>
        </details>
      )}
    </section>
  );
}

function listenerLabel(gateway: Gateway, listener: Listener): string {
  return `${title(gateway)} · ${listener.hostname || listener.name} :${listener.port}`;
}
