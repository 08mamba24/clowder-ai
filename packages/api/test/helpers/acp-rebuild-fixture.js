import { randomUUID } from 'node:crypto';
import { AgentSessionBridgeService } from '../../dist/domains/cats/services/agents/session-contract/AgentSessionBridgeService.js';
import { createAcpStdioSessionProvider } from '../../dist/domains/cats/services/agents/session-contract/acp-stdio-session-provider.js';

/** Exercise Host ACP session behavior with a wire whose resume capability is controlled by the test. */
export function createRebuildFixtureService(catId, wire, leaseState) {
  const client = {
    agentCapabilities: { loadSession: true },
    sessionResumeSupport: () => 'unknown',
    setSessionPermissionHandler() {},
    hasPromptFinalResponse: () => true,
    ...wire,
  };
  const provider = createAcpStdioSessionProvider({
    config: { id: catId, clientId: 'acp', mcpSupport: false },
    acpConfig: () => ({ mcpWhitelist: [] }),
    projectRoot: '/tmp',
    model: 'fixture',
    lifetime: new AbortController().signal,
    assertCurrent() {},
    leases: {
      async acquire(requestedId) {
        return {
          client,
          ...leaseState(requestedId),
          remember() {},
          release: async () => false,
        };
      },
    },
  });
  const bridge = new AgentSessionBridgeService({
    catId,
    provider,
    passHostOptions: true,
    resolveHostSession: (options) => ({
      sessionId: randomUUID(),
      resumeNativeSessionId: options?.sessionId,
    }),
  });
  return {
    invoke: (prompt, options) =>
      bridge.invoke(prompt, { ...options, invocationId: options?.invocationId ?? randomUUID() }),
  };
}
