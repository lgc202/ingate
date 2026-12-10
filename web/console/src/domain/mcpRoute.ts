export const maxMCPBackendRefs = 16;
export const maxMCPToolPrefixLength = 32;
export const maxMCPTools = 128;
export const maxMCPToolNameLength = 128;

const toolSeparator = '__';
const toolNamePattern = /^[A-Za-z0-9_.-]{1,128}$/;

export function isMCPToolName(name: string): boolean {
  return toolNamePattern.test(name);
}

export function exposedMCPToolName(prefix: string, tool: string): string {
  return `${prefix}${toolSeparator}${tool}`;
}

export function maxMCPUpstreamToolNameLength(prefix: string): number {
  return maxMCPToolNameLength - prefix.length - toolSeparator.length;
}
