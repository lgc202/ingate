import { useId, useState, type FormEvent } from 'react';
import { errorMessage } from '../api/client';
import { grantConsumerKeyModels } from '../api/security';
import { ResourceSelect } from '../components/ResourceSelect';
import { Drawer, Field } from '../components/ui';
import {
  extractRouteModels,
  modelRouteMatchesAll,
  type ModelRouteAccessScope,
} from '../domain/resources';
import { consumerKeyState, consumerKeyTitle, type ConsumerKey } from '../domain/security';

export function ConsumerKeyGrantEditor({
  route,
  keys,
  onClose,
  onGranted,
}: {
  route: ModelRouteAccessScope;
  keys: ConsumerKey[];
  onClose: () => void;
  onGranted: (key: ConsumerKey) => void;
}) {
  const [keyName, setKeyName] = useState('');
  const [selectedModels, setSelectedModels] = useState<string[]>([]);
  const [manualModel, setManualModel] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const formID = useId();

  const key = keys.find((candidate) => candidate.name === keyName);
  const scope = new Set(key?.allowedModels);
  const unrestricted = key && !scope.size;
  const routeModels = extractRouteModels(route);
  const matchesAll = modelRouteMatchesAll(route);
  const suppliedModel = manualModel.trim();
  const models = [
    ...new Set([...selectedModels, ...(suppliedModel ? [suppliedModel] : [])]),
  ].filter((model) => !scope.has(model));
  const canGrant = Boolean(key && !unrestricted && models.length);

  const close = () => {
    if (!busy) onClose();
  };

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || !canGrant) return;

    setBusy(true);
    setError('');
    try {
      const updated = await grantConsumerKeyModels(route.namespace, keyName, models);
      onGranted(updated);
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Drawer
      namespace={route.namespace}
      title="授权已有密钥"
      onClose={close}
      footer={
        <>
          <button type="button" className="button" disabled={busy} onClick={close}>
            返回路由编辑
          </button>
          <button
            type="submit"
            className="button primary"
            form={formID}
            disabled={busy || !canGrant}
          >
            {busy ? '保存中…' : '确认授权'}
          </button>
        </>
      }
    >
      <form id={formID} onSubmit={(event) => void submit(event)}>
        <fieldset className="editor-fields" disabled={busy}>
          {error && (
            <div className="notice error" role="alert">
              {error}
            </div>
          )}
          <Field label="调用密钥">
            <ResourceSelect
              label="调用密钥"
              value={keyName}
              options={keys.map((candidate) => ({
                value: candidate.name,
                label: consumerKeyTitle(candidate),
                detail: `${candidate.keyPrefix}… · ${consumerKeyState(candidate).label}`,
              }))}
              loading={false}
              onChange={(name) => {
                if (name === keyName) return;
                setKeyName(name);
                setSelectedModels([]);
                setManualModel('');
                setError('');
              }}
              searchPlaceholder="搜索密钥名称或前缀"
            />
          </Field>
          {unrestricted && <p className="key-scope-hint">该密钥已授权全部受保护模型。</p>}
          {key && !unrestricted && (
            <Field label="追加对外模型">
              <div className="model-checklist-card">
                <p className="key-scope-hint">
                  确认即保存密钥授权，适用于「{route.namespace}」命名空间内的受保护同名模型。
                </p>
                {routeModels.length > 0 && (
                  <div className="model-checklist">
                    {routeModels.map((model) => {
                      const granted = scope.has(model);
                      return (
                        <label className="model-check-item" key={model}>
                          <input
                            type="checkbox"
                            aria-label={model}
                            checked={granted || selectedModels.includes(model)}
                            disabled={granted}
                            onChange={(event) => {
                              setSelectedModels(
                                event.target.checked
                                  ? [...selectedModels, model]
                                  : selectedModels.filter((name) => name !== model),
                              );
                              setError('');
                            }}
                          />
                          <span className="mono">{model}</span>
                          {granted && <small className="model-route-meta">已授权</small>}
                        </label>
                      );
                    })}
                  </div>
                )}
                {matchesAll && (
                  <input
                    aria-label="补充对外模型名"
                    placeholder="输入调用方请求中的模型名"
                    value={manualModel}
                    onChange={(event) => {
                      setManualModel(event.target.value);
                      setError('');
                    }}
                  />
                )}
                {suppliedModel && scope.has(suppliedModel) && (
                  <p className="key-scope-hint">该模型已在这把密钥的授权范围内。</p>
                )}
              </div>
            </Field>
          )}
        </fieldset>
      </form>
    </Drawer>
  );
}
