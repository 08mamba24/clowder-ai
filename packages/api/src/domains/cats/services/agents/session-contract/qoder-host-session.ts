import type { CatId } from '@cat-cafe/shared';
import type { AgentMessage, AgentService } from '../../types.js';
import { type RegisterQoderAgentServiceInput, registerQoderAgentService } from '../providers/qoder-service-factory.js';
import { AgentServiceUnavailableError } from '../registry/AgentServiceUnavailableError.js';
import { AcpSessionProvider } from './acp-session-provider.js';
import type { HostSessionImplementation, SessionImplementationRegistry } from './implementation-registry.js';

export const qoderSessionRef = { builtin: 'qoder' } as const;

function adaptQoderService(service: AgentService, catId: CatId): AgentService {
  return {
    supportsToolExecutionPolicy: service.supportsToolExecutionPolicy?.bind(service),
    contextCapability: service.contextCapability?.bind(service),
    async *invoke(prompt, options) {
      let terminal: AgentMessage | undefined;
      let failure: AgentMessage | undefined;
      for await (const message of service.invoke(prompt, options)) {
        if (message.type === 'done') terminal = message;
        else {
          if (message.type === 'error') failure = message;
          yield message;
        }
      }
      // The default Qoder runner waits for supervised process exit and releases
      // its leases before EOF. An injected carrier need not furnish that proof.
      yield terminal ?? {
        type: 'done',
        catId,
        timestamp: Date.now(),
        errorCode: options?.signal?.aborted ? 'cancelled' : (failure?.errorCode ?? 'provider_error'),
        ...(options?.spawnCliOverride ? { providerTeardown: 'unconfirmed' } : {}),
      };
    },
  };
}

export function createQoderHostSession(catId: CatId, prepare: () => AgentService): HostSessionImplementation {
  let current: { service: AgentService; provider: AcpSessionProvider } | undefined;
  const session = new AcpSessionProvider({
    catId,
    service: {
      invoke(prompt, options) {
        if (!current) throw new Error('Qoder session service is unavailable');
        return current.service.invoke(prompt, options);
      },
    },
    async prepareHostService() {
      current = undefined;
      const service = adaptQoderService(prepare(), catId);
      current = { service, provider: new AcpSessionProvider({ catId, service }) };
      return service;
    },
    hostService: () => current?.service,
    bindHostService: (service) => (current?.service === service ? current.provider : undefined),
    async disposeHostService() {
      current = undefined;
    },
  });
  return Object.assign(session, { sessionLifetime: 'turn' as const });
}

export function registerQoderHostSessions(
  registry: SessionImplementationRegistry,
  readMember: (catId: CatId) => RegisterQoderAgentServiceInput | undefined,
) {
  const members = new Map<CatId, HostSessionImplementation>();
  registry.register(qoderSessionRef, ({ catId }) => {
    let session = members.get(catId);
    if (!session) {
      session = createQoderHostSession(catId, () => {
        const input = readMember(catId);
        const result = input && registerQoderAgentService(input);
        if (result?.ok) return result.service;
        throw new AgentServiceUnavailableError(catId, {
          code: 'QODER_BOOTSTRAP_UNAVAILABLE',
          message: result?.reason ?? 'Qoder member configuration is unavailable.',
        });
      });
      members.set(catId, session);
    }
    return session;
  });
  return async (catId: CatId) => {
    const session = members.get(catId);
    members.delete(catId);
    await session?.disposeHostService?.();
  };
}
