import { Field, Section } from '../../components/ui';
import {
  rateLimitFailureModes,
  type RateLimitConfig,
  type RateLimitFailureMode,
  type RateLimitMetric,
  type RateLimitRule,
  type RateLimitWindow,
} from '../../domain/resources';

const failOpen: RateLimitFailureMode = 'RATE_LIMIT_FAILURE_MODE_FAIL_OPEN';
const maxLimit = 1_000_000_000_000;

interface LimitSlot {
  defaultName: string;
  label: string;
  metric: RateLimitMetric;
  window: RateLimitWindow;
  placeholder: string;
}

const requestSlots: LimitSlot[] = [
  {
    defaultName: 'rps',
    label: '每秒请求数（RPS）',
    metric: 'RATE_LIMIT_METRIC_REQUESTS',
    window: 'RATE_LIMIT_WINDOW_SECOND',
    placeholder: '不限制',
  },
  {
    defaultName: 'rpm',
    label: '每分钟请求数（RPM）',
    metric: 'RATE_LIMIT_METRIC_REQUESTS',
    window: 'RATE_LIMIT_WINDOW_MINUTE',
    placeholder: '不限制',
  },
];

const tokenSlots: LimitSlot[] = [
  {
    defaultName: 'tpm',
    label: '每分钟 Token 数（TPM）',
    metric: 'RATE_LIMIT_METRIC_TOKENS',
    window: 'RATE_LIMIT_WINDOW_MINUTE',
    placeholder: '不限制',
  },
  {
    defaultName: 'tpd',
    label: '每日 Token 数（TPD）',
    metric: 'RATE_LIMIT_METRIC_TOKENS',
    window: 'RATE_LIMIT_WINDOW_DAY',
    placeholder: '不限制',
  },
];

function findRule(rules: RateLimitRule[], slot: LimitSlot): RateLimitRule | undefined {
  return rules.find((rule) => rule.metric === slot.metric && rule.window === slot.window);
}

function defaultEnabledConfig(): RateLimitConfig {
  return {
    failureMode: failOpen,
    rules: [
      {
        name: 'rpm',
        metric: 'RATE_LIMIT_METRIC_REQUESTS',
        window: 'RATE_LIMIT_WINDOW_MINUTE',
        limit: '60',
      },
    ],
  };
}

export function RateLimitFields({
  rateLimit,
  allowTokens = false,
  onChange,
}: {
  rateLimit?: RateLimitConfig | null;
  allowTokens?: boolean;
  onChange: (rateLimit?: RateLimitConfig) => void;
}) {
  const rules = rateLimit?.rules ?? [];
  const failureMode = rateLimit?.failureMode ?? failOpen;
  const activeSlots = allowTokens ? [...requestSlots, ...tokenSlots] : requestSlots;
  const emptyRules = Boolean(rateLimit) && rules.length === 0;

  const updateSlot = (slot: LimitSlot, rawValue: string) => {
    const trimmed = rawValue.trim();
    const existingByKey = new Map(
      rules.map((rule) => [`${rule.metric}:${rule.window}`, rule] as const),
    );
    const nextRules: RateLimitRule[] = [];
    for (const candidate of activeSlots) {
      const current = existingByKey.get(`${candidate.metric}:${candidate.window}`);
      if (candidate === slot) {
        if (trimmed) {
          nextRules.push({
            name: current?.name || candidate.defaultName,
            metric: candidate.metric,
            window: candidate.window,
            limit: trimmed,
          });
        }
      } else if (current) {
        nextRules.push(current);
      }
    }

    onChange({ failureMode, rules: nextRules });
  };

  const renderSlot = (slot: LimitSlot, requireWhenEmpty = false) => {
    const rule = findRule(rules, slot);
    return (
      <Field key={slot.defaultName} label={slot.label}>
        <input
          aria-label={slot.label}
          type="number"
          min={1}
          max={maxLimit}
          step={1}
          required={requireWhenEmpty && emptyRules}
          placeholder={slot.placeholder}
          value={rule?.limit ?? ''}
          onChange={(event) => {
            const raw = event.target.value;
            if (!raw.trim()) {
              updateSlot(slot, '');
              return;
            }
            const value = event.target.valueAsNumber;
            updateSlot(slot, Number.isNaN(value) ? raw : String(value));
          }}
        />
      </Field>
    );
  };

  return (
    <Section
      title={allowTokens ? '限流与配额' : '请求限流'}
      action={
        <label className="inline-actions">
          <input
            type="checkbox"
            checked={Boolean(rateLimit)}
            onChange={(event) =>
              onChange(event.target.checked ? defaultEnabledConfig() : undefined)
            }
          />
          {allowTokens ? '启用限流与配额' : '启用请求限流'}
        </label>
      }
    >
      {rateLimit && (
        <>
          <div className="grid-two">
            {renderSlot(requestSlots[0])}
            {renderSlot(requestSlots[1], true)}
          </div>
          {allowTokens && (
            <div className="grid-two" style={{ marginTop: 14 }}>
              {renderSlot(tokenSlots[0])}
              {renderSlot(tokenSlots[1])}
            </div>
          )}
          {emptyRules && (
            <p className="muted" role="status" style={{ marginTop: 8, marginBottom: 0 }}>
              请至少填写一项限流或配额阈值。
            </p>
          )}
          <div style={{ marginTop: 14 }}>
            <Field label="限流服务不可用时">
              <select
                aria-label="限流服务不可用时"
                value={failureMode}
                onChange={(event) =>
                  onChange({ rules, failureMode: event.target.value as RateLimitFailureMode })
                }
              >
                {Object.entries(rateLimitFailureModes).map(([value, label]) => (
                  <option key={value} value={value}>
                    {label}
                  </option>
                ))}
              </select>
            </Field>
          </div>
        </>
      )}
    </Section>
  );
}
