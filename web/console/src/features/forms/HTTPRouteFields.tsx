import type { Dispatch, SetStateAction } from 'react';
import { RateLimitFields } from './RateLimitFields';
import { useRowKeys } from './rowKeys';
import { Plus, Trash2, ArrowUp, ArrowDown } from 'lucide-react';
import { Field, Section } from '../../components/ui';
import { ResourcePicker, type CreateResource } from '../../components/ResourcePicker';
import { ParentsFields } from './ParentsFields';
import type { HTTPMatch, HTTPRoute, HTTPRule, HTTPTarget, Spec } from '../../domain/resources';

export function HTTPRouteFields({
  namespace,
  value,
  onChange,
  onCreate,
}: {
  namespace: string;
  value: Spec<HTTPRoute>;
  onChange: Dispatch<SetStateAction<Spec<HTTPRoute>>>;
  onCreate?: CreateResource;
}) {
  const { keyFor, replace } = useRowKeys();
  const rules = value.rules ?? [];
  const update = (index: number, rule: HTTPRule) =>
    onChange((current) => ({
      ...current,
      rules: (current.rules ?? []).map((item, position) =>
        position === index ? replace(item, rule) : item,
      ),
    }));
  const move = (index: number, direction: number) => {
    onChange((current) => {
      const next = [...(current.rules ?? [])];
      [next[index], next[index + direction]] = [next[index + direction], next[index]];
      return { ...current, rules: next };
    });
  };

  return (
    <>
      <ParentsFields
        onCreate={onCreate}
        namespace={namespace}
        parents={value.gatewayRefs ?? []}
        onChange={(nextParents) =>
          onChange((current) => ({
            ...current,
            gatewayRefs:
              typeof nextParents === 'function'
                ? nextParents(current.gatewayRefs ?? [])
                : nextParents,
          }))
        }
      />
      {rules.map((rule, index) => {
        const targets: HTTPTarget[] = rule.targets?.length
          ? rule.targets
          : [{ backend: '', weight: 1 }];

        return (
          <Section
            key={keyFor(rule)}
            title={`规则 ${index + 1}`}
            action={
              <div className="inline-actions">
                <button
                  type="button"
                  className="icon-button"
                  aria-label={`上移规则 ${index + 1}`}
                  disabled={index === 0}
                  onClick={() => move(index, -1)}
                >
                  <ArrowUp />
                </button>
                <button
                  type="button"
                  className="icon-button"
                  aria-label={`下移规则 ${index + 1}`}
                  disabled={index === rules.length - 1}
                  onClick={() => move(index, 1)}
                >
                  <ArrowDown />
                </button>
                <button
                  type="button"
                  className="icon-button"
                  aria-label={`删除规则 ${index + 1}`}
                  disabled={rules.length <= 1}
                  onClick={() =>
                    onChange((current) => ({
                      ...current,
                      rules: (current.rules ?? []).filter((_, position) => position !== index),
                    }))
                  }
                >
                  <Trash2 />
                </button>
              </div>
            }
          >
            <Field label="规则名称（可选）">
              <input
                aria-label={`规则名称 ${index + 1}`}
                value={rule.name ?? ''}
                onChange={(event) => update(index, { ...rule, name: event.target.value })}
              />
            </Field>
            <div className="subheading">
              <strong>请求匹配</strong>
              <button
                type="button"
                className="text-button"
                onClick={() =>
                  update(index, {
                    ...rule,
                    matches: [...(rule.matches ?? []), { path: { type: 'prefix', value: '/' } }],
                  })
                }
              >
                添加条件
              </button>
            </div>
            {!rule.matches?.length && <p className="muted">匹配所有路径（前缀 /）</p>}
            {rule.matches?.map((match, matchIndex) => (
              <div className="match-row" key={keyFor(match)}>
                <Field label="路径匹配">
                  <select
                    aria-label={`路径匹配 ${index + 1}-${matchIndex + 1}`}
                    value={match.path?.type === 'exact' ? 'exact' : 'prefix'}
                    onChange={(event) => {
                      const next: HTTPMatch = {
                        ...match,
                        path: {
                          value: match.path?.value ?? '/',
                          type: event.target.value as 'exact' | 'prefix',
                        },
                      };
                      update(index, {
                        ...rule,
                        matches: rule.matches!.map((item, current) =>
                          current === matchIndex ? replace(item, next) : item,
                        ),
                      });
                    }}
                  >
                    <option value="prefix">前缀匹配</option>
                    <option value="exact">精确匹配</option>
                  </select>
                </Field>
                <Field label="请求路径">
                  <input
                    aria-label={`请求路径 ${index + 1}-${matchIndex + 1}`}
                    required
                    value={match.path?.value ?? '/'}
                    onChange={(event) =>
                      update(index, {
                        ...rule,
                        matches: rule.matches!.map((item, current) =>
                          current === matchIndex
                            ? replace(item, {
                                ...match,
                                path: {
                                  type: match.path?.type ?? 'prefix',
                                  value: event.target.value,
                                },
                              })
                            : item,
                        ),
                      })
                    }
                  />
                </Field>
                <button
                  className="icon-button"
                  type="button"
                  aria-label={`删除匹配 ${index + 1}-${matchIndex + 1}`}
                  onClick={() =>
                    update(index, {
                      ...rule,
                      matches: rule.matches!.filter((_, current) => current !== matchIndex),
                    })
                  }
                >
                  <Trash2 />
                </button>
              </div>
            ))}
            <div className="subheading">
              <strong>转发目标</strong>
              <button
                type="button"
                className="text-button"
                onClick={() =>
                  update(index, {
                    ...rule,
                    targets: [...targets, { backend: '', weight: 1 }],
                  })
                }
              >
                添加分流目标
              </button>
            </div>
            {targets.map((target, targetIndex) => (
              <div className="match-row" key={targetIndex}>
                <Field label={targets.length > 1 ? `目标服务 ${targetIndex + 1}` : '目标服务'}>
                  <ResourcePicker
                    onCreate={onCreate}
                    namespace={namespace}
                    kind="backends"
                    label={`目标服务 ${index + 1}`}
                    value={target.backend}
                    onChange={(backend) =>
                      update(index, {
                        ...rule,
                        targets: targets.map((item, pos) =>
                          pos === targetIndex ? { ...item, backend } : item,
                        ),
                      })
                    }
                  />
                </Field>
                {targets.length > 1 && (
                  <>
                    <Field label="权重">
                      <input
                        aria-label={`目标权重 ${index + 1}-${targetIndex + 1}`}
                        type="number"
                        min={1}
                        max={1000}
                        value={target.weight ?? 1}
                        onChange={(event) =>
                          update(index, {
                            ...rule,
                            targets: targets.map((item, pos) =>
                              pos === targetIndex
                                ? { ...item, weight: Math.max(1, Number(event.target.value) || 1) }
                                : item,
                            ),
                          })
                        }
                      />
                    </Field>
                    <button
                      className="icon-button"
                      type="button"
                      aria-label={`删除目标 ${index + 1}-${targetIndex + 1}`}
                      onClick={() =>
                        update(index, {
                          ...rule,
                          targets: targets.filter((_, pos) => pos !== targetIndex),
                        })
                      }
                    >
                      <Trash2 />
                    </button>
                  </>
                )}
              </div>
            ))}
          </Section>
        );
      })}
      <button
        className="button add-section"
        type="button"
        onClick={() =>
          onChange((current) => ({
            ...current,
            rules: [
              ...(current.rules ?? []),
              {
                matches: [{ path: { type: 'prefix', value: '/' } }],
                targets: [{ backend: '', weight: 1 }],
              },
            ],
          }))
        }
      >
        <Plus />
        添加规则
      </button>
      <RateLimitFields
        rateLimit={value.rateLimit}
        onChange={(rateLimit) => onChange((current) => ({ ...current, rateLimit }))}
      />
    </>
  );
}
