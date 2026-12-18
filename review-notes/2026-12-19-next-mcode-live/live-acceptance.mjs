import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import {
  chmodSync,
  cpSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { homedir, tmpdir } from 'node:os';
import { basename, dirname, join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

// Isolated live acceptance of the ported MiCode native compaction: the candidate's
// configured member service, the real compaction route and the official MiniMax
// Code CLI. Native data is a private re-indexed copy, as in PR #93's acceptance;
// the daily profile, config and sessions are only read, never written.
// The private copy is removed on every exit path. A failed setup, a failed run and
// a signal all pass through one cleanup; verify-cleanup.mjs proves it with
// synthetic account data.
// Needs the candidate's API build (packages/api/dist).

export const OFFICIAL_LAUNCH = Object.freeze({
  command: '/opt/homebrew/opt/node@24/bin/node',
  startupArgs: ['/opt/homebrew/lib/node_modules/@minimax-ai/code/cli.js', 'acp'],
});

const catId = 'mcode-acceptance';
const threadId = 'acceptance';
const userId = 'acceptance-user';

export async function runLiveAcceptance({
  worktree,
  model = 'minimax/MiniMax-M3#none-thinking',
  launch = OFFICIAL_LAUNCH,
  memberConfig = {},
  home = homedir(),
  tmp = tmpdir(),
}) {
  const log = (value) => console.log(JSON.stringify(value));
  const report = {
    model,
    head: execFileSync('git', ['rev-parse', 'HEAD'], { cwd: worktree, encoding: 'utf8' }).trim(),
    node: process.version,
    startedAt: new Date().toISOString(),
    stage: 'load',
    ok: false,
  };
  // Load first: a missing build must fail before any private copy exists.
  const load = (path) => import(pathToFileURL(join(worktree, 'packages/api', path)).href);
  const { createConfiguredAcpMember } = await load(
    'dist/domains/cats/services/agents/session-contract/configured-acp-member.js',
  );
  const { AgentRegistry } = await load('dist/domains/cats/services/agents/registry/AgentRegistry.js');
  const { ContextEpochOwner } = await load('dist/domains/cats/services/session/context/ContextEpochOwner.js');
  const { InMemoryContextEpochStore } = await load('dist/domains/cats/services/stores/ports/ContextEpochStore.js');
  const { SessionChainStore } = await load('dist/domains/cats/services/stores/ports/SessionChainStore.js');
  const { nativeSessionControlRoutes } = await load('dist/routes/native-session-control-routes.js');
  const { default: Fastify } = await load('node_modules/fastify/fastify.js');

  // From the isolated root on, every failure path passes through the same cleanup.
  report.stage = 'prepare';
  const root = realpathSync(mkdtempSync(join(tmp, 'mcode-next-acceptance-')));
  let removed = false;
  const cleanup = () => {
    if (removed) return;
    removed = true;
    rmSync(root, { recursive: true, force: true });
    // The CLI mirrors its masked runtime events under the temp dir with the same
    // name as the private root; they leave with the copy.
    rmSync(join(tmp, basename(root)), { recursive: true, force: true });
  };
  // A signal removes the copy, then the default termination resumes.
  const onSignal = (signal) => {
    cleanup();
    process.kill(process.pid, signal);
  };
  process.once('exit', cleanup);
  process.once('uncaughtExceptionMonitor', cleanup);
  process.once('SIGINT', onSignal);
  process.once('SIGTERM', onSignal);

  let member;
  let turns = 0;
  const turn = async (prompt, resumeId) => {
    const events = [];
    for await (const event of member.service.invoke(prompt, {
      invocationId: `live-${++turns}`,
      ...(resumeId ? { sessionId: resumeId } : {}),
    }))
      events.push(event);
    const failed = events.find((event) => event.type === 'error');
    if (failed) throw new Error(`turn ${turns} failed: ${JSON.stringify(failed).slice(0, 600)}`);
    const text = events
      .filter((event) => event.type === 'text')
      .map((event) => event.content ?? '')
      .join('');
    return { text, nativeId: events.find((event) => event.type === 'session_init')?.sessionId };
  };

  try {
    chmodSync(root, 0o700);
    const data = join(root, 'data');
    const cwd = join(root, 'workspace');
    mkdirSync(data, { mode: 0o700 });
    mkdirSync(cwd);
    cpSync(join(home, '.minimax/config.yaml'), join(data, 'config.yaml'));
    chmodSync(join(data, 'config.yaml'), 0o600);
    cpSync(join(home, '.minimax/auth'), join(data, 'auth'), {
      recursive: true,
      filter: (path) => !path.endsWith('.lock'),
    });
    // Native file storage keys its copied credential by the auth directory's hash.
    // Re-index only this private test copy; the user's profile stays read-only.
    const authPath = join(data, 'auth/prod/cn/mcode-public/auth.json');
    const authCopy = JSON.parse(readFileSync(authPath, 'utf8'));
    const account = createHash('sha256')
      .update(`${join(data, 'auth')}\0mcode-public`)
      .digest('base64url');
    authCopy.records = Object.fromEntries(
      Object.entries(authCopy.records).map(([key, value]) => [`${key.split('\0')[0]}\0${account}`, value]),
    );
    writeFileSync(authPath, JSON.stringify(authCopy), { mode: 0o600 });

    // The same launch shape the Hub saves for the MiCode members.
    report.stage = 'construct';
    member = createConfiguredAcpMember({
      projectRoot: cwd,
      config: {
        id: catId,
        clientId: 'acp',
        provider: 'mcode',
        defaultModel: model,
        mcpSupport: false,
        configurationSource: 'native_tool',
        env: { MINIMAX_DATA_DIR: data, LOG_LEVEL: 'error' },
        ...memberConfig,
      },
      model,
      acpConfig: { ...launch, pool: { maxLiveProcesses: 1 } },
    });

    report.stage = 'first-turn';
    report.capability = member.service.contextCapability();
    const nonce = `MCodeMemory-${Math.random().toString(16).slice(2, 10)}`;
    const first = await turn(`Do not use tools. Remember this exact code: ${nonce}. Reply only saved.`);
    const nativeId = first.nativeId;
    if (!nativeId) throw new Error('the first turn returned no native session id');
    report.firstTurn = { nativeId, text: first.text.slice(0, 200), metrics: member.getMetrics() };
    log({ stage: 'first-turn', ...report.firstTurn });
    report.stage = 'filler';
    for (let n = 0; n < 3; n++) {
      const filler = await turn(
        `Do not use tools. Keep the code from the previous message. Reply only ok. Reference material ${n}: ${'Harmless synthetic filler for native context compaction. '.repeat(40)}`,
        nativeId,
      );
      log({ stage: 'filler', n, text: filler.text.slice(0, 60) });
    }
    report.beforeCompact = member.getMetrics();

    // Real handler, epoch owner and chain store; only the network socket is bypassed.
    report.stage = 'compact';
    const app = Fastify();
    const sessions = new SessionChainStore();
    const record = sessions.create({
      catId,
      threadId,
      userId,
      cliSessionId: nativeId,
      workingDirectory: cwd,
      compressionCount: 0,
    });
    const registry = new AgentRegistry();
    registry.register(catId, member.service);
    const epoch = new ContextEpochOwner(new InMemoryContextEpochStore());
    await epoch.resolve({
      userId,
      catId,
      threadId,
      disposition: {
        state: 'fresh',
        reason: 'no_prior_session',
        evidenceRef: 'acceptance',
        runtimeSessionId: nativeId,
      },
    });
    await app.register(nativeSessionControlRoutes, {
      enabled: true,
      agentRegistry: registry,
      contextEpochOwner: epoch,
      sessionChainStore: sessions,
      threadStore: {
        async get() {
          return { id: threadId, createdBy: userId };
        },
      },
      deliveryCursorStore: {
        async getCursor() {
          return 'cursor-before';
        },
        async getSeenCursor() {
          return 'seen-before';
        },
      },
    });
    const compactStarted = Date.now();
    const response = await app.inject({
      method: 'POST',
      url: `/api/threads/${threadId}/sessions/${catId}/compact-native`,
      headers: { 'x-cat-cafe-user': userId },
      payload: { sessionId: nativeId },
    });
    report.compact = {
      status: response.statusCode,
      body: response.json(),
      elapsedMs: Date.now() - compactStarted,
      metrics: member.getMetrics(),
    };
    await app.close();
    log({ stage: 'compact', ...report.compact });
    const stored = sessions.get(record.id);
    report.stored = { compressionCount: stored.compressionCount, contextHealth: stored.contextHealth ?? null };
    if (response.statusCode !== 200 || report.compact.body.outcome !== 'observed')
      throw new Error(
        `native compaction was not observed: ${response.statusCode} ${JSON.stringify(report.compact.body)}`,
      );
    if (stored.compressionCount !== 1) throw new Error('the compaction journal did not record exactly one event');
    if (report.compact.body.contextUsageStatus !== 'unavailable' && !stored.contextHealth?.windowTokens)
      throw new Error('neither native usage nor an explicit unavailable result was reported');

    report.stage = 'continuation';
    const after = await turn(
      'Do not use tools. What exact code did I ask you to remember? Reply only that code.',
      nativeId,
    );
    report.continuation = { nativeId: after.nativeId, text: after.text.slice(0, 200), metrics: member.getMetrics() };
    log({ stage: 'continuation', ...report.continuation });
    if (after.nativeId !== nativeId) throw new Error('the continuation ran in a different native session');
    if (!after.text.includes(nonce)) throw new Error('same-session memory continuation failed');
    report.ok = true;
  } catch (error) {
    report.ok = false;
    report.error = String(error?.stack ?? error).slice(0, 2000);
  } finally {
    await member?.stop().catch(() => undefined);
    if (member) report.metricsAfterStop = member.getMetrics();
    cleanup();
    process.off('exit', cleanup);
    process.off('uncaughtExceptionMonitor', cleanup);
    process.off('SIGINT', onSignal);
    process.off('SIGTERM', onSignal);
    report.privateDataRemoved = !existsSync(root) && !existsSync(join(tmp, basename(root)));
    report.finishedAt = new Date().toISOString();
  }
  return report;
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const [worktree, model, resultPath] = process.argv.slice(2);
  if (!resultPath) throw new Error('usage: live-acceptance.mjs <worktree> <model> <result.json>');
  // Verification only: lets verify-cleanup.mjs swap the official CLI for a silent stub.
  const launch = process.env.MCODE_LIVE_LAUNCH ? JSON.parse(process.env.MCODE_LIVE_LAUNCH) : OFFICIAL_LAUNCH;
  const report = await runLiveAcceptance({ worktree, model, launch });
  writeFileSync(resultPath, JSON.stringify(report, null, 2), { mode: 0o600 });
  console.log(JSON.stringify({ stage: 'done', ok: report.ok, result: resultPath, error: report.error }));
  process.exitCode = report.ok ? 0 : 1;
}
