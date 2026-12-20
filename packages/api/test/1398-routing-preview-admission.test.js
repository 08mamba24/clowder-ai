import './helpers/setup-cat-registry.js';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { test } from 'node:test';
import { catRegistry } from '@cat-cafe/shared';
import Fastify from 'fastify';
import { InvocationQueue } from '../dist/domains/cats/services/agents/invocation/InvocationQueue.js';
import { InvocationRegistry } from '../dist/domains/cats/services/agents/invocation/InvocationRegistry.js';
import { InvocationTracker } from '../dist/domains/cats/services/agents/invocation/InvocationTracker.js';
import { QueueProcessor } from '../dist/domains/cats/services/agents/invocation/QueueProcessor.js';
import { AgentRegistry } from '../dist/domains/cats/services/agents/registry/AgentRegistry.js';
import { AgentRouter } from '../dist/domains/cats/services/agents/routing/AgentRouter.js';
import { InvocationRecordStore } from '../dist/domains/cats/services/stores/ports/InvocationRecordStore.js';
import { MessageStore } from '../dist/domains/cats/services/stores/ports/MessageStore.js';
import { ThreadStore } from '../dist/domains/cats/services/stores/ports/ThreadStore.js';
import { messagesRoutes } from '../dist/routes/messages.js';
import { routingPreviewRoutes } from '../dist/routes/routing-preview.js';

async function fixture(t, { legacyTargetless = false, extraCats = [] } = {}) {
  const agents = new AgentRegistry();
  for (const catId of ['opus', 'codex', 'gemini', ...extraCats]) {
    agents.register(catId, {
      async *invoke() {
        throw new Error('Admission must not invoke a provider');
      },
    });
  }
  const messages = new MessageStore();
  const threads = new ThreadStore();
  const thread = threads.create('owner', 'real preview and admission');
  const registry = new InvocationRegistry();
  const router = new AgentRouter({ agentRegistry: agents, registry, messageStore: messages, threadStore: threads });
  const queue = new InvocationQueue(
    undefined,
    legacyTargetless
      ? {}
      : {
          resolveTargets: (targets, threadId, content, exact) =>
            router.resolveSendTargets(targets, threadId, content, exact),
        },
  );
  const app = Fastify();
  t.after(() => app.close());
  await app.register(routingPreviewRoutes, { threadStore: threads, router });
  await app.register(messagesRoutes, {
    registry,
    router,
    invocationQueue: queue,
    messageStore: messages,
    threadStore: threads,
    socketManager: { broadcastToRoom() {}, emitToUser() {}, broadcastAgentMessage() {} },
  });
  const reply = (catId, healthy = true) => {
    messages.append({
      from: { kind: 'agent', catId },
      userId: 'owner',
      threadId: thread.id,
      content: 'Existing reply without lifecycle metadata',
      mentions: [],
      timestamp: Date.now() - 1000,
    });
    threads.updateParticipantActivity(thread.id, catId, healthy);
  };
  const mention = (catId) =>
    messages.append({
      from: { kind: 'user', userId: 'owner' },
      userId: 'owner',
      threadId: thread.id,
      content: `@${catId} continue here`,
      mentions: [catId],
      timestamp: Date.now(),
    });
  return { app, agents, router, queue, messages, threads, thread, reply, mention };
}

test('visible breed mention previews and admits all available members across breed IDs', async (t) => {
  const f = await fixture(t, { extraCats: ['sonnet'] });
  const configs = catRegistry.getAllConfigs();
  const breedDisplayName = '俄罗斯蓝猫';
  t.mock.method(catRegistry, 'getAllConfigs', () => ({
    ...configs,
    opus: { ...configs.opus, breedId: 'blue-max', breedDisplayName },
    codex: { ...configs.codex, breedId: 'blue-flash', breedDisplayName },
    gemini: { ...configs.gemini, breedId: 'blue-unavailable', breedDisplayName },
    sonnet: { ...configs.sonnet, breedId: 'blue-pro', breedDisplayName: `${breedDisplayName} Pro` },
  }));
  f.agents.markUnavailable('gemini', { code: 'rejected-account-binding', message: 'unavailable member fixture' });
  f.router.refreshFromRegistry(f.agents);

  const preview = (content) =>
    f.app.inject({
      method: 'POST',
      url: '/api/routing/preview',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { scope: 'thread', threadId: f.thread.id, content },
    });
  const content = '@全体俄罗斯蓝猫 你好';
  for (const [text, expected] of [
    [content, ['opus', 'codex']],
    ['@全体俄罗斯蓝猫 @codex 你好', ['opus', 'codex']],
    ['@全体俄罗斯蓝猫 Pro，你好', ['sonnet']],
    ['@全体，你好', ['opus', 'codex', 'sonnet']],
    ['@all-blue-max 你好', ['opus']],
    ['@codex继续', ['codex']],
  ]) {
    const result = await preview(text);
    assert.equal(result.statusCode, 200, result.body);
    assert.deepEqual(result.json().targetCats, expected, text);
  }

  const sent = await f.app.inject({
    method: 'POST',
    url: '/api/messages',
    headers: { 'x-cat-cafe-user': 'owner' },
    payload: { threadId: f.thread.id, content, idempotencyKey: randomUUID() },
  });
  assert.equal(sent.statusCode, 202, sent.body);
  assert.deepEqual(f.queue.list(f.thread.id, 'owner')[0].targets, ['opus', 'codex']);
});

