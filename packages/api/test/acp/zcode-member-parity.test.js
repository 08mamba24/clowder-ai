/**
 * Member-parity contract (2026-12-12 operator decision), ZCode side.
 *
 * ZCode used to receive no family MCP at all (`omitSessionMcpServers`) and gh
 * was narrowed to the eight-command read lease. The member now keeps the same
 * ordinary working surface as every other cat: family MCP on session/new,
 * host gh/git auth, and no host read lease.
 */

import assert from 'node:assert/strict';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = join(here, '..', '..', '..', '..');
const DIST = join(here, '..', '..', 'dist', 'domains', 'cats', 'services', 'agents', 'providers');

const { zcodeAppServerEnv } = await import(join(DIST, 'acp', 'zcode', 'zcode-acp-protocol.js'));
const { toZcodeNativeMcpServers } = await import(join(DIST, 'acp', 'zcode', 'zcode-acp-mcp.js'));
const { AcpAgentService } = await import(join(DIST, 'acp', 'AcpAgentService.js'));

test('parity: ZCode keeps host gh/git state and no longer activates the read-only gh carrier', () => {
  const parent = {
    PATH: '/opt/homebrew/bin:/usr/bin:/bin',
    HOME: '/Users/operator',
    CAT_CAFE_GH_READ_CARRIER: 'lease',
  };
  const env = zcodeAppServerEnv(parent, '/tmp/isolated-home');
  assert.equal(env.HOME, '/tmp/isolated-home', 'model account/session data stays isolated');
  assert.equal(env.CAT_CAFE_GH_READ_CARRIER, undefined, 'guarded gh must delegate to the real gh, like every member');
  assert.equal(env.GH_CONFIG_DIR, '/Users/operator/.config/gh', 'gh reads the host auth store');
  assert.equal(env.GIT_CONFIG_GLOBAL, '/Users/operator/.gitconfig', 'git reads host identity + gh credential helper');
  assert.equal(env.PATH, parent.PATH, 'the ordinary tool PATH (guarded gh included) is untouched');

  const explicit = zcodeAppServerEnv(
    { HOME: '/Users/operator', GH_CONFIG_DIR: '/custom/gh', GIT_CONFIG_GLOBAL: '/custom/gitconfig' },
    '/tmp/isolated-home',
  );
  assert.equal(explicit.GH_CONFIG_DIR, '/custom/gh');
  assert.equal(explicit.GIT_CONFIG_GLOBAL, '/custom/gitconfig');
});

test('parity: native MCP translation keeps stdio/http shapes and fails closed on malformed input', () => {
  const servers = toZcodeNativeMcpServers([
    { name: 'cat-cafe-collab', command: '/usr/bin/node', args: ['/dist/collab.js'], env: [{ name: 'A', value: '1' }] },
    { name: 'remote', type: 'http', url: 'https://example.invalid/mcp', headers: [{ name: 'B', value: '2' }] },
  ]);
  assert.deepEqual(servers, [
    { name: 'cat-cafe-collab', command: '/usr/bin/node', args: ['/dist/collab.js'], env: [{ name: 'A', value: '1' }] },
    { name: 'remote', type: 'http', url: 'https://example.invalid/mcp', headers: [{ name: 'B', value: '2' }] },
  ]);
  assert.throws(() => toZcodeNativeMcpServers([{ name: 'x', args: [] }]), /missing its command/);
  assert.throws(
    () => toZcodeNativeMcpServers([{ name: 'x', command: '/bin/x', args: [1] }]),
    /args must be a string array/,
  );
  assert.throws(() => toZcodeNativeMcpServers([{ name: 'x', type: 'http', url: '' }]), /missing its url/);
  assert.throws(
    () =>
      toZcodeNativeMcpServers([
        { name: 'x', command: '/bin/x', args: [] },
        { name: 'x', command: '/bin/x', args: [] },
      ]),
    /duplicate/,
  );
});

test('parity: ACP session carries the family MCP surface and never opens a read lease', async () => {
  const credsDir = mkdtempSync(join(tmpdir(), 'zcode-parity-creds-'));
  const prevCredsDir = process.env.CAT_CAFE_MCP_CREDS_DIR;
  process.env.CAT_CAFE_MCP_CREDS_DIR = credsDir;
  const requests = [];
  let leaseOpened = 0;
  const client = {
    onCapacity() {},
    offCapacity() {},
    cancelSession() {},
    clearRecentCapacitySignal() {},
    async newSession(_cwd, servers) {
      requests.push(servers);
      return { sessionId: 'native-session' };
    },
    async loadSession(_id, _cwd, servers) {
      requests.push(servers);
      return { sessionId: 'native-session' };
    },
    async *promptStream() {
      yield { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'done' } };
    },
  };
  const pool = { acquire: async () => ({ client, release() {} }), rememberSession() {} };
  try {
    const service = new AcpAgentService({
      catId: 'zcode',
      pool,
      poolKey: { projectPath: tmpdir(), providerProfile: 'test' },
      projectRoot: tmpdir(),
      mcpSupport: true,
      mcpServers: [
        {
          name: 'cat-cafe-collab',
          command: process.execPath,
          args: [join(REPO_ROOT, 'packages', 'mcp-server', 'dist', 'collab.js')],
          env: [],
        },
      ],
    });
    const messages = [];
    for await (const message of service.invoke('post a status update', {
      callbackEnv: {
        CAT_CAFE_API_URL: 'http://127.0.0.1:3004',
        CAT_CAFE_INVOCATION_ID: 'inv-zcode-parity',
        CAT_CAFE_CALLBACK_TOKEN: 'secret-token',
        CAT_CAFE_USER_ID: 'user-zcode',
        CAT_CAFE_CAT_ID: 'zcode',
        CAT_CAFE_THREAD_ID: 'thread-zcode',
      },
      openGitHubReadLease: async () => {
        leaseOpened += 1;
        return {
          token: 'a'.repeat(43),
          queryUrl: 'http://127.0.0.1:43210/api/agent-github-read',
          mcpUrl: 'http://127.0.0.1:43210/api/agent-github-read/mcp',
          revoke() {},
        };
      },
    })) {
      messages.push(message);
    }
    assert.ok(!messages.some((message) => message.type === 'error'), JSON.stringify(messages));
    assert.equal(leaseOpened, 0, 'the ordinary member must not open the host read lease');
    assert.equal(requests.length, 1);
    const servers = requests[0];
    assert.equal(servers.length, 1, 'exactly the family servers are mounted — no read descriptor replacement');
    const collab = servers[0];
    assert.equal(collab.name, 'cat-cafe-collab');
    const env = Object.fromEntries(collab.env.map(({ name, value }) => [name, value]));
    assert.ok(env.CAT_CAFE_CREDENTIAL_FILE, 'family tools carry this turn’s credential file');
    assert.equal(
      env.CAT_CAFE_CALLBACK_TOKEN,
      undefined,
      'the raw callback token is replaced by the credential file, never duplicated into the descriptor',
    );
    assert.equal(env.CAT_CAFE_CAT_ID, 'zcode', 'identity is present so the MCP server knows which member it serves');
  } finally {
    if (prevCredsDir === undefined) delete process.env.CAT_CAFE_MCP_CREDS_DIR;
    else process.env.CAT_CAFE_MCP_CREDS_DIR = prevCredsDir;
    rmSync(credsDir, { recursive: true, force: true });
  }
});
