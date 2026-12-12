import { useEffect, useRef, useState, type FormEvent } from 'react';
import { Play } from 'lucide-react';
import type { createMCPTestClient, MCPTool } from '../../api/mcp-test';

type MCPTestClient = Awaited<ReturnType<typeof createMCPTestClient>>;
type TrialResult = Awaited<ReturnType<MCPTestClient['callTool']>>;

export function MCPToolTrial({
  tool,
  client,
  onBack,
}: {
  tool: MCPTool;
  client: MCPTestClient;
  onBack: () => void;
}) {
  const request = useRef<AbortController | null>(null);
  const back = useRef<HTMLButtonElement>(null);
  const [rawArgs, setRawArgs] = useState('{}');
  const [error, setError] = useState('');
  const [result, setResult] = useState<TrialResult>();
  const [running, setRunning] = useState(false);
  const fields = toolFields(tool);

  useEffect(() => {
    back.current?.focus();

    return () => request.current?.abort();
  }, []);

  async function run(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (request.current) return;

    let args: Record<string, unknown>;
    try {
      args = fields ? formArgs(fields, new FormData(event.currentTarget)) : parseArgs(rawArgs);
    } catch {
      setError('参数必须是有效的 JSON 对象。');
      return;
    }

    const controller = new AbortController();
    request.current = controller;
    setRunning(true);
    setError('');
    setResult(undefined);
    try {
      const outcome = await client.callTool(tool.name, args, controller.signal);
      if (!controller.signal.aborted) setResult(outcome);
    } catch {
      if (!controller.signal.aborted) setError('工具试运行失败。');
    } finally {
      request.current = null;
      if (!controller.signal.aborted) setRunning(false);
    }
  }

  return (
    <div className="drawer-section mcp-tool-trial">
      <button ref={back} type="button" className="text-button" onClick={onBack}>
        ← 返回工具列表
      </button>
      <h3 className="mono">{tool.name}</h3>
      {tool.description && <p className="muted">{tool.description}</p>}
      <form onSubmit={(event) => void run(event)}>
        <strong>调用参数</strong>
        {fields === undefined ? (
          <textarea
            aria-label="JSON 参数"
            spellCheck={false}
            rows={4}
            className="code-snippet"
            value={rawArgs}
            onChange={(event) => setRawArgs(event.target.value)}
          />
        ) : (
          fields.map((field) => (
            <label key={field.name} className="field">
              <span className="field-label mono">{field.name}</span>
              {field.type === 'boolean' ? (
                <select name={field.name} required={field.required} defaultValue="">
                  <option value="">未填写</option>
                  <option value="true">true</option>
                  <option value="false">false</option>
                </select>
              ) : (
                <input
                  type={field.type === 'string' ? 'text' : 'number'}
                  step={field.type === 'integer' ? 1 : 'any'}
                  name={field.name}
                  required={field.required}
                  autoComplete="off"
                />
              )}
              {field.description && <small className="muted">{field.description}</small>}
            </label>
          ))
        )}
        {fields?.length === 0 && <p className="muted">此工具没有声明参数。</p>}
        <details className="technical">
          <summary>查看参数 Schema</summary>
          <pre className="code-snippet">{JSON.stringify(tool.inputSchema, null, 2)}</pre>
        </details>
        <button className="button primary small" type="submit" disabled={running}>
          <Play size={14} aria-hidden="true" />
          {running ? '执行中…' : '运行工具'}
        </button>
      </form>
      {error && (
        <p role="alert" className="mcp-test-error">
          {error}
        </p>
      )}
      {result && (
        <section className="model-test-result" aria-label="返回结果" role="status">
          <div className="model-test-summary">
            <strong>
              {result.error ? '调用失败' : result.result?.isError ? '工具执行失败' : '执行成功'}
            </strong>
            {result.status !== undefined && <span>HTTP {result.status}</span>}
            <span>{result.durationMs} ms</span>
          </div>
          {result.requestID && (
            <small className="muted">
              请求 ID <code>{result.requestID}</code>
            </small>
          )}
          <pre className="code-snippet">
            {result.error || JSON.stringify(result.result, null, 2)}
          </pre>
        </section>
      )}
    </div>
  );
}

type ToolField = {
  name: string;
  type: 'string' | 'number' | 'integer' | 'boolean';
  required: boolean;
  description?: string;
};

function toolFields(tool: MCPTool): ToolField[] | undefined {
  const { properties, required, additionalProperties } = tool.inputSchema;
  if (
    additionalProperties ||
    ['allOf', 'anyOf', 'oneOf', '$ref', 'patternProperties'].some((key) => key in tool.inputSchema)
  )
    return;
  if (required?.some((name) => !Object.hasOwn(properties ?? {}, name))) return;
  const fields: ToolField[] = [];
  for (const [name, schema] of Object.entries(properties ?? {})) {
    if (typeof schema !== 'object' || !schema || !('type' in schema)) return;
    const { type } = schema;
    if (type !== 'string' && type !== 'number' && type !== 'integer' && type !== 'boolean') return;
    fields.push({
      name,
      type,
      required: required?.includes(name) ?? false,
      description:
        'description' in schema && typeof schema.description === 'string'
          ? schema.description
          : undefined,
    });
  }

  return fields;
}

function formArgs(fields: ToolField[], form: FormData): Record<string, unknown> {
  return Object.fromEntries(
    fields.flatMap(({ name, type }) => {
      const value = form.get(name);
      if (typeof value !== 'string' || value === '') return [];
      return [
        [name, type === 'string' ? value : type === 'boolean' ? value === 'true' : Number(value)],
      ];
    }),
  );
}

function parseArgs(raw: string): Record<string, unknown> {
  const value: unknown = JSON.parse(raw);
  if (!value || typeof value !== 'object' || Array.isArray(value))
    throw new Error('Invalid arguments');

  return value as Record<string, unknown>;
}