test('model family mention previews and admits members across breeds and carriers', async (t) => {
  const f = await fixture(t, { extraCats: ['sonnet'] });
  const configs = catRegistry.getAllConfigs();
  // One glm family across two breeds and two model-string shapes: a zcode-style
  // bare string and an mcode-style scoped carrier. Breed grouping cannot express
  // this span; the family grouping must.
  t.mock.method(catRegistry, 'getAllConfigs', () => ({
    ...configs,
    opus: { ...configs.opus, breedId: 'ragdoll-blue', breedDisplayName: '布偶猫', defaultModel: 'glm-5.3' },
    codex: {
      ...configs.codex,
      breedId: 'san-hua-blue',
      breedDisplayName: '三花猫',
      defaultModel: 'custom_provider:zhipu-ai-coding-plan/glm-5.3',
    },
    gemini: {
      ...configs.gemini,
      breedId: 'blue-unavailable',
      breedDisplayName: '俄罗斯蓝猫',
      defaultModel: 'glm-5.3-flash',
    },
    sonnet: {
      ...configs.sonnet,
      breedId: 'blue-pro',
      breedDisplayName: '俄罗斯蓝猫 Pro',
      defaultModel: 'Gemini 3.1 Pro (High)',
    },
  }));
  f.agents.markUnavailable('gemini', { code: 'rejected-account-binding', message: 'unavailable member fixture' });
  f.router.refreshFromRegistry(f.agents);

  const preview = (content) =>
    f.app.inject({
      method: 'POST',
      url: '/api/routing/preview',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { scope: 'thread', threadId: f.thread.id, content },
    });
  for (const [text, expected] of [
    ['@全体glm猫 你好', ['opus', 'codex']],
    ['@全体GLM猫 你好', ['opus', 'codex']], // matching is case-insensitive
    ['@全体glm 你好', ['opus', 'codex']], // bare alias without the 猫 suffix
    ['@all-glm 你好', ['opus', 'codex']], // latin alias, like @all-{breedId}
    ['@全体glm猫 @sonnet 你好', ['opus', 'codex', 'sonnet']], // union with an individual mention
    ['@全体gemini猫 你好', ['sonnet']], // human-readable model string resolves to its family
    ['@全体布偶猫 你好', ['opus']], // breed grouping stays independent of families
  ]) {
    const result = await preview(text);
    assert.equal(result.statusCode, 200, result.body);
    assert.deepEqual(result.json().targetCats, expected, text);
  }

  const sent = await f.app.inject({
    method: 'POST',
    url: '/api/messages',
    headers: { 'x-cat-cafe-user': 'owner' },
    payload: {
      threadId: f.thread.id,
      content: '@全体glm猫 你好',
      idempotencyKey: randomUUID(),
    },
  });
  assert.equal(sent.statusCode, 202, sent.body);
  assert.deepEqual(f.queue.list(f.thread.id, 'owner')[0].targets, ['opus', 'codex']);
});

test('multiple group mentions in one message all expand, merged by position', async (t) => {
  const f = await fixture(t, { extraCats: ['sonnet'] });
  const configs = catRegistry.getAllConfigs();
  t.mock.method(catRegistry, 'getAllConfigs', () => ({
    ...configs,
    opus: { ...configs.opus, breedId: 'ragdoll-blue', breedDisplayName: '布偶猫', defaultModel: 'glm-5.3' },
    codex: {
      ...configs.codex,
      breedId: 'san-hua-blue',
      breedDisplayName: '三花猫',
      defaultModel: 'custom_provider:zhipu-ai-coding-plan/glm-5.3',
    },
    gemini: {
      ...configs.gemini,
      breedId: 'blue-unavailable',
      breedDisplayName: '俄罗斯蓝猫',
      defaultModel: 'glm-5.3-flash',
    },
    sonnet: {
      ...configs.sonnet,
      breedId: 'blue-pro',
      breedDisplayName: '俄罗斯蓝猫 Pro',
      defaultModel: 'Gemini 3.1 Pro (High)',
    },
  }));
  f.agents.markUnavailable('gemini', { code: 'rejected-account-binding', message: 'unavailable member fixture' });
  f.router.refreshFromRegistry(f.agents);

  const preview = (content) =>
    f.app.inject({
      method: 'POST',
      url: '/api/routing/preview',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { scope: 'thread', threadId: f.thread.id, content },
    });
  // Two group mentions used to collapse onto whichever group owned the globally
  // longest pattern; every position must now contribute its own expansion.
  for (const [text, expected] of [
    ['@全体glm @全体gemini猫 你好', ['opus', 'codex', 'sonnet']],
    ['@全体gemini猫 @全体glm 你好', ['sonnet', 'opus', 'codex']], // position order decides
    ['@all @全体glm 你好', ['opus', 'codex', 'sonnet']], // global group absorbs the family set
    // Overlapping members across a breed group and a family group dedup by
    // first occurrence while both groups contribute.
    ['@全体布偶猫 @全体glm猫 你好', ['opus', 'codex']],
    ['@全体glm猫 @全体布偶猫 你好', ['opus', 'codex']],
  ]) {
    const result = await preview(text);
    assert.equal(result.statusCode, 200, result.body);
    assert.deepEqual(result.json().targetCats, expected, text);
  }

  const sent = await f.app.inject({
    method: 'POST',
    url: '/api/messages',
    headers: { 'x-cat-cafe-user': 'owner' },
    payload: {
      threadId: f.thread.id,
      content: '@全体glm @全体gemini猫 你好',
      idempotencyKey: randomUUID(),
    },
  });
  assert.equal(sent.statusCode, 202, sent.body);
  assert.deepEqual(f.queue.list(f.thread.id, 'owner')[0].targets, ['opus', 'codex', 'sonnet']);
});

