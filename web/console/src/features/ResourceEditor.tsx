import { useId, useState, type FormEvent } from 'react';
import type { CreateResource } from '../components/ResourcePicker';
import { Drawer, Field } from '../components/ui';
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
  type ModelRouteAccessScope,
  type MCPRoute,
  type Spec,
  type ResourceSpec,
} from '../domain/resources';
import { consumerKeyTitle, type ConsumerKey } from '../domain/security';
import { ModelServiceEditor } from './ModelServiceEditor';
import { RouteConsumerKeyEditor } from './ConsumerKeyEditor';
import { ConsumerKeyGrantEditor } from './ConsumerKeyGrantEditor';
import { GatewayFields } from './forms/GatewayFields';
import { BackendFields } from './forms/ServiceFields';
import { HTTPRouteFields } from './forms/HTTPRouteFields';
import { ModelRouteFields } from './forms/ModelRouteFields';
import { MCPRouteFields } from './forms/MCPRouteFields';

interface ResourceEditorProps {
  namespace: string;
  kind: Kind;
  observed?: AnyResource;
  initial?: ResourceSpec;
  active?: boolean;
  returnLabel?: string;
  configureAuthentication?: boolean;
  onClose: () => void;
  onSaved: (resource: AnyResource) => void;
}

export function ResourceEditor(props: ResourceEditorProps) {
  if (props.kind === 'ai-backends') {
    return (
      <ModelServiceEditor
        namespace={props.namespace}
        observed={props.observed as AIBackend | undefined}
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
  const [keyEditor, setKeyEditor] = useState<{
    route: ModelRouteAccessScope;
    keys?: ConsumerKey[];
  }>();
  const [keyRevision, setKeyRevision] = useState(0);
  const [keyNotice, setKeyNotice] = useState('');
  const [saved, setSaved] = useState(false);
  const createRelated: CreateResource = (targetKind, select) =>
    setRelated({ kind: targetKind, select });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const formID = useId();

  const updateDraft = (resource: ResourceSpec) => {
    setDraft(resource);
    setSaved(false);
  };

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || saved) return;
    setBusy(true);
    setError('');
    try {
      const resource = await saveResource(namespace, kind, draft, observed);
      if (kind === 'model-routes') {
        setDraft(resourceSpec(kind, resource as ModelRoute));
        setSaved(true);
      }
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
          keyRevision={keyRevision}
          onChange={updateDraft}
          onCreateKey={(route) => {
            setKeyNotice('');
            setKeyEditor({ route });
          }}
          onGrantKey={(route, keys) => {
            setKeyNotice('');
            setKeyEditor({ route, keys });
          }}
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
        active={active && !related && !keyEditor}
        namespace={namespace}
        title={(observed ? '编辑' : '新建') + labels[kind]}
        onClose={close}
        footer={
          <>
            <button type="button" className="button" disabled={busy} onClick={close}>
              {returnLabel || (saved ? '关闭' : '取消')}
            </button>
            <button className="button primary" form={formID} disabled={busy || saved} type="submit">
              {busy
                ? '保存中…'
                : saved
                  ? '已保存'
                  : observed
                    ? '保存修改'
                    : returnLabel
                      ? '保存并继续'
                      : '创建' + labels[kind]}
            </button>
          </>
        }
      >
        {(savedRelated.length > 0 || keyNotice) && (
          <div className="saved-resources" role="status">
            {savedRelated.length > 0 && (
              <p>{savedRelated.join('、')}已保存，结束当前配置后可继续复用。</p>
            )}
            {keyNotice && <p>{keyNotice}</p>}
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
                onChange={(event) => updateDraft({ ...draft, displayName: event.target.value })}
                placeholder="便于辨认的展示名称"
              />
            </Field>
            {fields}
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
      {keyEditor &&
        (keyEditor.keys ? (
          <ConsumerKeyGrantEditor
            route={keyEditor.route}
            keys={keyEditor.keys}
            onClose={() => setKeyEditor(undefined)}
            onGranted={(key) => {
              setKeyEditor(undefined);
              setKeyNotice(`已保存「${consumerKeyTitle(key)}」的模型授权。`);
              setKeyRevision((current) => current + 1);
            }}
          />
        ) : (
          <RouteConsumerKeyEditor
            route={keyEditor.route}
            returnLabel="返回路由编辑"
            onClose={() => setKeyEditor(undefined)}
            onCreated={() => setKeyRevision((current) => current + 1)}
          />
        ))}
    </>
  );
}
