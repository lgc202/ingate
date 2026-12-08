import type { MCPBackendReference } from './resources.ts';

export const maxMCPBackendRefs = 16;
export const maxMCPToolPrefixLength = 32;
export const maxMCPTools = 128;
export const maxMCPToolNameLength = 128;

const toolSeparator = '__';
const toolPrefixPattern = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;
const toolNamePattern = /^[A-Za-z0-9_.-]{1,128}$/;
const backendNamePattern = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$/;

interface BackendReferenceErrors {
  name?: string;
  toolPrefix?: string;
  tools?: string;
}

export function isMCPToolName(name: string): boolean {
  return toolNamePattern.test(name);
}

export function exposedMCPToolName(prefix: string, tool: string): string {
  return `${prefix}${toolSeparator}${tool}`;
}

export function maxMCPUpstreamToolNameLength(prefix: string): number {
  return maxMCPToolNameLength - prefix.length - toolSeparator.length;
}

export function validateMCPBackendRefs(refs: MCPBackendReference[]): {
  count?: string;
  refs: BackendReferenceErrors[];
} {
  const count =
    refs.length < 1 || refs.length > maxMCPBackendRefs
      ? `请选择 1 到 ${maxMCPBackendRefs} 个 MCP 服务。`
      : undefined;

  return {
    count,
    refs: refs.map(({ name, toolPrefix, tools }) => {
      const errors: BackendReferenceErrors = {};
      if (!name) {
        errors.name = '请选择 MCP 服务。';
      } else if (name.length > 253 || !backendNamePattern.test(name)) {
        errors.name = 'MCP 服务名必须是有效的 DNS 子域名。';
      } else if (refs.filter((ref) => ref.name === name).length > 1) {
        errors.name = 'MCP 服务不能重复。';
      }

      if (!toolPrefix) {
        errors.toolPrefix = '必须填写工具前缀。';
      } else if (
        toolPrefix.length > maxMCPToolPrefixLength ||
        !toolPrefixPattern.test(toolPrefix)
      ) {
        errors.toolPrefix = '请输入 1 到 32 个小写字母、数字或连字符，首尾须为字母或数字。';
      } else if (refs.filter((ref) => ref.toolPrefix === toolPrefix).length > 1) {
        errors.toolPrefix = '工具前缀不能重复。';
      }

      if (tools && tools.length > maxMCPTools) {
        errors.tools = `每个 MCP 服务最多选择 ${maxMCPTools} 个工具。`;
      } else if (tools?.some((tool) => !isMCPToolName(tool))) {
        errors.tools = '工具名须为 1 到 128 个字母、数字、下划线、连字符或点。';
      } else if (tools && new Set(tools).size !== tools.length) {
        errors.tools = '工具名不能重复。';
      } else if (tools?.some((tool) => tool.length > maxMCPUpstreamToolNameLength(toolPrefix))) {
        errors.tools = '工具名加上前缀和双下划线后不能超过 128 个字符。';
      }

      return errors;
    }),
  };
}
