import { randomUUID } from 'node:crypto';

/** On-disk prefix of every private launch home `createAgentLaunchHome` creates. */
export const AGENT_LAUNCH_HOME_PREFIX = 'agent-launch-';

/** POSIX `mkdtemp(3)` fills the six trailing slots with `[A-Za-z0-9]`. */
const POSIX_SUFFIX = /^[A-Za-z0-9]{6}$/;
/** Windows: `crypto.randomUUID()` writes a lowercase 8-4-4-4-12 UUID. */
const WIN32_SUFFIX = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

/** The launch-home name where `createAgentLaunchHome` cannot rely on `mkdtemp`. */
export function agentLaunchHomeName(): string {
  return AGENT_LAUNCH_HOME_PREFIX + randomUUID();
}

/**
 * Exactly the names `createAgentLaunchHome` has ever produced on either platform. Lease rows
 * outlive the API that wrote them, so every validator of a persisted run home shares this contract.
 */
export function isAgentLaunchHomeName(name: string): boolean {
  if (!name.startsWith(AGENT_LAUNCH_HOME_PREFIX)) return false;
  const suffix = name.slice(AGENT_LAUNCH_HOME_PREFIX.length);
  return POSIX_SUFFIX.test(suffix) || WIN32_SUFFIX.test(suffix);
}
