import assert from 'node:assert/strict';
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, isAbsolute, join, relative } from 'node:path';
import { test } from 'node:test';
import { defaultAcpPoolMaxProcesses } from '@cat-cafe/shared';
import Fastify from 'fastify';
import { AcpClient } from '../../dist/domains/cats/services/agents/providers/acp/AcpClient.js';
import { AgentRegistry } from '../../dist/domains/cats/services/agents/registry/AgentRegistry.js';
import { createAcpStdioLeases } from '../../dist/domains/cats/services/agents/session-contract/acp-stdio-leases.js';
import { nativeSessionControlRoutes } from '../../dist/routes/native-session-control-routes.js';
import { configuredAcpMemberForAdmission } from '../helpers/configured-acp-member.js';

for (const { clientId, maximum, expected } of [
  { clientId: 'acp', expected: 20 },
  { clientId: 'opencode', expected: 20 },
  { clientId: 'google', expected: 3 },
  { clientId: 'acp', maximum: 10, expected: 10 },
  { clientId: 'google', maximum: 8, expected: 8 },
]) {
  test('configured ACP capacity for ' + clientId + ' uses ' + (maximum ?? 'its registered default'), async (t) => {
    const signal = t.signal;
    const leases = createAcpStdioLeases({
      lifetime: signal,
      idleTtlMs: 60_000,
      maxProcesses: maximum ?? defaultAcpPoolMaxProcesses(clientId),
      multiplex: false,
      createClient: () => ({
        isAlive: true,
        isCwdIntact: true,
        async initialize() {},
        async close() {},
        isSessionSafeForReuse: () => true,
      }),
    });
    t.after(() => leases.stop());
    const acquired = await Promise.all(Array.from({ length: expected }, () => leases.acquire(undefined, signal)));
    assert.equal(leases.getMetrics().liveProcessCount, expected);
    await assert.rejects(leases.acquire(undefined, signal), /at capacity/);
    await Promise.all(acquired.map((lease) => lease.release()));
  });
}

function isolatedProject(t, prefix) {
  const projectRoot = mkdtempSync(join(tmpdir(), prefix));
  const previousMode = process.env.CAT_CAFE_WINDOWS_ACP_BOOTSTRAP_MODE;
  if (process.platform === 'win32') process.env.CAT_CAFE_WINDOWS_ACP_BOOTSTRAP_MODE = 'trusted-host';
  t.after(() => {
    if (previousMode === undefined) delete process.env.CAT_CAFE_WINDOWS_ACP_BOOTSTRAP_MODE;
    else process.env.CAT_CAFE_WINDOWS_ACP_BOOTSTRAP_MODE = previousMode;
    rmSync(projectRoot, { recursive: true, force: true });
  });
  return projectRoot;
}
const memberInput = (projectRoot) => ({
  projectRoot,
  model: 'configured-model',
  config: {
    id: 'configured-acp-fixture',
    clientId: 'acp',
    configurationSource: 'native_tool',
    defaultModel: 'legacy-model',
    mcpSupport: false,
  },
  acpConfig: { startupArgs: ['--model', '$' + '{model}'] },
});

test('configured ACP bootstrap and public context agree on the effective model', async (t) => {
  const projectRoot = isolatedProject(t, 'acp-effective-model-');
  const input = memberInput(projectRoot);
  const member = configuredAcpMemberForAdmission(t, input);
  let config;
  t.mock.method(AcpClient.prototype, 'initialize', async function () {
    config = this.config;
    throw new Error('fixture stopped before OS launch');
  });
  assert.match(
    (await Array.fromAsync(member.service.invoke('fixture', { workingDirectory: projectRoot }))).find(
      ({ type }) => type === 'error',
    )?.error ?? '',
    /fixture stopped before OS launch/,
  );
  assert.deepEqual(config.args, ['--model', 'configured-model']);
  assert.deepEqual(member.service.contextBinding(), { model: 'configured-model', source: 'service_spawn' });
  const current = {
    ...input,
    acpConfig: { ...input.acpConfig, command: process.execPath, bootstrapRoot: join(projectRoot, 'bootstrap') },
  };
  assert.equal(member.matches(current), true);
  assert.equal(member.matches({ ...current, config: { ...input.config, contextWindow: 128_000 } }), false);
});

