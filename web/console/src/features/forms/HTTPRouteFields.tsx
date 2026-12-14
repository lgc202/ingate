import type { Dispatch, SetStateAction } from 'react';
import { HTTPRouteRateLimitFields } from './HTTPRouteRateLimitFields';
import { useRowKeys } from './rowKeys';
import { Plus, Trash2, ArrowUp, ArrowDown } from 'lucide-react';
import { Field, Section } from '../../components/ui';
import { ResourcePicker, type CreateResource } from '../../components/ResourcePicker';
import { ParentsFields } from './ParentsFields';
import type { HTTPRoute, HTTPRule, HTTPMatch, Spec } from '../../domain/resources';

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
        parents={value.parentRefs ?? []}
        onChange={(nextParents) =>
          onChange((current) => ({
            ...current,
            parentRefs:
              typeof nextParents === 'function'
                ? nextParents(current.parentRefs ?? [])
                : nextParents,
          }))
        }
      />
      {rules.map((rule, index) => (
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
                  matches: [
                    ...(rule.matches ?? []),
                    { path: { type: 'PATH_MATCH_TYPE_PREFIX', value: '/' } },
                  ],
                })
              }
            >
              添加条件
            </button>
          </div>
          {!rule.matches?.length && <p className="muted">匹配所有路径（PathPrefix /）</p>}
          {rule.matches?.map((match, matchIndex) => (
            <div className="match-row" key={keyFor(match)}>
              <Field label="路径匹配">
                <select
                  aria-label={`路径匹配 ${index + 1}-${matchIndex + 1}`}
                  value={
                    match.path?.type === 'PATH_MATCH_TYPE_EXACT'
                      ? 'PATH_MATCH_TYPE_EXACT'
                      : 'PATH_MATCH_TYPE_PREFIX'
                  }
                  onChange={(event) => {
                    const next: HTTPMatch = {
                      ...match,
                      path: {
                        value: match.path?.value ?? '/',
                        type: event.target.value as
                          | 'PATH_MATCH_TYPE_EXACT'
                          | 'PATH_MATCH_TYPE_PREFIX',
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
                  <option value="PATH_MATCH_TYPE_PREFIX">前缀匹配</option>
                  <option value="PATH_MATCH_TYPE_EXACT">精确匹配</option>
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
                                type: match.path?.type ?? 'PATH_MATCH_TYPE_PREFIX',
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
          <Field label="目标服务">
            <ResourcePicker
              onCreate={onCreate}
              namespace={namespace}
              kind="backends"
              label={`目标服务 ${index + 1}`}
              value={rule.backendRefs?.[0]?.name ?? ''}
              onChange={(name) => update(index, { ...rule, backendRefs: [{ name }] })}
            />
          </Field>
        </Section>
      ))}
      <button
        className="button add-section"
        type="button"
        onClick={() =>
          onChange((current) => ({
            ...current,
            rules: [
              ...(current.rules ?? []),
              {
                matches: [{ path: { type: 'PATH_MATCH_TYPE_PREFIX', value: '/' } }],
                backendRefs: [{ name: '' }],
              },
            ],
          }))
        }
      >
        <Plus />
        添加规则
      </button>
      <HTTPRouteRateLimitFields
        rateLimit={value.rateLimit}
        onChange={(rateLimit) => onChange((current) => ({ ...current, rateLimit }))}
      />
    </>
  );
}
