import { useEffect, useId, useRef, useState } from 'react';
import { Copy } from 'lucide-react';
import { errorMessage } from '../../api/client';
import { Field } from '../../components/ui';
import {
  createMCPTestClient,
  mcpProtocolVersion,
  mcpTestError,
  mcpTestTarget,
  type MCPTestTarget,
  type MCPTool,
} from '../../api/mcp-test';
import { getResource } from '../../api/resources';
import { gatewayRouteListeners, resolveGatewayAddress } from '../../domain/curl';
import {
  isMCPRouteAuthRequired,
  listenerProtocol,
  title,
  type Gateway,
  type MCPRoute,
} from '../../domain/resources';
import { MCPToolList } from './MCPToolList';
import { MCPToolTrial } from './MCPToolTrial';

export function MCPRouteTest({ namespace, route }: { namespace: string; route: MCPRoute }) {
  const [resolved, setResolved] = useState<{ gateways: Gateway[]; error?: string }>();
  const [entryID, setEntryID] = useState('');
  const entryField = useId();
  const { parentRefs } = route;

  useEffect(() => {
    const controller = new AbortController();
    const names = new Set((parentRefs ?? []).map((parent) => parent.name));
    void Promise.allSettled(
      [...names].map((name) => getResource(namespace, 'gateways', name, controller.signal)),
    ).then((results) => {
      if (controller.signal.aborted) return;
      const gateways = results.flatMap((result) =>
        result.status === 'fulfilled' ? [result.value] : [],
      );
      const failure = results.find((result) => result.status === 'rejected');
      setResolved({ gateways, error: failure && errorMessage(failure.reason) });
    });

    return () => controller.abort();
  }, [namespace, parentRefs]);

  const entries = gatewayRouteListeners(resolved?.gateways ?? [], parentRefs);
  const entry = entries.find((item) => item.id === entryID) ?? entries[0];
  const dev = import.meta.env.DEV;
  const address = entry && resolveGatewayAddress(entry.listener, dev);
  const target = mcpTestTarget(address, route.path ?? '/mcp', window.location.origin, dev);

  return (
    <section className="drawer-section mcp-route-test" aria-label="MCP 接入">
      {entries.length > 1 && (
        <label className="mcp-route-entry" htmlFor={entryField}>
          网关入口
          <select
            id={entryField}
            value={entry?.id ?? ''}
            onChange={(event) => setEntryID(event.target.value)}
          >
            {entries.map(({ id, gateway, listener }) => (
              <option key={id} value={id}>
                {title(gateway)} · {listener.name} · {listenerProtocol(listener)} :{listener.port}
              </option>
            ))}
          </select>
        </label>
      )}
      {target ? (
        <MCPEntryTest
          key={entry?.id + target.publicURL}
          target={target}
          requiresAuth={isMCPRouteAuthRequired(route)}
        />
      ) : (
        <>
          <h3>对外地址</h3>
          <p className="muted">
            {resolved
              ? entries.length
                ? '无法从该入口生成接入地址，请检查监听域名和路由路径。'
                : resolved.error || '未找到该路由的网关入口。'
              : '正在读取网关入口…'}
          </p>
        </>
      )}
    </section>
  );
}

type MCPTestClient = Awaited<ReturnType<typeof createMCPTestClient>>;

function MCPEntryTest({ target, requiresAuth }: { target: MCPTestTarget; requiresAuth: boolean }) {
  const client = useRef<MCPTestClient | null>(null);
  const request = useRef<AbortController | null>(null);
  const [callerKey, setCallerKey] = useState('');
  const [tools, setTools] = useState<MCPTool[]>();
  const [selected, setSelected] = useState<MCPTool>();
  const [checking, setChecking] = useState(false);
  const [connectionError, setConnectionError] = useState('');
  const [copyMessage, setCopyMessage] = useState('');
  const { testURL } = target;

  useEffect(
    () => () => {
      request.current?.abort();
      request.current = null;
      void client.current?.close();
      client.current = null;
    },
    [],
  );

  function clearConnection() {
    void client.current?.close();
    client.current = null;
    setTools(undefined);
    setConnectionError('');
  }

  async function testConnection() {
    if (!testURL || request.current) return;

    clearConnection();
    const controller = new AbortController();
    request.current = controller;
    setChecking(true);

    try {
      const next = await createMCPTestClient(
        testURL,
        target.hostHeader,
        requiresAuth ? callerKey.trim() : undefined,
      );
      if (controller.signal.aborted) {
        await next.close();
        return;
      }
      client.current = next;
      const discovered = await next.listTools(controller.signal);
      if (!controller.signal.aborted) setTools(discovered);
    } catch (error) {
      if (!controller.signal.aborted) {
        setConnectionError(mcpTestError(error));
        const failed = client.current;
        client.current = null;
        await failed?.close();
      }
    } finally {
      if (request.current === controller) {
        request.current = null;
        setChecking(false);
      }
    }
  }

  async function copyAddress() {
    try {
      await navigator.clipboard.writeText(target.publicURL);
      setCopyMessage('已复制');
    } catch {
      setCopyMessage('无法写入剪贴板，可选中地址复制。');
    }
  }

  const trialClient = selected ? client.current : null;

  return (
    <>
      {selected && trialClient ? (
        <MCPToolTrial tool={selected} client={trialClient} onBack={() => setSelected(undefined)} />
      ) : (
        <>
          <div className="drawer-section-head">
            <h3>对外地址</h3>
            <button
              type="button"
              className="button small"
              onClick={() => void copyAddress()}
              aria-label="复制对外地址"
            >
              <Copy size={14} aria-hidden="true" />
              {copyMessage === '已复制' ? copyMessage : '复制地址'}
            </button>
          </div>
          <code className="code-snippet mcp-access-address">{target.publicURL}</code>
          {copyMessage && copyMessage !== '已复制' && (
            <span className="muted" role="status">
              {copyMessage}
            </span>
          )}
          <details className="technical">
            <summary>查看接入配置</summary>
            <dl>
              <dt>传输方式</dt>
              <dd>Streamable HTTP</dd>
              <dt>协议版本</dt>
              <dd>{mcpProtocolVersion}</dd>
              {target.hostHeader && (
                <>
                  <dt>本地请求 Host</dt>
                  <dd>{target.hostHeader}</dd>
                </>
              )}
            </dl>
          </details>
          {requiresAuth && testURL && (
            <Field label="调用密钥">
              <input
                aria-label="调用密钥"
                type="password"
                autoComplete="off"
                spellCheck={false}
                placeholder="输入本次测试使用的密钥"
                disabled={checking}
                value={callerKey}
                onChange={(event) => {
                  setCallerKey(event.target.value);
                  clearConnection();
                }}
              />
            </Field>
          )}
          <div className="drawer-section-head mcp-test-status">
            <span role="status" className={tools ? 'mcp-test-ready' : undefined}>
              {checking
                ? '正在连接…'
                : connectionError
                  ? '连接测试失败'
                  : tools
                    ? '连接通过'
                    : testURL
                      ? '待验证'
                      : '在线测试需要与控制台同源的入口'}
            </span>
            {testURL && (
              <button
                type="button"
                className="button small"
                disabled={checking || (requiresAuth && !callerKey.trim())}
                onClick={() => void testConnection()}
              >
                测试连接
              </button>
            )}
          </div>
          {connectionError && (
            <p role="alert" className="mcp-test-error">
              {connectionError}
            </p>
          )}
        </>
      )}
      {tools && <MCPToolList tools={tools} hidden={trialClient !== null} onSelect={setSelected} />}
    </>
  );
}
