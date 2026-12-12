/** Shared ZCode ACP adapter types and native protocol helpers. */

import {
  chmodSync,
  existsSync,
  lstatSync,
  mkdirSync,
  readlinkSync,
  statSync,
  symlinkSync,
  unlinkSync,
  writeFileSync,
} from 'node:fs';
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

export function ensureZcodeIsolatedHome(home: string, parent: NodeJS.ProcessEnv = process.env): string {
  mkdirSync(home, { recursive: true, mode: 0o700 });
  try {
    chmodSync(home, 0o700);
  } catch {
    /* best-effort on platforms that ignore mode */
  }
  linkZcodeHostToolState(home, parent);
  return home;
}

function hostHomeDir(parent: NodeJS.ProcessEnv): string {
  return parent.HOME?.trim() || homedir();
}

function isDirectory(path: string): boolean {
  try {
    return statSync(path).isDirectory();
  } catch {
    return false;
  }
}

/**
 * Host gh config lookup. An explicit `GH_CONFIG_DIR` wins; otherwise follow the
 * host's own candidates (custom XDG first, then the conventional and macOS
 * defaults) so a member with an isolated HOME still sees the same gh auth store
 * as its ordinary shell. Pointing `GH_CONFIG_DIR` at an existing custom XDG
 * directory also makes gh use it even when gh itself would ignore XDG.
 */
export function resolveZcodeHostGhConfigDir(parent: NodeJS.ProcessEnv = process.env): string {
  const explicit = parent.GH_CONFIG_DIR?.trim();
  if (explicit) return explicit;
  const hostHome = hostHomeDir(parent);
  const hostXdg = parent.XDG_CONFIG_HOME?.trim() || join(hostHome, '.config');
  const candidates = [
    join(hostXdg, 'gh'),
    join(hostHome, '.config', 'gh'),
    join(hostHome, 'Library', 'Application Support', 'gh'),
  ];
  return candidates.find(isDirectory) ?? join(hostHome, '.config', 'gh');
}

function quoteGitConfigPath(path: string): string {
  return `"${path.replaceAll('\\', '\\\\').replaceAll('"', '\\"')}"`;
}

/**
 * Host git global lookup with git's own semantics: `$XDG_CONFIG_HOME/git/config`
 * and `~/.gitconfig` are both global sources (XDG first, home last). An explicit
 * `GIT_CONFIG_GLOBAL` wins. If both host files exist, generate a tiny include
 * file inside the isolated home and point `GIT_CONFIG_GLOBAL` at it, so both
 * keep their original precedence instead of dropping a custom-XDG config.
 */
export function resolveZcodeHostGitGlobalConfig(
  parent: NodeJS.ProcessEnv = process.env,
  isolatedHome: string = resolveZcodeIsolatedHome(parent),
): string {
  const explicit = parent.GIT_CONFIG_GLOBAL?.trim();
  if (explicit) return explicit;
  const hostHome = hostHomeDir(parent);
  const hostXdg = parent.XDG_CONFIG_HOME?.trim() || join(hostHome, '.config');
  const xdgConfig = join(hostXdg, 'git', 'config');
  const homeConfig = join(hostHome, '.gitconfig');
  const xdgExists = existsSync(xdgConfig);
  const homeExists = existsSync(homeConfig);
  if (xdgExists && !homeExists) return xdgConfig;
  if (!xdgExists || !homeExists) return homeConfig;
  const includePath = join(isolatedHome, '.host-gitconfig');
  const body =
    '[include]\n' + `\tpath = ${quoteGitConfigPath(xdgConfig)}\n` + `\tpath = ${quoteGitConfigPath(homeConfig)}\n`;
  writeFileSync(includePath, body, { encoding: 'utf8', mode: 0o600 });
  return includePath;
}

