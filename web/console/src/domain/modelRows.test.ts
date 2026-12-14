import { test } from 'vitest';
import assert from 'node:assert/strict';
import { findModelRouteConflicts, modelRowsToRules, rulesToModelRows } from './modelRows';
import type { ModelRoute } from './resources';

test('rulesToModelRows 与 modelRowsToRules 往返保留同名透传、别名映射与通配符', () => {
  const rows = [
    { clientModel: 'deepseek-flash', backendName: 'ai-ds', upstreamModel: 'deepseek-flash' },
    { clientModel: 'deepseek-v4-pro', backendName: 'ai-ds', upstreamModel: 'deepseek-v4-pro' },
    { clientModel: 'deepseek-test', backendName: 'ai-ds', upstreamModel: 'deepseek-flash' },
    { clientModel: '*', backendName: 'ai-fallback', upstreamModel: '' },
  ];

  const rules = modelRowsToRules(rows);
  assert.equal(rules.length, 3);
  // 两条同名透传合并为一条规则且不写多余的 modelNameOverride
  assert.deepEqual(rules[0], {
    matches: [
      { headers: [{ name: 'x-ai-eg-model', type: 'Exact', value: 'deepseek-flash' }] },
      { headers: [{ name: 'x-ai-eg-model', type: 'Exact', value: 'deepseek-v4-pro' }] },
    ],
    backendRefs: [{ name: 'ai-ds', modelNameOverride: '' }],
  });
  // 别名映射保留 modelNameOverride
  assert.deepEqual(rules[1], {
    matches: [{ headers: [{ name: 'x-ai-eg-model', type: 'Exact', value: 'deepseek-test' }] }],
    backendRefs: [{ name: 'ai-ds', modelNameOverride: 'deepseek-flash' }],
  });
  // 通配符转换为空 matches
  assert.deepEqual(rules[2], {
    matches: [],
    backendRefs: [{ name: 'ai-fallback', modelNameOverride: '' }],
  });

  // 反向还原为完全等价的扁平表格行
  assert.deepEqual(rulesToModelRows(rules), rows);
});

test('空 headers 匹配项按通配符模型行还原，不退化为空字符串', () => {
  const rows = rulesToModelRows([
    { matches: [{}], backendRefs: [{ name: 'ai-fallback', modelNameOverride: '' }] },
  ]);
  assert.deepEqual(rows, [{ clientModel: '*', backendName: 'ai-fallback', upstreamModel: '' }]);
});

test('同名提示只匹配共享网关监听入口的其他路由', () => {
  const draft: ModelRoute = {
    name: 'editing',
    namespace: 'dev',
    displayName: '编辑中的路由',
    version: '1',
    parentRefs: [{ name: 'edge', sectionName: 'http' }],
    rules: modelRowsToRules([{ clientModel: 'coding', backendName: 'ai', upstreamModel: 'v4' }]),
  };
  const sharedEntrance = { ...draft, name: 'covers-all', parentRefs: [{ name: 'edge' }] };
  const routes = [
    { ...draft, name: 'same-entrance' },
    sharedEntrance,
    draft,
    { ...draft, name: 'other-listener', parentRefs: [{ name: 'edge', sectionName: 'other' }] },
    { ...draft, name: 'other-namespace', namespace: 'other' },
    { ...draft, name: 'other-gateway', parentRefs: [{ name: 'other' }] },
    {
      ...draft,
      name: 'same-upstream',
      rules: modelRowsToRules([{ clientModel: 'review', backendName: 'ai', upstreamModel: 'v4' }]),
    },
    {
      ...draft,
      name: 'fallback',
      rules: modelRowsToRules([{ clientModel: '*', backendName: 'ai', upstreamModel: 'v4' }]),
    },
  ];

  const conflicts = findModelRouteConflicts(draft, routes);

  assert.deepEqual(
    conflicts.map(({ route, models }) => [route.name, models]),
    [
      ['same-entrance', ['coding']],
      ['covers-all', ['coding']],
    ],
  );
});
