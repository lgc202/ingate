// @vitest-environment jsdom

import { cleanup, fireEvent, screen } from '@testing-library/react';
import { MemoryRouter, useLocation } from 'react-router-dom';
import { afterEach, expect, it, vi } from 'vitest';
import { mockFetch } from '../test/mockFetch';
import { renderWithQueries } from '../test/renderWithQueries';
import { NamespaceSwitcher } from './NamespaceSwitcher';

afterEach(() => {
  cleanup();
  localStorage.clear();
  vi.unstubAllGlobals();
});

function LocationProbe() {
  const location = useLocation();
  return <output data-testid="location-search">{location.search}</output>;
}

it('clears namespace-scoped filters including access-log params while preserving page tab', async () => {
  mockFetch((url) => {
    const parsed = new URL(url, 'https://example.test');
    if (parsed.searchParams.get('pageToken') === 'page-2') {
      return Response.json({ namespaces: [{ name: 'team-b' }] });
    }
    return Response.json({ namespaces: [{ name: 'team-a' }], nextPageToken: 'page-2' });
  });

  renderWithQueries(
    <MemoryRouter
      initialEntries={[
        '/observability/requests?namespace=team-a&kind=mcp-routes&mcpOnly=true&mcpMethod=tools%2Fcall&mcpName=search&statusCode=500&startTime=2026-01-01T00:00:00Z&consumerName=caller',
      ]}
    >
      <NamespaceSwitcher namespace="team-a" />
      <LocationProbe />
    </MemoryRouter>,
  );

  fireEvent.click(await screen.findByRole('option', { name: 'team-b' }));

  const next = new URLSearchParams(screen.getByTestId('location-search').textContent ?? '');
  expect(next.get('namespace')).toBe('team-b');
  expect(next.get('kind')).toBe('mcp-routes');
  expect(next.has('mcpOnly')).toBe(false);
  expect(next.has('mcpMethod')).toBe(false);
  expect(next.has('mcpName')).toBe(false);
  expect(next.has('statusCode')).toBe(false);
  expect(next.has('startTime')).toBe(false);
  expect(next.has('consumerName')).toBe(false);
});

it('resets consumer-keys view back to consumers when switching namespaces', async () => {
  mockFetch(() => Response.json({ namespaces: [{ name: 'team-a' }, { name: 'team-b' }] }));

  renderWithQueries(
    <MemoryRouter
      initialEntries={['/credentials?namespace=team-a&view=consumer-keys&consumerName=caller']}
    >
      <NamespaceSwitcher namespace="team-a" />
      <LocationProbe />
    </MemoryRouter>,
  );

  fireEvent.click(await screen.findByRole('option', { name: 'team-b' }));

  const next = new URLSearchParams(screen.getByTestId('location-search').textContent ?? '');
  expect(next.get('namespace')).toBe('team-b');
  expect(next.get('view')).toBe('consumers');
  expect(next.has('consumerName')).toBe(false);
});
