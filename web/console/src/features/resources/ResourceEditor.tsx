import { useId, useState, type FormEvent } from 'react';
import type { CreateResource } from '../../components/ResourcePicker';
import { Drawer, Field } from '../../components/ui';
import { saveResource } from '../../api/resources';
import { errorMessage } from '../../api/client';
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
  type MCPBackend,
  type HTTPRoute,
  type ModelRoute,
  type MCPRoute,
  type Spec,
  type ResourceSpec,
} from '../../domain/resources';
import { UpstreamServiceEditor } from './UpstreamServiceEditor';
import { GatewayFields } from '../forms/GatewayFields';
import { BackendFields } from '../forms/ServiceFields';
import { HTTPRouteFields } from '../forms/HTTPRouteFields';
import { ModelRouteFields } from '../forms/ModelRouteFields';
import { MCPRouteFields } from '../forms/MCPRouteFields';
import { RouteAccessModeField, type AccessMode } from '../detail/RoutePermissions';

interface ResourceEditorProps {
  namespace: string;
  kind: Kind;
  observed?: AnyResource;
  initial?: ResourceSpec;
  active?: boolean;
  returnLabel?: string;
  onClose: () => void;
  onSaved: (resource: AnyResource) => void;
}

export function ResourceEditor(props: ResourceEditorProps) {
  if (props.kind === 'ai-backends') {
    return (
      <UpstreamServiceEditor
        kind="ai-backends"
        namespace={props.namespace}
        observed={props.observed as AIBackend | undefined}
        active={props.active}
        returnLabel={props.returnLabel}
        onClose={props.onClose}
        onSaved={props.onSaved}
      />
    );
  }

  if (props.kind === 'mcp-backends') {
    return (
      <UpstreamServiceEditor
        {...props}
        kind="mcp-backends"
        observed={props.observed as MCPBackend | undefined}
      />
    );
  }
  return <ResourceForm {...props} />;
}

function ResourceForm({
  namespace,
  kind,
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
  const [accessMode, setAccessMode] = useState<AccessMode | ''>('');
  const createRelated: CreateResource = (targetKind, select) =>
    setRelated({ kind: targetKind, select });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const formID = useId();

  const chooseAccessMode = !observed && (kind === 'model-routes' || kind === 'mcp-routes');

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || (chooseAccessMode && !accessMode)) return;

    setBusy(true);
    setError('');
    try {
      const spec =
        chooseAccessMode && accessMode
          ? {
              ...draft,
              authentication: { mode: accessMode, grants: [] },
            }
          : draft;
      const resource = await saveResource(namespace, kind, spec, observed);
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
      fields = (
        <GatewayFields namespace={namespace} value={draft as Spec<Gateway>} onChange={setDraft} />
      );
      break;
    case 'backends':
      fields = <BackendFields value={draft as Spec<Backend>} onChange={setDraft} />;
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
          savedRoute={observed as ModelRoute | undefined}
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
      <Drawer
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
                  : chooseAccessMode && accessMode === 'CLIENT_AUTH_MODE_REQUIRED'
                    ? '保存并配置权限'
                    : returnLabel
                      ? '保存并继续'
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
            <Field label="名称">
              <input
                aria-label="资源名称"
                value={draft.displayName}
                onChange={(event) => setDraft({ ...draft, displayName: event.target.value })}
                placeholder="便于辨认的展示名称"
              />
            </Field>
            {fields}
            {chooseAccessMode && (
              <RouteAccessModeField value={accessMode} onChange={setAccessMode} />
            )}
          </fieldset>
        </form>
      </Drawer>
      {related && (
        <ResourceEditor
          namespace={namespace}
          kind={related.kind}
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
