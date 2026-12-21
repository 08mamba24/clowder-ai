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
import { basename, join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

// Isolated live acceptance of PR #101, the native compaction working directory,
// shaped like the production failure. The member service root and the
// conversation project are two different directories, every turn runs in the
// conversation project, and the session record carries no working directory,
// which is how the invoke pipeline records an ACP carrier's session. The
// compaction goes through the real route over a loopback socket and must load
// the native session in the conversation project; the continuation must stay in
// that native session and remember what was said before the compaction.
// Native data is a private re-indexed copy as in PR #93's acceptance and is
// removed on every exit path; the daily profile, config and sessions are only
// read. Needs the candidate's API build (packages/api/dist). Run it from
// outside the repository: the loaded API modules write data/logs under cwd.

export const OFFICIAL_LAUNCH = Object.freeze({
  command: '/opt/homebrew/opt/node@24/bin/node',
  startupArgs: ['/opt/homebrew/lib/node_modules/@minimax-ai/code/cli.js', 'acp'],
});

const catId = 'mcode-acceptance';
const threadId = 'acceptance';
const userId = 'acceptance-user';

/** A private re-indexed copy of the native credentials; the daily profile stays read-only. */
function copyNativeData(home, data) {
  mkdirSync(data, { mode: 0o700 });
  cpSync(join(home, '.minimax/config.yaml'), join(data, 'config.yaml'));
  chmodSync(join(data, 'config.yaml'), 0o600);
  cpSync(join(home, '.minimax/auth'), join(data, 'auth'), {
    recursive: true,
    filter: (path) => !path.endsWith('.lock'),
  });
  // Native file storage keys its copied credential by the auth directory's hash.
  // Re-index only this private test copy.
  const authPath = join(data, 'auth/prod/cn/mcode-public/auth.json');
  const authCopy = JSON.parse(readFileSync(authPath, 'utf8'));
  const account = createHash('sha256')
    .update(`${join(data, 'auth')}\0mcode-public`)
    .digest('base64url');
  authCopy.records = Object.fromEntries(
    Object.entries(authCopy.records).map(([key, value]) => [`${key.split('\0')[0]}\0${account}`, value]),
  );
  writeFileSync(authPath, JSON.stringify(authCopy), { mode: 0o600 });
}

/**
 * Record every native session/new and session/load with the directory it
 * received. The member service builds its carriers from this same class, so
 * one wrapper sees both the turns and the compact. Returns the restore.
 */
function recordNativeSessions(AcpClient, loads, stageOf) {
  const newSession = AcpClient.prototype.newSession;
  const loadSession = AcpClient.prototype.loadSession;
  AcpClient.prototype.newSession = function (cwd, ...rest) {
    loads.push({ stage: stageOf(), new: true, cwd });
    return newSession.call(this, cwd, ...rest);
  };
  AcpClient.prototype.loadSession = function (sessionId, cwd, ...rest) {
    loads.push({ stage: stageOf(), sessionId, cwd });
    return loadSession.call(this, sessionId, cwd, ...rest);
  };
  return () => {
    AcpClient.prototype.newSession = newSession;
    AcpClient.prototype.loadSession = loadSession;
  };
}

/**
 * Compact through the real route over a loopback socket, then verify what the
 * Host recorded. The session record is written the way the invoke pipeline
 * writes an ACP session: the native id, and no working directory.
 */
async function compactThroughRoute({ modules, member, project, nativeId, loads, report, log }) {
  const {
    Fastify,
    nativeSessionControlRoutes,
    AgentRegistry,
    ContextEpochOwner,
    InMemoryContextEpochStore,
    SessionChainStore,
  } = modules;
  const app = Fastify({ logger: false });
  const sessions = new SessionChainStore();
  const record = sessions.getOrCreateActive({
    catId,
    threadId,
    userId,
    cliSessionId: nativeId,
    compressionCount: 0,
  });
  if (record.workingDirectory) throw new Error('the acceptance record unexpectedly carries a working directory');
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
        return { id: threadId, createdBy: userId, projectPath: project };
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
  await app.listen({ port: 0, host: '127.0.0.1' });
  const loadsBefore = loads.length;
  const started = Date.now();
  let status;
  let body;
  try {
    const response = await fetch(
      `http://127.0.0.1:${app.server.address().port}/api/threads/${threadId}/sessions/${catId}/compact-native`,
      {
        method: 'POST',
        headers: { 'content-type': 'application/json', 'x-cat-cafe-user': userId },
        body: JSON.stringify({ sessionId: nativeId }),
      },
    );
    status = response.status;
    body = await response.json();
  } finally {
    await app.close();
  }
  report.compact = {
    status,
    body,
    elapsedMs: Date.now() - started,
    loads: loads.slice(loadsBefore),
    metrics: member.getMetrics(),
  };
  log({ stage: 'compact', ...report.compact });
  const stored = sessions.get(record.id);
  report.stored = { compressionCount: stored.compressionCount, contextHealth: stored.contextHealth ?? null };
  if (status !== 200 || body.outcome !== 'observed')
    throw new Error(`native compaction was not observed: ${status} ${JSON.stringify(body)}`);
  const compactLoad = report.compact.loads.find((item) => item.sessionId === nativeId);
  if (!compactLoad || realpathSync(compactLoad.cwd) !== realpathSync(project))
    throw new Error(
      `the compact did not load the native session in the conversation project: ${JSON.stringify(report.compact.loads)}`,
    );
  if (stored.compressionCount !== 1) throw new Error('the compaction journal did not record exactly one event');
  if (body.contextUsageStatus !== 'unavailable' && !stored.contextHealth?.windowTokens)
    throw new Error('neither native usage nor an explicit unavailable result was reported');
}

export async function runLiveAcceptance({
  worktree,
  model = 'minimax/MiniMax-M3.1-Flash',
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
    /** Every native session/new and session/load with the directory it received. */
    loads: [],
  };
  // Load first: a missing build must fail before any private copy exists.
  const worktreeRoot = realpathSync(worktree);
  const load = (path) => import(pathToFileURL(join(worktreeRoot, 'packages/api', path)).href);
  const members = await load('dist/domains/cats/services/agents/session-contract/configured-acp-member.js');
  const registry = await load('dist/domains/cats/services/agents/registry/AgentRegistry.js');
  const clients = await load('dist/domains/cats/services/agents/providers/acp/AcpClient.js');
  const epochs = await load('dist/domains/cats/services/session/context/ContextEpochOwner.js');
  const epochStore = await load('dist/domains/cats/services/stores/ports/ContextEpochStore.js');
  const sessions = await load('dist/domains/cats/services/stores/ports/SessionChainStore.js');
  const routes = await load('dist/routes/native-session-control-routes.js');
  const fastify = await load('node_modules/fastify/fastify.js');
  const modules = {
    Fastify: fastify.default,
    nativeSessionControlRoutes: routes.nativeSessionControlRoutes,
    AgentRegistry: registry.AgentRegistry,
    ContextEpochOwner: epochs.ContextEpochOwner,
    InMemoryContextEpochStore: epochStore.InMemoryContextEpochStore,
    SessionChainStore: sessions.SessionChainStore,
  };
  const restoreClient = recordNativeSessions(clients.AcpClient, report.loads, () => report.stage);

  // From the isolated root on, every failure path passes through the same cleanup.
  report.stage = 'prepare';
  const root = realpathSync(mkdtempSync(join(tmp, 'native-compact-acceptance-')));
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
  // A turn runs where the invoke pipeline runs it: in the conversation project.
  const turn = async (project, prompt, resumeId) => {
    const events = [];
    for await (const event of member.service.invoke(prompt, {
      invocationId: `live-${++turns}`,
      ...(resumeId ? { sessionId: resumeId } : {}),
      workingDirectory: project,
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
    // The Hub runtime directory on one side, the conversation's project on the other.
    const serviceRoot = join(root, 'hub-root');
    const project = join(root, 'conversation-project');
    mkdirSync(serviceRoot);
    mkdirSync(project);
    writeFileSync(join(project, 'README.md'), 'The conversation project of the PR #101 live acceptance.\n');
    report.directories = { serviceRoot, project };
    copyNativeData(home, data);

    // The same launch shape the Hub saves for the MiCode members.
    report.stage = 'construct';
    member = members.createConfiguredAcpMember({
      projectRoot: serviceRoot,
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
    const first = await turn(project, `Do not use tools. Remember this exact code: ${nonce}. Reply only saved.`);
    const nativeId = first.nativeId;
    if (!nativeId) throw new Error('the first turn returned no native session id');
    report.firstTurn = { nativeId, text: first.text.slice(0, 200), metrics: member.getMetrics() };
    log({ stage: 'first-turn', ...report.firstTurn, newSession: report.loads.filter((item) => item.new) });
    report.stage = 'filler';
    for (let n = 0; n < 3; n++) {
      const filler = await turn(
        project,
        `Do not use tools. Keep the code from the previous message. Reply only ok. Reference material ${n}: ${'Harmless synthetic filler for native context compaction. '.repeat(40)}`,
        nativeId,
      );
      log({ stage: 'filler', n, text: filler.text.slice(0, 60) });
    }
    report.beforeCompact = member.getMetrics();

    report.stage = 'compact';
    await compactThroughRoute({ modules, member, project, nativeId, loads: report.loads, report, log });

    report.stage = 'continuation';
    const after = await turn(
      project,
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
    restoreClient();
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

if (process.argv[1] && import.meta.url === pathToFileURL(realpathSync(resolve(process.argv[1]))).href) {
  const [worktree, model, resultPath] = process.argv.slice(2);
  if (!resultPath) throw new Error('usage: live-acceptance.mjs <worktree> <model> <result.json>');
  const report = await runLiveAcceptance({ worktree, model });
  writeFileSync(resultPath, JSON.stringify(report, null, 2), { mode: 0o600 });
  console.log(JSON.stringify({ stage: 'done', ok: report.ok, result: resultPath, error: report.error }));
  process.exitCode = report.ok ? 0 : 1;
}
