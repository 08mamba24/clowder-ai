import assert from 'node:assert/strict';
import { chmodSync, linkSync, mkdirSync, mkdtempSync, realpathSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import {
  AGY_ACCOUNT_LEASE_EXPIRY_BUFFER_MS,
  AGY_OAUTH_FILE,
  AGY_OAUTH_FILE_UNIFIED,
  agyOAuthFile,
  agyOAuthFileNames,
  hasFreshAgyOAuthToken,
  inspectAgyLogin,
} from '../../dist/config/agy-account.js';

const valid = {
  auth_method: 'consumer',
  token: { access_token: 'fixture-access', refresh_token: 'fixture-refresh', expiry: '2100-01-01T00:00:00Z' },
};

function credentialHome(t) {
  const root = realpathSync(mkdtempSync(join(tmpdir(), 'agy-oauth-file-')));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const home = join(root, 'account');
  for (const directory of [home, join(home, '.gemini'), join(home, '.gemini', 'antigravity-cli')])
    mkdirSync(directory, { mode: 0o700 });
  return { home, outside: join(root, 'outside') };
}

function writeToken(home, fileName, payload) {
  const path = join(home, '.gemini', 'antigravity-cli', fileName);
  mkdirSync(join(home, '.gemini', 'antigravity-cli'), { recursive: true, mode: 0o700 });
  writeFileSync(path, JSON.stringify(payload), { mode: 0o600 });
  return path;
}

test('a login made by agy 1.5.30 is read from the unified credential file', (t) => {
  const { home } = credentialHome(t);
  const unified = writeToken(home, AGY_OAUTH_FILE_UNIFIED, { ...valid, unified: { source: 'fixture' } });
  assert.deepEqual(agyOAuthFileNames(home), [AGY_OAUTH_FILE_UNIFIED]);
  assert.equal(agyOAuthFile(home), unified);
  assert.equal(inspectAgyLogin(home), 'ready');
});

test('a login made by an older CLI keeps the legacy credential file', (t) => {
  const { home } = credentialHome(t);
  const legacy = writeToken(home, AGY_OAUTH_FILE, valid);
  assert.deepEqual(agyOAuthFileNames(home), [AGY_OAUTH_FILE]);
  assert.equal(agyOAuthFile(home), legacy);
  assert.equal(inspectAgyLogin(home), 'ready');
});

test('the unified file is preferred when both exist, and an unusable one never falls back', (t) => {
  const { home } = credentialHome(t);
  writeToken(home, AGY_OAUTH_FILE, { ...valid, auth_method: 'enterprise' });
  const unified = writeToken(home, AGY_OAUTH_FILE_UNIFIED, valid);
  assert.deepEqual(agyOAuthFileNames(home), [AGY_OAUTH_FILE_UNIFIED, AGY_OAUTH_FILE]);
  assert.equal(agyOAuthFile(home), unified);
  assert.equal(inspectAgyLogin(home), 'ready');
  writeToken(home, AGY_OAUTH_FILE_UNIFIED, { ...valid, auth_method: 'enterprise' });
  writeToken(home, AGY_OAUTH_FILE, valid);
  assert.equal(inspectAgyLogin(home), 'unreadable');
});

test('an expired unified login with a refresh token stays refreshable', (t) => {
  const { home } = credentialHome(t);
  writeToken(home, AGY_OAUTH_FILE_UNIFIED, {
    ...valid,
    token: { ...valid.token, expiry: '2000-01-01T00:00:00Z' },
  });
  assert.equal(inspectAgyLogin(home), 'refreshable');
  writeToken(home, AGY_OAUTH_FILE_UNIFIED, {
    ...valid,
    token: { ...valid.token, expiry: '2000-01-01T00:00:00Z', refresh_token: '' },
  });
  assert.equal(inspectAgyLogin(home), 'not_logged_in');
});

test('no credential reports not_logged_in and keeps the legacy path for callers', (t) => {
  const { home } = credentialHome(t);
  assert.deepEqual(agyOAuthFileNames(home), []);
  assert.equal(agyOAuthFile(home), join(home, '.gemini', 'antigravity-cli', AGY_OAUTH_FILE));
  assert.equal(inspectAgyLogin(home), 'not_logged_in');
});

test('a linked, shared or world-readable unified entry is refused even beside a valid legacy file', (t) => {
  const { home, outside } = credentialHome(t);
  const legacy = writeToken(home, AGY_OAUTH_FILE, valid);
  const unified = join(home, '.gemini', 'antigravity-cli', AGY_OAUTH_FILE_UNIFIED);

  symlinkSync(writeToken(outside, AGY_OAUTH_FILE_UNIFIED, valid), unified);
  assert.equal(inspectAgyLogin(home), 'unreadable');
  rmSync(unified);

  linkSync(legacy, unified);
  assert.equal(inspectAgyLogin(home), 'unreadable');
  rmSync(unified);

  chmodSync(writeToken(home, AGY_OAUTH_FILE_UNIFIED, valid), 0o644);
  assert.equal(inspectAgyLogin(home), 'unreadable');
});

test('an unsafe entry under the other name refuses the account, as the carrier does', (t) => {
  const { home, outside } = credentialHome(t);
  const unified = writeToken(home, AGY_OAUTH_FILE_UNIFIED, valid);
  const legacy = join(home, '.gemini', 'antigravity-cli', AGY_OAUTH_FILE);

  // Only the entry's shape is judged for the other name; its payload is never read.
  writeToken(home, AGY_OAUTH_FILE, { ...valid, auth_method: 'enterprise' });
  assert.equal(inspectAgyLogin(home), 'ready');
  rmSync(legacy);

  symlinkSync(writeToken(outside, AGY_OAUTH_FILE, valid), legacy);
  assert.equal(inspectAgyLogin(home), 'unreadable');
  rmSync(legacy);

  linkSync(unified, legacy);
  assert.equal(inspectAgyLogin(home), 'unreadable');
  rmSync(legacy);

  if (process.platform !== 'win32') {
    chmodSync(writeToken(home, AGY_OAUTH_FILE, valid), 0o644);
    assert.equal(inspectAgyLogin(home), 'unreadable');
    rmSync(legacy);
  }

  assert.equal(inspectAgyLogin(home), 'ready');
});

test('hasFreshAgyOAuthToken only skips account lease when a safe token stays valid past the buffer', (t) => {
  const { home, outside } = credentialHome(t);
  const now = Date.parse('2026-12-23T14:00:00Z');
  const tokenAt = (expiryMs) => ({
    ...valid,
    token: { ...valid.token, expiry: new Date(expiryMs).toISOString() },
  });

  // Missing credential fails closed.
  assert.equal(hasFreshAgyOAuthToken(home, AGY_ACCOUNT_LEASE_EXPIRY_BUFFER_MS, now), false);

  // Strictly past buffer -> fresh (safe to launch concurrently).
  writeToken(home, AGY_OAUTH_FILE_UNIFIED, tokenAt(now + AGY_ACCOUNT_LEASE_EXPIRY_BUFFER_MS + 1));
  assert.equal(hasFreshAgyOAuthToken(home, AGY_ACCOUNT_LEASE_EXPIRY_BUFFER_MS, now), true);

  // At or inside buffer, or already expired -> fail closed (keep accountHome lease).
  writeToken(home, AGY_OAUTH_FILE_UNIFIED, tokenAt(now + AGY_ACCOUNT_LEASE_EXPIRY_BUFFER_MS));
  assert.equal(hasFreshAgyOAuthToken(home, AGY_ACCOUNT_LEASE_EXPIRY_BUFFER_MS, now), false);
  writeToken(home, AGY_OAUTH_FILE_UNIFIED, tokenAt(now + 60_000));
  assert.equal(hasFreshAgyOAuthToken(home, AGY_ACCOUNT_LEASE_EXPIRY_BUFFER_MS, now), false);
  writeToken(home, AGY_OAUTH_FILE_UNIFIED, tokenAt(now - 1_000));
  assert.equal(hasFreshAgyOAuthToken(home, AGY_ACCOUNT_LEASE_EXPIRY_BUFFER_MS, now), false);

  // Unsafe permissions or symlink under either name fail closed even with a far-future expiry.
  const unified = writeToken(home, AGY_OAUTH_FILE_UNIFIED, tokenAt(now + 60 * 60_000));
  assert.equal(hasFreshAgyOAuthToken(home, AGY_ACCOUNT_LEASE_EXPIRY_BUFFER_MS, now), true);
  if (process.platform !== 'win32') {
    chmodSync(unified, 0o644);
    assert.equal(hasFreshAgyOAuthToken(home, AGY_ACCOUNT_LEASE_EXPIRY_BUFFER_MS, now), false);
    chmodSync(unified, 0o600);
  }
  symlinkSync(writeToken(outside, AGY_OAUTH_FILE, valid), join(home, '.gemini', 'antigravity-cli', AGY_OAUTH_FILE));
  assert.equal(hasFreshAgyOAuthToken(home, AGY_ACCOUNT_LEASE_EXPIRY_BUFFER_MS, now), false);
});
