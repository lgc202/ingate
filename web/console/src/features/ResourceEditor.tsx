import { useId, useState, type FormEvent } from 'react';
import type { CreateResource } from '../components/ResourcePicker';
import { EditorSurface, Field, type BreadcrumbItem } from '../components/ui';
import { saveResource } from '../api/resources';
import { errorMessage } from '../api/client';
import {
  labels,
  newSpec,
  resourceSpec,
  title,
  type AnyResource,
  type Kind,
  type Gateway,
  type Backend,
  type AIBackend,
  type HTTPRoute,
  type ModelRoute,
  type MCPRoute,
  type Spec,
  type ResourceSpec,
} from '../domain/resources';
import { ModelServiceEditor } from './ModelServiceEditor';
import { GatewayFields } from './forms/GatewayFields';
import { AIBackendFields, BackendFields } from './forms/ServiceFields';
import { HTTPRouteFields } from './forms/HTTPRouteFields';
import { ModelRouteFields } from './forms/ModelRouteFields';
import { MCPRouteFields } from './forms/MCPRouteFields';

interface ResourceEditorProps {
  namespace: string;
  kind: Kind;
  mode?: 'page' | 'drawer';
  breadcrumbs?: BreadcrumbItem[];
  observed?: AnyResource;
  initial?: ResourceSpec;
  active?: boolean;
  returnLabel?: string;
  configureAuthentication?: boolean;
  onClose: () => void;
  onSaved: (resource: AnyResource) => void;
}

export function ResourceEditor(props: ResourceEditorProps) {
  if (props.kind === 'ai-backends' && !props.observed) {
    return (
      <ModelServiceEditor
        namespace={props.namespace}
        mode={props.mode}
        breadcrumbs={props.breadcrumbs}
        active={props.active}
        returnLabel={props.returnLabel}
        configureAuthentication={props.configureAuthentication}
        onClose={props.onClose}
        onSaved={props.onSaved}
      />
    );
  }

  return <ResourceForm {...props} />;
}

function ResourceForm({
  namespace,
  kind,
  mode = 'drawer',
  breadcrumbs,
  observed,
  initial,
  active = true,
  returnLabel,
  onClose,
  onSaved,
}: ResourceEditorProps) {
  const [draft, setDraft] = useState(() =>
    observed ? resourceSpec(kind, observed) : structuredClone(initial || newSpec(kind)),
  );
  const [related, setRelated] = useState<{ kind: Kind; select: (resource: AnyResource) => void }>();
  const [savedRelated, setSavedRelated] = useState<string[]>([]);
  const createRelated: CreateResource = (kind, select) => setRelated({ kind, select });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const formID = useId();
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      const resource = await saveResource(namespace, kind, draft, observed);
      onSaved(resource);
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  };
  const close = () => {
    if (!busy) onClose();
  };
  let fields;
  switch (kind) {
    case 'gateways':
      fields = <GatewayFields value={draft as Spec<Gateway>} onChange={setDraft} />;
      break;
    case 'backends':
      fields = <BackendFields value={draft as Spec<Backend>} onChange={setDraft} />;
      break;
    case 'ai-backends':
      fields = (
        <AIBackendFields
          onCreate={createRelated}
          namespace={namespace}
          value={draft as Spec<AIBackend>}
          onChange={setDraft}
        />
      );
      break;
    case 'http-routes':
      fields = (
        <HTTPRouteFields
          onCreate={createRelated}
          namespace={namespace}
          value={draft as Spec<HTTPRoute>}
          onChange={setDraft}
        />
      );
      break;
    case 'model-routes':
      fields = (
        <ModelRouteFields
          onCreate={createRelated}
          namespace={namespace}
          value={draft as Spec<ModelRoute>}
          onChange={setDraft}
        />
      );
      break;
    case 'mcp-routes':
      fields = (
        <MCPRouteFields
          onCreate={createRelated}
          namespace={namespace}
          value={draft as Spec<MCPRoute>}
          onChange={setDraft}
        />
      );
      break;
  }

  return (
    <>
      <EditorSurface
        mode={mode}
        breadcrumbs={breadcrumbs}
        active={active && !related}
        namespace={namespace}
        title={(observed ? '编辑' : '新建') + labels[kind]}
        onClose={close}
        footer={
          <>
            <button type="button" className="button" disabled={busy} onClick={close}>
              {returnLabel || '取消'}
            </button>
            <button className="button primary" form={formID} disabled={busy} type="submit">
              {busy
                ? '保存中…'
                : observed
                  ? '保存修改'
                  : returnLabel
                    ? '保存' + labels[kind] + '并继续'
                    : '创建' + labels[kind]}
            </button>
          </>
        }
      >
        {savedRelated.length > 0 && (
          <div className="saved-resources" role="status">
            <p>{savedRelated.join('、')}已保存，结束当前配置后可继续复用。</p>
          </div>
        )}
        <form id={formID} onSubmit={(event) => void submit(event)}>
          <fieldset disabled={busy} className="editor-fields">
            {error && (
              <div role="alert" className="notice error">
                {error}
              </div>
            )}
            <div className="form-card">
              <Field label="名称">
                <input
                  aria-label="资源名称"
                  value={draft.displayName}
                  onChange={(event) => setDraft({ ...draft, displayName: event.target.value })}
                  placeholder="便于辨认的展示名称"
                />
              </Field>
            </div>
            {fields}
          </fieldset>
        </form>
      </EditorSurface>
      {related && (
        <ResourceEditor
          namespace={namespace}
          kind={related.kind}
          mode={mode}
          breadcrumbs={
            breadcrumbs
              ? [
                  ...breadcrumbs.slice(0, -1),
                  {
                    label: (observed ? '编辑' : '新建') + labels[kind],
                    onClick: () => setRelated(undefined),
                  },
                  { label: '新建' + labels[related.kind] },
                ]
              : undefined
          }
          active={active}
          returnLabel={'返回' + labels[kind] + '配置'}
          onClose={() => setRelated(undefined)}
          onSaved={(resource) => {
            related.select(resource);
            setSavedRelated((current) => [
              ...current,
              labels[related.kind] + '「' + title(resource) + '」',
            ]);
            setRelated(undefined);
          }}
        />
      )}
    </>
  );
}