test('a breed-owned family alias keeps breed routing and falls the family back to its free form', async (t) => {
  const f = await fixture(t, { extraCats: ['sonnet'] });
  const configs = catRegistry.getAllConfigs();
  // A custom breed with breedId=glm and displayName=GLM猫 owns @all-glm and
  // @全体glm猫 on the router side; its two qwen members are not glm-family cats,
  // while codex alone keeps the glm family here (gemini unavailable).
  t.mock.method(catRegistry, 'getAllConfigs', () => ({
    ...configs,
    opus: { ...configs.opus, breedId: 'glm', breedDisplayName: 'GLM猫', defaultModel: 'qwen3-max' },
    sonnet: { ...configs.sonnet, breedId: 'glm', breedDisplayName: 'GLM猫', defaultModel: 'qwen3-max' },
    gemini: { ...configs.gemini, defaultModel: 'glm-5.3' },
    codex: { ...configs.codex, defaultModel: 'glm-5.3' },
  }));
  f.agents.markUnavailable('gemini', { code: 'rejected-account-binding', message: 'unavailable member fixture' });
  f.router.refreshFromRegistry(f.agents);

  const preview = (content) =>
    f.app.inject({
      method: 'POST',
      url: '/api/routing/preview',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { scope: 'thread', threadId: f.thread.id, content },
    });
  for (const [text, expected] of [
    // The breed keeps both of its owned strings — no family hijack.
    ['@全体glm猫 你好', ['opus', 'sonnet']],
    ['@全体GLM猫 你好', ['opus', 'sonnet']], // case-insensitive breed ownership
    ['@all-glm 你好', ['opus', 'sonnet']],
    // The family falls back to its remaining free form.
    ['@全体glm 你好', ['codex']],
  ]) {
    const result = await preview(text);
    assert.equal(result.statusCode, 200, result.body);
    assert.deepEqual(result.json().targetCats, expected, text);
  }
});

test('an individual-owned family alias keeps the individual as sole recipient', async (t) => {
  const f = await fixture(t, { extraCats: ['sonnet'] });
  const configs = catRegistry.getAllConfigs();
  // sonnet carries an individual alias equal to the family's @all- form; that
  // member owns the string and the family must drop the form instead of
  // expanding alongside the individual.
  t.mock.method(catRegistry, 'getAllConfigs', () => ({
    ...configs,
    opus: { ...configs.opus, defaultModel: 'glm-5.3' },
    codex: { ...configs.codex, defaultModel: 'glm-5.3' },
    sonnet: { ...configs.sonnet, defaultModel: 'claude-sonnet-4-6', mentionPatterns: ['@sonnet', '@all-glm'] },
  }));
  f.router.refreshFromRegistry(f.agents);

  const preview = (content) =>
    f.app.inject({
      method: 'POST',
      url: '/api/routing/preview',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { scope: 'thread', threadId: f.thread.id, content },
    });
  for (const [text, expected] of [
    ['@all-glm 你好', ['sonnet']], // the individual alias wins its string alone
    ['@全体glm猫 你好', ['opus', 'codex']], // other family forms stay untouched
  ]) {
    const result = await preview(text);
    assert.equal(result.statusCode, 200, result.body);
    assert.deepEqual(result.json().targetCats, expected, text);
  }
});

test('a family whose primary forms are all owned stays reachable via the 家族 fallback form', async (t) => {
  const f = await fixture(t, { extraCats: ['sonnet'] });
  const configs = catRegistry.getAllConfigs();
  // Breeds claim @全体glm猫 (displayName GLM猫), @all-glm (breedId glm) and
  // @全体glm (displayName glm); the family must remain addressable as @全体glm家族.
  t.mock.method(catRegistry, 'getAllConfigs', () => ({
    ...configs,
    opus: { ...configs.opus, defaultModel: 'glm-5.3' },
    codex: { ...configs.codex, defaultModel: 'glm-5.3' },
    gemini: { ...configs.gemini, breedId: 'glm', breedDisplayName: 'GLM猫', defaultModel: 'qwen3-max' },
    sonnet: { ...configs.sonnet, breedId: 'glm猫', breedDisplayName: 'glm', defaultModel: 'qwen3-max' },
  }));
  f.router.refreshFromRegistry(f.agents);

  const preview = (content) =>
    f.app.inject({
      method: 'POST',
      url: '/api/routing/preview',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { scope: 'thread', threadId: f.thread.id, content },
    });
  for (const [text, expected] of [
    ['@全体glm猫 你好', ['gemini']], // breed-owned by displayName GLM猫
    ['@全体glm 你好', ['sonnet']], // breed-owned by displayName glm
    ['@all-glm 你好', ['gemini']], // breed-owned by breedId glm
    ['@全体glm家族 你好', ['opus', 'codex']], // the family fallback form
  ]) {
    const result = await preview(text);
    assert.equal(result.statusCode, 200, result.body);
    assert.deepEqual(result.json().targetCats, expected, text);
  }
});

