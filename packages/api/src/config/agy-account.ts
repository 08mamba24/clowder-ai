import { lstatSync, mkdirSync, readFileSync } from 'node:fs';
import { homedir } from 'node:os';
import { isAbsolute, join, resolve } from 'node:path';
import type { AccountConfig } from '@cat-cafe/shared';
import { findMonorepoRoot } from '../utils/monorepo-root.js';
import { resolveAccountWriteRoot } from './account-store-topology.js';
import {
  areWin32DirectoriesAclPrivate,
  canonicalWin32Path,
  createWin32PrivateDirectory,
  hasOnlyControlledWin32Hardlinks,
  isControlledAgyOAuthAlias,
} from './win32-fs-security.js';

/**
 * `agy` 1.5.30 signs in to `antigravity-oauth-token-unified`; a login made by an older CLI keeps the
 * legacy file. The CLI reads only the name it wrote, so the two are never renamed into each other.
 */
export const AGY_OAUTH_FILE = 'antigravity-oauth-token';
export const AGY_OAUTH_FILE_UNIFIED = `${AGY_OAUTH_FILE}-unified`;
export const AGY_OAUTH_FILES = [AGY_OAUTH_FILE_UNIFIED, AGY_OAUTH_FILE] as const;
export type AgyOAuthFileName = (typeof AGY_OAUTH_FILES)[number];
export type AgyLoginStatus = 'ready' | 'refreshable' | 'not_logged_in' | 'unreadable';
/** Safety buffer before OAuth expiry during which shared AGY account launches serialize. */
export const AGY_ACCOUNT_LEASE_EXPIRY_BUFFER_MS = 5 * 60_000;

export function agyOAuthFilePath(home: string, fileName: AgyOAuthFileName): string {
  return join(home, '.gemini', 'antigravity-cli', fileName);
}

/** Existing credential entries, preferred first. A symlink entry still counts so its checks fail closed. */
export function agyOAuthFileNames(home: string): AgyOAuthFileName[] {
  return AGY_OAUTH_FILES.filter((fileName) => lstatSync(agyOAuthFilePath(home, fileName), { throwIfNoEntry: false }));
}

/** The credential the CLI currently uses: the unified file once it exists, otherwise the legacy one. */
export function agyOAuthFile(home: string): string {
  return agyOAuthFilePath(home, agyOAuthFileNames(home)[0] ?? AGY_OAUTH_FILE);
}

function hasUnsafePosixPermissions(mode: number): boolean {
  return process.platform !== 'win32' && (mode & 0o077) !== 0;
}

/**
 * A credential entry that is linked, hard-linked outside its own view aliases, or readable by other users.
 * A missing entry is not unsafe: that name is simply not in use.
 */
function agyOAuthEntryUnsafe(home: string, fileName: AgyOAuthFileName): boolean {
  const path = agyOAuthFilePath(home, fileName);
  const stat = lstatSync(path, { throwIfNoEntry: false });
  if (!stat) return false;
  return (
    !stat.isFile() ||
    stat.isSymbolicLink() ||
    hasUnsafePosixPermissions(stat.mode) ||
    (stat.nlink !== 1 &&
      (process.platform !== 'win32' ||
        !hasOnlyControlledWin32Hardlinks(path, isControlledAgyOAuthAlias(home, fileName))))
  );
}

