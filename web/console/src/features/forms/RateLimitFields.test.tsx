// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import type { RateLimitConfig } from '../../domain/resources';
import { RateLimitFields } from './RateLimitFields';

afterEach(cleanup);

function Harness({
  initial,
  allowTokens,
  onChange,
}: {
  initial?: RateLimitConfig;
  allowTokens?: boolean;
  onChange: (value?: RateLimitConfig) => void;
}) {
  const [value, setValue] = useState<RateLimitConfig | undefined>(initial);
  return (
    <RateLimitFields
      allowTokens={allowTokens}
      rateLimit={value}
      onChange={(next) => {
        setValue(next);
        onChange(next);
      }}
    />
  );
}

it('支持在 AI 模式下同时配置 RPS/RPM 与 TPM/TPD 并保留已有规则名', () => {
  const onChange = vi.fn<(value?: RateLimitConfig) => void>();
  render(
    <Harness
      allowTokens
      initial={{
        failureMode: 'fail_open',
        rules: [
          {
            name: 'custom-rpm',
            metric: 'requests',
            window: 'minute',
            limit: 30,
          },
        ],
      }}
      onChange={onChange}
    />,
  );

  fireEvent.change(screen.getByRole('spinbutton', { name: '每分钟 Token 数（TPM）' }), {
    target: { value: '100000' },
  });
  fireEvent.change(screen.getByRole('spinbutton', { name: '每日 Token 数（TPD）' }), {
    target: { value: '1000000' },
  });

  expect(onChange.mock.lastCall?.[0]).toEqual({
    failureMode: 'fail_open',
    rules: [
      {
        name: 'custom-rpm',
        metric: 'requests',
        window: 'minute',
        limit: 30,
      },
      {
        name: 'tpm',
        metric: 'tokens',
        window: 'minute',
        limit: 100000,
      },
      {
        name: 'tpd',
        metric: 'tokens',
        window: 'day',
        limit: 1000000,
      },
    ],
  });
});

it('未启用 allowTokens 时不展示 Token 配额输入框', () => {
  render(
    <Harness
      initial={{
        failureMode: 'fail_open',
        rules: [
          {
            name: 'rpm',
            metric: 'requests',
            window: 'minute',
            limit: 60,
          },
        ],
      }}
      onChange={vi.fn()}
    />,
  );

  expect(screen.queryByRole('spinbutton', { name: '每分钟 Token 数（TPM）' })).toBeNull();
  expect(screen.queryByRole('spinbutton', { name: '每日 Token 数（TPD）' })).toBeNull();
});
