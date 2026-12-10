import { vi } from 'vitest';

export function mockFetch<T extends string | URL>(
  respond: (input: T, options: RequestInit) => Response | Promise<Response>,
) {
  const fetch = vi.fn(respond);
  vi.stubGlobal('fetch', fetch);
  return fetch;
}
