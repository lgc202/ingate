import { Field, Section } from '../../components/ui';
import { ResourcePicker, type CreateResource } from '../../components/ResourcePicker';
import { ParentsFields } from './ParentsFields';
import type { MCPRoute, Spec } from '../../domain/resources';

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
      <Section title="转发目标">
        <Field label="MCP 服务">
          <ResourcePicker
            onCreate={onCreate}
            namespace={namespace}
            kind="mcp-backends"
            label="MCP 服务"
            value={value.backendRefs?.[0]?.name ?? ''}
            onChange={(name) =>
              onChange({
                ...value,
                backendRefs: [{ name }],
              })
            }
          />
        </Field>
      </Section>
    </>
  );
}
