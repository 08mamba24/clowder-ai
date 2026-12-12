/** Shared ZCode ACP adapter types and native protocol helpers. */

import { chmodSync, lstatSync, mkdirSync, readlinkSync, statSync, unlinkSync, writeFileSync } from 'node:fs';
import { homedir } from 'node:os';
import { dirname, join, resolve } from 'node:path';

export type JsonRpc = {
  jsonrpc?: string;
  id?: number | string;
  method?: string;
  params?: unknown;
  result?: unknown;
  error?: unknown;
};

export type TurnFailure = { code?: string; message?: string };

export type TurnEvent = {
  delta?: string;
  terminal?: 'completed' | 'failed' | 'cancelled';
  failure?: TurnFailure;
};

/** Explicit image support for GLM-5.4. Unknown models retain their native defaults. */
export function zcodeModelSupportsImages(modelId: string | undefined): boolean {
  return modelId?.trim().toLowerCase() === 'glm-5.4';
}

export function flattenAcpPrompt(prompt: unknown): string {
  if (typeof prompt === 'string') return prompt;
  if (!Array.isArray(prompt)) return '';
  const parts: string[] = [];
  for (const block of prompt) {
    if (typeof block === 'string') parts.push(block);
    else if (block && typeof block === 'object' && 'text' in block && typeof block.text === 'string') {
      parts.push(block.text);
    }
  }
  return parts.join('');
}

export function zcodeLaunchPlan(bin: string): { command: string; args: string[] } {
  const args = ['app-server', '--surface', 'terminal', '--mode', 'yolo'];
  if (bin.endsWith('.cjs') || bin.endsWith('.js') || bin.endsWith('.mjs')) {
    return { command: process.execPath, args: [bin, ...args] };
  }
  return { command: bin, args };
}

type TurnPayload = {
  kind?: string;
  delta?: string;
  resultType?: string;
  error?: { type?: string; code?: string; message?: string };
  turnPhase?: string;
};

export function parseTurnEvent(msg: JsonRpc, sessionId: string): TurnEvent | undefined {
  if (msg.method !== 'session/event') return undefined;
  const params = (msg.params ?? {}) as { type?: string; payload?: TurnPayload; sessionId?: string };
  if (params.sessionId && params.sessionId !== sessionId) return undefined;
  const payload = params.payload ?? {};
  if (params.type === 'model.streaming' && payload.kind === 'text_delta' && payload.delta) {
    return { delta: payload.delta };
  }
  if (params.type === 'turn.completed' || params.type === 'turn.terminal') {
    if (payload.resultType === 'cancelled') return { terminal: 'cancelled' };
    if (payload.resultType && payload.resultType !== 'success') {
      return { terminal: 'failed', failure: { code: payload.resultType } };
    }
    return { terminal: 'completed' };
  }
  if (params.type === 'turn.failed') {
    const nested = payload.error;
    return {
      terminal: 'failed',
      failure: {
        code: nested?.code ?? nested?.type,
        message: nested?.message,
      },
    };
  }
  return undefined;
}

const CREDENTIAL_KEY = 'ANTHROPIC_API_KEY|ZCODE_API_KEY|x-api-key|api[_-]?key|access[_-]?token|secret|authorization';

const SECRET_PATTERNS: readonly RegExp[] = [
  new RegExp(`"(?:${CREDENTIAL_KEY})"\\s*:\\s*"(?:\\\\.|[^"\\\\])*"`, 'gi'),
  new RegExp(`'(?:${CREDENTIAL_KEY})'\\s*:\\s*'(?:\\\\.|[^'\\\\])*'`, 'gi'),
  new RegExp(`\\b(?:${CREDENTIAL_KEY})\\s*[:=]\\s*["']?[^\\s"']+`, 'gi'),
  /\bsk-[A-Za-z0-9_-]{8,}\b/g,
  /\bBearer\s+[A-Za-z0-9._\-+=/]+\b/gi,
];

