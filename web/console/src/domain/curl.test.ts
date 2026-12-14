import { test } from 'vitest';
import assert from 'node:assert/strict';
import { buildModelCurlCommand, gatewayOrigin, resolveGatewayAddress } from './curl';
import { extractRouteModels, type Listener, type ModelRoute } from './resources';

test('extractRouteModels 提取去重后的模型名称', () => {
  const route: ModelRoute = {
    namespace: 'dev',
    name: 'route-1',
    displayName: 'DeepSeek',
    version: '1',
    rules: [
      {
        matches: [
          { headers: [{ name: 'x-ai-eg-model', value: 'deepseek-chat' }] },
          { headers: [{ name: 'X-Ai-Eg-Model', value: 'deepseek-reasoner' }] },
        ],
        backendRefs: [{ name: 'ai-1' }],
      },
      {
        matches: [{ headers: [{ name: 'x-ai-eg-model', value: 'deepseek-chat' }] }],
        backendRefs: [{ name: 'ai-1' }],
      },
    ],
  };

  assert.deepEqual(extractRouteModels(route), ['deepseek-chat', 'deepseek-reasoner']);
});

test('resolveGatewayAddress 使用所选监听器，开发端口映射保留 Host', () => {
  const local: Listener = { name: 'http', protocol: 'LISTENER_PROTOCOL_HTTP', port: 8080 };
  const wildcard = { ...local, hostname: '*.ai.local' };

  assert.deepEqual(resolveGatewayAddress(local, true), {
    baseURL: 'http://127.0.0.1:18088',
    hostHeader: undefined,
  });
  assert.equal(resolveGatewayAddress(local), undefined);
  assert.deepEqual(resolveGatewayAddress(wildcard, true), {
    baseURL: 'http://127.0.0.1:18088',
    hostHeader: 'api.ai.local',
  });
  assert.deepEqual(resolveGatewayAddress(wildcard), { baseURL: 'http://api.ai.local:8080' });
  assert.deepEqual(
    resolveGatewayAddress({ ...local, port: 9000, hostname: 'llm.example.com' }, true),
    {
      baseURL: 'http://llm.example.com:9000',
    },
  );
});

test('HTTPS 示例保留 SNI 域名并使用开发环境发布端口', () => {
  const listener: Listener = {
    name: 'https',
    protocol: 'LISTENER_PROTOCOL_HTTPS',
    hostname: 'api.example.com',
    port: 8443,
  };

  assert.deepEqual(resolveGatewayAddress(listener, true), {
    baseURL: 'https://api.example.com:18444',
  });
  assert.deepEqual(resolveGatewayAddress(listener), { baseURL: 'https://api.example.com:8443' });
});

test('gatewayOrigin 只接受 HTTP(S) 源地址', () => {
  assert.equal(gatewayOrigin('https://ai.example.com/'), 'https://ai.example.com');
  assert.equal(gatewayOrigin('file:///tmp/ai'), undefined);
  assert.equal(gatewayOrigin('https://user:pass@ai.example.com'), undefined);
  assert.equal(gatewayOrigin('https://ai.example.com/v1?key=secret'), undefined);
});

test('buildModelCurlCommand 生成 Chat Completions 和 Responses 示例并转义单引号', () => {
  const chat = buildModelCurlCommand({
    endpoint: 'chat-completions',
    baseURL: 'http://127.0.0.1:18088',
    model: 'deepseek-chat',
  });
  assert.match(chat, /\/v1\/chat\/completions/);
  assert.match(chat, /"model": "deepseek-chat"/);
  assert.match(chat, /"messages"/);

  const responses = buildModelCurlCommand({
    endpoint: 'responses',
    baseURL: 'http://127.0.0.1:8080',
    hostHeader: 'api.ai.local',
    model: "o'model",
    prompt: '测试内容',
    requireAuth: true,
  });
  assert.match(responses, /\/v1\/responses/);
  assert.match(responses, /-H 'Host: api\.ai\.local'/);
  assert.match(responses, /-H 'Authorization: Bearer <YOUR_VIRTUAL_KEY>'/);
  assert.match(responses, /o'\\''model/);
  assert.match(responses, /"input": "测试内容"/);
  assert.doesNotMatch(chat, /Authorization:/);

  const messages = buildModelCurlCommand({
    endpoint: 'messages',
    baseURL: 'http://127.0.0.1:8080',
    model: 'claude-sonnet-4-6',
    prompt: 'Hello Claude',
    requireAuth: true,
  });
  assert.match(messages, /\/v1\/messages/);
  assert.match(messages, /-H 'x-api-key: <YOUR_VIRTUAL_KEY>'/);
  assert.match(messages, /-H 'anthropic-version: 2023-06-01'/);
  assert.match(messages, /"max_tokens": 1024/);
});
