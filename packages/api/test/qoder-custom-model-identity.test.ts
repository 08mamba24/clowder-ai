import assert from 'node:assert/strict';
import { test } from 'node:test';
import { resolveQoderCustomModelIdentity } from '../src/domains/cats/services/agents/providers/qoder-custom-model-identity.js';

const id = 'bailian/qwen4.0-max-tp';
const name = 'Qwen-4.0-Max (Alibaba Cloud Model Studio)';

test('native model list binds a custom ID to its exact display name including nested parentheses', () => {
  assert.deepEqual(resolveQoderCustomModelIdentity(`MODEL\r\nAuto\r\n${name} (${id})\r\n`, id), {
    requestedModel: id,
    displayName: name,
  });
});

test('a model installed only in another profile cannot be substituted by its built-in counterpart', () => {
  assert.throws(() => resolveQoderCustomModelIdentity('MODEL\nAuto\nQwen4-Max\n', id), /unavailable/);
  assert.throws(() => resolveQoderCustomModelIdentity(`${name} (${id}-other)\n`, id), /unavailable/);
});

test('ambiguous display names and duplicate IDs never authorize the init model alias', () => {
  for (const output of [
    `${name} (${id})\n${name} (other/model)\n`,
    `${name} (${id})\nAnother (${id})\n`,
    `${name}\n${name} (${id})\n`,
    `Auto (${id})\n`,
  ]) {
    assert.throws(() => resolveQoderCustomModelIdentity(output, id), /unavailable|ambiguous/);
  }
});
