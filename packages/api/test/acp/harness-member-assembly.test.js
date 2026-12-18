// @ts-check

import assert from 'node:assert/strict';
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { basename, dirname, join } from 'node:path';
import { describe, it } from 'node:test';
import { fileURLToPath } from 'node:url';

const __dirname = dirname(fileURLToPath(import.meta.url));
const REPO_TEMPLATE_PATH = join(__dirname, '..', '..', '..', '..', 'cat-template.json');

const { bootstrapCatCatalog } = await import('../../dist/config/cat-catalog-store.js');
const { prepareConfiguredAcpMember } = await import(
  '../../dist/domains/cats/services/agents/session-contract/configured-acp-member.js'
);
const { resolveAcpMcpServers } = await import('../../dist/config/capabilities/agent-mcp/acp-mcp-resolver.js');
const { getAcpConfig, loadCatConfig, toAllCatConfigs, _resetCachedConfig } = await import(
  '../../dist/config/cat-config-loader.js'
);
const { dshOmitsAcpSessionMcp, prepareDshAcpSpawnForProject } = await import(
  '../../dist/domains/cats/services/agents/providers/acp/dsh-acp-bootstrap.js'
);

const SLIM_MCP = [
  'cat-cafe-memory',
  'cat-cafe-collab',
  'cat-cafe-signals',
  'zai-mcp-server',
  'zread',
  'web-search-prime',
  'web-reader',
];

function isolateTemplate() {
  const projectRoot = mkdtempSync(join(tmpdir(), 'harness-member-'));
  const templatePath = join(projectRoot, 'cat-template.json');
  copyFileSync(REPO_TEMPLATE_PATH, templatePath);
  return { projectRoot, templatePath };
}

function writeDshFixture() {
  const root = mkdtempSync(join(tmpdir(), 'dsh-fixture-'));
  const binDir = join(root, 'packages', 'examples', 'acp-demo', 'lib');
  mkdirSync(binDir, { recursive: true });
  const bin = join(binDir, 'bin.js');
  writeFileSync(bin, '#!/usr/bin/env node\n');
  const mcpClientLib = join(root, 'packages', 'mcp', 'mcp-client', 'lib');
  mkdirSync(mcpClientLib, { recursive: true });
  writeFileSync(
    join(root, 'packages', 'mcp', 'mcp-client', 'package.json'),
    JSON.stringify({ name: '@deepseek-ai/dsh-mcp-client', type: 'module', main: 'lib/index.js' }),
  );
  writeFileSync(join(mcpClientLib, 'index.js'), 'export default {}\n');
  const configDir = join(root, 'examples', 'acp-agent');
  mkdirSync(configDir, { recursive: true });
  writeFileSync(
    join(configDir, 'cordis.yml'),
    "- id: acp-agent\n  name: '@deepseek-ai/dsh-acp-demo'\n  config:\n    provider: deepseek-official\n    model: deepseek-v4-pro\n",
  );
  return { root, bin, configDir };
}

function withDshRoot(root, fn) {
  const prevRoot = process.env.CAT_CAFE_DSH_ROOT;
  const prevConfig = process.env.CAT_CAFE_DSH_ACP_CONFIG;
  process.env.CAT_CAFE_DSH_ROOT = root;
  delete process.env.CAT_CAFE_DSH_ACP_CONFIG;
  return fn().finally(() => {
    if (prevRoot === undefined) delete process.env.CAT_CAFE_DSH_ROOT;
    else process.env.CAT_CAFE_DSH_ROOT = prevRoot;
    if (prevConfig === undefined) delete process.env.CAT_CAFE_DSH_ACP_CONFIG;
    else process.env.CAT_CAFE_DSH_ACP_CONFIG = prevConfig;
  });
}