/** Only new account-owned directories. Never import an existing profile or system keychain. */
export function prepareAgyAccount(projectRoot: string, accountRef: string): NonNullable<AccountConfig['agy']> {
  if (!/^agy-[a-f0-9-]{36}$/.test(accountRef)) throw new Error('agy_account_ref_invalid');
  const parent = join(resolveAccountWriteRoot(projectRoot), '.cat-cafe');
  const parentStat = lstatSync(parent, { throwIfNoEntry: false });
  if (parentStat && (!parentStat.isDirectory() || parentStat.isSymbolicLink()))
    throw new Error('agy_account_directory_unsafe');
  mkdirSync(parent, { recursive: true });
  const base = join(parent, 'agy-accounts');
  const home = join(base, accountRef);
  const dirs = [base, home, join(home, '.gemini'), join(home, '.gemini', 'antigravity-cli')];
  const existingDirs: string[] = [];
  for (const path of dirs) {
    const stat = lstatSync(path, { throwIfNoEntry: false });
    if (stat) {
      if (!stat.isDirectory() || stat.isSymbolicLink() || hasUnsafePosixPermissions(stat.mode))
        throw new Error('agy_account_directory_unsafe');
      existingDirs.push(path);
    } else if (process.platform === 'win32') createWin32PrivateDirectory(path);
    else mkdirSync(path, { mode: 0o700 });
  }
  if (existingDirs.length > 0 && !areWin32DirectoriesAclPrivate(existingDirs))
    throw new Error('agy_account_directory_unsafe');
  return { storage: 'cli_file', credentialHome: canonicalWin32Path(home) };
}

export function assertAgyCredentialHome(home: string): void {
  if (!isAbsolute(home) || resolve(home) === resolve(homedir())) throw new Error('agy_account_directory_unsafe');
  const dirs = [home, join(home, '.gemini'), join(home, '.gemini', 'antigravity-cli')];
  for (const path of dirs) {
    const stat = lstatSync(path);
    if (!stat.isDirectory() || stat.isSymbolicLink() || hasUnsafePosixPermissions(stat.mode))
      throw new Error('agy_account_directory_unsafe');
  }
  if (!areWin32DirectoriesAclPrivate(dirs)) throw new Error('agy_account_directory_unsafe');
}

function readAgyOAuthState(
  home: string,
  now = Date.now(),
): { readonly status: AgyLoginStatus; readonly expiry?: number } {
  try {
    assertAgyCredentialHome(home);
    const canonicalHome = canonicalWin32Path(home);
    const present = agyOAuthFileNames(canonicalHome);
    if (!present.length) return { status: 'not_logged_in' };
    if (present.some((fileName) => agyOAuthEntryUnsafe(canonicalHome, fileName))) return { status: 'unreadable' };
    const path = agyOAuthFilePath(canonicalHome, present[0] ?? AGY_OAUTH_FILE);
    const parsed = JSON.parse(readFileSync(path, 'utf8')) as {
      auth_method?: unknown;
      token?: { access_token?: unknown; refresh_token?: unknown; expiry?: unknown };
    };
    if (
      parsed.auth_method !== 'consumer' ||
      typeof parsed.token?.access_token !== 'string' ||
      !parsed.token.access_token
    )
      return { status: 'unreadable' };
    const expiry = typeof parsed.token.expiry === 'string' ? Date.parse(parsed.token.expiry) : Number.NaN;
    if (!Number.isFinite(expiry)) return { status: 'unreadable' };
    if (expiry > now) return { status: 'ready', expiry };
    return {
      status:
        typeof parsed.token.refresh_token === 'string' && parsed.token.refresh_token ? 'refreshable' : 'not_logged_in',
      expiry,
    };
  } catch {
    return { status: 'unreadable' };
  }
}

/**
 * Observes the official credential files only; expiry alone does not invalidate a refreshable login.
 * The carrier hands the CLI the preferred file alone and refuses the account while any credential present
 * is unsafe, so the status refuses on the same condition: an account reported ready here can launch.
 */
export function inspectAgyLogin(home: string): AgyLoginStatus {
  return readAgyOAuthState(home).status;
}

/**
 * Returns true only when the canonical AGY account directory holds a safe, readable consumer
 * OAuth token that will not expire within `bufferMs`. Any missing, unsafe, invalid, or
 * near-expiry credential fails closed (returns false) so callers keep the `accountHome` lease.
 */
export function hasFreshAgyOAuthToken(
  home: string,
  bufferMs = AGY_ACCOUNT_LEASE_EXPIRY_BUFFER_MS,
  now = Date.now(),
): boolean {
  const { status, expiry } = readAgyOAuthState(home, now);
  return status === 'ready' && expiry !== undefined && expiry - now > bufferMs;
}
