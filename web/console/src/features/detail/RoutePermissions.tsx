import { useState } from 'react';
import { errorMessage } from '../../api/client';
import { saveResource } from '../../api/resources';
import { Field, Section } from '../../components/ui';
import {
  resourceSpec,
  type MCPRoute,
  type MCPRouteAuthentication,
  type ModelRoute,
  type ModelRouteAuthentication,
} from '../../domain/resources';
import { MCPRouteAccess } from './MCPRouteAccess';
import { ModelRouteAccess } from './ModelRouteAccess';

export type AccessMode = 'CLIENT_AUTH_MODE_NONE' | 'CLIENT_AUTH_MODE_REQUIRED';
type RoutePermissionsProps =
  | { kind: 'model-routes'; route: ModelRoute }
  | { kind: 'mcp-routes'; route: MCPRoute };

export function RouteAccessModeField({
  value,
  onChange,
}: {
  value: AccessMode | '';
  onChange: (value: AccessMode | '') => void;
}) {
  return (
    <Field label="访问方式">
      <select
        aria-label="访问方式"
        required
        value={value}
        onChange={(event) => onChange(event.target.value as AccessMode)}
      >
        <option value="" disabled>
          选择访问方式
        </option>
        <option value="CLIENT_AUTH_MODE_NONE">公开访问</option>
        <option value="CLIENT_AUTH_MODE_REQUIRED">要求调用密钥</option>
      </select>
    </Field>
  );
}

export function RoutePermissions(
  props: RoutePermissionsProps & { onSaved: (route: ModelRoute | MCPRoute) => void },
) {
  const { kind, route, onSaved } = props;
  const mode: AccessMode =
    route.authentication?.mode === 'CLIENT_AUTH_MODE_REQUIRED'
      ? 'CLIENT_AUTH_MODE_REQUIRED'
      : 'CLIENT_AUTH_MODE_NONE';
  const [nextMode, setNextMode] = useState<AccessMode | ''>('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');

  async function save(authentication: ModelRouteAuthentication | MCPRouteAuthentication) {
    if (saving) return false;

    setSaving(true);
    setError('');
    setMessage('');
    try {
      const spec = resourceSpec(kind, route);
      const saved = await saveResource(route.namespace, kind, { ...spec, authentication }, route);
      onSaved(saved);
      setMessage('已保存访问权限。');
      return true;
    } catch (cause) {
      setError(errorMessage(cause));
      return false;
    } finally {
      setSaving(false);
    }
  }

  async function changeMode() {
    if (!nextMode || nextMode === mode) return;

    const saved = await save({ mode: nextMode, grants: [] });
    if (saved) setNextMode('');
  }

  return (
    <fieldset className="editor-fields" disabled={saving}>
      {error && (
        <p className="notice error" role="alert">
          {error}
        </p>
      )}
      {message && (
        <p className="notice success" role="status">
          {message}
        </p>
      )}
      <Section title="访问方式">
        {nextMode ? (
          <>
            <RouteAccessModeField value={nextMode} onChange={setNextMode} />
            {nextMode !== mode && (
              <p className="field-hint">
                {nextMode === 'CLIENT_AUTH_MODE_NONE'
                  ? '公开后，所有客户端均可访问，现有调用方授权将清空。'
                  : '启用后，所有客户端都会被拒绝，直至添加授权。'}
              </p>
            )}
            <div className="route-access-actions">
              <button type="button" className="button small" onClick={() => setNextMode('')}>
                取消
              </button>
              <button
                type="button"
                className="button small primary"
                disabled={nextMode === mode}
                onClick={() => void changeMode()}
              >
                保存访问方式
              </button>
            </div>
          </>
        ) : (
          <div className="kv-row">
            <strong>{mode === 'CLIENT_AUTH_MODE_REQUIRED' ? '要求调用密钥' : '公开访问'}</strong>
            <button type="button" className="text-button" onClick={() => setNextMode(mode)}>
              更改访问方式
            </button>
          </div>
        )}
      </Section>
      {mode === 'CLIENT_AUTH_MODE_REQUIRED' &&
        !nextMode &&
        (props.kind === 'model-routes' ? (
          <ModelRouteAccess
            route={props.route}
            onSave={(grants) => save({ mode: 'CLIENT_AUTH_MODE_REQUIRED', grants })}
          />
        ) : (
          <MCPRouteAccess
            namespace={props.route.namespace}
            backendRefs={props.route.backendRefs ?? []}
            grants={props.route.authentication?.grants ?? []}
            onSave={(grants) => save({ mode: 'CLIENT_AUTH_MODE_REQUIRED', grants })}
          />
        ))}
    </fieldset>
  );
}