describe('Grok Build and DeepSeek Harness member assembly', () => {
  it('resolves Grok Build to ACP stdio and DSH to dsh-acp-demo with family MCP in --config', async () => {
    const { projectRoot, templatePath } = isolateTemplate();
    const fixture = writeDshFixture();
    _resetCachedConfig();
    await withDshRoot(fixture.root, async () => {
      try {
        const all = toAllCatConfigs(loadCatConfig(templatePath));
        const grok = all['grok-build'];
        const dsh = all.dsh;
        const deepseek = all.deepseek;
        const zcode = all.zcode;
        const glm = all.glm;
        assert.ok(grok, 'grok-build must exist in the template roster');
        assert.ok(dsh, 'dsh must exist in the template roster');
        assert.ok(deepseek, 'OpenCode 渊渊 must stay in the roster');
        assert.ok(zcode, 'zcode must exist in the template roster');
        assert.ok(glm, 'OpenCode 橘猫 must stay in the roster');
        assert.equal(grok.clientId, 'acp');
        assert.equal(dsh.clientId, 'acp');
        assert.equal(zcode.clientId, 'acp');
        assert.equal(deepseek.clientId, 'opencode');
        assert.equal(glm.clientId, 'opencode');
        assert.notEqual(dsh.id, deepseek.id);
        assert.notEqual(zcode.id, glm.id);

        const grokAcp = getAcpConfig('grok-build', projectRoot);
        const dshAcp = getAcpConfig('dsh', projectRoot);
        const zcodeAcp = getAcpConfig('zcode', projectRoot);
        assert.ok(grokAcp, 'grok-build must have an acp section');
        assert.ok(dshAcp, 'dsh must have an acp section');
        assert.ok(zcodeAcp, 'zcode must have an acp section');
        assert.equal(grokAcp.command, 'grok');
        assert.equal(dshAcp.command, 'dsh');
        assert.equal(zcodeAcp.command, 'zcode');
        assert.deepEqual(grokAcp.mcpWhitelist, SLIM_MCP);
        assert.deepEqual(dshAcp.mcpWhitelist, SLIM_MCP);
        assert.equal(dshOmitsAcpSessionMcp(dshAcp.command), true);
        assert.equal(dshOmitsAcpSessionMcp(grokAcp.command), false);
        assert.equal(zcode.mcpSupport, true, 'parity: zcode receives the family MCP surface like every member');
        assert.deepEqual(zcodeAcp.mcpWhitelist ?? [], []);

        assert.ok(grokAcp.startupArgs.includes('agent') && grokAcp.startupArgs.includes('stdio'));
        const dshSpawn = await prepareDshAcpSpawnForProject({
          command: dshAcp.command,
          args: dshAcp.startupArgs,
          projectRoot,
          bootstrapCwd: projectRoot,
          model: dsh.defaultModel,
          mcpWhitelist: dshAcp.mcpWhitelist,
          mcpSupport: true,
          catId: dsh.id,
        });
        assert.ok(dshSpawn.ok, dshSpawn.ok ? undefined : dshSpawn.error.message);
        assert.equal(dshSpawn.command, process.execPath);
        assert.equal(dshSpawn.args[0], fixture.bin);
        const overlayPath = dshSpawn.overlayPath;
        assert.equal(dirname(overlayPath), fixture.configDir);
        assert.match(basename(overlayPath), /^cat-cafe-dsh-acp\.[a-f0-9]{64}\.cordis\.yml$/);
        assert.deepEqual(dshSpawn.args.slice(-2), ['--config', overlayPath]);
        const overlayYaml = readFileSync(overlayPath, 'utf-8');
        assert.match(
          overlayYaml,
          new RegExp(`id: acp-agent[\\s\\S]*model: '${dsh.defaultModel}'`),
          'DSH overlay must bind the assembled member model',
        );
        assert.match(overlayYaml, /serverName: 'cat-cafe-memory'/);
        assert.match(overlayYaml, /serverName: 'cat-cafe-collab'/);
        assert.match(overlayYaml, /serverName: 'cat-cafe-signals'/);
        assert.match(overlayYaml, /transport: stdio/);
        assert.match(overlayYaml, /CAT_CAFE_API_URL:/);
        assert.match(overlayYaml, /CAT_CAFE_CREDENTIAL_FILE: !!js process\.env\.CAT_CAFE_CREDENTIAL_FILE/);
        assert.match(overlayYaml, /failOnStartupError: true/);
        assert.doesNotMatch(overlayYaml, /serverName: 'cat-cafe-limb'/);
        assert.doesNotMatch(overlayYaml, /serverName: 'cat-cafe-audio'/);
        assert.doesNotMatch(overlayYaml, /serverName: 'cat-cafe-finance'/);
        assert.match(overlayYaml, /name: '\.\.\/\.\.\/packages\/mcp\/mcp-client\/lib\/index\.js'/);
        assert.ok(overlayYaml.includes('mcp-client'), 'plugin name must be a path containing mcp-client');
        assert.doesNotMatch(overlayYaml, /name: '@deepseek-ai\/dsh-mcp-client'/);
      } finally {
        _resetCachedConfig();
        rmSync(projectRoot, { recursive: true, force: true });
        rmSync(fixture.root, { recursive: true, force: true });
      }
    });
  });

  it('skips DSH registration when the official ACP demo is missing', async () => {
    const { projectRoot, templatePath } = isolateTemplate();
    const prevRoot = process.env.CAT_CAFE_DSH_ROOT;
    const prevConfig = process.env.CAT_CAFE_DSH_ACP_CONFIG;
    const prevPath = process.env.PATH;
    delete process.env.CAT_CAFE_DSH_ROOT;
    delete process.env.CAT_CAFE_DSH_ACP_CONFIG;
    process.env.PATH = '/nonexistent';
    _resetCachedConfig();
    try {
      const all = toAllCatConfigs(loadCatConfig(templatePath));
      const dshAcp = getAcpConfig('dsh', projectRoot);
      assert.ok(dshAcp);
      await assert.rejects(
        prepareConfiguredAcpMember({
          projectRoot,
          config: all.dsh,
          model: all.dsh.defaultModel,
          acpConfig: dshAcp,
        }),
        (error) => error.reason?.code === 'ACP_BOOTSTRAP_UNAVAILABLE' && /dsh-acp-demo|ACP stdio/.test(error.message),
      );
    } finally {
      if (prevRoot === undefined) delete process.env.CAT_CAFE_DSH_ROOT;
      else process.env.CAT_CAFE_DSH_ROOT = prevRoot;
      if (prevConfig === undefined) delete process.env.CAT_CAFE_DSH_ACP_CONFIG;
      else process.env.CAT_CAFE_DSH_ACP_CONFIG = prevConfig;
      process.env.PATH = prevPath;
      _resetCachedConfig();
      rmSync(projectRoot, { recursive: true, force: true });
    }
  });

  it('resolves the slim cat-cafe MCP whitelist through the shipped ACP resolver', async () => {
    const { projectRoot } = isolateTemplate();
    try {
      const grokAcp = getAcpConfig('grok-build', projectRoot);
      const dshAcp = getAcpConfig('dsh', projectRoot);
      assert.ok(grokAcp && dshAcp);
      const grokServers = await resolveAcpMcpServers(projectRoot, grokAcp.mcpWhitelist ?? [], {
        capabilitiesConfig: null,
        mcpSupport: true,
        catId: 'grok-build',
      });
      const dshServers = await resolveAcpMcpServers(projectRoot, dshAcp.mcpWhitelist ?? [], {
        capabilitiesConfig: null,
        mcpSupport: true,
        catId: 'dsh',
      });
      const grokNames = grokServers.map((server) => server.name);
      const dshNames = dshServers.map((server) => server.name);
      assert.ok(
        grokNames.some((name) => name === 'cat-cafe' || name.startsWith('cat-cafe')),
        `Grok Build MCP resolve must include family servers, got ${grokNames.join(',')}`,
      );
      assert.ok(
        dshNames.some((name) => name === 'cat-cafe' || name.startsWith('cat-cafe')),
        `DeepSeek Harness MCP resolve must include family servers, got ${dshNames.join(',')}`,
      );
    } finally {
      rmSync(projectRoot, { recursive: true, force: true });
    }
  });

  it('upgrades a persisted catalog pinning the pre-zai slim whitelist, for both harness members', () => {
    const { projectRoot, templatePath } = isolateTemplate();
    try {
      const template = JSON.parse(readFileSync(templatePath, 'utf-8'));
      const LEGACY_PIN = ['cat-cafe-memory', 'cat-cafe-collab', 'cat-cafe-signals'];
      // Both members still pin the exact pre-zai shipped default.
      const breeds = ['grok-build', 'dsh'].map((breedId) => {
        const breed = structuredClone(template.breeds.find((candidate) => candidate.id === breedId));
        breed.variants[0].acp.mcpWhitelist = [...LEGACY_PIN];
        return breed;
      });
      const catalogPath = join(projectRoot, '.cat-cafe', 'cat-catalog.json');
      mkdirSync(dirname(catalogPath), { recursive: true });
      writeFileSync(catalogPath, JSON.stringify({ version: template.version, breeds }));

      const original = readFileSync(catalogPath, 'utf-8');
      // Member reads project compatibility without mutating the stored catalog.
      for (const catId of ['grok-build', 'dsh']) {
        assert.deepEqual(
          getAcpConfig(catId, projectRoot)?.mcpWhitelist,
          SLIM_MCP,
          `${catId}: legacy default pin upgrades to the shipped 7`,
        );
      }

      assert.equal(readFileSync(catalogPath, 'utf-8'), original);
      bootstrapCatCatalog(projectRoot, templatePath);
      const saved = readFileSync(catalogPath, 'utf-8');
      const persisted = JSON.parse(saved);
      for (const breedId of ['grok-build', 'dsh']) {
        const persistedBreed = persisted.breeds.find((breed) => breed.id === breedId);
        assert.deepEqual(
          persistedBreed.variants[0].acp.mcpWhitelist,
          SLIM_MCP,
          `${breedId}: upgraded whitelist written back to the catalog`,
        );
        assert.deepEqual(
          getAcpConfig(breedId, projectRoot)?.mcpWhitelist,
          SLIM_MCP,
          `${breedId}: reload from the upgraded catalog stays at the shipped 7`,
        );
      }
      bootstrapCatCatalog(projectRoot, templatePath);
      assert.equal(readFileSync(catalogPath, 'utf-8'), saved);
    } finally {
      _resetCachedConfig();
      rmSync(projectRoot, { recursive: true, force: true });
    }
  });

  it('leaves customized whitelists untouched by the pre-zai pin migration', () => {
    const { projectRoot, templatePath } = isolateTemplate();
    try {
      const template = JSON.parse(readFileSync(templatePath, 'utf-8'));
      // Both members carry user-customized lists that differ from the legacy
      // default pin in content and length — the migration must not touch them.
      const customizations = {
        'grok-build': ['cat-cafe-memory', 'zread'],
        dsh: ['cat-cafe-memory'],
      };
      const breeds = ['grok-build', 'dsh'].map((breedId) => {
        const breed = structuredClone(template.breeds.find((candidate) => candidate.id === breedId));
        breed.variants[0].acp.mcpWhitelist = [...customizations[breedId]];
        return breed;
      });
      const catalogPath = join(projectRoot, '.cat-cafe', 'cat-catalog.json');
      mkdirSync(dirname(catalogPath), { recursive: true });
      writeFileSync(catalogPath, JSON.stringify({ version: template.version, breeds }));

      for (const [catId, expected] of Object.entries(customizations)) {
        assert.deepEqual(
          getAcpConfig(catId, projectRoot)?.mcpWhitelist,
          expected,
          `${catId}: customized whitelist is the user decision and must not be touched`,
        );
      }
      const persisted = JSON.parse(readFileSync(catalogPath, 'utf-8'));
      for (const [breedId, expected] of Object.entries(customizations)) {
        const persistedBreed = persisted.breeds.find((breed) => breed.id === breedId);
        assert.deepEqual(persistedBreed.variants[0].acp.mcpWhitelist, expected);
      }
    } finally {
      _resetCachedConfig();
      rmSync(projectRoot, { recursive: true, force: true });
    }
  });
});
