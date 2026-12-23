import assert from 'node:assert/strict';
import { test } from 'node:test';

// The Host launches an official agent only with what its registered archive declares. These
// assertions read the tracked producer receipt directly, so they hold before any build.
const inputs = JSON.parse(
  await (await import('node:fs/promises')).readFile(
    new URL('../../../src/domains/plugin/bundled-agent-archive-inputs.json', import.meta.url),
    'utf8',
  ),
);
const agentAgy = inputs.packages.find((row) => row.pluginId === 'official.agent-agy');

test('the bundled Agent archive passes images on every carrier turn the Host can launch', () => {
  assert.ok(agentAgy, 'official.agent-agy must stay bundled');
  const turns = agentAgy.adapterDeclaration.adapters
    .flatMap((adapter) => adapter.launchPlan)
    .filter((step) => step.action === 'startTurn');
  assert.deepEqual(turns.map(({ carrier, id }) => `${carrier}:${id}`).sort(), [
    'acp:native-acp-turn',
    'acp:native-acp-turn-read-only',
    'cli:native-cli-read-only',
    'cli:native-cli-turn',
  ]);
  for (const turn of turns)
    assert.equal(turn.executable.nativeInput.messageImages, true, `${turn.id} must declare messageImages`);
});
