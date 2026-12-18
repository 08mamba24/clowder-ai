import { resolveEnvReferences } from '../../utils/env-references.js';
import { resolveMcpServerEnvReferences } from './mcp-env-reference.js';

/** Capture only documented environment/header fields. Commands and opaque provider options remain literal. */
export function captureMcpEnvironment<T extends Record<string, unknown>>(
  server: T,
  referenceEnvironment?: Readonly<Record<string, string | undefined>>,
  name?: string,
): T {
  const captured: Record<string, Record<string, string>> = {};
  for (const field of ['env', 'environment', 'headers']) {
    const value = server[field];
    if (!value || typeof value !== 'object' || Array.isArray(value)) continue;
    const entries = Object.entries(value);
    if (entries.every((entry): entry is [string, string] => typeof entry[1] === 'string')) {
      const env = Object.fromEntries(entries);
      captured[field] = referenceEnvironment
        ? resolveMcpServerEnvReferences({ env }, referenceEnvironment, name).env
        : resolveEnvReferences(env);
    }
  }
  return { ...server, ...captured };
}
