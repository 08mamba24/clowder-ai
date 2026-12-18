import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { resolveWindowsSpawnPlan } from '../../../../../utils/cli-spawn-win.js';

export interface QoderCustomModelIdentity {
  readonly requestedModel: string;
  readonly displayName: string;
}

export interface QoderModelListInput {
  readonly binary: string;
  readonly profileDir: string;
  readonly workingDirectory: string;
  readonly env: NodeJS.ProcessEnv;
  readonly signal?: AbortSignal;
}

const execute = promisify(execFile);

/** Native 1.1.51 lists custom entries as `Display name (provider/model-id)`. */
export function resolveQoderCustomModelIdentity(output: string, requestedModel: string): QoderCustomModelIdentity {
  const rows = output
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
  const custom = rows.flatMap((line) => {
    const match = /^(.+) \(([^()\s]+\/[^()\s]+)\)$/.exec(line);
    return match?.[1] && match[2] ? [{ requestedModel: match[2], displayName: match[1] }] : [];
  });
  const matches = custom.filter((entry) => entry.requestedModel === requestedModel);
  const entry = matches[0];
  if (!entry || matches.length !== 1) throw new Error('qoder_custom_model_unavailable');
  if (
    /^(?:auto|default)$/i.test(entry.displayName) ||
    rows.includes(entry.displayName) ||
    custom.filter((candidate) => candidate.displayName === entry.displayName).length !== 1
  ) {
    throw new Error('qoder_custom_model_identity_ambiguous');
  }
  return entry;
}

/** Read the exact member's catalog without starting an inference or opening a session. */
export async function listQoderModels(input: QoderModelListInput): Promise<string> {
  const args = ['--config-dir', input.profileDir, '--list-models'];
  const plan = process.platform === 'win32' ? resolveWindowsSpawnPlan(input.binary, args) : undefined;
  try {
    const { stdout } = await execute(plan?.command ?? input.binary, plan?.args ?? args, {
      cwd: input.workingDirectory,
      env: input.env,
      ...(plan?.shell ? { shell: plan.shell } : {}),
      ...(input.signal ? { signal: input.signal } : {}),
      encoding: 'utf8',
      timeout: 20_000,
      maxBuffer: 1024 * 1024,
      windowsHide: true,
    });
    return stdout;
  } catch {
    // execFile errors contain native stdout/stderr; do not publish credentials or raw logs.
    throw new Error('qoder_custom_model_catalog_unavailable');
  }
}
