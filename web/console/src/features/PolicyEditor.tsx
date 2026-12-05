import { useId, useState, type FormEvent } from 'react';
import { Plus, Trash2 } from 'lucide-react';
import { saveBackendSecurityPolicy } from '../api/security';
import { errorMessage } from '../api/client';
import { Drawer, Field, Section } from '../components/ui';
import { ResourcePicker } from '../components/ResourcePicker';
import { CredentialPicker } from '../components/CredentialPicker';
import { CredentialEditor } from './CredentialEditor';
import { ResourceEditor } from './ResourceEditor';
import { title, type AnyResource } from '../domain/resources';
import type {
  Credential,
  BackendSecurityPolicy,
  BackendSecurityPolicySpec,
} from '../domain/security';

export function PolicyEditor({
  namespace,
  observed,
  onClose,
  onSaved,
}: {
  namespace: string;
  observed?: BackendSecurityPolicy;
  onClose: () => void;
  onSaved: (policy: BackendSecurityPolicy) => void;
}) {
  const [draft, setDraft] = useState<BackendSecurityPolicySpec>(
    () =>
      observed?.spec ?? {
        targetRefs: [{ group: 'gateway.ingate.io', kind: 'AIBackend', name: '' }],
        type: 'APIKey',
        apiKey: { secretRef: { name: '' } },
      },
  );
  const [createCredential, setCreateCredential] = useState<{
    select: (credential: Credential) => void;
  }>();
  const [createModel, setCreateModel] = useState<{ select: (resource: AnyResource) => void }>();
  const [savedRelated, setSavedRelated] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const formID = useId();
  const close = () => {
    if (!busy) onClose();
  };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const names = draft.targetRefs.map((target) => target.name);
    if (new Set(names).size !== names.length) {
      setError('同一个策略中请勿重复选择模型服务。');
      return;
    }

    setBusy(true);
    setError('');

    try {
      onSaved(await saveBackendSecurityPolicy(namespace, draft, observed));
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Drawer
        active={!createCredential && !createModel}
        namespace={namespace}
        title={observed ? '编辑认证策略' : '创建认证策略'}
        onClose={close}
        footer={
          <>
            <button className="button" disabled={busy} onClick={close}>
              取消
            </button>
            <button className="button primary" disabled={busy} form={formID} type="submit">
              {busy ? '保存中…' : observed ? '保存修改' : '创建认证策略'}
            </button>
          </>
        }
      >
        {savedRelated.length > 0 && (
          <div className="saved-resources" role="status">
            <p>{savedRelated.join('、')}已保存，结束当前策略配置后可继续复用。</p>
          </div>
        )}
        <form id={formID} onSubmit={(event) => void submit(event)}>
          <fieldset className="editor-fields" disabled={busy}>
            {error && (
              <div className="notice error" role="alert">
                {error}
              </div>
            )}
            <Section title="服务凭据">
              <Field
                label="API Key"
                help="策略与模型服务、凭据位于同一 Namespace。多个策略绑定同一模型服务时，Controller 将报告冲突。"
              >
                <CredentialPicker
                  onCreate={(select) => setCreateCredential({ select })}
                  namespace={namespace}
                  value={draft.apiKey.secretRef.name}
                  onChange={(name) => setDraft({ ...draft, apiKey: { secretRef: { name } } })}
                />
              </Field>
            </Section>
            <Section
              title="模型服务"
              action={
                <button
                  className="button"
                  type="button"
                  onClick={() =>
                    setDraft({
                      ...draft,
                      targetRefs: [
                        ...draft.targetRefs,
                        { group: 'gateway.ingate.io', kind: 'AIBackend', name: '' },
                      ],
                    })
                  }
                >
                  <Plus />
                  添加模型服务
                </button>
              }
            >
              {draft.targetRefs.map((target, index) => (
                <div className="policy-target" key={index}>
                  <Field label={'模型服务 ' + (index + 1)}>
                    <ResourcePicker
                      onCreate={(_, select) => setCreateModel({ select })}
                      namespace={namespace}
                      kind="ai-backends"
                      label={'模型服务 ' + (index + 1)}
                      value={target.name}
                      onChange={(name) =>
                        setDraft({
                          ...draft,
                          targetRefs: draft.targetRefs.map((current, position) =>
                            position === index ? { ...current, name } : current,
                          ),
                        })
                      }
                    />
                  </Field>
                  <button
                    className="icon-button"
                    type="button"
                    aria-label={'移除模型服务 ' + (index + 1)}
                    disabled={draft.targetRefs.length <= 1}
                    onClick={() =>
                      setDraft({
                        ...draft,
                        targetRefs: draft.targetRefs.filter((_, position) => position !== index),
                      })
                    }
                  >
                    <Trash2 />
                  </button>
                </div>
              ))}
            </Section>
          </fieldset>
        </form>
      </Drawer>
      {createCredential && (
        <CredentialEditor
          namespace={namespace}
          returnLabel="返回认证策略配置"
          onClose={() => setCreateCredential(undefined)}
          onSaved={(credential) => {
            createCredential.select(credential);
            setSavedRelated((current) => [...current, '凭据「' + title(credential) + '」']);
            setCreateCredential(undefined);
          }}
        />
      )}
      {createModel && (
        <ResourceEditor
          namespace={namespace}
          kind="ai-backends"
          configureAuthentication={false}
          returnLabel="返回认证策略配置"
          onClose={() => setCreateModel(undefined)}
          onSaved={(resource) => {
            createModel.select(resource);
            setSavedRelated((current) => [...current, '模型服务「' + title(resource) + '」']);
            setCreateModel(undefined);
          }}
        />
      )}
    </>
  );
}
