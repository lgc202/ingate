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
import type { MCPRoute, MCPTarget, Spec } from '../../domain/resources';
import { MCPToolPicker } from './MCPToolPicker';
import { ParentsFields } from './ParentsFields';
import { RateLimitFields } from './RateLimitFields';
import { useRowKeys } from './rowKeys';

const defaultTargets: MCPTarget[] = [{ backend: '', toolPrefix: '' }];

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
  const targets = value.targets?.length ? value.targets : defaultTargets;
  const { keyFor, replace } = useRowKeys();
  const fieldID = useId();
  const multiple = targets.length > 1;

  function updateTarget(index: number, target: MCPTarget) {
    onChange((current) => {
      const list = current.targets?.length ? current.targets : defaultTargets;
      return {
        ...current,
        targets: list.map((item, i) => (i === index ? replace(item, target) : item)),
      };
    });
  }

  function addTarget() {
    onChange((current) => {
      const list = current.targets?.length ? current.targets : defaultTargets;
      return { ...current, targets: [...list, { backend: '', toolPrefix: '' }] };
    });
  }

  function removeTarget(index: number) {
    onChange((current) => {
      const list = current.targets?.length ? current.targets : defaultTargets;
      return { ...current, targets: list.filter((_, i) => i !== index) };
    });
  }

  return (
    <>
      <ParentsFields
        onCreate={onCreate}
        namespace={namespace}
        parents={value.gatewayRefs ?? []}
        onChange={(nextParents) =>
          onChange((current) => ({
            ...current,
            gatewayRefs:
              typeof nextParents === 'function'
                ? nextParents(current.gatewayRefs ?? [])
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
            disabled={targets.length >= maxMCPBackendRefs}
            onClick={addTarget}
          >
            添加 MCP 服务
          </button>
        }
      >
        <div className="mcp-backend-refs">
          {targets.map((target, index) => {
            const rowKey = keyFor(target);
            const prefixHint = `${fieldID}-${rowKey}-prefix`;
            const restricted = target.tools !== undefined;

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
                      value={target.backend}
                      onChange={(backend) => {
                        if (backend !== target.backend)
                          updateTarget(index, {
                            ...target,
                            backend,
                            tools: restricted ? [] : undefined,
                          });
                      }}
                    />
                  </Field>
                  {multiple && (
                    <button
                      type="button"
                      className="text-button danger"
                      onClick={() => removeTarget(index)}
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
                    value={target.toolPrefix ?? ''}
                    onChange={(event) =>
                      updateTarget(index, { ...target, toolPrefix: event.target.value })
                    }
                  />
                  <p id={prefixHint} className="mcp-backend-hint muted">
                    对外工具名{' '}
                    <code>{exposedMCPToolName(target.toolPrefix || '<前缀>', '<工具名>')}</code>
                  </p>
                </Field>
                <Field label="暴露工具范围">
                  <select
                    aria-label="暴露工具范围"
                    value={restricted ? 'tools' : 'all'}
                    onChange={(event) =>
                      updateTarget(index, {
                        ...target,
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
                    {!target.tools?.length && (
                      <p className="muted mcp-backend-hint">未选工具时，保存后将暴露全部工具。</p>
                    )}
                    <MCPBackendTools
                      key={JSON.stringify([namespace, target.backend])}
                      namespace={namespace}
                      target={target}
                      onChange={(tools) => updateTarget(index, { ...target, tools })}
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
  target: { backend, toolPrefix, tools },
  onChange,
}: {
  namespace: string;
  target: MCPTarget;
  onChange: (tools: string[]) => void;
}) {
  const { data, error, isFetching, refetch } = useQuery(mcpBackendToolsQuery(namespace, backend));

  const maxNameLength = maxMCPUpstreamToolNameLength(toolPrefix ?? '');
  const names = (data ?? []).filter((tool) => tool.length <= maxNameLength);
  return (
    <MCPToolPicker
      names={names}
      selected={tools ?? []}
      loading={Boolean(backend) && isFetching}
      errors={error ? [errorMessage(error)] : []}
      canLoad={Boolean(backend)}
      maxNameLength={maxNameLength}
      onRefresh={() => void refetch()}
      onChange={onChange}
    />
  );
}