export function sanitizeZcodeFailureText(value: string): string {
  let out = value;
  for (const pattern of SECRET_PATTERNS) {
    out = out.replace(pattern, '[redacted]');
  }
  out = out.replace(/\b(ANTHROPIC_API_KEY|ZCODE_API_KEY)\b/g, '[redacted-env]');
  out = out.replace(/[A-Za-z0-9+/_-]{48,}={0,2}/g, '[redacted]');
  return out.slice(0, 400);
}

export const ZCODE_STDERR_LINE_MAX = 4096;

/** Line-buffered stderr redaction so credentials split across pipe chunks cannot leak. */
export class ZcodeStderrRedactor {
  private buf = '';
  /** After an oversize logical line, ignore remaining fragments until newline. */
  private dropping = false;

  push(chunk: string): string[] {
    const lines: string[] = [];
    const data = this.buf + chunk;
    this.buf = '';
    let offset = 0;
    while (offset < data.length) {
      if (this.dropping) {
        const nl = data.indexOf('\n', offset);
        if (nl < 0) return lines.filter((line) => line.trim());
        offset = nl + 1;
        this.dropping = false;
        continue;
      }
      const nl = data.indexOf('\n', offset);
      if (nl >= 0) {
        lines.push(sanitizeZcodeFailureText(data.slice(offset, nl)));
        offset = nl + 1;
        continue;
      }
      const tail = data.slice(offset);
      if (tail.length > ZCODE_STDERR_LINE_MAX) {
        lines.push('[redacted-truncated]');
        this.dropping = true;
      } else {
        this.buf = tail;
      }
      break;
    }
    return lines.filter((line) => line.trim());
  }

  flush(): string | undefined {
    if (this.dropping) {
      this.dropping = false;
      this.buf = '';
      return undefined;
    }
    if (!this.buf) return undefined;
    const leftover = this.buf;
    this.buf = '';
    if (leftover.length > ZCODE_STDERR_LINE_MAX) return '[redacted-truncated]';
    const out = sanitizeZcodeFailureText(leftover).trim();
    return out || undefined;
  }
}

export function formatZcodeTurnFailure(failure: TurnFailure | undefined): string {
  const code = sanitizeZcodeFailureText(failure?.code?.trim() || 'turn.failed');
  const message = sanitizeZcodeFailureText(failure?.message?.trim() || 'ZCode turn failed');
  return `zcode ${code}: ${message}`;
}

export function extractZcodeFailure(error: unknown): TurnFailure {
  if (typeof error === 'string') return { message: error };
  if (error instanceof Error) return { code: error.name, message: error.message };
  if (!error || typeof error !== 'object') return { message: 'ZCode native error' };
  const rec = error as Record<string, unknown>;
  const nested = rec.error && typeof rec.error === 'object' ? (rec.error as Record<string, unknown>) : rec;
  const code = nested.code ?? nested.type;
  const message = nested.message;
  return {
    code: typeof code === 'string' || typeof code === 'number' ? String(code) : undefined,
    message: typeof message === 'string' ? message : undefined,
  };
}

/**
 * The Hub catalog supplies a model token (e.g. GLM-5.2). The adapter binds it
 * to its own Anthropic provider; native provider/model or JSON selectors are
 * not catalog model IDs.
 */
export function readZcodeEnvModel(raw: string | undefined): string | undefined {
  const trimmed = raw?.trim();
  if (!trimmed || trimmed.startsWith('{') || trimmed.includes('/')) return undefined;
  return trimmed;
}

export function hasZcodeProviderCredential(env: NodeJS.ProcessEnv): boolean {
  return Boolean(env.ANTHROPIC_API_KEY?.trim() || env.ZCODE_API_KEY?.trim());
}

export type ZcodeSpawnReadyResult = { ok: true; envModel: string } | { ok: false; error: Error };

