import test from 'node:test';
import assert from 'node:assert/strict';
import {
  applyBaseURLToBackend,
  formatBaseURL,
  isMCPServicePath,
  needsAdvancedBackend,
  parseBaseURL,
  parseMCPServiceURL,
} from './url.ts';

test('parseBaseURL 解析 HTTPS 根路径、带前缀路径及 HTTP 自定义端口', () => {
  const deepseek = parseBaseURL('https://api.deepseek.com/');
  assert.deepEqual(deepseek, {
    ok: true,
    tls: true,
    address: 'api.deepseek.com',
    port: 443,
    sni: 'api.deepseek.com',
    prefix: '/',
  });

  const openai = parseBaseURL('https://api.openai.com/v1/');
  assert.deepEqual(openai, {
    ok: true,
    tls: true,
    address: 'api.openai.com',
    port: 443,
    sni: 'api.openai.com',
    prefix: '/v1',
  });

  const local = parseBaseURL('http://10.0.12.8:8000/v1');
  assert.deepEqual(local, {
    ok: true,
    tls: false,
    address: '10.0.12.8',
    port: 8000,
    sni: '',
    prefix: '/v1',
  });
});

test('parseBaseURL 拒绝非法协议、查询参数和凭据段', () => {
  assert.equal(parseBaseURL('').ok, false);
  assert.equal(parseBaseURL('api.deepseek.com').ok, false);
  assert.equal(parseBaseURL('ftp://example.com').ok, false);
  assert.equal(parseBaseURL('https://api.deepseek.com/v1?key=1').ok, false);
  assert.equal(parseBaseURL('https://user:pass@api.deepseek.com/v1').ok, false);
});

test('formatBaseURL 与 applyBaseURLToBackend 往返保持一致并识别高级配置', () => {
  const parsed = parseBaseURL('https://api.openai.com/v1');
  assert.equal(parsed.ok, true);
  if (!parsed.ok) return;

  const backend = applyBaseURLToBackend(parsed);
  assert.equal(formatBaseURL(backend, parsed.prefix), 'https://api.openai.com/v1');
  assert.equal(needsAdvancedBackend(backend), false);

  assert.equal(
    needsAdvancedBackend({
      endpoints: [{ address: '10.0.0.1', port: 443, weight: 1 }],
      tls: { sni: 'models.example.com', wellKnownCaCertificates: 'System' },
    }),
    true,
  );
  assert.equal(
    needsAdvancedBackend({
      endpoints: [
        { address: '10.0.0.1', port: 8000, weight: 2 },
        { address: '10.0.0.2', port: 8000, weight: 1 },
      ],
      tls: null,
    }),
    true,
  );
});

test('MCP 地址默认使用 /mcp，并保留显式根路径、转义和尾斜杠', () => {
  const parsePath = (raw: string) => {
    const parsed = parseMCPServiceURL(raw);
    assert.equal(parsed.ok, true);
    return parsed.prefix;
  };

  assert.equal(parsePath('https://example.com'), '/mcp');
  assert.equal(parsePath('https://example.com/'), '/');
  assert.equal(parsePath('https://example.com/mcp/%2F/'), '/mcp/%2F/');
  assert.equal(parseMCPServiceURL('https://example.com/mcp?').ok, false);
});

test('MCP 上游路径校验接受绝对路径、保留转义并拒绝无效路径', () => {
  for (const path of ['/', '/mcp/%2F/', '/文档/']) assert.equal(isMCPServicePath(path), true);
  for (const path of [
    '',
    'mcp',
    '//mcp.example.com',
    '/mcp?',
    '/mcp#',
    '/mcp/%zz',
    '/mcp/\u0000',
    '/' + 'a'.repeat(1024),
  ])
    assert.equal(isMCPServicePath(path), false, path);
});