for (const { name, breedDisplayName = 'GLM @sonnet 猫', content, unavailable, targets } of [
  { name: 'nested broadcast', breedDisplayName: 'GLM @all 猫', content: '@全体GLM @all 猫 你好', targets: ['gemini'] },
  { name: 'repeated alias outside the name', content: '@全体GLM @sonnet 猫 @sonnet', targets: ['gemini', 'sonnet'] },
  { name: 'no routable member', content: '@全体GLM @sonnet 猫 @codex', unavailable: true, targets: ['codex'] },
  {
    name: 'literal speech alias in the display name',
    breedDisplayName: 'GLM at sonnet 猫',
    content: '@全体GLM at sonnet 猫 @codex',
    targets: ['gemini', 'codex'],
  },
  {
    name: 'speech-like prose before the group',
    content: `${'请看 at 宪宪 的名字。'.repeat(12)}@全体GLM @sonnet 猫`,
    targets: ['gemini'],
  },
  {
    name: 'speech route line with an explicit alias after the group',
    content: 'at 宪宪 @全体GLM @sonnet 猫 @codex @sonnet',
    targets: ['opus', 'gemini', 'codex', 'sonnet'],
  },
]) {
  test(`a matched group mention is one token: ${name}`, async (t) => {
    const f = await fixture(t, { extraCats: ['sonnet'] });
    const configs = catRegistry.getAllConfigs();
    t.mock.method(catRegistry, 'getAllConfigs', () => ({
      ...configs,
      gemini: { ...configs.gemini, breedId: 'space-breed', breedDisplayName, defaultModel: 'qwen3-max' },
      opus: { ...configs.opus, defaultModel: 'glm-5.3' },
      codex: { ...configs.codex, defaultModel: 'glm-5.3' },
      sonnet: { ...configs.sonnet, defaultModel: 'claude-sonnet-4-6' },
    }));
    if (unavailable) {
      f.agents.markUnavailable('gemini', { code: 'rejected-account-binding', message: 'unavailable member fixture' });
    }
    f.router.refreshFromRegistry(f.agents);

    const preview = await f.app.inject({
      method: 'POST',
      url: '/api/routing/preview',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { scope: 'thread', threadId: f.thread.id, content },
    });
    assert.equal(preview.statusCode, 200, preview.body);
    const sent = await f.app.inject({
      method: 'POST',
      url: '/api/messages',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { threadId: f.thread.id, content, idempotencyKey: randomUUID() },
    });
    assert.equal(sent.statusCode, 202, sent.body);
    assert.deepEqual(
      {
        preview: preview.json().targetCats,
        mentions: f.messages.getById(sent.json().userMessageId).mentions,
        queue: f.queue.list(f.thread.id, 'owner')[0].targets,
      },
      { preview: targets, mentions: targets, queue: targets },
    );
  });
}

test('a group mention with a case-folding prefix keeps its embedded speech alias inside the span', async (t) => {
  const f = await fixture(t, { extraCats: ['sonnet'] });
  const configs = catRegistry.getAllConfigs();
  t.mock.method(catRegistry, 'getAllConfigs', () => ({
    ...configs,
    gemini: {
      ...configs.gemini,
      breedId: 'space-breed',
      breedDisplayName: 'GLM at sonnet 猫',
      defaultModel: 'qwen3-max',
    },
    opus: { ...configs.opus, defaultModel: 'glm-5.3' },
    codex: { ...configs.codex, defaultModel: 'glm-5.3' },
    sonnet: { ...configs.sonnet, defaultModel: 'claude-sonnet-4-6' },
  }));
  f.router.refreshFromRegistry(f.agents);

  // İ lowercases to two UTF-16 code units; the speech-normalized scan and the
  // group span must share one lowercased coordinate system or the embedded
  // "at sonnet" alias leaks out of the group token and routes to Sonnet.
  const content = `${'İstanbul '.repeat(16)}\n@全体GLM at sonnet 猫\n正文 at                    codex`;
  const preview = await f.app.inject({
    method: 'POST',
    url: '/api/routing/preview',
    headers: { 'x-cat-cafe-user': 'owner' },
    payload: { scope: 'thread', threadId: f.thread.id, content },
  });
  assert.equal(preview.statusCode, 200, preview.body);
  const sent = await f.app.inject({
    method: 'POST',
    url: '/api/messages',
    headers: { 'x-cat-cafe-user': 'owner' },
    payload: { threadId: f.thread.id, content, idempotencyKey: randomUUID() },
  });
  assert.equal(sent.statusCode, 202, sent.body);
  assert.deepEqual(
    {
      preview: preview.json().targetCats,
      mentions: f.messages.getById(sent.json().userMessageId).mentions,
      queue: f.queue.list(f.thread.id, 'owner')[0].targets,
    },
    { preview: ['gemini'], mentions: ['gemini'], queue: ['gemini'] },
  );
});

