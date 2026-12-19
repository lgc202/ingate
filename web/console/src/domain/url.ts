import type { Endpoint, UpstreamTLS } from './resources';

export interface NetworkConfig {
  endpoints?: Endpoint[];
  tls?: UpstreamTLS | null;
}

type ParsedBaseURL =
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
  if (!trimmed) return { ok: false, error: '请输入完整的服务地址，例如 https://api.deepseek.com' };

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
  if (trimmed.includes('?') || trimmed.includes('#')) {
    return { ok: false, error: '服务地址不要包含查询参数（?）或锚点（#）。' };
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

// MCP 的路径必须保留原始转义和尾斜杠。地址未填写路径时使用 /mcp。
export function parseMCPServiceURL(raw: string): ParsedBaseURL {
  const parsed = parseBaseURL(raw);
  if (!parsed.ok) return parsed;

  const match = /^https?:\/\/[^/\\]+(\/.*)?$/i.exec(raw.trim());
  if (!match) return { ok: false, error: '请输入包含 http:// 或 https:// 的完整服务地址。' };

  return { ...parsed, prefix: match[1] ?? '/mcp' };
}

export function isMCPServicePath(path: string): boolean {
  return (
    path.startsWith('/') &&
    !/^\/\/[^/]/.test(path) &&
    !/[?#\x00-\x1f\x7f]/.test(path) &&
    !/%(?![0-9a-f]{2})/i.test(path) &&
    [...path].length <= 1024
  );
}

export function applyBaseURLToNetwork<T extends NetworkConfig>(
  parsed: Extract<ParsedBaseURL, { ok: true }>,
  current: T,
): T {
  const existingWeight = current.endpoints?.[0]?.weight || 1;
  return {
    ...current,
    endpoints: [{ address: parsed.address, port: parsed.port, weight: existingWeight }],
    tls: parsed.tls
      ? {
          ...(current.tls ?? {}),
          sni: parsed.sni,
        }
      : null,
  };
}

export function formatBaseURL(network: NetworkConfig | null | undefined, prefix?: string): string {
  const first: Endpoint | undefined = network?.endpoints?.[0];
  if (!first?.address) return '';

  const tls = Boolean(network?.tls);
  const scheme = tls ? 'https://' : 'http://';
  const host = first.address.includes(':') ? `[${first.address}]` : first.address;
  const defaultPort = tls ? 443 : 80;
  const portPart = first.port && first.port !== defaultPort ? `:${first.port}` : '';
  const pathPart = prefix ? (prefix === '/' ? '' : prefix) : '';

  return `${scheme}${host}${portPart}${pathPart}`;
}

export function describeUpstreamTLS(tls?: UpstreamTLS | null): string {
  if (!tls) return 'HTTP';
  if (tls.insecureSkipVerify) return 'HTTPS · 跳过校验';
  if (tls.caCredential) return `HTTPS · 自定义 CA (${tls.caCredential})`;
  return 'HTTPS · 系统 CA';
}

export function needsAdvancedNetwork(network: NetworkConfig | undefined): boolean {
  if (!network) return false;
  const endpoints = network.endpoints ?? [];
  if (endpoints.length > 1) return true;
  if (network.tls?.caCredential || network.tls?.insecureSkipVerify) return true;
  if (endpoints.length === 1 && network.tls?.sni && network.tls.sni !== endpoints[0].address) {
    return true;
  }
  return false;
}
