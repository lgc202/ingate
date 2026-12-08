import type { MCPBackend } from '../domain/resources';
import { UpstreamServiceEditor, type UpstreamEditorProps } from './UpstreamServiceEditor';

export function MCPServiceEditor(props: UpstreamEditorProps<MCPBackend>) {
  return <UpstreamServiceEditor kind="mcp-backends" {...props} />;
}