for (const content of ['at İpek @codex', '艾特 İpek @codex']) {
  test(`a speech mention with a Unicode custom alias keeps its member and the outside mention: ${content}`, async (t) => {
    const f = await fixture(t, { extraCats: ['sonnet'] });
    const configs = catRegistry.getAllConfigs();
    t.mock.method(catRegistry, 'getAllConfigs', () => ({
      ...configs,
      sonnet: { ...configs.sonnet, defaultModel: 'claude-sonnet-4-6', mentionPatterns: ['@sonnet', '@İpek'] },
    }));
    f.router.refreshFromRegistry(f.agents);

    // The speech alias table must be folded the same way as the lowercased scan
    // text: İ becomes two UTF-16 code units, so an unfolded alias cannot match.
    const preview = await f.app.inject({
      method: 'POST',
      url: '/api/routing/preview',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { scope: 'thread', threadId: f.thread.id, content },
    });
    assert.equal(preview.statusCode, 200, preview.body);
    const sent = await f.app.inject({
      method: 'POST',
      url: '/api/messages',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { threadId: f.thread.id, content, idempotencyKey: randomUUID() },
    });
    assert.equal(sent.statusCode, 202, sent.body);
    const expected = ['sonnet', 'codex'];
    assert.deepEqual(
      {
        preview: preview.json().targetCats,
        mentions: f.messages.getById(sent.json().userMessageId).mentions,
        queue: f.queue.list(f.thread.id, 'owner')[0].targets,
      },
      { preview: expected, mentions: expected, queue: expected },
    );
  });
}

for (const { name, content, unavailable, targets, reason } of [
  {
    name: 'a family with no routable member uses the ordinary fallback and never broadcasts',
    content: '@全体qwen猫 你好', // qwen family exists in the registry (qoder) but is not routable here
    unavailable: [],
    targets: ['gemini'],
    reason: 'recent_replier',
  },
  {
    name: 'extra Chinese text after a family mention does not match a group mention',
    content: '@全体glm猫们 你好',
    unavailable: [],
    targets: ['gemini'],
    reason: 'recent_replier',
  },
  {
    name: 'a partly available family only queues its available members',
    content: '@全体glm猫，你好',
    unavailable: ['opus'],
    targets: ['codex'],
    reason: 'current_message_mentions',
  },
]) {
  test(name, async (t) => {
    const f = await fixture(t, { extraCats: ['sonnet'] });
    const configs = catRegistry.getAllConfigs();
    // gemini keeps its template model (gemini family) so it stays the fallback
    // replier outside the glm family under test.
    t.mock.method(catRegistry, 'getAllConfigs', () => ({
      ...configs,
      opus: { ...configs.opus, breedId: 'ragdoll-blue', breedDisplayName: '布偶猫', defaultModel: 'glm-5.3' },
      codex: {
        ...configs.codex,
        breedId: 'san-hua-blue',
        breedDisplayName: '三花猫',
        defaultModel: 'custom_provider:zhipu-ai-coding-plan/glm-5.3',
      },
    }));
    for (const catId of unavailable) {
      f.agents.markUnavailable(catId, { code: 'rejected-account-binding', message: 'unavailable member fixture' });
    }
    f.router.refreshFromRegistry(f.agents);
    f.reply('gemini');

    const preview = await f.app.inject({
      method: 'POST',
      url: '/api/routing/preview',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { scope: 'thread', threadId: f.thread.id, content },
    });
    assert.equal(preview.statusCode, 200, preview.body);
    assert.deepEqual(preview.json().targetCats, targets);
    assert.equal(preview.json().reason.kind, reason);
  });
}

