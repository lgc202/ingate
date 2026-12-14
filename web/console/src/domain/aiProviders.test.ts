import assert from 'node:assert/strict';
import { test } from 'vitest';
import { aiProviderPresets, findAIProviderPreset, normalizeAISchemaName } from './aiProviders';
import { parseBaseURL } from './url';

test('所有厂商预设都可被 parseBaseURL 正常解析且具备唯一 ID', () => {
  const seen = new Set<string>();
  for (const preset of aiProviderPresets) {
    assert.equal(seen.has(preset.id), false, `duplicate preset id: ${preset.id}`);
    seen.add(preset.id);

    const parsed = parseBaseURL(preset.baseURL);
    assert.equal(parsed.ok, true, `invalid preset baseURL for ${preset.id}: ${preset.baseURL}`);
  }

  const anthropic = findAIProviderPreset('anthropic');
  assert.equal(anthropic?.schema, 'Anthropic');
  assert.equal(anthropic?.authHeader, 'x-api-key');
  assert.equal(anthropic?.authPrefix, '');

  const dashscope = findAIProviderPreset('dashscope');
  assert.equal(dashscope?.schema, 'OpenAI');
  assert.equal(normalizeAISchemaName('Anthropic'), 'Anthropic');
  assert.equal(normalizeAISchemaName(undefined), 'OpenAI');
});
