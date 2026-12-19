// @vitest-environment jsdom

import { useState } from 'react';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it } from 'vitest';
import type { Backend, Spec } from '../../domain/resources';
import { BackendFields } from './ServiceFields';

afterEach(cleanup);

function Wrapper({ initial }: { initial: Spec<Backend> }) {
  const [value, setValue] = useState(initial);
  return <BackendFields value={value} onChange={setValue} />;
}

it('marks invalid URLs as custom-invalid and clears stale URL when returning from advanced mode', () => {
  render(
    <Wrapper
      initial={{
        displayName: 'API',
        endpoints: [{ address: '10.0.0.1', port: 8080, weight: 1 }],
      }}
    />,
  );
  const urlInput = screen.getByRole<HTMLInputElement>('textbox', { name: '服务地址 URL' });
  expect(urlInput.value).toBe('http://10.0.0.1:8080');
  expect(urlInput.checkValidity()).toBe(true);

  fireEvent.change(urlInput, { target: { value: 'ftp://bad.example' } });
  expect(urlInput.checkValidity()).toBe(false);

  fireEvent.change(urlInput, { target: { value: 'http://api.example.com:8080' } });
  expect(urlInput.checkValidity()).toBe(true);

  fireEvent.click(screen.getByRole('button', { name: '高级连接（多节点 / SNI / 自定义 CA）' }));
  fireEvent.change(screen.getByRole('textbox', { name: '服务地址 1' }), {
    target: { value: '' },
  });
  fireEvent.click(screen.getByRole('button', { name: '切回单地址（URL）' }));

  const returnedInput = screen.getByRole<HTMLInputElement>('textbox', { name: '服务地址 URL' });
  expect(returnedInput.value).toBe('');
});