for (const { name, content, unavailable, targets, reason } of [
  {
    name: 'an unavailable family uses the ordinary fallback and never broadcasts',
    content: '@全体俄罗斯蓝猫 你好',
    unavailable: ['opus', 'codex'],
    targets: ['gemini'],
    reason: 'recent_replier',
  },
  {
    name: 'a partly available family only queues its available member',
    content: '@全体俄罗斯蓝猫，你好',
    unavailable: ['opus'],
    targets: ['codex'],
    reason: 'current_message_mentions',
  },
  {
    name: 'extra Chinese text after a family name does not match a group mention',
    content: '@全体俄罗斯蓝猫咪 你好',
    unavailable: [],
    targets: ['gemini'],
    reason: 'recent_replier',
  },
  {
    name: 'an unknown word after the global alias does not trigger a broadcast',
    content: '@全体队友 你好',
    unavailable: [],
    targets: ['gemini'],
    reason: 'recent_replier',
  },
]) {
  test(name, async (t) => {
    const f = await fixture(t, { extraCats: ['sonnet'] });
    const configs = catRegistry.getAllConfigs();
    const breedDisplayName = '俄罗斯蓝猫';
    t.mock.method(catRegistry, 'getAllConfigs', () => ({
      ...configs,
      opus: { ...configs.opus, breedId: 'blue-max', breedDisplayName },
      codex: { ...configs.codex, breedId: 'blue-flash', breedDisplayName },
    }));
    for (const catId of unavailable) {
      f.agents.markUnavailable(catId, { code: 'rejected-account-binding', message: 'unavailable member fixture' });
    }
    f.router.refreshFromRegistry(f.agents);
    f.reply('gemini');

    const preview = await f.app.inject({
      method: 'POST',
      url: '/api/routing/preview',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { scope: 'thread', threadId: f.thread.id, content },
    });
    assert.equal(preview.statusCode, 200, preview.body);
    assert.deepEqual(preview.json().targetCats, targets);
    assert.equal(preview.json().reason.kind, reason);

    const request = {
      method: 'POST',
      url: '/api/messages',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { threadId: f.thread.id, content, idempotencyKey: randomUUID() },
    };
    const sent = await f.app.inject(request);
    assert.equal(sent.statusCode, 202, sent.body);
    assert.deepEqual(
      f.messages.getById(sent.json().userMessageId).mentions,
      reason === 'recent_replier' ? [] : targets,
    );
    assert.deepEqual(f.queue.list(f.thread.id, 'owner')[0].targets, targets);
    const replay = await f.app.inject(request);
    assert.equal(replay.statusCode, 202, replay.body);
    assert.equal(replay.json().userMessageId, sent.json().userMessageId);
    assert.deepEqual(
      f.queue.list(f.thread.id, 'owner').map((entry) => entry.targets),
      [targets],
    );
  });
}

test('legacy targetless Queue recovery applies the original content policy', async (t) => {
  const f = await fixture(t, { legacyTargetless: true });
  f.reply('opus');
  f.threads.updateRoutingPolicy(f.thread.id, {
    v: 1,
    scopes: { review: { avoidCats: ['opus'], preferCats: ['codex'] } },
  });
  const sent = await f.app.inject({
    method: 'POST',
    url: '/api/messages',
    headers: { 'x-cat-cafe-user': 'owner' },
    payload: { threadId: f.thread.id, content: 'please review this change', idempotencyKey: randomUUID() },
  });
  assert.equal(sent.statusCode, 202, sent.body);
  assert.deepEqual(
    f.queue.list(f.thread.id, 'owner')[0].targets,
    [],
    'simulate a legacy writer without admission resolution',
  );
  const deliveries = [];
  const delivered = Promise.withResolvers();
  // Keep actual admission, recovery policy and Queue processing; replace only the
  // provider execution boundary to observe its exact recipient without a model call.
  f.router.routeExecution = async function* (...args) {
    const [userId, content, threadId, , targetCats, , options] = args;
    deliveries.push({ content, targetCats });
    delivered.resolve();
    await options.onLifecycleInvocationStarted({
      userId,
      threadId,
      catId: targetCats[0],
      invocationId: randomUUID(),
      parentInvocationId: options.parentInvocationId,
      startedAt: Date.now(),
    });
    yield { type: 'done', catId: targetCats[0], isFinal: true, timestamp: Date.now() };
  };
  const processor = new QueueProcessor({
    queue: f.queue,
    invocationTracker: new InvocationTracker(),
    invocationRecordStore: new InvocationRecordStore(),
    messageStore: f.messages,
    router: f.router,
    socketManager: { emitToUser() {}, broadcastAgentMessage() {}, broadcastToRoom() {} },
    log: { info() {}, warn() {}, error() {} },
  });
  const attempt = await processor.processNext(f.thread.id, 'owner');
  assert.equal(attempt.started, true);
  await delivered.promise;
  assert.deepEqual(deliveries, [{ content: 'please review this change', targetCats: ['codex'] }]);
});