export function diagnoseZcodeSpawnReady(env: NodeJS.ProcessEnv): ZcodeSpawnReadyResult {
  const envModel = readZcodeEnvModel(env.ZCODE_MODEL);
  if (!envModel) {
    return {
      ok: false,
      error: new Error(
        'ZCode ACP skipped: ZCODE_MODEL must be a catalog model token such as GLM-5.2, not provider/model or native model JSON.',
      ),
    };
  }
  if (!hasZcodeProviderCredential(env)) {
    return {
      ok: false,
      error: new Error(
        'ZCode ACP skipped: no provider credential. Bind a Hub API-key account to @zcode, or export ANTHROPIC_API_KEY before starting Hub. Hub uses an isolated app-server home; do not write the user ~/.zcode.',
      ),
    };
  }
  return { ok: true, envModel };
}

export function resolveZcodeIsolatedHome(env: NodeJS.ProcessEnv = process.env): string {
  const override = env.CAT_CAFE_ZCODE_HOME?.trim();
  if (override) return override;
  const catCafeHome = env.CAT_CAFE_HOME?.trim();
  const root = catCafeHome || join(env.HOME?.trim() || homedir(), '.cat-cafe');
  return join(root, 'zcode', 'app-server-home');
}

export function ensureZcodeIsolatedHome(
  home: string,
  parent: NodeJS.ProcessEnv = process.env,
  platform: NodeJS.Platform = process.platform,
): string {
  mkdirSync(home, { recursive: true, mode: 0o700 });
  try {
    chmodSync(home, 0o700);
  } catch {
    /* best-effort on platforms that ignore mode */
  }
  removeLegacyZcodeKeychainMapping(home, parent, platform);
  ensureZcodeHostHomeTools(home, parent, platform);
  return home;
}

function hostHomeDir(parent: NodeJS.ProcessEnv): string {
  return parent.HOME?.trim() || homedir();
}

/**
 * Tools that must run with the host HOME even though the app-server itself is
 * confined to the isolated home.
 *
 * `git` needs it because Git resolves `~/.gitconfig`, `includeIf "gitdir:~/..."`
 * and custom-XDG globals through HOME, and its credential helper is the host's
 * own `gh`. `gh` needs it because on macOS the OAuth token lives in
 * `$HOME/Library/Keychains/login.keychain-db` (hosts.yml stores no token), so an
 * isolated HOME makes `gh` report "token invalid" even with GH_CONFIG_DIR. Both
 * therefore get exactly the environment an ordinary cat shell has.
 */
const ZCODE_HOST_HOME_TOOLS = ['git', 'gh'] as const;

/** Directory holding the host-HOME shims; prepended to the member's PATH. */
export function zcodeHostHomeToolsDir(isolatedHome: string): string {
  return join(isolatedHome, 'host-home-bin');
}

