import { afterEach, expect, it, vi } from 'vitest';
import { createQueryClient } from '../app/queryClient';
import { mockFetch } from '../test/mockFetch';
import { resourceDetailQuery, resourceKey } from './resourceQueries';
import { consumerNameQuery } from './securityQueries';

const client = createQueryClient();

afterEach(() => {
  client.clear();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

function backend(namespace: string, displayName: string) {
  return Response.json({ backend: { namespace, name: 'api', version: '1', displayName } });
}

it('deduplicates pending lookups and invalidates only the changed collection', async () => {
  vi.useFakeTimers();
  const response = Promise.withResolvers<Response>();
  const fetch = mockFetch((url: string) =>
    backend(url.includes('/team-b/') ? 'team-b' : 'team-a', 'New'),
  ).mockReturnValueOnce(response.promise);
  const teamA = resourceDetailQuery('team-a', 'backends', 'api');
  const teamB = resourceDetailQuery('team-b', 'backends', 'api');

  const first = client.fetchQuery(teamA);
  const second = client.fetchQuery(teamA);
  expect(fetch).toHaveBeenCalledTimes(1);

  response.resolve(backend('team-a', 'Old'));
  await expect(first).resolves.toMatchObject({ displayName: 'Old' });
  await expect(second).resolves.toMatchObject({ displayName: 'Old' });
  await expect(client.fetchQuery(teamB)).resolves.toMatchObject({ namespace: 'team-b' });
  await expect(client.fetchQuery(teamA)).resolves.toMatchObject({ displayName: 'Old' });
  expect(fetch).toHaveBeenCalledTimes(2);

  await client.invalidateQueries({ queryKey: resourceKey('team-a', 'backends') });

  await expect(client.fetchQuery(teamA)).resolves.toMatchObject({ displayName: 'New' });
  await expect(client.fetchQuery(teamB)).resolves.toMatchObject({ namespace: 'team-b' });
  expect(fetch).toHaveBeenCalledTimes(3);

  vi.advanceTimersByTime(30_001);
  await expect(client.fetchQuery(teamA)).resolves.toMatchObject({ displayName: 'New' });
  expect(fetch).toHaveBeenCalledTimes(4);
});

it('can retry a transient lookup and caches missing historical consumers', async () => {
  const fetch = mockFetch(() => new Response(null, { status: 404 })).mockReturnValueOnce(
    new Response(null, { status: 503 }),
  );
  const options = consumerNameQuery('team-a', 'deleted');

  await expect(client.fetchQuery(options)).rejects.toMatchObject({ status: 503 });
  await expect(client.fetchQuery(options)).resolves.toBe('历史调用方');
  await expect(client.fetchQuery(options)).resolves.toBe('历史调用方');
  expect(fetch).toHaveBeenCalledTimes(2);
});