const cases = [
  ...['@thread', '@本帖', '@全体参与者'].flatMap((group) => [
    {
      name: `empty ${group} uses the conversation preference`,
      content: `${group} continue`,
      arrange: (f) => f.threads.updatePreferredCats(f.thread.id, ['codex']),
      expected: ['codex'],
    },
    ...[`${group} @gemini continue`, `@gemini ${group} continue`].map((content) => ({
      name: `empty group mixed with an explicit member: ${content}`,
      content,
      arrange: (f) => f.threads.updatePreferredCats(f.thread.id, ['codex']),
      expected: ['gemini'],
    })),
    {
      name: `${group} with only unavailable participants uses the preference`,
      content: `${group} continue`,
      arrange: (f) => {
        f.threads.addParticipants(f.thread.id, ['opus']);
        f.threads.updatePreferredCats(f.thread.id, ['gemini']);
        f.agents.markUnavailable('opus', { code: 'rejected-account-binding', message: 'unavailable group fixture' });
        f.router.refreshFromRegistry(f.agents);
      },
      expected: ['gemini'],
    },
  ]),
  { name: 'existing thread before lifecycle upgrade', arrange: (f) => f.reply('codex'), expected: ['codex'] },
  {
    name: 'last Human mention wins over another member reply',
    arrange: (f) => {
      f.reply('gemini');
      f.mention('codex');
    },
    expected: ['codex'],
  },
  {
    name: 'new conversation preference',
    arrange: (f) => f.threads.updatePreferredCats(f.thread.id, ['codex']),
    expected: ['codex'],
  },
  {
    name: 'concierge duty preference',
    arrange: (f) => {
      f.mention('gemini');
      f.threads.updatePreferredCats(f.thread.id, ['codex']);
      f.threads.updateThreadKind(f.thread.id, 'concierge');
    },
    expected: ['codex'],
  },
  {
    name: 'thread scoped review policy',
    content: 'please review this change',
    arrange: (f) => {
      f.reply('opus');
      f.threads.updateRoutingPolicy(f.thread.id, {
        v: 1,
        scopes: { review: { avoidCats: ['opus'], preferCats: ['codex'] } },
      });
    },
    expected: ['codex'],
  },
  {
    name: 'explicit ideation with preferred members',
    content: '#ideate compare these options',
    arrange: (f) => f.threads.updatePreferredCats(f.thread.id, ['codex', 'gemini']),
    expected: ['codex', 'gemini'],
  },
  {
    name: 'unhealthy reply does not take over history',
    arrange: (f) => {
      f.reply('codex');
      f.reply('gemini', false);
    },
    expected: ['codex'],
  },
  {
    name: 'current explicit mention overrides history and preference',
    content: '@gemini this one is for you',
    arrange: (f) => {
      f.reply('codex');
      f.mention('opus');
    },
    expected: ['gemini'],
  },
  {
    name: 'unavailable explicitly mentioned provider requires confirmation of the proposed recipient',
    pluginExpected: ['opus'],
    content: '@opus continue',
    arrange: (f) => {
      f.reply('codex');
      f.agents.markUnavailable('opus', { code: 'rejected-account-binding', message: 'unavailable fixture' });
      f.router.refreshFromRegistry(f.agents);
    },
    expected: ['codex'],
  },
];

test('frozen prose expansion does not allow a retry to change content, explicit targets or visibility', async (t) => {
  const f = await fixture(t);
  f.threads.updatePreferredCats(f.thread.id, ['codex']);
  const payload = { threadId: f.thread.id, content: '@thread continue', idempotencyKey: randomUUID() };
  const send = (body) =>
    f.app.inject({
      method: 'POST',
      url: '/api/messages',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: body,
    });
  const first = await send(payload);
  assert.equal(first.statusCode, 202, first.body);
  for (const changed of [
    { content: '@gemini changed request' },
    { mentions: ['gemini'] },
    { visibility: 'whisper', whisperTo: ['codex'] },
  ]) {
    const rejected = await send({ ...payload, ...changed });
    assert.ok(rejected.statusCode >= 400, rejected.body);
    assert.deepEqual(
      f.queue.list(f.thread.id, 'owner').map((entry) => entry.targets),
      [['codex']],
    );
    assert.equal(f.messages.getById(first.json().userMessageId).content, payload.content);
  }
});

for (const group of ['@thread', '@本帖', '@全体参与者']) {
  test(`concurrent HTTP ${group} retries preserve the first admission after stale preflight`, async (t) => {
    const f = await fixture(t);
    f.threads.updatePreferredCats(f.thread.id, ['codex']);
    const firstCanProceed = Promise.withResolvers();
    const firstCompleted = Promise.withResolvers();
    const originalRead = f.messages.getByIdempotencyKey.bind(f.messages);
    let reads = 0;
    f.messages.getByIdempotencyKey = (...args) => {
      const snapshot = originalRead(...args);
      if (++reads === 1) return firstCanProceed.promise.then(() => snapshot);
      if (reads === 2) {
        firstCanProceed.resolve();
        return firstCompleted.promise.then(() => snapshot);
      }
      return snapshot;
    };
    const request = {
      method: 'POST',
      url: '/api/messages',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { threadId: f.thread.id, content: `${group} continue`, idempotencyKey: randomUUID() },
    };
    const first = f.app.inject(request).then((response) => {
      firstCompleted.resolve();
      return response;
    });
    const second = f.app.inject(request);
    const responses = await Promise.all([first, second]);
    for (const response of responses) assert.equal(response.statusCode, 202, response.body);
    assert.equal(responses[0].json().userMessageId, responses[1].json().userMessageId);
    assert.deepEqual(f.messages.getById(responses[0].json().userMessageId).mentions, []);
    assert.deepEqual(
      f.queue.list(f.thread.id, 'owner').map((entry) => entry.targets),
      [['codex']],
    );
  });
}