function singleQuote(value: string): string {
  return `'${value.replaceAll("'", `'\\''`)}'`;
}

function isExecutableFile(path: string): boolean {
  try {
    const entry = statSync(path);
    return entry.isFile() && (entry.mode & 0o111) !== 0;
  } catch {
    return false;
  }
}

/** First executable `name` on `pathValue`, skipping the shim directory itself. */
function findOnPath(name: string, pathValue: string | undefined, shimDir: string): string | undefined {
  const dirs = pathValue?.split(':').filter(Boolean) ?? [];
  for (const dir of dirs) {
    if (resolve(dir) === resolve(shimDir)) continue;
    const candidate = join(dir, name);
    if (isExecutableFile(candidate)) return candidate;
  }
  return undefined;
}

/**
 * Write `git`/`gh` wrappers that restore the host HOME for their own process
 * tree. ZCode pins `PATH` into its shell snapshot from the spawn environment
 * (`export PATH=<spawn PATH>` is the last line it writes), so this directory
 * survives shell init; absolute-path invocations are the only ones that bypass
 * it. A tool missing from the host PATH gets no wrapper instead of a broken one.
 *
 * Every wrapper drops its own directory from PATH before exec'ing. The host
 * `gh` is itself a guarded wrapper that delegates by re-resolving `gh` through
 * PATH, so a shim left in PATH would recurse into the shim forever (observed:
 * a silent hang with no output, not an error).
 */
export function ensureZcodeHostHomeTools(
  isolatedHome: string,
  parent: NodeJS.ProcessEnv = process.env,
  platform: NodeJS.Platform = process.platform,
): string {
  const shimDir = zcodeHostHomeToolsDir(isolatedHome);
  if (platform === 'win32') return shimDir;
  mkdirSync(shimDir, { recursive: true, mode: 0o700 });
  const hostHome = hostHomeDir(parent);
  for (const tool of ZCODE_HOST_HOME_TOOLS) {
    const file = join(shimDir, tool);
    const real = findOnPath(tool, parent.PATH, shimDir);
    if (!real) {
      try {
        unlinkSync(file);
      } catch {
        /* no stale wrapper to drop */
      }
      continue;
    }
    const body = [
      '#!/bin/sh',
      `# Generated by Clowder AI: ${tool} keeps the host HOME so Git identity,`,
      '# gh auth and the macOS login keychain behave as in an ordinary cat shell.',
      `shim_dir=${singleQuote(shimDir)}`,
      'case "$PATH" in',
      `  "$shim_dir":*) PATH=\${PATH#"$shim_dir":} ;;`,
      'esac',
      `HOME=${singleQuote(hostHome)}`,
      `USERPROFILE=${singleQuote(hostHome)}`,
      'export HOME USERPROFILE PATH',
      `exec ${singleQuote(real)} "$@"`,
      '',
    ].join('\n');
    writeFileSync(file, body, { encoding: 'utf8', mode: 0o755 });
    chmodSync(file, 0o755);
  }
  return shimDir;
}

/**
 * The host-HOME shims give gh/git the host's own HOME, so they resolve the
 * login keychain themselves and the previous isolated-HOME keychain mapping is
 * dead weight. Remove only mappings this repository created: the old
 * whole-Keychains-directory link and the later single login-keychain link,
 * both recognized by their exact target. Foreign links, real directories and
 * their data are never touched.
 *
 * The whole-directory check runs before any host-file probe: a host without
 * `login.keychain-db` must still lose the old whole-store link instead of
 * keeping it forever (Astra 6.3 review, 2026-12-12).
 */
export function removeLegacyZcodeKeychainMapping(
  isolatedHome: string,
  parent: NodeJS.ProcessEnv = process.env,
  platform: NodeJS.Platform = process.platform,
): void {
  if (platform !== 'darwin') return;
  const hostKeychains = join(hostHomeDir(parent), 'Library', 'Keychains');
  const keychainsDir = join(isolatedHome, 'Library', 'Keychains');
  const pointsAt = (linkPath: string, expectedTarget: string): boolean => {
    try {
      if (!lstatSync(linkPath).isSymbolicLink()) return false;
      return resolve(dirname(linkPath), readlinkSync(linkPath)) === resolve(expectedTarget);
    } catch {
      return false;
    }
  };
  try {
    const entry = lstatSync(keychainsDir);
    if (entry.isSymbolicLink()) {
      if (pointsAt(keychainsDir, hostKeychains)) unlinkSync(keychainsDir);
      return;
    }
    if (!entry.isDirectory()) return;
  } catch {
    return; // absent
  }
  // Previous parity build: a real Keychains directory holding one file link.
  const loginLink = join(keychainsDir, 'login.keychain-db');
  if (pointsAt(loginLink, join(hostKeychains, 'login.keychain-db'))) {
    try {
      unlinkSync(loginLink);
    } catch {
      // A leftover link is harmless: gh/git no longer read this isolated home.
      // Stay bootable instead of failing the spawn over cleanup.
    }
  }
}

/**
 * ZCode's Anthropic SDK treats baseURL like `https://api.anthropic.com/v1`
 * and appends `/messages`. Claude-Code-style docs omit `/v1`; that 404s here.
 */
