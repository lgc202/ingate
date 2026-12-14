import { useId, type Dispatch, type SetStateAction } from 'react';
import { useQuery } from '@tanstack/react-query';
import { errorMessage } from '../../api/client';
import { mcpBackendToolsQuery } from '../../api/resourceQueries';
import { Field, Section } from '../../components/ui';
import { ResourcePicker, type CreateResource } from '../../components/ResourcePicker';
import {
  exposedMCPToolName,
  maxMCPBackendRefs,
  maxMCPToolPrefixLength,
  maxMCPUpstreamToolNameLength,
} from '../../domain/mcpRoute';
import type { MCPBackendReference, MCPRoute, Spec } from '../../domain/resources';
import { MCPToolPicker } from './MCPToolPicker';
import { ParentsFields } from './ParentsFields';
import { RateLimitFields } from './RateLimitFields';
import { useRowKeys } from './rowKeys';

const defaultBackendRefs: MCPBackendReference[] = [{ name: '', toolPrefix: '' }];

export function MCPRouteFields({
  namespace,
  value,
  onChange,
  onCreate,
}: {
  namespace: string;
  value: Spec<MCPRoute>;
  onChange: Dispatch<SetStateAction<Spec<MCPRoute>>>;
  onCreate?: CreateResource;
}) {
  const backendRefs = value.backendRefs?.length ? value.backendRefs : defaultBackendRefs;
  const { keyFor, replace } = useRowKeys();
  const fieldID = useId();
  const multiple = backendRefs.length > 1;

  function updateRef(index: number, ref: MCPBackendReference) {
    onChange((current) => {
      const refs = current.backendRefs?.length ? current.backendRefs : defaultBackendRefs;
      return {
        ...current,
        backendRefs: refs.map((item, i) => (i === index ? replace(item, ref) : item)),
      };
    });
  }

  function addRef() {
    onChange((current) => {
      const refs = current.backendRefs?.length ? current.backendRefs : defaultBackendRefs;
      return { ...current, backendRefs: [...refs, { name: '', toolPrefix: '' }] };
    });
  }

  function removeRef(index: number) {
    onChange((current) => {
      const refs = current.backendRefs?.length ? current.backendRefs : defaultBackendRefs;
      return { ...current, backendRefs: refs.filter((_, i) => i !== index) };
    });
  }

  return (
    <>
      <ParentsFields
        onCreate={onCreate}
        namespace={namespace}
        parents={value.parentRefs ?? []}
        onChange={(nextParents) =>
          onChange((current) => ({
            ...current,
            parentRefs:
              typeof nextParents === 'function'
                ? nextParents(current.parentRefs ?? [])
                : nextParents,
          }))
        }
      />
      <Section title="请求匹配">
        <Field label="入口路径" help="客户端访问的完整路径，当前采用精确匹配。留空不是有效路径。">
          <input
            aria-label="入口路径"
            required
            value={value.path ?? '/mcp'}
            onChange={(event) => onChange((current) => ({ ...current, path: event.target.value }))}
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
        <div className="mcp-backend-refs">
          {backendRefs.map((ref, index) => {
            const rowKey = keyFor(ref);
            const prefixHint = `${fieldID}-${rowKey}-prefix`;
            // 编辑中的空数组保留指定工具模式，提交时按全部工具处理。
            const restricted = ref.tools !== undefined;

            return (
              <div
                className="mcp-backend-ref"
                role="group"
                aria-label={`第 ${index + 1} 个 MCP 服务`}
                key={rowKey}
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
                    aria-describedby={prefixHint}
                    required
                    pattern="[a-z0-9](?:[a-z0-9\-]*[a-z0-9])?"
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
      <RateLimitFields
        rateLimit={value.rateLimit}
        onChange={(rateLimit) => onChange((current) => ({ ...current, rateLimit }))}
      />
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
  const { data, error, isFetching, refetch } = useQuery(mcpBackendToolsQuery(namespace, name));

  const maxNameLength = maxMCPUpstreamToolNameLength(toolPrefix ?? '');
  const names = (data ?? []).filter((tool) => tool.length <= maxNameLength);
  return (
    <MCPToolPicker
      names={names}
      selected={tools ?? []}
      loading={Boolean(name) && isFetching}
      errors={error ? [errorMessage(error)] : []}
      canLoad={Boolean(name)}
      maxNameLength={maxNameLength}
      onRefresh={() => void refetch()}
      onChange={onChange}
    />
  );
}
