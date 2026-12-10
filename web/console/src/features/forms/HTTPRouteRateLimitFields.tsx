import { ArrowDown, ArrowUp, Plus, Trash2 } from 'lucide-react';
import { Field, Section } from '../../components/ui';
import {
  rateLimitFailureModes,
  rateLimitWindows,
  type HTTPRateLimitRule,
  type HTTPRouteRateLimit,
  type RateLimitFailureMode,
  type RateLimitWindow,
} from '../../domain/resources';
import { useRowKeys } from './rowKeys';

const windows = Object.keys(rateLimitWindows) as RateLimitWindow[];
const failOpen = 'RATE_LIMIT_FAILURE_MODE_FAIL_OPEN';
const maxLimit = 1_000_000_000_000;

function newRule(window: RateLimitWindow): HTTPRateLimitRule {
  return { name: '', metric: 'RATE_LIMIT_METRIC_REQUESTS', window, limit: '100' };
}

export function HTTPRouteRateLimitFields({
  rateLimit,
  onChange,
}: {
  rateLimit?: HTTPRouteRateLimit | null;
  onChange: (rateLimit?: HTTPRouteRateLimit) => void;
}) {
  const { keyFor, replace } = useRowKeys();
  const rules = rateLimit?.rules ?? [];
  const failureMode = rateLimit?.failureMode ?? failOpen;
  const unusedWindow = windows.find((window) => !rules.some((rule) => rule.window === window));
  const saveRules = (rules: HTTPRateLimitRule[]) => onChange({ failureMode, rules });
  const update = (rule: HTTPRateLimitRule, change: Partial<HTTPRateLimitRule>) =>
    saveRules(rules.map((item) => (item === rule ? replace(item, { ...item, ...change }) : item)));
  const move = (index: number, direction: number) => {
    const next = [...rules];
    [next[index], next[index + direction]] = [next[index + direction], next[index]];
    saveRules(next);
  };

  return (
    <Section
      title="请求限流"
      action={
        <label className="inline-actions">
          <input
            type="checkbox"
            checked={Boolean(rateLimit)}
            onChange={(event) =>
              onChange(
                event.target.checked
                  ? { failureMode: failOpen, rules: [newRule('RATE_LIMIT_WINDOW_SECOND')] }
                  : undefined,
              )
            }
          />
          启用请求限流
        </label>
      }
    >
      {rateLimit && (
        <>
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
          {rules.map((rule, index) => (
            <div className="listener" key={keyFor(rule)}>
              <header>
                <span>限流规则 {index + 1}</span>
                <div className="inline-actions">
                  <button
                    className="icon-button"
                    type="button"
                    aria-label={`上移限流规则 ${index + 1}`}
                    disabled={index === 0}
                    onClick={() => move(index, -1)}
                  >
                    <ArrowUp />
                  </button>
                  <button
                    className="icon-button"
                    type="button"
                    aria-label={`下移限流规则 ${index + 1}`}
                    disabled={index === rules.length - 1}
                    onClick={() => move(index, 1)}
                  >
                    <ArrowDown />
                  </button>
                  <button
                    className="icon-button"
                    type="button"
                    aria-label={`删除限流规则 ${index + 1}`}
                    disabled={rules.length <= 1}
                    onClick={() => saveRules(rules.filter((item) => item !== rule))}
                  >
                    <Trash2 />
                  </button>
                </div>
              </header>
              <div className="listener-grid">
                <Field label="规则名称">
                  <input
                    aria-label={`限流规则名称 ${index + 1}`}
                    required
                    maxLength={32}
                    pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?"
                    value={rule.name}
                    onChange={(event) => update(rule, { name: event.target.value })}
                  />
                </Field>
                <Field label="请求上限">
                  <input
                    aria-label={`请求上限 ${index + 1}`}
                    type="number"
                    required
                    min={1}
                    max={maxLimit}
                    step={1}
                    value={rule.limit}
                    onChange={(event) => {
                      const value = event.target.valueAsNumber;
                      update(rule, { limit: Number.isNaN(value) ? '' : String(value) });
                    }}
                  />
                </Field>
                <Field label="窗口">
                  <select
                    aria-label={`限流窗口 ${index + 1}`}
                    value={rule.window}
                    onChange={(event) =>
                      update(rule, { window: event.target.value as RateLimitWindow })
                    }
                  >
                    {windows.map((window) => (
                      <option
                        key={window}
                        value={window}
                        disabled={window !== rule.window && window !== unusedWindow}
                      >
                        {rateLimitWindows[window]}
                      </option>
                    ))}
                  </select>
                </Field>
              </div>
            </div>
          ))}
          <button
            type="button"
            className="button"
            disabled={!unusedWindow}
            onClick={() => {
              if (unusedWindow) saveRules([...rules, newRule(unusedWindow)]);
            }}
          >
            <Plus /> 添加限流规则
          </button>
        </>
      )}
    </Section>
  );
}
