import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { test } from 'node:test';
import { prepareConfiguredAcpMember } from '../../dist/domains/cats/services/agents/session-contract/configured-acp-member.js';

test('configured DeepSeek Harness uses the ACP demo overlay and fresh credentials on each carrier', async (t) => {
  const root = mkdtempSync(join(tmpdir(), 'configured-acp-dsh-'));
  const bin = join(root, 'packages/examples/acp-demo/lib/bin.js');
  const configPath = join(root, 'examples/acp-agent/cordis.yml');
  const credentialDir = join(root, 'credentials');
  const spawnLog = join(root, 'spawn.ndjson');
  const acpFixture = new URL('../fixtures/agent-session-reference/fake-acp-agent.mjs', import.meta.url);
  mkdirSync(dirname(bin), { recursive: true });
  mkdirSync(dirname(configPath), { recursive: true });
  writeFileSync(
    bin,
    [
      "const { appendFileSync } = require('node:fs');",
      'const overlay = process.argv[process.argv.indexOf("--config") + 1];',
      'const credentialFile = process.env.CAT_CAFE_CREDENTIAL_FILE;',
      'appendFileSync(' +
        JSON.stringify(spawnLog) +
        ', JSON.stringify({ overlay, credentialFile, cwd: process.cwd() }) + "\\n");',
      'void import(' + JSON.stringify(acpFixture.href) + ');',
    ].join('\n'),
  );
  writeFileSync(
    configPath,
    "- id: acp-agent\n  name: '@deepseek-ai/dsh-acp-demo'\n  config:\n    provider: deepseek-official\n    model: deepseek-v4-pro\n",
  );

  const environment = { CAT_CAFE_DSH_ROOT: root, CAT_CAFE_MCP_CREDS_DIR: credentialDir };
  const previous = Object.fromEntries(Object.keys(environment).map((key) => [key, process.env[key]]));
  Object.assign(process.env, environment);
  let member;
  t.after(async () => {
    await member?.stop();
    for (const [key, value] of Object.entries(previous)) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
    rmSync(root, { recursive: true, force: true });
  });

  const id = 'dsh-wiring';
  const model = 'deepseek-v4-flash';
  member = await prepareConfiguredAcpMember({
    config: { id, clientId: 'acp', defaultModel: model, mcpSupport: false },
    acpConfig: { command: 'dsh', startupArgs: [], supportsMultiplexing: true, pool: { maxLiveProcesses: 1 } },
    projectRoot: root,
    model,
  });

  for (const invocationId of ['first', 'second']) {
    const messages = [];
    for await (const message of member.service.invoke('#inspect-scope', {
      invocationId,
      workingDirectory: root,
      callbackEnv: {
        CAT_CAFE_CAT_ID: id,
        CAT_CAFE_THREAD_ID: 'fixture-thread',
        CAT_CAFE_INVOCATION_ID: invocationId,
        CAT_CAFE_CALLBACK_TOKEN: 'fixture-token',
      },
    })) {
      messages.push(message);
    }
    assert.deepEqual(
      messages.filter(({ type }) => type === 'error'),
      [],
    );
    const scope = JSON.parse(
      messages
        .filter(({ type }) => type === 'text')
        .map(({ content }) => content)
        .join(''),
    );
    assert.deepEqual(scope.tools, [], 'the DSH demo uses the overlay, never the session MCP field');
    assert.equal(member.getMetrics().liveProcessCount, 0);
  }

  const [first, second] = readFileSync(spawnLog, 'utf8')
    .trim()
    .split('\n')
    .map((line) => JSON.parse(line));
  assert.equal(member.getMetrics().coldStartCount, 2);
  assert.equal(dirname(first.overlay), dirname(configPath));
  assert.notEqual(first.overlay, configPath);
  assert.match(readFileSync(first.overlay, 'utf8'), /model: 'deepseek-v4-flash'/);
  assert.match(first.cwd, /cat-cafe-acp-bootstrap/);
  assert.equal(dirname(first.credentialFile), credentialDir);
  assert.equal(dirname(second.credentialFile), credentialDir);
  assert.notEqual(first.credentialFile, second.credentialFile);
  assert.equal(JSON.parse(readFileSync(first.credentialFile, 'utf8')).invocationId, 'first');
  assert.equal(JSON.parse(readFileSync(second.credentialFile, 'utf8')).invocationId, 'second');
});
