import { useEffect, useId, useRef, useState } from 'react';
import { errorMessage } from '../../api/client';
import { discoverMCPBackendTools } from '../../api/resources';
import { Field, Section } from '../../components/ui';
import { ResourcePicker, type CreateResource } from '../../components/ResourcePicker';
import {
  exposedMCPToolName,
  isMCPToolName,
  maxMCPBackendRefs,
  maxMCPToolPrefixLength,
  maxMCPUpstreamToolNameLength,
  validateMCPBackendRefs,
} from '../../domain/mcpRoute';
import type { MCPBackendReference, MCPRoute, Spec } from '../../domain/resources';
import { MCPToolPicker } from '../MCPToolPicker';
import { ParentsFields } from './ParentsFields';

export function MCPRouteFields({
  namespace,
  value,
  onChange,
  onCreate,
}: {
  namespace: string;
  value: Spec<MCPRoute>;
  onChange: (value: Spec<MCPRoute>) => void;
  onCreate?: CreateResource;
}) {
  const backendRefs = value.backendRefs?.length
    ? value.backendRefs
    : [{ name: '', toolPrefix: '' }];
  const [rowKeys, setRowKeys] = useState(() => backendRefs.map((_, index) => index));
  const nextRowKey = useRef(backendRefs.length);
  const fieldID = useId();
  const multiple = backendRefs.length > 1;
  const errors = validateMCPBackendRefs(backendRefs);

  function updateRef(index: number, ref: MCPBackendReference) {
    onChange({
      ...value,
      backendRefs: backendRefs.map((current, i) => (i === index ? ref : current)),
    });
  }

  function addRef() {
    setRowKeys([...rowKeys, nextRowKey.current++]);
    onChange({ ...value, backendRefs: [...backendRefs, { name: '', toolPrefix: '' }] });
  }

  function removeRef(index: number) {
    setRowKeys(rowKeys.filter((_, i) => i !== index));
    onChange({ ...value, backendRefs: backendRefs.filter((_, i) => i !== index) });
  }

  return (
    <>
      <ParentsFields
        onCreate={onCreate}
        namespace={namespace}
        parents={value.parentRefs ?? []}
        onChange={(parentRefs) => onChange({ ...value, parentRefs })}
      />
      <Section title="请求匹配">
        <Field label="入口路径" help="客户端访问的完整路径，当前采用精确匹配。留空不是有效路径。">
          <input
            aria-label="入口路径"
            required
            value={value.path ?? '/mcp'}
            onChange={(event) => onChange({ ...value, path: event.target.value })}
          />
        </Field>
      </Section>
      <Section
        title="转发目标"
        action={
          <button
            type="button"
            className="button small"
            disabled={backendRefs.length >= maxMCPBackendRefs}
            onClick={addRef}
          >
            添加 MCP 服务
          </button>
        }
      >
        {errors.count && (
          <p className="error" role="alert">
            {errors.count}
          </p>
        )}
        <div className="mcp-backend-refs">
          {backendRefs.map((ref, index) => {
            const problems = errors.refs[index];
            const prefixHint = `${fieldID}-${rowKeys[index]}-prefix`;
            // 编辑中的空数组保留指定工具模式，提交时按全部工具处理。
            const restricted = ref.tools !== undefined;

            return (
              <div
                className="mcp-backend-ref"
                role="group"
                aria-label={`第 ${index + 1} 个 MCP 服务`}
                key={rowKeys[index]}
              >
                <div className="mcp-backend-select">
                  <Field label="MCP 服务">
                    <ResourcePicker
                      onCreate={onCreate}
                      namespace={namespace}
                      kind="mcp-backends"
                      label="MCP 服务"
                      value={ref.name}
                      onChange={(name) => {
                        if (name !== ref.name)
                          updateRef(index, { ...ref, name, tools: restricted ? [] : undefined });
                      }}
                    />
                    {ref.name && problems.name && (
                      <p className="mcp-backend-hint error" role="alert">
                        {problems.name}
                      </p>
                    )}
                  </Field>
                  {multiple && (
                    <button
                      type="button"
                      className="text-button danger"
                      onClick={() => removeRef(index)}
                    >
                      移除
                    </button>
                  )}
                </div>
                <Field label="工具前缀（必填）">
                  <input
                    aria-label="工具前缀"
                    aria-invalid={Boolean(problems.toolPrefix)}
                    aria-describedby={prefixHint}
                    required
                    maxLength={maxMCPToolPrefixLength}
                    spellCheck={false}
                    placeholder="例如 github"
                    value={ref.toolPrefix ?? ''}
                    onChange={(event) =>
                      updateRef(index, { ...ref, toolPrefix: event.target.value })
                    }
                  />
                  <p id={prefixHint} className="mcp-backend-hint muted">
                    对外工具名{' '}
                    <code>{exposedMCPToolName(ref.toolPrefix || '<前缀>', '<工具名>')}</code>
                  </p>
                  {problems.toolPrefix && (
                    <p className="mcp-backend-hint error" role="alert">
                      {problems.toolPrefix}
                    </p>
                  )}
                </Field>
                <Field label="暴露工具范围">
                  <select
                    aria-label="暴露工具范围"
                    value={restricted ? 'tools' : 'all'}
                    onChange={(event) =>
                      updateRef(index, {
                        ...ref,
                        tools: event.target.value === 'tools' ? [] : undefined,
                      })
                    }
                  >
                    <option value="all">全部工具</option>
                    <option value="tools">仅暴露指定工具</option>
                  </select>
                </Field>
                {restricted && (
                  <>
                    {!ref.tools?.length && (
                      <p className="muted mcp-backend-hint">未选工具时，保存后将暴露全部工具。</p>
                    )}
                    {problems.tools && (
                      <p className="error mcp-backend-hint" role="alert">
                        {problems.tools}
                      </p>
                    )}
                    <MCPBackendTools
                      key={JSON.stringify([namespace, ref.name])}
                      namespace={namespace}
                      backendRef={ref}
                      onChange={(tools) => updateRef(index, { ...ref, tools })}
                    />
                  </>
                )}
              </div>
            );
          })}
        </div>
      </Section>
    </>
  );
}

function MCPBackendTools({
  namespace,
  backendRef: { name, toolPrefix, tools },
  onChange,
}: {
  namespace: string;
  backendRef: MCPBackendReference;
  onChange: (tools: string[]) => void;
}) {
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<{ attempt: number; names: string[]; error?: string }>();
  const catalog = result?.attempt === attempt ? result : undefined;

  useEffect(() => {
    if (!name) return;

    const controller = new AbortController();
    void discoverMCPBackendTools(namespace, name, controller.signal).then(
      (names) => {
        if (!controller.signal.aborted) setResult({ attempt, names });
      },
      (cause) => {
        if (!controller.signal.aborted)
          setResult({ attempt, names: [], error: errorMessage(cause) });
      },
    );

    return () => controller.abort();
  }, [namespace, name, attempt]);

  const maxNameLength = maxMCPUpstreamToolNameLength(toolPrefix ?? '');
  const names =
    catalog?.names.filter((tool) => isMCPToolName(tool) && tool.length <= maxNameLength) ?? [];
  return (
    <MCPToolPicker
      names={names}
      selected={tools ?? []}
      loading={Boolean(name) && !catalog}
      errors={catalog?.error ? [catalog.error] : []}
      canLoad={Boolean(name)}
      maxNameLength={maxNameLength}
      onRefresh={() => setAttempt((current) => current + 1)}
      onChange={onChange}
    />
  );
}
