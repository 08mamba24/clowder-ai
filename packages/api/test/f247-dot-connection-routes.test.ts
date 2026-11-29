import assert from 'node:assert/strict';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import Fastify from 'fastify';
import { AgentKeyRegistry } from '../src/domains/cats/services/agents/agent-key/AgentKeyRegistry.js';
import { DotConnectionService } from '../src/domains/cats/services/cloud-bridge/dot/DotConnectionService.js';
import { DotConnectionStore } from '../src/domains/cats/services/cloud-bridge/dot/DotConnectionStore.js';
import { DotDispatchStore } from '../src/domains/cats/services/cloud-bridge/dot/DotDispatchStore.js';
import { DotPluginStateProjection } from '../src/domains/cats/services/cloud-bridge/dot/DotPluginStateProjection.js';
import { ThreadStore } from '../src/domains/cats/services/stores/ports/ThreadStore.js';
import { registerDotConnectionRoutes } from '../src/routes/chatgpt-dot-connection-routes.js';
import { registerDotTestRoutes } from '../src/routes/chatgpt-dot-test-routes.js';

async function dotRoutes(publicBaseUrl: () => string | undefined) {
  const owner = process.env.DEFAULT_OWNER_USER_ID ?? 'owner';
  const directory = await mkdtemp(join(tmpdir(), 'f247-dot-route-'));
  const store = new DotConnectionStore(join(directory, 'connection.json'));
  const service = new DotConnectionService({
    store,
    keys: new AgentKeyRegistry(),
    ensureIdentity: async () => {},
    authority: async () => ({ ownerUserId: owner, pluginInstanceId: 'pi_dot' }),
  });
  const app = Fastify();
  app.addHook('preHandler', async (request) => {
    if (typeof request.headers['x-test-session-user'] === 'string')
      request.sessionUserId = request.headers['x-test-session-user'];
  });
  registerDotConnectionRoutes(app, { connection: service, publicBaseUrl });
  registerDotTestRoutes(app, {
    connection: service,
    dispatches: new DotDispatchStore(join(directory, 'events')),
    threads: new ThreadStore(),
    startTest: async () => {
      throw new Error('unexpected test start');
    },
  });
  return {
    app,
    service,
    store,
    headers: { host: 'localhost:3102', origin: 'http://localhost:3101', 'x-test-session-user': owner },
    close: async () => {
      await app.close();
      await rm(directory, { recursive: true, force: true });
    },
  };
}

test('connection state and setup require the actual owner; user fields cannot manufacture credentials', async () => {
  const owner = process.env.DEFAULT_OWNER_USER_ID ?? 'owner';
  const directory = await mkdtemp(join(tmpdir(), 'f247-dot-route-'));
  const keys = new AgentKeyRegistry();
  const store = new DotConnectionStore(join(directory, 'connection.json'));
  const service = new DotConnectionService({
    store,
    keys,
    ensureIdentity: async () => {},
    authority: async () => ({ ownerUserId: owner, pluginInstanceId: 'pi_dot' }),
  });
  const app = Fastify();
  app.addHook('preHandler', async (request) => {
    if (typeof request.headers['x-test-session-user'] === 'string')
      request.sessionUserId = request.headers['x-test-session-user'];
  });
  registerDotConnectionRoutes(app, { connection: service, publicBaseUrl: () => 'https://example.com' });
  registerDotTestRoutes(app, {
    connection: service,
    dispatches: new DotDispatchStore(join(directory, 'events')),
    threads: new ThreadStore(),
    startTest: async () => {
      throw new Error('unexpected test start');
    },
  });
  const headers = { host: 'localhost:3102', origin: 'http://localhost:3101', 'x-test-session-user': owner };
  try {
    assert.equal((await app.inject({ url: '/api/plugins/chatgpt-dot/connection' })).statusCode, 401);
    const guest = await app.inject({
      url: '/api/plugins/chatgpt-dot/connection',
      headers: { ...headers, 'x-test-session-user': 'guest' },
    });
    assert.equal(guest.statusCode, 403);
    const invalid = await app.inject({
      method: 'POST',
      url: '/api/plugins/chatgpt-dot/prepare',
      headers,
      payload: { catId: 'gpt-pro', ownerUserId: 'guest' },
    });
    assert.equal(invalid.statusCode, 400);
    assert.equal(await store.read(), null);
    const setup = await app.inject({ method: 'POST', url: '/api/plugins/chatgpt-dot/prepare', headers, payload: {} });
    assert.equal(setup.statusCode, 200, setup.payload);
    assert.equal(new URL(setup.json().endpointUrl).search, '', 'prepare never exports a second connection credential');
    assert.equal(setup.json().credentialSecret, undefined);
    assert.equal(setup.json().catId, 'gpt-dot');
    assert.equal(new URL(setup.json().endpointUrl).pathname, '/mcp');
    const status = await app.inject({ url: '/api/plugins/chatgpt-dot/connection', headers });
    assert.equal(status.statusCode, 200);
    assert.equal(status.json().paired, false);
    assert.equal(status.json().credentialSecret, undefined);
    assert.equal(Object.hasOwn(status.json(), 'allowedCatIds'), false);
    assert.equal(status.headers['cache-control'], 'no-store');
    assert.equal(new URL(status.json().endpointUrl).search, '', 'read projection never leaks a credential-bearing URL');
    const before = await store.read();
    const retired = await app.inject({
      method: 'POST',
      url: '/api/plugins/chatgpt-dot/allowed-cats',
      headers,
      payload: { catIds: [] },
    });
    assert.equal(retired.statusCode, 404, 'retired settings cannot reinstate a per-cat restriction');
    assert.deepEqual(await store.read(), before);
  } finally {
    await app.close();
    await rm(directory, { recursive: true, force: true });
  }
});

