import { test } from 'node:test';
import assert from 'node:assert/strict';
import { modelRowsToRules, rulesToModelRows } from './modelRows.ts';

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
