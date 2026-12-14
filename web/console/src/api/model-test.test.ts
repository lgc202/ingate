import { afterEach, test, vi } from 'vitest';
import { mockFetch } from '../test/mockFetch';
import assert from 'node:assert/strict';
import { testModelRoute } from './model-test';

afterEach(() => vi.unstubAllGlobals());

test('本地调用使用固定 Envoy 代理，携带选中入口和调用方密钥', async () => {
  const fetch = mockFetch(async (path: string, options: RequestInit) => {
    assert.equal(path, '/__ingate/model-test/v1/chat/completions');
    assert.equal(options.method, 'POST');
    assert.equal(options.credentials, 'omit');
    assert.equal(options.redirect, 'error');
    const headers = new Headers(options.headers);
    assert.equal(headers.get('X-Ingate-Model-Test-Host'), 'api.example.test');
    assert.equal(headers.get('Authorization'), 'Bearer sk-ig-test');
    assert.equal(headers.get('X-Ingate-Browser'), null);
    assert.deepEqual(JSON.parse(String(options.body)), {
      model: 'demo-chat',
      messages: [{ role: 'user', content: '只回复 OK' }],
    });
    return Response.json({
      choices: [{ message: { content: 'OK' } }],
      usage: { prompt_tokens: 8, completion_tokens: 0 },
    });
  });

  const result = await testModelRoute({
    origin: 'http://127.0.0.1:18088',
    hostHeader: 'api.example.test',
    endpoint: 'chat-completions',
    model: 'demo-chat',
    prompt: '只回复 OK',
    key: 'sk-ig-test',
    localDevelopment: true,
    signal: new AbortController().signal,
  });

  assert.equal(fetch.mock.calls.length, 1);
  assert.equal(result.status, 200);
  assert.equal(result.message, 'OK');
  assert.equal(result.inputTokens, 8);
  assert.equal(result.outputTokens, 0);
});

test('部署环境的 Responses 测试直连所选网关并展示回答', async () => {
  mockFetch(async (path: string, options: RequestInit) => {
    assert.equal(path, 'https://api.example.test/v1/responses');
    assert.equal(new Headers(options.headers).get('X-Ingate-Model-Test-Host'), null);
    assert.deepEqual(JSON.parse(String(options.body)), { model: 'demo-chat', input: 'Hi' });
    return Response.json({
      output: [{ content: [{ type: 'output_text', text: 'Hello' }] }],
      usage: { input_tokens: 2, output_tokens: 3 },
    });
  });

  const result = await testModelRoute({
    origin: 'https://api.example.test',
    endpoint: 'responses',
    model: 'demo-chat',
    prompt: 'Hi',
    key: '',
    localDevelopment: false,
    signal: new AbortController().signal,
  });

  assert.equal(result.status, 200);
  assert.equal(result.message, 'Hello');
  assert.equal(result.inputTokens, 2);
  assert.equal(result.outputTokens, 3);
});

test('鉴权失败展示网关状态和错误内容', async () => {
  mockFetch(async () =>
    Response.json(
      { error: { message: 'API key is not authorized for this model' } },
      { status: 403 },
    ),
  );

  const result = await testModelRoute({
    origin: 'https://api.example.test',
    endpoint: 'chat-completions',
    model: 'demo-chat',
    prompt: 'Hi',
    key: 'sk-ig-test',
    localDevelopment: false,
    signal: new AbortController().signal,
  });

  assert.equal(result.status, 403);
  assert.equal(result.message, 'API key is not authorized for this model');
  assert.equal(result.inputTokens, undefined);
});

test('Anthropic Messages 测试使用 x-api-key 与 anthropic-version 并解析文本块', async () => {
  mockFetch(async (path: string, options: RequestInit) => {
    assert.equal(path, 'https://api.example.test/v1/messages');
    const headers = new Headers(options.headers);
    assert.equal(headers.get('x-api-key'), 'sk-ig-ant');
    assert.equal(headers.get('Authorization'), null);
    assert.equal(headers.get('anthropic-version'), '2023-06-01');
    assert.deepEqual(JSON.parse(String(options.body)), {
      model: 'claude-sonnet-4-6',
      max_tokens: 1024,
      messages: [{ role: 'user', content: 'Hi Claude' }],
    });
    return Response.json({
      content: [{ type: 'text', text: 'Hello from Claude' }],
      usage: { input_tokens: 12, output_tokens: 5 },
    });
  });

  const result = await testModelRoute({
    origin: 'https://api.example.test',
    endpoint: 'messages',
    model: 'claude-sonnet-4-6',
    prompt: 'Hi Claude',
    key: 'sk-ig-ant',
    localDevelopment: false,
    signal: new AbortController().signal,
  });

  assert.equal(result.status, 200);
  assert.equal(result.message, 'Hello from Claude');
  assert.equal(result.inputTokens, 12);
  assert.equal(result.outputTokens, 5);
});