test('configured ACP resolves project-relative launch files inside its isolated bootstrap path', async (t) => {
  const projectRoot = isolatedProject(t, 'acp-cold-bootstrap-');
  writeFileSync(join(projectRoot, 'agent.js'), '// fixture');
  writeFileSync(join(projectRoot, 'agent.json'), '{}');
  const input = memberInput(projectRoot);
  const bootstrap = join(projectRoot, 'bootstrap');
  const member = configuredAcpMemberForAdmission(t, {
    ...input,
    acpConfig: { command: './agent.js', startupArgs: ['--config=./agent.json'], bootstrapRoot: bootstrap },
  });
  const plans = [];
  t.mock.method(AcpClient.prototype, 'initialize', async function () {
    plans.push(this.config);
    throw new Error('fixture stopped before OS launch');
  });
  assert.match(
    (await Array.fromAsync(member.service.invoke('fixture', { workingDirectory: projectRoot }))).find(
      ({ type }) => type === 'error',
    )?.error ?? '',
    /fixture stopped before OS launch/,
  );
  const [first] = plans;
  assert.equal(first.command, join(projectRoot, 'agent.js'));
  assert.deepEqual(first.args, ['--config=' + join(projectRoot, 'agent.json')]);
  const child = relative(bootstrap, first.cwd);
  assert.ok(child && !child.startsWith('..') && !isAbsolute(child));
  rmSync(first.cwd, { recursive: true });
  assert.match(
    (await Array.fromAsync(member.service.invoke('fixture', { workingDirectory: projectRoot }))).find(
      ({ type }) => type === 'error',
    )?.error ?? '',
    /fixture stopped before OS launch/,
  );
  assert.equal(plans[1].cwd, first.cwd);
  assert.ok(existsSync(first.cwd));
});

// Official mcode entry, including the Node pin needed by its native SQLite dependency (#F296).
function mcodeEntry(projectRoot) {
  const entry = join(projectRoot, 'node_modules', '@minimax-ai', 'code', 'cli.js');
  mkdirSync(dirname(entry), { recursive: true });
  writeFileSync(entry, '// Isolated official-entry layout; never executed.\n');
  return entry;
}
const tick = () => new Promise(setImmediate);

test('configured member keeps direct mcode support and does not enable native control for unrelated Node entries', async (t) => {
  const projectRoot = isolatedProject(t, 'mcode-launch-boundary-');
  const official = join(projectRoot, 'node_modules', '@minimax-ai', 'code', 'cli.js');
  const cases = [
    { command: 'mcode', startupArgs: ['acp'], supported: true },
    { command: process.execPath, startupArgs: [join(projectRoot, 'cli.js'), 'acp'], supported: false },
    {
      command: process.execPath,
      startupArgs: [official.replace('@minimax-ai', '@another-ai'), 'acp'],
      supported: false,
    },
    { command: process.execPath, startupArgs: [official.replace('cli.js', 'mcode-tools.js'), 'acp'], supported: false },
    { command: process.execPath, startupArgs: [official, '--version'], supported: false },
    { command: process.execPath, startupArgs: ['--eval', official, 'acp'], supported: false },
    { command: 'python3', startupArgs: [official, 'acp'], supported: false },
  ];
  for (const [index, { supported, ...acpConfig }] of cases.entries()) {
    const member = configuredAcpMemberForAdmission(t, {
      ...memberInput(projectRoot),
      config: { ...memberInput(projectRoot).config, id: `launch-${index}` },
      acpConfig,
    });
    assert.equal(typeof member.service.requestNativeCompaction === 'function', supported, JSON.stringify(acpConfig));
    assert.equal(member.service.contextCapability().nativeCompressionControl, supported);
  }
});

