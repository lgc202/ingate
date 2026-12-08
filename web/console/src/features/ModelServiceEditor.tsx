import type { AIBackend } from '../domain/resources';
import { UpstreamServiceEditor, type UpstreamEditorProps } from './UpstreamServiceEditor';

export function ModelServiceEditor(props: UpstreamEditorProps<AIBackend>) {
  return <UpstreamServiceEditor kind="ai-backends" {...props} />;
}