for (const scenario of cases) {
  test(`composer preview equals actual HTTP Message + Queue admission: ${scenario.name}`, async (t) => {
    const f = await fixture(t);
    scenario.arrange(f);
    const content = scenario.content ?? 'Continue the conversation';
    const preview = await f.app.inject({
      method: 'POST',
      url: '/api/routing/preview',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { scope: 'thread', threadId: f.thread.id, content },
    });
    assert.equal(preview.statusCode, 200, preview.body);
    assert.deepEqual(preview.json().targetCats, scenario.expected, 'visible destination follows the accepted rule');
    const request = {
      method: 'POST',
      url: '/api/messages',
      headers: { 'x-cat-cafe-user': 'owner' },
      payload: { threadId: f.thread.id, content, idempotencyKey: randomUUID() },
    };
    let admitted = await f.app.inject(request);
    if (preview.json().requiresConfirmation) {
      assert.equal(admitted.statusCode, 409, admitted.body);
      assert.equal(f.queue.list(f.thread.id, 'owner').length, 0);
      request.payload.confirmedTargetCats = preview.json().targetCats;
      admitted = await f.app.inject(request);
    }
    assert.equal(admitted.statusCode, 202, admitted.body);
    assert.deepEqual(
      admitted.json().entries.map((entry) => entry.targetCatId),
      preview.json().targetCats,
    );
    const [entry] = f.queue.list(f.thread.id, 'owner');
    assert.deepEqual(entry.targets, scenario.expected, 'persisted Queue targets match the preview');
    assert.equal(f.messages.getById(admitted.json().userMessageId).content, content);
    f.threads.updatePreferredCats(f.thread.id, ['opus']);
    f.mention('gemini');
    const replay = await f.app.inject(request);
    assert.equal(replay.statusCode, 202, replay.body);
    assert.equal(replay.json().userMessageId, admitted.json().userMessageId);
    assert.deepEqual(
      f.queue.list(f.thread.id, 'owner')[0].targets,
      scenario.expected,
      'same-ID retry keeps its admitted recipient',
    );
    assert.equal(f.queue.list(f.thread.id, 'owner').length, 1);
  });
}

for (const scenario of [
  ...cases,
  {
    name: 'unrecognized mention',
    content: '@missing-member continue',
    arrange: (f) => f.reply('codex'),
    expected: ['codex'],
  },
  {
    name: 'removed member mention',
    content: '@removed-member continue',
    arrange: (f) => f.reply('codex'),
    expected: ['codex'],
  },
]) {
  test(`plugin conversation uses the actual user queue routing: ${scenario.name}`, async (t) => {
    const { createMessagingDomain } = await import('../dist/domains/messaging/index.js');
    const { createPluginMessagingHost } = await import('../dist/domains/plugin/host-surface/plugin-messaging-host.js');
    const { createPluginConversationDelivery } = await import(
      '../dist/domains/plugin/host-surface/plugin-conversation-delivery.js'
    );
    const f = await fixture(t);
    scenario.arrange(f);
    const content = scenario.content ?? 'Continue the conversation';
    const expected = await f.router.resolveSendTargets([], f.thread.id, content);
    const messaging = createMessagingDomain({
      messageStore: f.messages,
      invokeTrigger: createPluginConversationDelivery({ messageStore: f.messages, queue: f.queue, router: f.router }),
    });
    const host = createPluginMessagingHost({
      pluginId: 'dev.fixture.notification',
      pluginInstanceId: 'plugin-notification',
      ownerUserId: 'owner',
      threadStore: f.threads,
      messageStore: f.messages,
      messaging,
      manifest: {
        pluginId: 'dev.fixture.notification',
        contributions: [{ type: 'identity', id: 'notification', displayName: 'Notification' }],
        features: [
          {
            id: 'notification',
            contributions: [{ type: 'identity', id: 'notification' }],
            capabilities: ['messaging.send'],
          },
        ],
      },
    });
    const input = {
      threadId: f.thread.id,
      idempotencyKey: randomUUID(),
      wake: 'auto',
      payload: {
        provenance: { epistemicStatus: 'observation' },
        elements: [{ elementId: 'text', kind: 'text', payload: { text: content } }],
      },
    };
    const receipt = await host.send(input);
    assert.deepEqual(await host.send(input), receipt);
    assert.equal(f.messages.getById(receipt.messageId).content, content);
    const entries = f.queue.list(f.thread.id, 'owner');
    assert.equal(entries.length, 1);
    assert.deepEqual(entries[0].targets, expected);
    assert.deepEqual(entries[0].targets, scenario.pluginExpected ?? scenario.expected);
    assert.equal(entries[0].kind, 'conversation_input');
    // Exercise the real queue drain; substitute only the model invocation boundary.
    const delivered = Promise.withResolvers();
    f.router.routeExecution = async function* (userId, body, threadId, _unused, targets, _history, options) {
      delivered.resolve({ body, targets });
      await options.onLifecycleInvocationStarted({
        userId,
        threadId,
        catId: targets[0],
        invocationId: randomUUID(),
        parentInvocationId: options.parentInvocationId,
        startedAt: Date.now(),
      });
      yield { type: 'done', catId: targets[0], isFinal: true, timestamp: Date.now() };
    };
    const processor = new QueueProcessor({
      queue: f.queue,
      invocationTracker: new InvocationTracker(),
      invocationRecordStore: new InvocationRecordStore(),
      messageStore: f.messages,
      router: f.router,
      socketManager: { emitToUser() {}, broadcastAgentMessage() {}, broadcastToRoom() {} },
      log: { info() {}, warn() {}, error() {} },
    });
    const attempt = await processor.processNext(f.thread.id, 'owner');
    if (scenario.pluginExpected) {
      assert.equal(attempt.started, false);
      assert.equal(f.queue.list(f.thread.id, 'owner').length, 0);
      assert.ok(f.messages.getByThread(f.thread.id).some((row) => row.lifecycle?.reason === 'invalid_explicit_target'));
      return;
    }
    assert.equal(attempt.started, true);
    assert.deepEqual(await delivered.promise, { body: content, targets: scenario.expected });
  });
}
