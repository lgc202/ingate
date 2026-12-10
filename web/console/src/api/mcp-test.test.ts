import assert from 'node:assert/strict';
import { afterEach, onTestFinished, test, vi } from 'vitest';
import { mockFetch } from '../test/mockFetch';
import { createMCPTestClient, mcpProtocolVersion, mcpTestTarget } from './mcp-test';

afterEach(() => vi.unstubAllGlobals());

test('MCP 试调只走同源入口或本机开发代理，保留配置的尾斜杠', () => {
  const local = { baseURL: 'http://127.0.0.1:18088', hostHeader: 'mcp.example.test' };
  const consoleOrigin = 'http://127.0.0.1:5173';
  const development = mcpTestTarget(local, '/mcp/docs/', consoleOrigin, true);
  assert.equal(development?.testURL?.href, consoleOrigin + '/__ingate/mcp-test/mcp/docs/');
  assert.equal(development?.publicURL, local.baseURL + '/mcp/docs/');
  assert.equal(development?.hostHeader, local.hostHeader);
  assert.equal(mcpTestTarget(local, '/mcp/docs/', consoleOrigin, false)?.testURL, undefined);

  const deployed = { baseURL: 'https://mcp.example.test:443' };
  const sameOrigin = 'https://mcp.example.test';
  assert.equal(
    mcpTestTarget(deployed, '/mcp', sameOrigin, false)?.testURL?.href,
    sameOrigin + '/mcp',
  );
  assert.equal(mcpTestTarget(deployed, '/mcp/../other', sameOrigin, false), undefined);
  assert.equal(mcpTestTarget(deployed, '//other.example.test/mcp', sameOrigin, false), undefined);
});

test('官方客户端携带调用密钥发现服务、读取分页工具并区分 SSE 工具错误与 HTTP 成功', async () => {
  const url = new URL('https://mcp.example.test/mcp/docs');
  const tool = { name: 'search_docs', inputSchema: { type: 'object' } };
  const requests: string[] = [];
  mockFetch(async (target: URL, options: RequestInit) => {
    const body = JSON.parse(options.body as string);
    const headers = new Headers(options.headers);
    requests.push(body.method);
    assert.equal(String(target), url.href);
    assert.equal(options.credentials, 'omit');
    assert.equal(options.redirect, 'error');
    assert.equal(headers.get('authorization'), 'Bearer example-caller-key');
    assert.equal(headers.get('mcp-protocol-version'), mcpProtocolVersion);
    assert.equal(headers.get('mcp-method'), body.method);
    assert.equal(body.params._meta['io.modelcontextprotocol/protocolVersion'], mcpProtocolVersion);

    if (body.method === 'server/discover') {
      return Response.json({
        jsonrpc: '2.0',
        id: body.id,
        result: {
          resultType: 'complete',
          supportedVersions: [mcpProtocolVersion],
          capabilities: { tools: {} },
        },
      });
    }
    if (body.method === 'tools/list') {
      const page =
        body.params.cursor === 'next' ? { tools: [tool] } : { tools: [], nextCursor: 'next' };
      return Response.json({
        jsonrpc: '2.0',
        id: body.id,
        result: { resultType: 'complete', ttlMs: 0, cacheScope: 'private', ...page },
      });
    }

    assert.equal(body.method, 'tools/call');
    assert.equal(headers.get('mcp-name'), tool.name);
    assert.deepEqual(body.params.arguments, { query: '部署' });
    const reply = {
      jsonrpc: '2.0',
      id: body.id,
      result: {
        resultType: 'complete',
        content: [{ type: 'text', text: '文档不可用' }],
        isError: true,
      },
    };
    return new Response('event: message\ndata: ' + JSON.stringify(reply) + '\n\n', {
      headers: { 'content-type': 'text/event-stream', 'x-request-id': 'request-1' },
    });
  });

  const client = await createMCPTestClient(url, undefined, 'example-caller-key');
  onTestFinished(() => client.close());
  const { signal } = new AbortController();
  const tools = await client.listTools(signal);
  assert.deepEqual(
    tools.map(({ name }) => name),
    [tool.name],
  );
  const trial = await client.callTool(tool.name, { query: '部署' }, signal);

  assert.deepEqual(requests, ['server/discover', 'tools/list', 'tools/list', 'tools/call']);
  assert.equal(trial.status, 200);
  assert.equal(trial.requestID, 'request-1');
  assert.equal(trial.result?.isError, true);
  assert.equal(trial.error, '');
});

test('撤销连接测试时中断尚未完成的服务发现', { timeout: 2000 }, async () => {
  const started = Promise.withResolvers<AbortSignal>();
  mockFetch(async (_target: URL, { signal }: RequestInit) => {
    assert.ok(signal);
    started.resolve(signal);

    return new Promise<Response>((_resolve, reject) => {
      signal.addEventListener('abort', () => reject(signal.reason), { once: true });
    });
  });

  const client = await createMCPTestClient(new URL('https://mcp.example.test/mcp'));
  onTestFinished(() => client.close());
  const controller = new AbortController();
  const listing = client.listTools(controller.signal);
  const fetchSignal = await started.promise;
  controller.abort();

  await assert.rejects(listing, { name: 'AbortError' });
  assert.equal(fetchSignal.aborted, true);
});

test('聚合路由列出带前缀的同名工具，并用暴露名称试调指定工具', async () => {
  const names = ['github__search', 'docs__search'];
  const requests: string[] = [];
  mockFetch(async (_target: URL, options: RequestInit) => {
    const request = JSON.parse(options.body as string);
    requests.push(request.method);
    let result;
    switch (request.method) {
      case 'server/discover':
        result = {
          resultType: 'complete',
          supportedVersions: [mcpProtocolVersion],
          capabilities: { tools: {} },
          cacheScope: 'private',
          ttlMs: 0,
          _meta: { 'io.modelcontextprotocol/serverInfo': { name: 'mcp-tools' } },
        };
        break;
      case 'tools/list':
        assert.equal(request.params.cursor, undefined);
        result = {
          resultType: 'complete',
          cacheScope: 'private',
          ttlMs: 0,
          tools: names.map((name) => ({ name, inputSchema: { type: 'object' } })),
        };
        break;
      case 'tools/call':
        assert.equal(new Headers(options.headers).get('mcp-name'), names[1]);
        assert.equal(request.params.name, names[1]);
        result = { resultType: 'complete', content: [{ type: 'text', text: 'docs' }] };
        break;
      default:
        assert.fail(`收到意外方法 ${request.method}`);
    }
    return Response.json({ jsonrpc: '2.0', id: request.id, result });
  });

  const client = await createMCPTestClient(new URL('https://mcp.example.test/mcp'));
  onTestFinished(() => client.close());
  const { signal } = new AbortController();
  const tools = await client.listTools(signal);
  const trial = await client.callTool(tools[1].name, {}, signal);

  assert.deepEqual(
    tools.map(({ name }) => name),
    names,
  );
  assert.deepEqual(trial.result?.content, [{ type: 'text', text: 'docs' }]);
  assert.deepEqual(requests, ['server/discover', 'tools/list', 'tools/call']);
});
