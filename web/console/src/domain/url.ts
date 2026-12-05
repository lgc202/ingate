import type { Backend, Endpoint, Spec } from './resources.ts';

export type ParsedBaseURL =
  | {
      ok: true;
      tls: boolean;
      address: string;
      port: number;
      sni: string;
      prefix: string;
    }
  | {
      ok: false;
      error: string;
    };

export function parseBaseURL(raw: string): ParsedBaseURL {
  const trimmed = raw.trim();
  if (!trimmed) return { ok: false, error: '请输入完整的上游地址，例如 https://api.deepseek.com' };

  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return {
      ok: false,
      error: '地址格式无效，请包含 http:// 或 https://，例如 https://api.deepseek.com',
    };
  }

  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return { ok: false, error: '仅支持 http:// 或 https:// 协议。' };
  }
  if (parsed.username || parsed.password) {
    return { ok: false, error: '地址中不要包含用户名或密码，请使用 API Key 凭据配置。' };
  }
  if (parsed.search || parsed.hash) {
    return { ok: false, error: '上游地址不要包含查询参数（?）或锚点（#）。' };
  }
  if (!parsed.hostname) {
    return { ok: false, error: '缺少主机名或 IP 地址。' };
  }

  const tls = parsed.protocol === 'https:';
  const port = parsed.port ? Number(parsed.port) : tls ? 443 : 80;
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    return { ok: false, error: '端口必须在 1 到 65535 之间。' };
  }

  const address =
    parsed.hostname.startsWith('[') && parsed.hostname.endsWith(']')
      ? parsed.hostname.slice(1, -1)
      : parsed.hostname;
  const rawPath = parsed.pathname || '/';
  const normalizedPath = rawPath.length > 1 ? rawPath.replace(/\/+$/, '') : '/';

  return {
    ok: true,
    tls,
    address,
    port,
    sni: tls ? address : '',
    prefix: normalizedPath || '/',
  };
}

export function applyBaseURLToBackend(
  parsed: Extract<ParsedBaseURL, { ok: true }>,
  current?: Spec<Backend>,
): Spec<Backend> {
  const existingWeight = current?.endpoints?.[0]?.weight || 1;
  return {
    displayName: current?.displayName ?? '',
    endpoints: [{ address: parsed.address, port: parsed.port, weight: existingWeight }],
    tls: parsed.tls
      ? {
          sni: parsed.sni,
          wellKnownCaCertificates: 'System',
        }
      : null,
  };
}

export function formatBaseURL(
  backend: Pick<Backend, 'endpoints' | 'tls'> | null | undefined,
  prefix?: string,
): string {
  const first: Endpoint | undefined = backend?.endpoints?.[0];
  if (!first?.address) return '';

  const tls = Boolean(backend?.tls);
  const scheme = tls ? 'https://' : 'http://';
  const host = first.address.includes(':') ? `[${first.address}]` : first.address;
  const defaultPort = tls ? 443 : 80;
  const portPart = first.port && first.port !== defaultPort ? `:${first.port}` : '';
  const pathPart = prefix ? (prefix === '/' ? '' : prefix) : '';

  return `${scheme}${host}${portPart}${pathPart}`;
}

export function needsAdvancedBackend(
  backend: Pick<Backend, 'endpoints' | 'tls'> | undefined,
): boolean {
  if (!backend) return false;
  const endpoints = backend.endpoints ?? [];
  if (endpoints.length > 1) return true;
  if (endpoints.length === 1 && backend.tls?.sni && backend.tls.sni !== endpoints[0].address) {
    return true;
  }
  return false;
}
