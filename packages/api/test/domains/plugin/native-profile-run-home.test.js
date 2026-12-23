import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { existsSync, mkdirSync, mkdtempSync, realpathSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { basename, dirname, join } from 'node:path';
import { test } from 'node:test';
import { setTimeout as delay } from 'node:timers/promises';
import Database from 'better-sqlite3';
import { ensureAgentProfileDirectory } from '../../../dist/domains/plugin/declared/agent-adapter/agent-file-resources.js';
import { createAgentLaunchHome } from '../../../dist/domains/plugin/declared/agent-adapter/launch/agent-launch-gatekeeper.js';
import { parseNativeTurnOwner } from '../../../dist/domains/plugin/declared/agent-adapter/native-profile-lease/store.js';
import { readUnixProcessSnapshotSync, sameUnixProcess } from '../../../dist/utils/cli-process-ownership.js';
import { acquireProfileTurn, profileLeaseLayout } from '../../helpers/native-profile-lease-fixture.js';
import { retiredProfileOwnerEvidence } from '../../helpers/retired-process-identity.js';

const launchHomeNameUrl = new URL(
  '../../../dist/domains/plugin/declared/agent-adapter/launch/agent-launch-home-name.js',
  import.meta.url,
);
const tables = [
  ['native_conversation_turn', 'conversation_id'],
  ['native_profile_turn', 'slot'],
];
/** The two Host calls that give a native launch its run home under a profile. */
const createProfileRunHome = (home) =>
  ensureAgentProfileDirectory(home, profileLeaseLayout.runDirectory).then((runs) => createAgentLaunchHome(runs));
const credentialIn = (run) =>
  join(run, '.gemini/config/cat-cafe-credentials/aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa.json');
const parseOwner = (profileHome, runHome) =>
  parseNativeTurnOwner(
    JSON.stringify({
      identity: { pid: 4242, ppid: 1, pgid: 4242, startedAt: 'Tue Dec 23 21:20:30 2026' },
      dataRoot: 'C:\\isolated\\data-root',
      runHome,
    }),
    profileHome,
    profileLeaseLayout,
  );

function profile(t, prefix) {
  // The Host only leases profiles that are real paths: createAgentLaunchHome resolves its base.
  const home = realpathSync(mkdtempSync(join(tmpdir(), prefix)));
  t.after(() => rmSync(home, { recursive: true, force: true, maxRetries: 3 }));
  return home;
}

function ownerRow(home, table, key, value) {
  const db = new Database(join(home, '.cat-cafe-native-turn.sqlite'), { readonly: true });
  try {
    return JSON.parse(db.prepare(`SELECT owner FROM ${table} WHERE ${key} = ?`).get(value).owner);
  } finally {
    db.close();
  }
}

/** Present a crashed API's rows exactly as a restart finds them: same run home, dead owner. */
function markOwnerRetired(home, runHome, retired) {
  const db = new Database(join(home, '.cat-cafe-native-turn.sqlite'));
  try {
    for (const [table, key] of tables) {
      for (const row of db.prepare(`SELECT ${key} AS k, owner FROM ${table}`).all()) {
        const owner = JSON.parse(row.owner);
        if (owner.runHome !== runHome) continue;
        const next = { ...owner, ...retired, dataRoot: join(home, 'isolated-data') };
        db.prepare(`UPDATE ${table} SET owner = ? WHERE ${key} = ?`).run(JSON.stringify(next), row.k);
      }
    }
  } finally {
    db.close();
  }
}

test('a lease owner accepts every run-home name the Host has generated', async (t) => {
  const home = 'C:\\isolated\\profiles\\qa';
  const runHome = (name) => join(home, profileLeaseLayout.runDirectory, name);
  // Before #2347 the Host created run homes with mkdtemp(join(runs, 'run-')).
  for (const name of ['run-Ab3xY9', 'run-0']) {
    assert.equal(parseOwner(home, runHome(name)).runHome, runHome(name));
  }
  // The current POSIX generator, through the real createAgentLaunchHome.
  const current = profile(t, 'native-run-home-posix-');
  const generated = await createProfileRunHome(current);
  assert.match(basename(generated), /^agent-launch-/);
  assert.equal(parseOwner(current, generated).runHome, generated);
  // The current Windows generator: agent-launch-<randomUUID()>.
  const { agentLaunchHomeName } = await import(launchHomeNameUrl.href);
  for (let index = 0; index < 8; index++) {
    const path = runHome(agentLaunchHomeName());
    assert.equal(parseOwner(home, path).runHome, path);
  }
});

test('a lease owner still refuses run homes outside the generator contract', () => {
  const home = 'C:\\isolated\\profiles\\qa';
  const { runDirectory } = profileLeaseLayout;
  const uuid = '3f2a9c1e-0b47-4d8e-9a6f-2c5b7d8e9f01';
  const rejected = [
    'run-',
    'run-abc-def',
    'run-abc.def',
    'run_abcdef',
    'agent-launch',
    'agent-launch-',
    'agent-launch-abcdefg',
    'agent-launch-abc.def',
    'agent-launch-abc_def',
    'agent-launch-/abcdef',
    'agent-launch-abc/def',
    'Agent-Launch-abcdef',
    'launch-abcdef',
    uuid,
    'agent-launch-3f2a9c1e0b474d8e9a6f2c5b7d8e9f01',
    `agent-launch-${uuid.toUpperCase()}`,
    '..',
    '.',
    '.gemini',
  ];
  for (const name of rejected) {
    const path = join(home, runDirectory, name);
    assert.throws(() => parseOwner(home, path), /invalid run directory/, name);
  }
  // A present run home must be a path: anything else downgrades the proof it stands for.
  for (const value of [null, '', 123, {}, true]) {
    assert.throws(() => parseOwner(home, value), /invalid run directory/, String(value));
  }
  // A generated name still belongs to exactly this profile's run directory.
  for (const path of [
    join(home, 'agent-launch-Ab3xY9'),
    join(home, runDirectory, 'agent-launch-Ab3xY9', 'agent-launch-Cd4eZ0'),
    join(home, 'other-profile', runDirectory, 'agent-launch-Ab3xY9'),
    join(home, runDirectory, '..', 'agent-launch-Ab3xY9'),
  ]) {
    assert.throws(() => parseOwner(home, path), /invalid run directory/, path);
  }
});

for (const redirected of [false, true]) {
  test(
    'a restart residual lease written with the current run home is taken over once its owner is proven retired (redirected=' +
      redirected +
      ')',
    async (t) => {
      const home = profile(t, 'native-run-home-restart-');
      const retired = await retiredProfileOwnerEvidence(t, join(home, 'isolated-data'));
      const restarted = await createProfileRunHome(home);
      const live = await createProfileRunHome(home);
      for (const run of [restarted, live]) {
        mkdirSync(dirname(credentialIn(run)), { recursive: true });
        writeFileSync(credentialIn(run), '{}');
      }
      // acquireNativeProcessLease records the launch run home on the turn and on the profile slot.
      const crashed = [
        await acquireProfileTurn(home, 'restarted-api-turn', {
          conversationId: 'A',
          invocationId: 'restarted-invocation',
          runHome: restarted,
        }),
        await acquireProfileTurn(home, 'restarted-api-slot', { runHome: restarted }),
      ];
      const survivor = await acquireProfileTurn(home, 'live-b', { conversationId: 'B', runHome: live });
      try {
        markOwnerRetired(home, restarted, retired);
        assert.equal(ownerRow(home, 'native_conversation_turn', 'conversation_id', 'A').runHome, restarted);
        assert.equal(ownerRow(home, 'native_profile_turn', 'slot', 1).runHome, restarted);
        if (redirected) {
          rmSync(restarted, { recursive: true });
          symlinkSync(live, restarted, process.platform === 'win32' ? 'junction' : 'dir');
          await assert.rejects(acquireProfileTurn(home, 'next-a', { conversationId: 'A' }), /ancestor is unsafe/);
        } else {
          const nextTurn = await acquireProfileTurn(home, 'next-a', { conversationId: 'A' });
          const nextSlot = await acquireProfileTurn(home, 'next-slot');
          await Promise.all([nextTurn(), nextSlot()]);
          assert.equal(existsSync(credentialIn(restarted)), false, 'the retired run loses its orphan credentials');
        }
        assert.equal(existsSync(credentialIn(live)), true, 'a live conversation keeps its credentials');
        await assert.rejects(acquireProfileTurn(home, 'next-b', { conversationId: 'B' }), /Another native turn/);
      } finally {
        await Promise.all([...crashed, survivor].map((release) => release()));
      }
    },
  );
}

test(
  'a draining provider carrying the current run home keeps the residual lease fenced',
  { skip: process.platform === 'win32' },
  async (t) => {
    const home = profile(t, 'native-run-home-drain-');
    const retired = await retiredProfileOwnerEvidence(t, join(home, 'isolated-data'));
    const restarted = await createProfileRunHome(home);
    const marker = `--gemini_dir=${join(restarted, '.gemini')}`;
    // `--` keeps the launch argument out of node's own option parsing.
    const provider = spawn(process.execPath, ['-e', 'setInterval(() => {}, 1000)', '--', marker], {
      detached: true,
      stdio: 'ignore',
      // Linux snapshots read /proc/<pid>/environ, not argv.
      env: { ...process.env, CAT_CAFE_TEST_RUN_HOME_MARKER: marker },
    });
    provider.unref();
    const crashed = [
      await acquireProfileTurn(home, 'restarted-api-turn', { conversationId: 'A', runHome: restarted }),
      await acquireProfileTurn(home, 'restarted-api-slot', { runHome: restarted }),
    ];
    const alive = () => readUnixProcessSnapshotSync({ pids: [provider.pid] })?.get(provider.pid);
    let identity;
    try {
      for (let index = 0; index < 100 && !identity; index++) {
        identity = alive();
        if (!identity) await delay(20);
      }
      assert.ok(identity, 'the provider is observable before its owner is presented as dead');
      markOwnerRetired(home, restarted, retired);
      await assert.rejects(acquireProfileTurn(home, 'next-a', { conversationId: 'A' }), /Another native turn/);
      process.kill(provider.pid, 'SIGTERM');
      if (provider.exitCode === null && provider.signalCode === null) await once(provider, 'exit');
      for (let index = 0; index < 100 && sameUnixProcess(identity, alive()); index++) await delay(20);
      assert.equal(sameUnixProcess(identity, alive()), false);
      const successor = [
        await acquireProfileTurn(home, 'next-a', { conversationId: 'A' }),
        await acquireProfileTurn(home, 'next-slot'),
      ];
      await Promise.all(successor.map((release) => release()));
    } finally {
      if (identity && sameUnixProcess(identity, alive())) process.kill(provider.pid, 'SIGTERM');
      await Promise.all(crashed.map((release) => release()));
    }
  },
);

test('the launch-home generator and the lease validator share one naming contract', async (t) => {
  const { AGENT_LAUNCH_HOME_PREFIX, agentLaunchHomeName, isAgentLaunchHomeName } = await import(launchHomeNameUrl.href);
  assert.equal(AGENT_LAUNCH_HOME_PREFIX, 'agent-launch-');
  const runs = realpathSync(mkdtempSync(join(tmpdir(), 'agent-launch-homes-')));
  t.after(() => rmSync(runs, { recursive: true, force: true }));
  for (let index = 0; index < 4; index++) {
    const generated = await createAgentLaunchHome(runs);
    assert.equal(dirname(generated), runs);
    assert.ok(isAgentLaunchHomeName(basename(generated)), basename(generated));
  }
  const windows = agentLaunchHomeName();
  assert.match(windows, /^agent-launch-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/);
  assert.ok(isAgentLaunchHomeName(windows));
  for (const name of ['', 'agent-launch-', 'agent-launch-abcdefg', 'agent-launch_abcdef', 'run-abcdef']) {
    assert.equal(isAgentLaunchHomeName(name), false, name);
  }
});