export function normalizeZcodeAnthropicBaseUrl(raw: string | undefined): string | undefined {
  const trimmed = raw?.trim();
  if (!trimmed) return undefined;
  const noSlash = trimmed.replace(/\/+$/, '');
  if (/\/v1$/i.test(noSlash)) return noSlash;
  if (/\/api\/anthropic$/i.test(noSlash)) return `${noSlash}/v1`;
  return noSlash;
}

export function zcodeAppServerEnv(parent: NodeJS.ProcessEnv, isolatedHome: string): NodeJS.ProcessEnv {
  const anthropicBaseUrl = normalizeZcodeAnthropicBaseUrl(parent.ANTHROPIC_BASE_URL);
  const hostToolsDir = zcodeHostHomeToolsDir(isolatedHome);
  // The app-server keeps an isolated HOME because that is the only thing that
  // keeps it away from the host's own ZCode user config: the CLI resolves its
  // user config and session DB from `homedir()` (`$HOME/.zcode/cli/...`), and
  // `ZCODE_DATA_BASE_DIR` / `ZCODE_HOME` do not redirect that lookup. With the
  // host HOME inherited the member spawns the operator's desktop MCP servers
  // from `~/.zcode/cli/config.json` (verified: computer-use + node_repl canaries
  // actually start). Model accounts and session data stay isolated the same way:
  // `ZCODE_STORAGE_DIR`/`ZCODE_SESSION_DB_PATH` both resolve `homedir()/.zcode`
  // when unset, so clearing them is safe *only* because HOME is isolated.
  //
  // Host tool parity is restored for git/gh by `zcodeHostHomeTools` shims on
  // PATH, not by HOME: that keeps `~` anchored at the host for Git identity,
  // `includeIf` and the macOS login keychain. XDG is inherited unchanged so a
  // custom host `XDG_CONFIG_HOME` keeps resolving to the host's git/gh config.
  return {
    ...parent,
    HOME: isolatedHome,
    USERPROFILE: isolatedHome,
    PATH: parent.PATH ? `${hostToolsDir}:${parent.PATH}` : hostToolsDir,
    ZCODE_DATA_BASE_DIR: isolatedHome,
    // The helper/computer-use home resolves `ZCODE_HOME || $HOME/.zcode`; keep
    // it inside the isolated tree instead of defaulting into the host store.
    ZCODE_HOME: join(isolatedHome, '.zcode'),
    ZCODE_STORAGE_DIR: undefined,
    ZCODE_LOG_DIR: undefined,
    // When set, the CLI prepends its own preinstalled-tools directory to PATH
    // and would shadow the host-HOME shims above.
    ZCODE_PREINSTALLED_TOOLS_AVAILABLE: undefined,
    // These belong to the selected native child, not the desktop parent.
    // In particular, an inherited bundled-refresh path could make the CLI
    // write to the official read-only provider file used by the Hub.
    ZCODE_BUILTIN_PROVIDER_CONFIG_FILE: undefined,
    ZCODE_PERSONAL_PROVIDER_CONFIG_FILE: undefined,
    ZCODE_BUILTIN_PROVIDER_BUNDLED_CONFIG_FILE: undefined,
    // No read-only gh carrier: the member runs the ordinary guarded gh from
    // PATH, exactly like every other cat.
    CAT_CAFE_GH_READ_CARRIER: undefined,
    ...(anthropicBaseUrl ? { ANTHROPIC_BASE_URL: anthropicBaseUrl } : {}),
  };
}

export function zcodeWorkspace(cwd: string): { workspacePath: string; workspaceKey: string } {
  return { workspacePath: cwd, workspaceKey: cwd };
}

export function readZcodeSessionId(result: unknown): string | undefined {
  if (!result || typeof result !== 'object') return undefined;
  const rec = result as Record<string, unknown>;
  const session = rec.session;
  if (session && typeof session === 'object') {
    const sessionId = (session as { sessionId?: unknown }).sessionId;
    if (typeof sessionId === 'string' && sessionId.trim()) return sessionId;
  }
  return typeof rec.sessionId === 'string' && rec.sessionId.trim() ? rec.sessionId : undefined;
}
