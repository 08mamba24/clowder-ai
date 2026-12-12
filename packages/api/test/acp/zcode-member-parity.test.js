/**
 * Member-parity contract (2026-12-12 operator decision), ZCode side.
 *
 * ZCode used to receive no family MCP at all (`omitSessionMcpServers`) and gh
 * was narrowed to the eight-command read lease. The member now keeps the same
 * ordinary working surface as every other cat: family MCP on session/new,
 * host gh/git auth, and no host read lease.
 */

import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import {
  existsSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readlinkSync,
  realpathSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = join(here, '..', '..', '..', '..');
const DIST = join(here, '..', '..', 'dist', 'domains', 'cats', 'services', 'agents', 'providers');

const { linkZcodeHostToolState, resolveZcodeHostGhConfigDir, resolveZcodeHostGitGlobalConfig, zcodeAppServerEnv } =
  await import(join(DIST, 'acp', 'zcode', 'zcode-acp-protocol.js'));
const { toZcodeNativeMcpServers } = await import(join(DIST, 'acp', 'zcode', 'zcode-acp-mcp.js'));
const { AcpAgentService } = await import(join(DIST, 'acp', 'AcpAgentService.js'));

test('parity: ZCode keeps host gh/git state and no longer activates the read-only gh carrier', () => {
  const hostHome = mkdtempSync(join(tmpdir(), 'zcode-host-home-'));
  const parent = {
    PATH: '/opt/homebrew/bin:/usr/bin:/bin',
    HOME: hostHome,
    CAT_CAFE_GH_READ_CARRIER: 'lease',
  };
  try {
    const env = zcodeAppServerEnv(parent, '/tmp/isolated-home');
    assert.equal(env.HOME, '/tmp/isolated-home', 'model account/session data stays isolated');
    assert.equal(env.CAT_CAFE_GH_READ_CARRIER, undefined, 'guarded gh must delegate to the real gh, like every member');
    assert.equal(env.GH_CONFIG_DIR, join(hostHome, '.config', 'gh'), 'gh reads the host auth store');
    assert.equal(env.GIT_CONFIG_GLOBAL, join(hostHome, '.gitconfig'), 'git reads host identity + gh credential helper');
    assert.equal(env.PATH, parent.PATH, 'the ordinary tool PATH (guarded gh included) is untouched');

    const explicit = zcodeAppServerEnv(
      { HOME: hostHome, GH_CONFIG_DIR: '/custom/gh', GIT_CONFIG_GLOBAL: '/custom/gitconfig' },
      '/tmp/isolated-home',
    );
    assert.equal(explicit.GH_CONFIG_DIR, '/custom/gh');
    assert.equal(explicit.GIT_CONFIG_GLOBAL, '/custom/gitconfig');
  } finally {
    rmSync(hostHome, { recursive: true, force: true });
  }
});

test('parity: git/gh follow a custom host XDG instead of silently reading only ~/.config', () => {
  const root = mkdtempSync(join(tmpdir(), 'zcode-custom-xdg-'));
  const hostHome = join(root, 'host');
  const hostXdg = join(root, 'host-xdg');
  const isolated = join(root, 'isolated');
  mkdirSync(join(hostXdg, 'git'), { recursive: true });
  mkdirSync(join(hostXdg, 'gh'), { recursive: true });
  mkdirSync(isolated, { recursive: true });
  writeFileSync(join(hostXdg, 'git', 'config'), '[user]\n\tname = XDG User\n');
  writeFileSync(join(hostXdg, 'gh', 'config.yml'), 'editor: xdg\n');
  try {
    const parent = { HOME: hostHome, XDG_CONFIG_HOME: hostXdg };
    assert.equal(resolveZcodeHostGhConfigDir(parent), join(hostXdg, 'gh'));
    assert.equal(resolveZcodeHostGitGlobalConfig(parent, isolated), join(hostXdg, 'git', 'config'));

    const env = zcodeAppServerEnv(parent, isolated);
    assert.equal(env.GH_CONFIG_DIR, join(hostXdg, 'gh'));
    assert.equal(env.GIT_CONFIG_GLOBAL, join(hostXdg, 'git', 'config'));
    assert.equal(env.XDG_CONFIG_HOME, join(isolated, '.config'), 'ZCode data stays in the isolated home');
    const git = spawnSync('git', ['config', '--get', 'user.name'], { env, encoding: 'utf8' });
    assert.equal(git.status, 0, git.stderr);
    assert.equal(git.stdout.trim(), 'XDG User', 'the real git tool resolves the host custom-XDG identity');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('parity: both host git globals are preserved (XDG first, ~/.gitconfig last)', () => {
  const root = mkdtempSync(join(tmpdir(), 'zcode-git-both-'));
  const hostHome = join(root, 'host');
  const hostXdg = join(root, 'host-xdg');
  const isolated = join(root, 'isolated');
  mkdirSync(join(hostXdg, 'git'), { recursive: true });
  mkdirSync(hostHome, { recursive: true });
  mkdirSync(isolated, { recursive: true });
  writeFileSync(join(hostXdg, 'git', 'config'), '[user]\n\tname = XDG User\n\temail = xdg@example.invalid\n');
  writeFileSync(join(hostHome, '.gitconfig'), '[user]\n\tname = Home User\n');
  try {
    const parent = { HOME: hostHome, XDG_CONFIG_HOME: hostXdg };
    const globalConfig = resolveZcodeHostGitGlobalConfig(parent, isolated);
    assert.equal(globalConfig, join(isolated, '.host-gitconfig'), 'a generated include file keeps both sources');
    const body = readFileSync(globalConfig, 'utf8');
    assert.match(body, /include/);
    assert.ok(body.includes(join(hostXdg, 'git', 'config')));
    assert.ok(body.includes(join(hostHome, '.gitconfig')));

    const env = zcodeAppServerEnv(parent, isolated);
    const git = spawnSync('git', ['config', '--get', 'user.name'], { env, encoding: 'utf8' });
    assert.equal(git.status, 0, git.stderr);
    assert.equal(git.stdout.trim(), 'Home User', '~/.gitconfig keeps git’s normal last-wins precedence');
    const email = spawnSync('git', ['config', '--get', 'user.email'], { env, encoding: 'utf8' });
    assert.equal(email.status, 0, email.stderr);
    assert.equal(email.stdout.trim(), 'xdg@example.invalid', 'the custom-XDG file is not dropped');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('parity: only the login keychain is shared; existing dirs and the old whole-dir link are handled', () => {
  const root = mkdtempSync(join(tmpdir(), 'zcode-keychain-'));
  const hostHome = join(root, 'host');
  const hostKeychains = join(hostHome, 'Library', 'Keychains');
  mkdirSync(hostKeychains, { recursive: true });
  writeFileSync(join(hostKeychains, 'login.keychain-db'), 'fake-keychain');
  writeFileSync(join(hostKeychains, 'metadata.keychain-db'), 'fake-metadata');
  const parent = { HOME: hostHome };
  try {
    // Case 1: fresh isolated home gets a narrow file link, not a whole-dir link.
    const fresh = join(root, 'fresh');
    mkdirSync(fresh, { recursive: true });
    linkZcodeHostToolState(fresh, parent, 'darwin');
    const keychainsDir = join(fresh, 'Library', 'Keychains');
    assert.ok(lstatSync(keychainsDir).isDirectory(), 'Keychains is a real directory, not a whole-store symlink');
    const loginLink = join(keychainsDir, 'login.keychain-db');
    assert.ok(lstatSync(loginLink).isSymbolicLink());
    assert.equal(realpathSync(loginLink), realpathSync(join(hostKeychains, 'login.keychain-db')));
    assert.equal(existsSync(join(keychainsDir, 'metadata.keychain-db')), false, 'other keychains stay private');

    // Case 2: a pre-existing real Keychains directory is no longer skipped.
    const existing = join(root, 'existing');
    mkdirSync(join(existing, 'Library', 'Keychains'), { recursive: true });
    linkZcodeHostToolState(existing, parent, 'darwin');
    assert.ok(lstatSync(join(existing, 'Library', 'Keychains', 'login.keychain-db')).isSymbolicLink());

    // Case 3: the previous whole-directory link is migrated, not kept forever.
    const legacy = join(root, 'legacy');
    mkdirSync(join(legacy, 'Library'), { recursive: true });
    symlinkSync(hostKeychains, join(legacy, 'Library', 'Keychains'), 'dir');
    linkZcodeHostToolState(legacy, parent, 'darwin');
    const migrated = join(legacy, 'Library', 'Keychains');
    assert.ok(lstatSync(migrated).isDirectory(), 'old whole-dir link is replaced by a real directory');
    assert.equal(readlinkSync(join(migrated, 'login.keychain-db')), join(hostKeychains, 'login.keychain-db'));

    // Case 4: a foreign link or a non-directory is never written through.
    const foreign = join(root, 'foreign');
    const foreignTarget = join(root, 'somewhere-else');
    mkdirSync(join(foreign, 'Library'), { recursive: true });
    mkdirSync(foreignTarget, { recursive: true });
    symlinkSync(foreignTarget, join(foreign, 'Library', 'Keychains'), 'dir');
    linkZcodeHostToolState(foreign, parent, 'darwin');
    assert.equal(existsSync(join(foreignTarget, 'login.keychain-db')), false, 'foreign target must stay untouched');
    const blocked = join(root, 'blocked');
    mkdirSync(join(blocked, 'Library'), { recursive: true });
    writeFileSync(join(blocked, 'Library', 'Keychains'), 'not a directory');
    linkZcodeHostToolState(blocked, parent, 'darwin');
    assert.equal(readFileSync(join(blocked, 'Library', 'Keychains'), 'utf8'), 'not a directory');

    // Non-macOS stays a no-op (no credential mapping on platforms that do not need it).
    const linux = join(root, 'linux');
    mkdirSync(linux, { recursive: true });
    linkZcodeHostToolState(linux, parent, 'linux');
    assert.equal(existsSync(join(linux, 'Library')), false);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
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