test('the installed owner prepares dot instructions without a public HTTPS address; nothing else is relaxed', async () => {
  const { app, service, store, headers, close } = await dotRoutes(() => undefined);
  const prepare = (session: string | undefined) => ({
    method: 'POST' as const,
    url: '/api/plugins/chatgpt-dot/prepare',
    headers:
      session === undefined
        ? { host: headers.host, origin: headers.origin }
        : { ...headers, 'x-test-session-user': session },
    payload: {},
  });
  try {
    // Access is decided by the owner session, exactly as before; no credential is issued on a refusal.
    assert.equal((await app.inject(prepare(undefined))).statusCode, 401);
    for (const refused of ['guest', 'someone-else']) {
      const attempt = await app.inject(prepare(refused));
      assert.ok([403, 409].includes(attempt.statusCode), `${refused}: ${attempt.payload}`);
      assert.equal(attempt.json().instructions, undefined, `${refused} must not receive instructions`);
      assert.equal(attempt.json().attemptId, undefined);
      const read = await app.inject({
        url: '/api/plugins/chatgpt-dot/connection',
        headers: { ...headers, 'x-test-session-user': refused },
      });
      assert.ok([403, 409].includes(read.statusCode), `${refused}: ${read.payload}`);
      assert.equal(read.json().pairingCode, undefined);
    }
    assert.equal(await store.read(), null);

    const status = await app.inject({ url: '/api/plugins/chatgpt-dot/connection', headers });
    assert.equal(status.statusCode, 200, status.payload);
    assert.equal(status.json().endpointUrl, null, 'an absent address is reported as absent, never as a placeholder');
    assert.equal(status.json().installed, true);
    assert.equal(status.json().paired, false);
    assert.equal(status.json().credentialSecret, undefined);

    const setup = await app.inject(prepare(headers['x-test-session-user']));
    assert.equal(setup.statusCode, 200, setup.payload);
    const body = setup.json();
    assert.equal(body.endpointUrl, null);
    assert.equal(
      body.instructions,
      `订阅猫咖的 dot.summoned 事件，attempt_id 为 ${body.attemptId}，pairing_code 为 ${body.pairingCode}。收到召唤后读取原消息，并在原对话回复；不另行通知我。`,
    );
    assert.match(body.attemptId, /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/);
    assert.match(body.pairingCode, /^[0-9a-f]{32}$/);
    assert.equal(body.credentialSecret, undefined);
    assert.equal(body.catId, 'gpt-dot');
    assert.equal(setup.headers['cache-control'], 'no-store');
    const record = await store.read();
    assert.ok(record);
    assert.equal(record.ownerUserId, headers['x-test-session-user']);
    assert.equal(record.pairedAt, null, 'preparing instructions does not pair the dot');
    assert.equal(record.subscription, null);
    assert.equal(setup.payload.includes(record.credentialSecret), false, 'the dot credential never leaves the API');
    assert.equal(setup.payload.includes(record.agentKeyId), false, 'the key id stays with the stored credential');

    // Asking again reuses the open attempt instead of minting another credential.
    const again = await app.inject(prepare(headers['x-test-session-user']));
    assert.equal(again.statusCode, 200, again.payload);
    assert.equal(again.json().attemptId, body.attemptId);
    assert.equal(again.json().pairingCode, body.pairingCode);
    assert.equal((await store.read())?.agentKeyId, record.agentKeyId);

    // Readiness is still pairing plus two verified round trips; prepared instructions prove neither.
    const after = await app.inject({ url: '/api/plugins/chatgpt-dot/connection', headers });
    assert.equal(after.json().paired, false);
    assert.equal(after.json().subscription, 'absent');
    assert.equal(after.json().replyAt, null);
    assert.equal(after.json().imageAt, null);
    assert.deepEqual((await app.inject({ url: '/api/plugins/chatgpt-dot/test', headers })).json(), { tests: [] });
    assert.equal(
      (await app.inject({ method: 'POST', url: '/api/plugins/chatgpt-dot/test', headers, payload: {} })).statusCode,
      409,
    );
    const projection = new DotPluginStateProjection(
      () => service,
      async () => true,
    );
    assert.deepEqual(await projection.read({ pluginId: 'official.chatgpt-dot' }), {
      authState: 'pending',
      configState: 'incomplete',
    });
  } finally {
    await close();
  }
});

test('a configured public address stays display metadata: well-formed values are projected, others are not', async () => {
  for (const [configured, expected] of [
    ['https://mcp.example.com', 'https://mcp.example.com/mcp'],
    ['https://mcp.example.com/sub/?x=1#y', null],
    ['http://mcp.example.com', null],
    ['https://user:pass@mcp.example.com', null],
    ['https://mcp.example.com/?token=secret', null],
    ['mcp.example.com', null],
    ['', null],
  ] as const) {
    const { app, headers: owner, close } = await dotRoutes(() => configured);
    try {
      const status = await app.inject({ url: '/api/plugins/chatgpt-dot/connection', headers: owner });
      assert.equal(status.statusCode, 200, status.payload);
      assert.equal(status.json().endpointUrl, expected, configured);
      // An unusable address is dropped, never turned into a refusal of the subscription entry.
      const setup = await app.inject({
        method: 'POST',
        url: '/api/plugins/chatgpt-dot/prepare',
        headers: owner,
        payload: {},
      });
      assert.equal(setup.statusCode, 200, `${configured}: ${setup.payload}`);
      assert.equal(setup.json().endpointUrl, expected, configured);
      assert.equal(typeof setup.json().instructions, 'string');
      assert.equal(setup.payload.includes('secret'), false, 'a rejected address is not echoed back');
    } finally {
      await close();
    }
  }
});
