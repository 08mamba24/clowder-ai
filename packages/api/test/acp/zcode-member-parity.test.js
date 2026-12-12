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

const { ensureZcodeIsolatedHome, zcodeAppServerEnv } = await import(
  join(DIST, 'acp', 'zcode', 'zcode-acp-protocol.js')
);
const { toZcodeNativeMcpServers } = await import(join(DIST, 'acp', 'zcode', 'zcode-acp-mcp.js'));
const { AcpAgentService } = await import(join(DIST, 'acp', 'AcpAgentService.js'));

test('parity: ZCode keeps an isolated HOME and restores host git/gh through PATH shims', () => {
  const root = mkdtempSync(join(tmpdir(), 'zcode-host-tools-'));
  const hostHome = join(root, 'host');
  const hostBin = join(root, 'host-bin');
  const isolated = join(root, 'isolated');
  mkdirSync(hostHome, { recursive: true });
  mkdirSync(hostBin, { recursive: true });
  for (const tool of ['git', 'gh']) {
    writeFileSync(join(hostBin, tool), '#!/bin/sh\necho "HOME=$HOME"\n', { mode: 0o755 });
  }
  const parent = {
    PATH: `${hostBin}:/usr/bin:/bin`,
    HOME: hostHome,
    XDG_CONFIG_HOME: join(hostHome, '.config'),
    CAT_CAFE_GH_READ_CARRIER: 'lease',
    ZCODE_PREINSTALLED_TOOLS_AVAILABLE: '1',
  };
  try {
    ensureZcodeIsolatedHome(isolated, parent);
    const env = zcodeAppServerEnv(parent, isolated);
    const shimDir = join(isolated, 'host-home-bin');

    // The CLI resolves its user config and session DB from $HOME alone
    // (`~/.zcode/cli/config.json`, `~/.zcode/cli/db/db.sqlite`); neither
    // ZCODE_DATA_BASE_DIR nor ZCODE_HOME redirects that lookup. The host file
    // holds the operator's desktop MCP servers and they really do get spawned.
    assert.equal(env.HOME, isolated, 'the app-server HOME stays isolated');
    assert.equal(env.USERPROFILE, isolated);
    assert.equal(env.ZCODE_DATA_BASE_DIR, isolated, 'model account/session data stays isolated');
    assert.equal(env.ZCODE_HOME, join(isolated, '.zcode'), 'helper state stays inside the isolated tree');
    assert.equal(
      env.ZCODE_PREINSTALLED_TOOLS_AVAILABLE,
      undefined,
      'the CLI must not prepend its own tools ahead of the host-HOME shims',
    );
    assert.equal(env.PATH, `${shimDir}:${parent.PATH}`, 'the host git/gh shims come first');
    assert.equal(env.CAT_CAFE_GH_READ_CARRIER, undefined, 'guarded gh delegates to the real gh, like every member');
    assert.equal(env.GH_CONFIG_DIR, undefined, 'gh finds the host auth store through the shim HOME');
    assert.equal(env.GIT_CONFIG_GLOBAL, undefined, 'git does its own host lookup through the shim HOME');

    // The shim hands the tool back the host HOME, exactly like an ordinary shell.
    const git = spawnSync(join(shimDir, 'git'), [], { env, encoding: 'utf8' });
    assert.equal(git.status, 0, git.stderr);
    assert.equal(git.stdout.trim(), `HOME=${hostHome}`, 'git runs with the host HOME');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('parity: a tool missing from the host PATH gets no broken shim', () => {
  const root = mkdtempSync(join(tmpdir(), 'zcode-no-tool-'));
  const hostHome = join(root, 'host');
  const isolated = join(root, 'isolated');
  mkdirSync(hostHome, { recursive: true });
  try {
    ensureZcodeIsolatedHome(isolated, { HOME: hostHome, PATH: join(root, 'nowhere-bin') });
    assert.equal(existsSync(join(isolated, 'host-home-bin', 'git')), false, 'no wrapper without a real tool');
    const env = zcodeAppServerEnv({ HOME: hostHome, PATH: join(root, 'nowhere-bin') }, isolated);
    assert.equal(
      env.PATH,
      `${join(isolated, 'host-home-bin')}:${join(root, 'nowhere-bin')}`,
      'the shim dir stays first even when it holds no wrapper',
    );
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('parity: the shims drop themselves from PATH so a delegating wrapper cannot recurse', () => {
  const root = mkdtempSync(join(tmpdir(), 'zcode-no-recurse-'));
  const hostHome = join(root, 'host');
  const hostBin = join(root, 'host-bin');
  const isolated = join(root, 'isolated');
  mkdirSync(hostHome, { recursive: true });
  mkdirSync(hostBin, { recursive: true });
  // The host gh is itself a guarded wrapper that delegates by re-resolving
  // `gh` through PATH (CAT_CAFE_REAL_GH_PATH ?? 'gh'). A shim left in PATH
  // makes it call the shim again, which re-enters the wrapper forever: the
  // observed symptom is a silent hang, not an error.
  writeFileSync(join(hostBin, 'gh'), '#!/bin/sh\necho "$PATH"\n', { mode: 0o755 });
  const parent = { HOME: hostHome, PATH: `${hostBin}:/usr/bin:/bin` };
  try {
    ensureZcodeIsolatedHome(isolated, parent);
    const env = zcodeAppServerEnv(parent, isolated);
    const out = spawnSync(join(isolated, 'host-home-bin', 'gh'), [], { env, encoding: 'utf8' });
    assert.equal(out.status, 0, out.stderr);
    assert.equal(out.stdout.trim(), parent.PATH, 'the delegating tool no longer sees the shim directory');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('parity: the real git resolves the host custom-XDG identity through the shim', () => {
  const root = mkdtempSync(join(tmpdir(), 'zcode-custom-xdg-'));
  const hostHome = join(root, 'host');
  const hostXdg = join(root, 'host-xdg');
  const isolated = join(root, 'isolated');
  mkdirSync(join(hostXdg, 'git'), { recursive: true });
  mkdirSync(hostHome, { recursive: true });
  mkdirSync(isolated, { recursive: true });
  writeFileSync(join(hostXdg, 'git', 'config'), '[user]\n\tname = XDG User\n');
  try {
    const parent = { HOME: hostHome, XDG_CONFIG_HOME: hostXdg, PATH: process.env.PATH };
    ensureZcodeIsolatedHome(isolated, parent);
    const env = zcodeAppServerEnv(parent, isolated);
    assert.equal(env.XDG_CONFIG_HOME, hostXdg, 'the host custom XDG is inherited, not replaced by the isolated home');
    const git = spawnSync(join(isolated, 'host-home-bin', 'git'), ['config', '--get', 'user.name'], {
      cwd: hostHome,
      env,
      encoding: 'utf8',
    });
    assert.equal(git.status, 0, git.stderr);
    assert.equal(git.stdout.trim(), 'XDG User', 'the real git tool resolves the host custom-XDG identity');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('parity: both host git globals keep git’s own precedence', () => {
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
    const parent = { HOME: hostHome, XDG_CONFIG_HOME: hostXdg, PATH: process.env.PATH };
    ensureZcodeIsolatedHome(isolated, parent);
    const env = zcodeAppServerEnv(parent, isolated);
    const shim = join(isolated, 'host-home-bin', 'git');
    const name = spawnSync(shim, ['config', '--get', 'user.name'], { cwd: hostHome, env, encoding: 'utf8' });
    assert.equal(name.status, 0, name.stderr);
    assert.equal(name.stdout.trim(), 'Home User', '~/.gitconfig keeps git’s normal last-wins precedence');
    const email = spawnSync(shim, ['config', '--get', 'user.email'], { cwd: hostHome, env, encoding: 'utf8' });
    assert.equal(email.status, 0, email.stderr);
    assert.equal(email.stdout.trim(), 'xdg@example.invalid', 'the custom-XDG file is not dropped');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('parity: host includeIf "gitdir:~/..." resolves with the member environment', () => {
  const root = mkdtempSync(join(tmpdir(), 'zcode-includeif-'));
  const hostHome = join(root, 'host');
  const repo = join(hostHome, 'codespace', 'repo');
  const isolated = join(root, 'isolated');
  mkdirSync(join(hostHome, 'codespace'), { recursive: true });
  mkdirSync(repo, { recursive: true });
  mkdirSync(isolated, { recursive: true });
  // Astra 6.3 repro: identity only exists through a ~-anchored includeIf and
  // auto-detection is disabled, so a wrong HOME reports "no email".
  writeFileSync(
    join(hostHome, '.gitconfig'),
    '[user]\n\tuseConfigOnly = true\n[includeIf "gitdir:~/codespace/"]\n\tpath = ~/codespace/identity.gitconfig\n',
  );
  writeFileSync(
    join(hostHome, 'codespace', 'identity.gitconfig'),
    '[user]\n\tname = Codespace User\n\temail = codespace@example.invalid\n',
  );
  const init = spawnSync('git', ['init', '-q'], {
    cwd: repo,
    env: { ...process.env, HOME: hostHome },
    encoding: 'utf8',
  });
  assert.equal(init.status, 0, init.stderr);
  try {
    const parent = { HOME: hostHome, PATH: process.env.PATH };
    ensureZcodeIsolatedHome(isolated, parent);
    const env = zcodeAppServerEnv(parent, isolated);
    const ident = spawnSync(join(isolated, 'host-home-bin', 'git'), ['var', 'GIT_AUTHOR_IDENT'], {
      cwd: repo,
      env,
      encoding: 'utf8',
    });
    assert.equal(ident.status, 0, ident.stderr);
    assert.match(ident.stdout, /codespace@example\.invalid/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('parity: legacy isolated-HOME keychain mappings are removed without touching foreign data', () => {
  const root = mkdtempSync(join(tmpdir(), 'zcode-keychain-'));
  const hostHome = join(root, 'host');
  const hostKeychains = join(hostHome, 'Library', 'Keychains');
  // The host deliberately has no login.keychain-db: the old whole-dir link must
  // still be migrated (the previous early return skipped it).
  mkdirSync(hostKeychains, { recursive: true });
  const parent = { HOME: hostHome };
  try {
    // Case 1: the old whole-store link is removed even without a host login keychain.
    const legacy = join(root, 'legacy');
    mkdirSync(join(legacy, 'Library'), { recursive: true });
    symlinkSync(hostKeychains, join(legacy, 'Library', 'Keychains'), 'dir');
    ensureZcodeIsolatedHome(legacy, parent, 'darwin');
    assert.equal(existsSync(join(legacy, 'Library', 'Keychains')), false, 'old whole-dir link is gone');
    assert.equal(existsSync(join(hostKeychains, 'login.keychain-db')), false, 'nothing was created in the host store');

    // Case 2: a fresh isolated home gets no keychain mapping at all.
    const fresh = join(root, 'fresh');
    ensureZcodeIsolatedHome(fresh, parent, 'darwin');
    assert.equal(existsSync(join(fresh, 'Library')), false, 'the host HOME resolves the keychain now');

    // Case 3: the previous single-file link is removed; the directory and other data stay.
    const existing = join(root, 'existing');
    const existingKeychains = join(existing, 'Library', 'Keychains');
    mkdirSync(existingKeychains, { recursive: true });
    symlinkSync(join(hostKeychains, 'login.keychain-db'), join(existingKeychains, 'login.keychain-db'));
    writeFileSync(join(existingKeychains, 'member-note.txt'), 'keep me');
    ensureZcodeIsolatedHome(existing, parent, 'darwin');
    assert.equal(existsSync(join(existingKeychains, 'login.keychain-db')), false, 'our stale file link is removed');
    assert.equal(readFileSync(join(existingKeychains, 'member-note.txt'), 'utf8'), 'keep me');

    // Case 4: a foreign link or non-directory is never written through.
    const foreign = join(root, 'foreign');
    const foreignTarget = join(root, 'somewhere-else');
    mkdirSync(join(foreign, 'Library'), { recursive: true });
    mkdirSync(foreignTarget, { recursive: true });
    writeFileSync(join(foreignTarget, 'foreign-note.txt'), 'leave me');
    symlinkSync(foreignTarget, join(foreign, 'Library', 'Keychains'), 'dir');
    ensureZcodeIsolatedHome(foreign, parent, 'darwin');
    assert.equal(readFileSync(join(foreignTarget, 'foreign-note.txt'), 'utf8'), 'leave me');
    assert.ok(lstatSync(join(foreign, 'Library', 'Keychains')).isSymbolicLink(), 'foreign link stays');
    const blocked = join(root, 'blocked');
    mkdirSync(join(blocked, 'Library'), { recursive: true });
    writeFileSync(join(blocked, 'Library', 'Keychains'), 'not a directory');
    ensureZcodeIsolatedHome(blocked, parent, 'darwin');
    assert.equal(readFileSync(join(blocked, 'Library', 'Keychains'), 'utf8'), 'not a directory');

    // Non-macOS stays a no-op (no keychain mapping was ever created there).
    const linux = join(root, 'linux');
    ensureZcodeIsolatedHome(linux, parent, 'linux');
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
