import type { ProviderCompactionObservation } from '../../../types.js';
import type { AcpClient } from './AcpClient.js';

export interface NativeCompactionNotNeeded {
  readonly outcome: 'not_needed';
}

/** Qualified against MiniMax Code 0.8.8's built-in ACP /compact response. */
export async function requestMcodeCompaction(input: {
  client: Pick<AcpClient, 'loadSession' | 'promptStream' | 'cancelSession'>;
  sessionId: string;
  workingDirectory: string;
  invocationId: string;
  timeoutMs: number;
  onObserved?: (event: ProviderCompactionObservation) => Promise<void>;
  /** Releases session custody only when the actual operation (including a late load) settles. */
  onSettled?: () => void;
}): Promise<ProviderCompactionObservation | NativeCompactionNotNeeded> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  let compacted: ProviderCompactionObservation | undefined;
  const operation = async () => {
    const loaded = await input.client.loadSession(input.sessionId, input.workingDirectory, []);
    if (expired) throw new Error('mcode_native_compaction_timeout');
    if (loaded.sessionId !== input.sessionId) throw new Error('mcode_native_session_mismatch');
    const { events, text, stopReason } = await collectCommand(
      input.client,
      input.sessionId,
      '/compact',
      input.timeoutMs,
    );
    if (expired) throw new Error('mcode_native_compaction_timeout');
    if (stopReason !== 'end_turn') throw new Error('mcode_native_compaction_incomplete');
    if (text === 'No compaction is needed for this conversation yet.') return { outcome: 'not_needed' as const };
    if (!text.startsWith('Compaction completed.\n')) throw new Error('mcode_native_compaction_unverified');
    const counts = [...text.matchAll(/^(?:Messages|Tokens): ([\d,]+) → ([\d,]+)$/gm)].map((match) => [
      Number(match[1].replaceAll(',', '')),
      Number(match[2].replaceAll(',', '')),
    ]);
    if (
      !counts.length ||
      counts.some(([before, after]) => !Number.isSafeInteger(before) || !Number.isSafeInteger(after))
    )
      throw new Error('mcode_native_compaction_unverified');
    // Rebuilding native instructions can increase the token count. Only the
    // provider's explicit no-op result means nothing happened, not a heuristic.
    const usage = events
      .filter((event) => event.sessionId === input.sessionId && event.update.sessionUpdate === 'usage_update')
      .at(-1)?.update;
    const used = usage?.used;
    const size = usage?.size;
    const contextUsage =
      typeof used === 'number' &&
      Number.isFinite(used) &&
      used >= 0 &&
      typeof size === 'number' &&
      Number.isFinite(size) &&
      size > 0
        ? { usedTokens: used, windowTokens: size }
        : undefined;
    const event: ProviderCompactionObservation = {
      eventId: `context-compaction:mcode:${input.sessionId}:${input.invocationId}`,
      runtimeSessionId: input.sessionId,
      evidenceRef: `mcode_acp_compact:${input.sessionId}:${input.invocationId}`,
    };
    // Preserve the proven boundary even if the subsequent metadata read fails.
    await input.onObserved?.(event);
    compacted = event;
    if (contextUsage) return { ...event, contextUsage };
    // Native usage_update may arrive after the command's response. /context is
    // a built-in read, so refresh the completed native state without a model turn.
    try {
      if (expired) throw new Error('mcode_native_compaction_timeout');
      const context = await collectCommand(input.client, input.sessionId, '/context', input.timeoutMs);
      if (expired) throw new Error('mcode_native_compaction_timeout');
      const budget = /^Budget: ([\d,]+) \/ ([\d,]+) tokens/m.exec(context.text);
      if (context.stopReason !== 'end_turn' || !budget) throw new Error('mcode_context_usage_unavailable');
      const usedTokens = Number(budget[1].replaceAll(',', ''));
      const windowTokens = Number(budget[2].replaceAll(',', ''));
      if (!Number.isSafeInteger(usedTokens) || !Number.isSafeInteger(windowTokens) || windowTokens <= 0)
        throw new Error('mcode_context_usage_unavailable');
      return { ...event, contextUsage: { usedTokens, windowTokens } };
    } catch {
      return { ...event, contextUsageStatus: 'unavailable' as const };
    }
  };
  let expired = false;
  try {
    return await Promise.race([
      operation().finally(input.onSettled),
      new Promise<ProviderCompactionObservation>((resolve, reject) => {
        timer = setTimeout(() => {
          expired = true;
          input.client.cancelSession(input.sessionId);
          if (compacted) resolve({ ...compacted, contextUsageStatus: 'unavailable' });
          else reject(new Error('mcode_native_compaction_timeout'));
        }, input.timeoutMs);
      }),
    ]);
  } finally {
    clearTimeout(timer);
  }
}

async function collectCommand(
  client: Pick<AcpClient, 'promptStream'>,
  sessionId: string,
  command: string,
  timeoutMs: number,
) {
  const events = [];
  const stream = client.promptStream(sessionId, command, { timeoutMs });
  let next = await stream.next();
  while (!next.done) {
    events.push(next.value);
    next = await stream.next();
  }
  const text = events
    .flatMap((event) => {
      if (event.sessionId !== sessionId || event.update.sessionUpdate !== 'agent_message_chunk') return [];
      const content = event.update.content;
      return content && !Array.isArray(content) && content.type === 'text' ? [content.text] : [];
    })
    .join('')
    .trim();
  return { events, text, stopReason: next.value };
}
