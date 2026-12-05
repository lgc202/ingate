import { test } from 'node:test';
import assert from 'node:assert/strict';
import { buildModelCurlCommand, resolveGatewayAddress } from './curl.ts';
import { extractRouteModels, type Gateway, type ModelRoute } from './resources.ts';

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

test('resolveGatewayAddress 按 sectionName 和域名生成入口地址', () => {
  const gateway: Gateway = {
    namespace: 'dev',
    name: 'gw-1',
    displayName: '入口',
    version: '1',
    listeners: [
      { name: 'http', protocol: 'LISTENER_PROTOCOL_HTTP', port: 18088, hostname: '' },
      { name: 'wild', protocol: 'LISTENER_PROTOCOL_HTTP', port: 8080, hostname: '*.ai.local' },
      {
        name: 'exact',
        protocol: 'LISTENER_PROTOCOL_HTTP',
        port: 9000,
        hostname: 'llm.example.com',
      },
    ],
  };

  assert.deepEqual(resolveGatewayAddress(gateway), { baseURL: 'http://127.0.0.1:18088' });
  assert.deepEqual(resolveGatewayAddress(gateway, 'wild'), {
    baseURL: 'http://127.0.0.1:8080',
    hostHeader: 'api.ai.local',
  });
  assert.deepEqual(resolveGatewayAddress(gateway, 'exact'), {
    baseURL: 'http://llm.example.com:9000',
  });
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
    requireAuth: true,
  });
  assert.match(responses, /\/v1\/responses/);
  assert.match(responses, /-H 'Host: api\.ai\.local'/);
  assert.match(responses, /-H 'Authorization: Bearer <YOUR_VIRTUAL_KEY>'/);
  assert.match(responses, /o'\\''model/);
  assert.doesNotMatch(chat, /Authorization:/);
});
