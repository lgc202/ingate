import {
  developmentGateway,
  modelCallBody,
  modelCallPath,
  type ModelEndpointKind,
} from '../domain/curl';

export type ModelTestResult = {
  status: number;
  durationMs: number;
  message: string;
  inputTokens?: number;
  outputTokens?: number;
};

export async function testModelRoute(options: {
  origin: string;
  hostHeader?: string;
  endpoint: ModelEndpointKind;
  model: string;
  prompt: string;
  key: string;
  localDevelopment: boolean;
  signal: AbortSignal;
}): Promise<ModelTestResult> {
  const path = modelCallPath(options.endpoint);
  const headers = new Headers({ 'Content-Type': 'application/json', Accept: 'application/json' });
  if (options.endpoint === 'messages') headers.set('anthropic-version', '2023-06-01');
  if (options.key) {
    headers.set(
      options.endpoint === 'messages' ? 'x-api-key' : 'Authorization',
      options.endpoint === 'messages' ? options.key : `Bearer ${options.key}`,
    );
  }

  const local = options.localDevelopment && options.origin === developmentGateway.origin;
  if (local && options.hostHeader) headers.set(developmentGateway.hostHeader, options.hostHeader);

  const start = performance.now();
  const response = await fetch((local ? developmentGateway.proxyPath : options.origin) + path, {
    method: 'POST',
    body: JSON.stringify(modelCallBody(options.endpoint, options.model, options.prompt)),
    headers,
    credentials: 'omit',
    cache: 'no-store',
    redirect: 'error',
    signal: AbortSignal.any([options.signal, AbortSignal.timeout(30000)]),
  });
  const raw = await readResponse(response);
  const durationMs = Math.round(performance.now() - start);

  return { status: response.status, durationMs, ...parseResponse(raw, response.ok) };
}

async function readResponse(response: Response): Promise<string> {
  // 测试面板只显示一次普通响应，限制浏览器为上游正文分配的内存。
  if (!response.body) return '';
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let size = 0;
  let text = '';
  while (true) {
    const { done, value } = await reader.read();
    if (done) return text + decoder.decode();
    size += value.byteLength;
    if (size > 1024 * 1024) {
      void reader.cancel().catch(() => {});
      throw new Error('响应超过 1 MiB，请缩短提示词或复制 curl 在终端查看。');
    }
    text += decoder.decode(value, { stream: true });
  }
}

function parseResponse(raw: string, ok: boolean) {
  let body: unknown;
  try {
    body = JSON.parse(raw);
  } catch {
    return { message: ok ? '收到的正文不是模型 JSON 响应。' : raw || '网关未返回错误详情。' };
  }

  const data = object(body);
  if (!ok) {
    const message = object(data?.error)?.message;
    return { message: typeof message === 'string' ? message : raw };
  }

  const choices = Array.isArray(data?.choices) ? data.choices : [];
  const chat = object(object(choices[0])?.message)?.content;
  const outputs = Array.isArray(data?.output) ? data.output : [];
  const parts = outputs.flatMap((item: unknown) => {
    const content = object(item)?.content;
    return Array.isArray(content) ? content : [];
  });
  const responses = parts
    .map((part: unknown) => object(part)?.text)
    .filter((text): text is string => typeof text === 'string')
    .join('\n');
  const contentBlocks = Array.isArray(data?.content) ? data.content : [];
  const anthropicText = contentBlocks
    .map((block: unknown) => object(block))
    .filter((block) => block?.type === 'text' && typeof block.text === 'string')
    .map((block) => block!.text as string)
    .join('\n');
  const usage = object(data?.usage);

  return {
    message:
      (typeof chat === 'string' && chat) ||
      responses ||
      anthropicText ||
      JSON.stringify(body, null, 2),
    inputTokens: tokenCount(usage?.input_tokens ?? usage?.prompt_tokens),
    outputTokens: tokenCount(usage?.output_tokens ?? usage?.completion_tokens),
  };
}

function object(value: unknown): Record<string, unknown> | undefined {
  return typeof value === 'object' && value !== null
    ? (value as Record<string, unknown>)
    : undefined;
}

function tokenCount(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : undefined;
}
