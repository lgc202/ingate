import { useEffect, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { APIError, errorMessage } from '../../api/client';
import { resourceKey } from '../../api/resourceQueries';
import { saveResource } from '../../api/resources';
import { saveCredential } from '../../api/security';
import { credentialServiceRefsKey, securityKey } from '../../api/securityQueries';
import type { AISchemaName } from '../../domain/aiProviders';
import {
  labels,
  type AIBackend,
  type Backend,
  type MCPBackend,
  type Spec,
} from '../../domain/resources';
import type { Credential } from '../../domain/security';
import {
  applyBaseURLToBackend,
  isMCPServicePath,
  parseBaseURL,
  parseMCPServiceURL,
} from '../../domain/url';
import {
  upstreamAuthError,
  upstreamSecurityPolicy,
  type UpstreamAuthDraft,
} from '../forms/UpstreamAuthFields';

export interface SaveUpstreamInput {
  displayName: string;
  schemaName?: AISchemaName;
  connection: 'new' | 'existing';
  showAdvanced: boolean;
  baseURL: string;
  path: string;
  backendName: string;
  backend: Spec<Backend>;
  auth: UpstreamAuthDraft;
  onClearAPIKey: () => void;
}

export type SaveUpstreamTarget =
  | { kind: 'ai-backends'; observed?: AIBackend; onSaved: (resource: AIBackend) => void }
  | { kind: 'mcp-backends'; observed?: MCPBackend; onSaved: (resource: MCPBackend) => void };

export function useSaveUpstreamService(namespace: string, target: SaveUpstreamTarget) {
  const queryClient = useQueryClient();
  const [savedBackend, setSavedBackend] = useState<Backend>();
  const [savedCredential, setSavedCredential] = useState<Credential>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [unconfirmed, setUnconfirmed] = useState(false);
  const saving = useRef(false);
  const mounted = useRef(false);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  async function save(input: SaveUpstreamInput) {
    if (saving.current || unconfirmed) return;

    const isModel = target.kind === 'ai-backends';
    const label = labels[target.kind];
    const defaultPath = isModel ? '/v1' : '/mcp';
    const parsed = (isModel ? parseBaseURL : parseMCPServiceURL)(input.baseURL);

    let nextBackend = input.backend;
    let nextPath = isModel ? input.path.trim() || defaultPath : input.path;
    if (input.connection === 'new' && !input.showAdvanced && !savedBackend) {
      if (!parsed.ok) {
        setError(parsed.error);
        return;
      }
      nextBackend = applyBaseURLToBackend(parsed, input.backend);
      if (isModel) nextPath = parsed.prefix;
    }
    if (input.connection === 'existing' && !input.backendName) {
      setError('请选择要使用的后端服务。');
      return;
    }
    if (!isModel && !isMCPServicePath(nextPath)) {
      setError('请输入有效的绝对 MCP 路径，例如 /mcp。路径最多 1024 个字符。');
      return;
    }
    const validationError = upstreamAuthError(input.auth, savedCredential);
    if (validationError) {
      setError(validationError);
      return;
    }

    saving.current = true;
    setBusy(true);
    setError('');

    let phase = '服务连接';
    try {
      let backendRefName = savedBackend?.name ?? input.backendName;
      if (input.connection === 'new' && !savedBackend) {
        const created = await saveResource(namespace, 'backends', {
          ...nextBackend,
          displayName: input.displayName ? input.displayName + ' 连接' : label + '连接',
        });
        void queryClient.invalidateQueries({ queryKey: resourceKey(namespace, 'backends') });
        if (!mounted.current) return;
        setSavedBackend(created);
        backendRefName = created.name;
      }

      phase = 'API Key 凭据';
      let secret = savedCredential?.name ?? input.auth.credentialName;
      if (input.auth.mode === 'new' && !savedCredential) {
        const created = await saveCredential(
          namespace,
          input.auth.newCredentialName.trim() || (input.displayName || label) + ' 凭据',
          input.auth.apiKey,
        );
        void queryClient.invalidateQueries({ queryKey: securityKey(namespace, 'credentials') });
        if (!mounted.current) return;
        setSavedCredential(created);
        input.onClearAPIKey();
        secret = created.name;
      }

      phase = label;
      const spec = {
        displayName: input.displayName,
        backendRef: { name: backendRefName },
        securityPolicy: upstreamSecurityPolicy(input.auth, secret),
      };
      if (target.kind === 'ai-backends') {
        const saved = await saveResource(
          namespace,
          target.kind,
          { ...spec, schema: { name: input.schemaName ?? 'OpenAI', prefix: nextPath } },
          target.observed,
        );
        void queryClient.invalidateQueries({ queryKey: credentialServiceRefsKey(namespace) });
        if (mounted.current) target.onSaved(saved);
      } else {
        const saved = await saveResource(
          namespace,
          target.kind,
          { ...spec, path: nextPath },
          target.observed,
        );
        void queryClient.invalidateQueries({ queryKey: credentialServiceRefsKey(namespace) });
        if (mounted.current) target.onSaved(saved);
      }
    } catch (cause) {
      if (!mounted.current) return;
      // 创建返回不明确时，禁止直接重放，避免重复创建后端或凭据。
      setUnconfirmed(
        !(cause instanceof APIError) ||
          cause.status === 0 ||
          cause.status === 408 ||
          cause.status >= 500 ||
          cause.reason === 'INVALID_RESPONSE',
      );
      setError(phase + '保存失败，' + errorMessage(cause));
    } finally {
      saving.current = false;
      if (mounted.current) setBusy(false);
    }
  }

  return { savedBackend, savedCredential, busy, error, unconfirmed, save };
}
