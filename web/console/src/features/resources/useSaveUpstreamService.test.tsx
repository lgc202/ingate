// @vitest-environment jsdom

import { act, cleanup, renderHook } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { APIError } from '../../api/client';
import { saveResource } from '../../api/resources';
import { saveCredential } from '../../api/security';
import { newSpec, type AIBackend, type Backend, type Spec } from '../../domain/resources';
import { newUpstreamAuthDraft } from '../forms/UpstreamAuthFields';
import { useSaveUpstreamService, type SaveUpstreamInput } from './useSaveUpstreamService';

vi.mock('../../api/resources', () => ({ saveResource: vi.fn() }));
vi.mock('../../api/security', () => ({ saveCredential: vi.fn() }));

beforeEach(() => vi.resetAllMocks());
afterEach(cleanup);

function createWrapper() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  );
}

function sampleInput(): SaveUpstreamInput {
  return {
    displayName: 'DeepSeek 官方',
    connection: 'new',
    showAdvanced: false,
    baseURL: 'https://api.deepseek.com/v1',
    path: '/v1',
    backendName: '',
    backend: newSpec('backends') as Spec<Backend>,
    auth: {
      ...newUpstreamAuthDraft(),
      mode: 'new',
      newCredentialName: 'ds-key',
      apiKey: 'sk-secret',
    },
    onClearAPIKey: vi.fn(),
  };
}

it('reuses already-created backend and credential after a 4xx service error on retry', async () => {
  const createdBackend: Backend = {
    namespace: 'team-a',
    name: 'be-1',
    displayName: 'DeepSeek 官方 连接',
    version: '1',
    endpoints: [{ address: 'api.deepseek.com', port: 443, weight: 1 }],
    tls: { sni: 'api.deepseek.com', wellKnownCaCertificates: 'System' },
  };
  const createdCredential = {
    namespace: 'team-a',
    name: 'cred-1',
    displayName: 'ds-key',
    version: '1',
    type: 'CREDENTIAL_TYPE_API_KEY' as const,
  };
  const savedService: AIBackend = {
    namespace: 'team-a',
    name: 'ai-1',
    displayName: 'DeepSeek 官方',
    version: '1',
    backendRef: { name: 'be-1' },
    schema: { name: 'OpenAI', prefix: '/v1' },
  };

  vi.mocked(saveResource)
    .mockResolvedValueOnce(createdBackend)
    .mockRejectedValueOnce(new APIError(400, 'INVALID_ARGUMENT', '模型服务配置无效'))
    .mockResolvedValueOnce(savedService);
  vi.mocked(saveCredential).mockResolvedValueOnce(createdCredential);

  const onSaved = vi.fn();
  const { result } = renderHook(
    () => useSaveUpstreamService('team-a', { kind: 'ai-backends', onSaved }),
    { wrapper: createWrapper() },
  );

  const input = sampleInput();
  await act(async () => {
    await result.current.save(input);
  });

  expect(result.current.savedBackend).toEqual(createdBackend);
  expect(result.current.savedCredential).toEqual(createdCredential);
  expect(result.current.unconfirmed).toBe(false);
  expect(result.current.error).toContain('模型服务保存失败');
  expect(input.onClearAPIKey).toHaveBeenCalledTimes(1);

  await act(async () => {
    await result.current.save({ ...input, auth: { ...input.auth, apiKey: '' } });
  });

  expect(onSaved).toHaveBeenCalledWith(savedService);
  expect(saveResource).toHaveBeenCalledTimes(3);
  expect(saveCredential).toHaveBeenCalledTimes(1);
});

it('locks replay when an ambiguous 5xx error occurs during creation', async () => {
  vi.mocked(saveResource).mockRejectedValueOnce(
    new APIError(503, 'UNAVAILABLE', 'upstream timeout'),
  );
  const onSaved = vi.fn();
  const { result } = renderHook(
    () => useSaveUpstreamService('team-a', { kind: 'ai-backends', onSaved }),
    { wrapper: createWrapper() },
  );

  await act(async () => {
    await result.current.save(sampleInput());
  });

  expect(result.current.unconfirmed).toBe(true);
  expect(result.current.error).toContain('服务连接保存失败');

  await act(async () => {
    await result.current.save(sampleInput());
  });
  expect(saveResource).toHaveBeenCalledTimes(1);
});

it('saves Anthropic schema and x-api-key header when configured', async () => {
  const createdBackend: Backend = {
    namespace: 'team-a',
    name: 'be-ant',
    displayName: 'Anthropic 连接',
    version: '1',
    endpoints: [{ address: 'api.anthropic.com', port: 443, weight: 1 }],
    tls: { sni: 'api.anthropic.com', wellKnownCaCertificates: 'System' },
  };
  const savedService: AIBackend = {
    namespace: 'team-a',
    name: 'ai-ant',
    displayName: 'Anthropic',
    version: '1',
    backendRef: { name: 'be-ant' },
    schema: { name: 'Anthropic', prefix: '/v1' },
  };

  vi.mocked(saveResource).mockResolvedValueOnce(createdBackend).mockResolvedValueOnce(savedService);

  const onSaved = vi.fn();
  const { result } = renderHook(
    () => useSaveUpstreamService('team-a', { kind: 'ai-backends', onSaved }),
    { wrapper: createWrapper() },
  );

  await act(async () => {
    await result.current.save({
      ...sampleInput(),
      displayName: 'Anthropic',
      schemaName: 'Anthropic',
      baseURL: 'https://api.anthropic.com/v1',
      path: '/v1',
      auth: {
        mode: 'existing',
        credentialName: 'claude-cred',
        newCredentialName: '',
        apiKey: '',
        injection: 'custom',
        header: 'x-api-key',
        prefix: '',
      },
    });
  });

  expect(onSaved).toHaveBeenCalledWith(savedService);
  expect(saveResource).toHaveBeenNthCalledWith(
    2,
    'team-a',
    'ai-backends',
    expect.objectContaining({
      schema: { name: 'Anthropic', prefix: '/v1' },
      securityPolicy: {
        type: 'APIKey',
        apiKey: { secretRef: { name: 'claude-cred' }, header: 'x-api-key', prefix: '' },
      },
    }),
    undefined,
  );
});
