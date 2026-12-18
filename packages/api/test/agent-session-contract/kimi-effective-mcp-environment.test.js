import assert from 'node:assert/strict';
import { mkdir, readFile, realpath, writeFile } from 'node:fs/promises';
import { delimiter, join } from 'node:path';
import { test } from 'node:test';
import { catRegistry } from '@cat-cafe/shared';
import { withInvocationPluginMcpView } from '../../dist/config/capabilities/invocation-plugin-mcp-view.js';
import { writeCatalogAccount } from '../../dist/config/catalog-accounts.js';
import { writeCredential } from '../../dist/config/credentials.js';
import { freezeExecutionAccountBinding } from '../../dist/domains/cats/services/agents/invocation/execution-account-binding.js';
import { createRequestGenerationRecorder } from '../../dist/domains/cats/services/agents/invocation/request-generation-recorder.js';
import { captureInvocationL0Input } from '../../dist/domains/cats/services/agents/providers/l0-input-capture.js';
import { TranscriptWriter } from '../../dist/domains/cats/services/session/TranscriptWriter.js';
import { SessionChainStore } from '../../dist/domains/cats/services/stores/ports/SessionChainStore.js';
import { NativePluginActions } from '../../dist/domains/plugin/declared/native-plugin-actions.js';
import { invalidateCliCommand, resolveCliCommand } from '../../dist/utils/cli-resolve.js';
import { setupBundledKimiMember } from '../helpers/bundled-kimi-member-fixture.js';