/**
 * The isolated HOME owns ZCode's own model/session data, but the ordinary tool
 * environment still needs the host's credential state. On macOS, gh reads its
 * OAuth token from the login keychain, which `security` resolves through
 * `$HOME/Library` — an isolated HOME therefore makes `gh` report "token
 * invalid" even with the host GH_CONFIG_DIR. Share only the default login
 * keychain file (not the whole Keychains store, not HOME, not ~/.zcode) so
 * gh/git-push behave like every other member while ZCode keeps writing its own
 * profile/data into the isolated tree.
 */
export function linkZcodeHostToolState(
  isolatedHome: string,
  parent: NodeJS.ProcessEnv = process.env,
  platform: NodeJS.Platform = process.platform,
): void {
  if (platform !== 'darwin') return;
  const hostKeychains = join(hostHomeDir(parent), 'Library', 'Keychains');
  const hostLogin = join(hostKeychains, 'login.keychain-db');
  try {
    if (!statSync(hostLogin).isFile()) return;
  } catch {
    return;
  }
  const keychainsDir = join(isolatedHome, 'Library', 'Keychains');
  // Migrate the previous whole-directory link to a real directory. The old
  // implementation also returned early whenever the target already existed,
  // silently skipping a real directory; creating the narrow link inside it is
  // safe and idempotent. A foreign symlink or non-directory is never written
  // through: fail soft so the app-server still boots and gh reports honestly.
  try {
    const entry = lstatSync(keychainsDir);
    if (entry.isSymbolicLink()) {
      const target = readlinkSync(keychainsDir);
      if (resolve(dirname(keychainsDir), target) !== resolve(hostKeychains)) return;
      unlinkSync(keychainsDir);
    } else if (!entry.isDirectory()) {
      return;
    }
  } catch {
    // absent → created below
  }
  try {
    mkdirSync(keychainsDir, { recursive: true, mode: 0o700 });
  } catch {
    return;
  }
  const loginLink = join(keychainsDir, 'login.keychain-db');
  try {
    lstatSync(loginLink);
    return;
  } catch {
    // absent → create the link below
  }
  try {
    symlinkSync(hostLogin, loginLink, 'file');
  } catch {
    // Concurrent first use or a filesystem that refuses links: keep the
    // app-server bootable; gh will report its honest auth state.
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
  // The isolated HOME owns only ZCode's model account/session data. Shell,
  // file, Git and gh capabilities belong to the ordinary tool environment the
  // other members use (2026-12-12 parity decision): point git at the host
  // global config (user identity + `gh auth git-credential`) and gh at the
  // host auth store instead of rebuilding a credential-free sandbox. The
  // resolvers keep the host's custom XDG locations, not just ~/.gitconfig.
  return {
    ...parent,
    HOME: isolatedHome,
    USERPROFILE: isolatedHome,
    XDG_CONFIG_HOME: join(isolatedHome, '.config'),
    XDG_DATA_HOME: join(isolatedHome, '.local', 'share'),
    XDG_STATE_HOME: join(isolatedHome, '.local', 'state'),
    XDG_CACHE_HOME: join(isolatedHome, '.cache'),
    ZCODE_DATA_BASE_DIR: isolatedHome,
    ZCODE_HOME: undefined,
    ZCODE_STORAGE_DIR: undefined,
    ZCODE_LOG_DIR: undefined,
    // These belong to the selected native child, not the desktop parent.
    // In particular, an inherited bundled-refresh path could make the CLI
    // write to the official read-only provider file used by the Hub.
    ZCODE_BUILTIN_PROVIDER_CONFIG_FILE: undefined,
    ZCODE_PERSONAL_PROVIDER_CONFIG_FILE: undefined,
    ZCODE_BUILTIN_PROVIDER_BUNDLED_CONFIG_FILE: undefined,
    // No read-only gh carrier: the member runs the ordinary guarded gh from
    // PATH, exactly like every other cat.
    CAT_CAFE_GH_READ_CARRIER: undefined,
    GH_CONFIG_DIR: resolveZcodeHostGhConfigDir(parent),
    GIT_CONFIG_GLOBAL: resolveZcodeHostGitGlobalConfig(parent, isolatedHome),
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
