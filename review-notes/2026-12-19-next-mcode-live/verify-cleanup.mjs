import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { OFFICIAL_LAUNCH, runLiveAcceptance } from './live-acceptance.mjs';

// Proves the private credential copy never outlives a run of live-acceptance.mjs.
// Synthetic account data only: no real credential, no MiniMax CLI and no network.
const worktree = fileURLToPath(new URL('../..', import.meta.url));
const script = fileURLToPath(new URL('./live-acceptance.mjs', import.meta.url));
// Stands in for the CLI: reports its pid, stays silent, leaves when stdin closes.
const SILENT_CLI = [
  'require("node:fs").writeFileSync(process.argv[1], String(process.pid));',
  'process.stdin.resume();',
  'process.stdin.on("end", () => process.exit(0));',
  'setInterval(() => {}, 1000);',
].join('');
const SYNTHETIC_AUTH = JSON.stringify({
  records: { 'synthetic\0account': { token: 'not-a-real-credential' } },
});

function sandbox(t, credential) {
  const home = mkdtempSync(join(tmpdir(), 'mcode-verify-home-'));
  const tmp = mkdtempSync(join(tmpdir(), 'mcode-verify-tmp-'));
  t.after(() => {
    rmSync(home, { recursive: true, force: true });
    rmSync(tmp, { recursive: true, force: true });
  });
  const authDir = join(home, '.minimax/auth/prod/cn/mcode-public');
  mkdirSync(authDir, { recursive: true });
  writeFileSync(join(home, '.minimax/config.yaml'), 'model: synthetic\n');
  if (credential !== 'missing') writeFileSync(join(authDir, 'auth.json'), credential);
  return {
    home,
    tmp,
    privateRoots: () => readdirSync(tmp).filter((name) => name.startsWith('mcode-next-acceptance-')),
  };
}

test('a missing credential file leaves no private copy behind', async (t) => {
  const box = sandbox(t, 'missing');
  const report = await runLiveAcceptance({
    worktree,
    model: 'synthetic/model',
    launch: OFFICIAL_LAUNCH,
    home: box.home,
    tmp: box.tmp,
  });
  assert.equal(report.ok, false);
  assert.equal(report.stage, 'prepare');
  assert.match(report.error, /ENOENT/);
  assert.equal(report.privateDataRemoved, true);
  assert.deepEqual(box.privateRoots(), []);
});

test('an unparsable credential file leaves no private copy behind', async (t) => {
  const box = sandbox(t, '{ not json');
  const report = await runLiveAcceptance({
    worktree,
    model: 'synthetic/model',
    launch: OFFICIAL_LAUNCH,
    home: box.home,
    tmp: box.tmp,
  });
  assert.equal(report.ok, false);
  assert.equal(report.stage, 'prepare');
  assert.deepEqual(box.privateRoots(), []);
});

test('a member that cannot be constructed leaves no private copy behind', async (t) => {
  const box = sandbox(t, SYNTHETIC_AUTH);
  const report = await runLiveAcceptance({
    worktree,
    model: 'synthetic/model',
    launch: OFFICIAL_LAUNCH,
    memberConfig: { clientId: 'antigravity' },
    home: box.home,
    tmp: box.tmp,
  });
  assert.equal(report.ok, false);
  assert.equal(report.stage, 'construct');
  assert.match(report.error, /AGY_IDE_EXECUTION_RETIRED/);
  assert.equal(report.privateDataRemoved, true);
  assert.deepEqual(box.privateRoots(), []);
});

test('SIGTERM during the first turn leaves no private copy behind', { timeout: 60_000 }, async (t) => {
  const box = sandbox(t, SYNTHETIC_AUTH);
  const marker = join(box.tmp, 'silent-cli.pid');
  const child = spawn(process.execPath, [script, worktree, 'synthetic/model', join(box.tmp, 'result.json')], {
    env: {
      HOME: box.home,
      TMPDIR: box.tmp,
      PATH: process.env.PATH,
      LANG: 'en_US.UTF-8',
      MCODE_LIVE_LAUNCH: JSON.stringify({ command: process.execPath, startupArgs: ['-e', SILENT_CLI, '--', marker] }),
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  let output = '';
  child.stdout.on('data', (chunk) => {
    output += chunk;
  });
  child.stderr.on('data', (chunk) => {
    output += chunk;
  });
  t.after(() => {
    if (child.exitCode === null && child.signalCode === null) child.kill('SIGKILL');
  });
  const deadline = Date.now() + 30_000;
  while (!existsSync(marker) && Date.now() < deadline) await delay(50);
  assert.ok(existsSync(marker), `the silent CLI never started:\n${output.slice(-2000)}`);
  const silentCli = Number(readFileSync(marker, 'utf8'));
  t.after(() => {
    try {
      process.kill(silentCli, 'SIGKILL');
    } catch {
      // It already left with its stdin.
    }
  });
  assert.deepEqual(box.privateRoots().length, 1, 'the run owns its private copy while it waits');

  child.kill('SIGTERM');
  const outcome = await new Promise((done) => child.once('close', (code, signal) => done({ code, signal })));

  assert.equal(outcome.signal, 'SIGTERM', output.slice(-2000));
  assert.deepEqual(box.privateRoots(), []);
});