test('configured mcode member leases one native session to a single compact owner and releases on the real settle', async (t) => {
  const projectRoot = isolatedProject(t, 'mcode-custody-');
  const member = configuredAcpMemberForAdmission(t, {
    ...memberInput(projectRoot),
    acpConfig: { command: process.execPath, startupArgs: [mcodeEntry(projectRoot), 'acp'] },
  });
  const trace = [];
  let release;
  const loaded = new Promise((resolve) => {
    release = resolve;
  });
  t.mock.method(AcpClient.prototype, 'initialize', async () => ({
    protocolVersion: 1,
    agentInfo: { name: 'mcode-fixture', version: '0.8.8' },
    agentCapabilities: { loadSession: true },
  }));
  t.mock.getter(AcpClient.prototype, 'isAlive', () => true);
  t.mock.getter(AcpClient.prototype, 'isCwdIntact', () => true);
  t.mock.getter(AcpClient.prototype, 'isSafeForSingleFlightReuse', () => true);
  t.mock.method(AcpClient.prototype, 'close', async () => {});
  t.mock.method(AcpClient.prototype, 'isSessionSafeForReuse', () => true);
  t.mock.method(AcpClient.prototype, 'cancelSession', () => {});
  t.mock.method(AcpClient.prototype, 'loadSession', async (id) => {
    trace.push(`load:${id}`);
    await loaded;
    return { sessionId: id };
  });
  t.mock.method(AcpClient.prototype, 'promptStream', async function* (id, prompt) {
    trace.push(`prompt:${id}:${prompt}`);
    yield {
      sessionId: id,
      update: {
        sessionUpdate: 'agent_message_chunk',
        content: { type: 'text', text: 'Compaction completed.\nMessages: 10 → 2' },
      },
    };
    return 'end_turn';
  });
  const compact = (invocationId) =>
    member.service.requestNativeCompaction({ sessionId: 'native-1', invocationId, timeoutMs: 5000 });
  const first = compact('one');
  while (!trace.length) await tick();
  assert.equal(member.getMetrics().activeLeaseCount, 1);
  await assert.rejects(compact('two'), /already has an active/);
  assert.deepEqual(trace, ['load:native-1'], 'the refused owner never reaches the native session');
  release();
  assert.equal((await first).runtimeSessionId, 'native-1');
  assert.equal(member.getMetrics().activeLeaseCount, 0, 'custody ends when the native operation settles');
  assert.equal((await compact('three')).runtimeSessionId, 'native-1');
  assert.equal(member.getMetrics().activeLeaseCount, 0);
});

test('native compression is listed for all four Node-pinned official mcode members', async (t) => {
  const projectRoot = isolatedProject(t, 'mcode-node-factory-');
  const entry = mcodeEntry(projectRoot);
  const members = ['mcode-m3', 'mcode-m4', 'mcode-m31-flash', 'mcode-ds-flash'];
  const registry = new AgentRegistry();
  for (const id of members) {
    const member = configuredAcpMemberForAdmission(t, {
      ...memberInput(projectRoot),
      config: { ...memberInput(projectRoot).config, id },
      acpConfig: { command: process.execPath, startupArgs: [entry, 'acp'] },
    });
    assert.equal(typeof member.service.requestNativeCompaction, 'function', id);
    assert.equal(member.service.contextCapability().nativeCompressionControl, true, id);
    registry.register(id, member.service);
  }
  const app = Fastify();
  try {
    await app.register(nativeSessionControlRoutes, {
      enabled: (id) => registry.get(id).contextCapability()?.nativeCompressionControl === true,
      agentRegistry: registry,
      threadStore: { get: async () => ({ id: 'probe', createdBy: 'owner' }) },
      sessionChainStore: {},
      contextEpochOwner: {},
      deliveryCursorStore: {},
    });
    const response = await app.inject({
      url: '/api/threads/probe/native-compaction-capabilities',
      headers: { 'x-cat-cafe-user': 'owner' },
    });
    assert.equal(response.statusCode, 200);
    assert.deepEqual(response.json().catIds, members);
  } finally {
    await app.close();
  }
});
