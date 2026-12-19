export class APIError extends Error {
  readonly status: number;
  readonly reason: string;
  readonly metadata?: Record<string, string>;

  constructor(status: number, reason: string, message: string, metadata?: Record<string, string>) {
    super(message);
    this.name = 'APIError';
    this.status = status;
    this.reason = reason;
    this.metadata = metadata;
  }
}

const RESOURCE_LABELS: Record<string, string> = {
  namespace: '命名空间',
  gateway: '网关',
  backend: '后端资源',
  httproute: '路由',
  aibackend: '模型服务',
  modelroute: '模型路由',
  mcpbackend: 'MCP 服务',
  mcproute: 'MCP 路由',
  credential: '凭据',
  consumer: '调用方',
  consumerkey: '调用密钥',
  accountrule: '账号识别规则',
  apiasset: 'API 资产',
  accountprofile: '账号画像',
  modelpricing: '模型定价',
  budgetpolicy: '预算策略',
  budgetledger: '费用账本',
};

const REASON_MESSAGES: Record<string, string> = {
  AUTH_INVALID_CREDENTIALS: '用户名或密码错误。',
  AUTH_SESSION_REQUIRED: '会话已过期，请重新登录。',
  AUTH_UNAVAILABLE: '认证服务暂时不可用，请稍后重试。',
  AUTH_BROWSER_ORIGIN: '浏览器请求来源不被允许。',
  CURRENT_PASSWORD_INVALID: '当前密码错误。',
  PASSWORD_UNCHANGED: '新密码不能与当前密码相同。',
  ACCESS_LOG_UNAVAILABLE: '访问日志查询未配置。',
  AI_BACKEND_DISCOVERY_UNAVAILABLE: '模型服务未绑定可用的网络后端或节点，无法拉取上游模型列表。',
  AI_BACKEND_DISCOVERY_AUTH_FAILED: '上游鉴权失败，请检查模型服务绑定的上游 API Key。',
  AI_BACKEND_DISCOVERY_FAILED:
    '拉取上游模型列表失败，请确认上游服务支持 OpenAI /models 接口且网络可达。',
  MCP_BACKEND_DISCOVERY_UNAVAILABLE: 'MCP 服务缺少可用的网络后端，无法加载工具目录。',
  MCP_BACKEND_DISCOVERY_CREDENTIAL_UNAVAILABLE: 'MCP 服务绑定的上游凭据不可用，无法加载工具目录。',
  MCP_BACKEND_DISCOVERY_FAILED: '无法加载工具目录，请检查目标服务和上游 MCP 路径。',
  PAYLOAD_TOO_LARGE: '请求体超出大小限制。',
  FORBIDDEN: '无权执行该操作。',
  SERVICE_UNAVAILABLE: '服务暂时不可用，请稍后重试。',
  DEADLINE_EXCEEDED: '请求处理超时，请稍后重试。',
  REQUEST_CANCELED: '请求已取消。',
  INTERNAL_SERVER_ERROR: '服务器内部错误，请稍后重试。',
};

export async function request<T>(
  path: string,
  {
    notifyUnauthorized = true,
    mutating,
    ...options
  }: RequestInit & { notifyUnauthorized?: boolean; mutating?: boolean } = {},
): Promise<T> {
  const headers = new Headers(options.headers);
  headers.set('Accept', 'application/json');
  headers.set('X-Ingate-Browser', '1');
  if (options.body) headers.set('Content-Type', 'application/json');
  let response: Response;
  let text: string;
  try {
    response = await fetch('/api/admin/v1' + path, {
      ...options,
      // 只使用同源 Cookie；不接收、存储、拼装 Bearer Token。
      credentials: 'same-origin',
      signal: options.signal
        ? AbortSignal.any([options.signal, AbortSignal.timeout(15000)])
        : AbortSignal.timeout(15000),
      headers,
    });
    text = await response.text();
  } catch (cause) {
    if (options.signal?.aborted) throw cause;
    const isWrite = mutating ?? Boolean(options.body || options.method === 'DELETE');
    throw new APIError(
      0,
      'NETWORK_ERROR',
      isWrite
        ? '未能确认写入结果，请刷新查询后再决定是否重试，避免重复提交。'
        : '无法连接管理 API 或请求超时，请检查服务和同源代理。',
    );
  }
  if (response.status === 401 && notifyUnauthorized && typeof window !== 'undefined') {
    window.dispatchEvent(new Event('ingate:unauthorized'));
  }

  let body: unknown;
  try {
    body = response.status === 204 || !text ? {} : JSON.parse(text);
  } catch {
    throw new APIError(
      response.status,
      'INVALID_RESPONSE',
      '管理 API 未返回有效 JSON，请检查同源代理配置。',
    );
  }

  if (!response.ok) {
    const error = body as {
      reason?: string;
      message?: string;
      metadata?: Record<string, string>;
    } | null;
    throw new APIError(
      response.status,
      error?.reason ?? 'REQUEST_FAILED',
      error?.message ?? `请求失败（${response.status}）`,
      error?.metadata,
    );
  }

  return body as T;
}

export function errorMessage(error: unknown): string {
  if (!(error instanceof APIError)) {
    return error instanceof Error ? error.message : '操作失败，请重试。';
  }

  const label = RESOURCE_LABELS[error.metadata?.resource ?? ''] ?? '资源';
  switch (error.reason) {
    case 'NOT_FOUND':
      return `${label}不存在。`;
    case 'ALREADY_EXISTS':
      return `${label}已存在。`;
    case 'CONFLICT':
      return `${label}版本已变化，请刷新后重新编辑；不会自动覆盖其他人的修改。`;
    case 'IN_USE':
    case 'CREDENTIAL_IN_USE':
      return error.message || `${label}正在被其他资源引用，无法删除。`;
    case 'INVALID_ARGUMENT':
      return `${label}参数不合法。`;
  }

  if (REASON_MESSAGES[error.reason]) {
    return REASON_MESSAGES[error.reason];
  }
  if (error.status === 401) {
    return '会话已过期，请重新登录。';
  }
  if (error.status === 409 && error.reason.endsWith('_CONFLICT')) {
    return '资源版本已变化，请刷新后重新编辑；不会自动覆盖其他人的修改。';
  }

  return error.message || '操作失败，请重试。';
}