test('the bundled Kimi turn stages the admitted plugin MCP and releases its private callback credential', async (t) => {
  const { catId, projectRoot, service } = await setupBundledKimiMember(t);
  const cwd = join(projectRoot, 'workspace');
  const nativeHome = join(projectRoot, 'native');
  const bin = join(projectRoot, 'bin');
  await Promise.all(
    [cwd, nativeHome, bin, join(projectRoot, '.cat-cafe')].map((path) => mkdir(path, { recursive: true })),
  );
  const vars = {
    HOME: projectRoot,
    USERPROFILE: projectRoot,
    CAT_CAFE_CONFIG_ROOT: projectRoot,
    CAT_CAFE_GLOBAL_CONFIG_ROOT: projectRoot,
    CAT_CAFE_DATA_DIR: join(projectRoot, 'data'),
    KIMI_CODE_HOME: nativeHome,
    CAT_CAFE_CALLBACK_TOKEN: 'fixture-present-only-in-host',
    KIMI_MODEL_THINKING_EFFORT: 'fixture-present-only-in-host',
    KIMI_FIXTURE_HOST_ONLY: 'fixture-present-only-in-host',
    PATH: bin + delimiter + process.env.PATH,
  };
  const previous = Object.fromEntries(Object.keys(vars).map((key) => [key, process.env[key]]));
  const memberConfigs = catRegistry.getAllConfigs();
  Object.assign(process.env, vars);
  invalidateCliCommand('kimi');
  t.after(async () => {
    await service.releaseAll('fixture cleanup');
    catRegistry.reset();
    for (const [id, config] of Object.entries(memberConfigs)) catRegistry.register(id, config);
    for (const [key, value] of Object.entries(previous)) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
    invalidateCliCommand('kimi');
  });

  const actionInstance = { pluginInstanceId: 'kimi-effective-mcp-fixture' };
  const actions = new NativePluginActions(async () => assert.fail('no MCP action should execute'));
  actions.activate(
    { instance: actionInstance, packageRecord: { manifest: { contributions: [{ type: 'mcp', id: 'native' }] } } },
    0,
    async () => ({}),
  );
  t.after(() => actions.deactivateAll());
  const references = actions.environmentReferences(actionInstance.pluginInstanceId, 'native');
  const issued = actions.environment(actionInstance.pluginInstanceId, 'native');
  const capability = {
    id: 'plugin:effective:native',
    type: 'mcp',
    source: 'plugin',
    pluginId: 'fixture.effective',
    globalEnabled: true,
    mcpServer: { command: process.execPath, args: ['never-executed.js'], env: references },
  };
  await writeFile(
    join(projectRoot, '.cat-cafe', 'capabilities.json'),
    JSON.stringify({ version: 2, capabilities: [capability] }),
  );
  await writeFile(
    join(nativeHome, 'mcp.json'),
    JSON.stringify({ mcpServers: { nativeOnly: { command: 'never-executed' } } }),
  );

  const witness = join(projectRoot, 'native-witness.json');
  const script = join(bin, 'native-witness.js');
  await writeFile(
    script,
    [
      'const { readFileSync, writeFileSync } = require("node:fs");',
      `const witness = ${JSON.stringify(witness)};`,
      'try {',
      '  const staged = JSON.parse(readFileSync(".kimi-code/mcp.json", "utf8")).mcpServers;',
      '  const env = staged.plugin__effective__native?.env;',
      '  const credential = env?.CAT_CAFE_CREDENTIAL_FILE && JSON.parse(readFileSync(env.CAT_CAFE_CREDENTIAL_FILE, "utf8"));',
      '  writeFileSync(witness, JSON.stringify({ env, credential, nativeOnly: staged.nativeOnly, rawCallback: process.env.CAT_CAFE_CALLBACK_TOKEN, accountKey: process.env.KIMI_API_KEY }));',
      '} catch (error) { writeFileSync(witness, JSON.stringify({ error: error.message })); }',
      'console.log("To resume this session: kimi -r 9d2210ab-3745-471a-bca1-6eb3a2ec9349");',
      'console.log(JSON.stringify({ role: "assistant", content: "fixture response" }));',
    ].join('\n'),
  );
  const shim = join(bin, process.platform === 'win32' ? 'kimi.cmd' : 'kimi');
  await writeFile(
    shim,
    process.platform === 'win32'
      ? '@node "%~dp0\\native-witness.js" %*\r\n'
      : `#!/bin/sh\nexec "${process.execPath}" "${script}" "$@"\n`,
    { mode: 0o700 },
  );
  assert.equal(await realpath(resolveCliCommand('kimi')), await realpath(shim));

  const role = {
    id: catId,
    clientId: 'kimi',
    carrier: 'cli',
    configurationSource: 'managed_account',
    defaultModel: 'fixture-kimi-model',
    agentProvider: 'plugin:official.agent-kimi/kimi',
    accountRef: 'fixture-kimi-mcp-account',
    mcpSupport: true,
  };
  catRegistry.register(catId, role);
  writeCatalogAccount(projectRoot, role.accountRef, {
    clientId: 'kimi',
    authType: 'api_key',
    baseUrl: 'https://example.invalid',
  });
  writeCredential(role.accountRef, { apiKey: 'synthetic-unused-key' }, projectRoot);
  const account = freezeExecutionAccountBinding({
    catId,
    catConfig: role,
    workspace: { workingDirectory: cwd, usesDefaultWorkspace: false },
  });
  const invocation = service.forInvocation();
  const input = { workingDirectory: cwd, accountEnv: account.accountEnv, mcpSupport: true };
  const registryPath = join(projectRoot, '.cat-cafe', 'capabilities.json');
  for (const variable of [
    'CAT_CAFE_CALLBACK_TOKEN',
    'KIMI_MODEL_THINKING_EFFORT',
    'KIMI_FIXTURE_HOST_ONLY',
    'KIMI_FIXTURE_MISSING',
  ]) {
    const external = {
      id: 'fixture-external',
      type: 'mcp',
      source: 'external',
      globalEnabled: true,
      mcpServer: { command: process.execPath, env: { FIXTURE_VALUE: `\${${variable}}` } },
    };
    await writeFile(registryPath, JSON.stringify({ version: 2, capabilities: [external] }));
    await assert.rejects(invocation.captureInvocationOptions(input), {
      name: 'MissingMcpEnvironmentVariableError',
      variableNames: [variable],
    });
    await assert.rejects(readFile(witness), { code: 'ENOENT' });
    await assert.rejects(readFile(join(cwd, '.kimi-code', 'mcp.json')), { code: 'ENOENT' });
  }
  await writeFile(registryPath, JSON.stringify({ version: 2, capabilities: [capability] }));
  const captured = await withInvocationPluginMcpView(() => invocation.captureInvocationOptions(input), {
    entries: [
      {
        capabilityId: capability.id,
        pluginId: capability.pluginId,
        isCurrent: () => true,
        server: { ...capability.mcpServer, transport: 'stdio', workingDir: cwd, env: issued },
      },
    ],
  });
  const owner = { catId, threadId: 'kimi-effective-fixture-thread', userId: 'fixture-owner' };
  const invocationId = 'kimi-effective-fixture-invocation';
  const sessionChainStore = new SessionChainStore();
  const session = sessionChainStore.create(owner);
  const recorder = createRequestGenerationRecorder({
    ...owner,
    invocationId,
    sessionChainStore,
    transcriptWriter: new TranscriptWriter({ dataDir: vars.CAT_CAFE_DATA_DIR }),
    snapshot: () => ({
      continuity: { capability: 'unknown', compactionRefs: [] },
      messageSourceRefs: [],
      nativeInstructionSourceRefs: [],
      presentations: [],
    }),
  });
  const output = await Array.fromAsync(
    invocation.invoke('Fixture question', {
      ...input,
      ...captured,
      executionAccount: account.executionAccount,
      executionPreferences: account.executionPreferences,
      executionAccountProjectRoot: projectRoot,
      hostSessionId: session.id,
      frozenL0Input: captureInvocationL0Input({
        catId,
        projection: 'scoped-member',
        catConfig: role,
        model: role.defaultModel,
      }),
      invocationId,
      beforeProviderLaunch: (request) => recorder.recordPrepared(request, { attempt: 1 }),
      callbackEnv: {
        CAT_CAFE_CAT_ID: catId,
        CAT_CAFE_INVOCATION_ID: invocationId,
        CAT_CAFE_THREAD_ID: owner.threadId,
        CAT_CAFE_CALLBACK_TOKEN: 'synthetic-current-callback',
        CAT_CAFE_MCP_TRANSPORT: 'stdio',
      },
      signal: t.signal,
    }),
  );
  assert.equal(
    output.find(({ type }) => type === 'error'),
    undefined,
    JSON.stringify(output),
  );
  assert.equal(output.find(({ type }) => type === 'text')?.content, 'fixture response');
  const observed = JSON.parse(await readFile(witness, 'utf8'));
  assert.equal(observed.error, undefined);
  assert.ok(observed.env, 'the admitted plugin MCP must be present in native workspace configuration');
  assert.equal(observed.env.CLOWDER_PLUGIN_ACTION_TOKEN, issued.CLOWDER_PLUGIN_ACTION_TOKEN);
  assert.equal(observed.env.CLOWDER_PLUGIN_ACTION_PATH, issued.CLOWDER_PLUGIN_ACTION_PATH);
  assert.equal(observed.nativeOnly.enabled, false);
  assert.equal(observed.env.CAT_CAFE_CALLBACK_TOKEN, undefined);
  assert.equal(observed.rawCallback, undefined);
  assert.equal(observed.accountKey, 'synthetic-unused-key');
  assert.equal(observed.credential.callbackToken, 'synthetic-current-callback');
  await assert.rejects(readFile(observed.env.CAT_CAFE_CREDENTIAL_FILE), { code: 'ENOENT' });
  await assert.rejects(readFile(join(cwd, '.kimi-code', 'mcp.json')), { code: 'ENOENT' });
});
