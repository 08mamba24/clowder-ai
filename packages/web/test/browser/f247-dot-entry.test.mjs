import assert from 'node:assert/strict';
import { mkdir } from 'node:fs/promises';
import { join } from 'node:path';
import { test } from 'node:test';
import { managerDot, personalProState } from './f247-dot-entry.fixtures.mjs';
import { openProof } from './f247-dot-entry.harness.mjs';

const catalog = { status: 'fresh', refreshedAt: 1 };
// The current shell reads the local inventory (`/plugins/_local…`) before remote discovery; both
// paths answer the same fixture here.
function dotEntryApi(state, { status, instructions, test }) {
  return ({ request, url }) => {
    const pathname = url.pathname.replace('/plugins/_local', '/plugins');
    const dot = managerDot(state.installed, state.enabled, state.tested, state.paired);
    if (pathname === '/api/plugin-manager/plugins/install') {
      state.installed = true;
      return { body: { pluginId: dot.pluginId } };
    }
    if (pathname.endsWith('/set-enabled')) {
      state.enabled = request.postDataJSON().enabled;
      return { body: {} };
    }
    // The page checks marketplace sources before it reports the catalog as complete.
    if (pathname === '/api/plugin-manager/marketplaces/refresh') return { body: { sources: [{ status: 'ready' }] } };
    if (pathname === '/api/plugin-manager/plugins' || pathname.endsWith('/plugins/search'))
      return { body: { plugins: [dot], catalog } };
    if (pathname === '/api/plugin-manager/plugins/official.chatgpt-dot')
      return { body: { plugin: { ...dot, configFields: [], capabilities: [], contributions: [] }, catalog } };
    if (pathname.endsWith('/documentation')) return { body: {} };
    if (pathname.endsWith('/contributions/tools')) return { body: { pluginId: dot.pluginId, tools: [] } };
    if (pathname === '/api/plugins') return { body: { plugins: [] } };
    if (pathname === '/api/plugins/official') return { body: { plugins: [] } };
    if (pathname === '/api/plugins/personal-chrome') return { body: personalProState };
    if (pathname === '/api/plugins/chatgpt-dot/connection') return { body: status() };
    if (pathname === '/api/plugins/chatgpt-dot/prepare') return { body: { ...status(), instructions: instructions() } };
    if (pathname === '/api/plugins/chatgpt-dot/test') return { body: test ? test(request) : { tests: [] } };
    return null;
  };
}
async function openDotEntry(width, api, permissions = []) {
  const proof = await openProof({ viewport: { width, height: 1000 }, api, permissions });
  const page = proof.page;
  try {
    await page.getByTestId('settings-button').click();
    // Below the desktop breakpoint the settings frame keeps its sections behind the navigation toggle.
    const navigation = page.locator('button[aria-controls="settings-mobile-navigation"]');
    if (await navigation.isVisible()) await navigation.click();
    await page.getByTestId('settings-entry-connect').click();
    await page.getByTestId('settings-tab-plugins').click();
    assert.equal(new URL(page.url()).searchParams.has('pluginManagerLive'), false);
    const row = page.locator('[data-plugin-id="official.chatgpt-dot"]');
    await row.waitFor();
    assert.equal(await row.count(), 1);
    return { ...proof, row };
  } catch (error) {
    await page.close();
    throw error;
  }
}
async function screenshot(page, name) {
  if (!process.env.F247_DOT_BROWSER_EVIDENCE_DIR) return;
  await mkdir(process.env.F247_DOT_BROWSER_EVIDENCE_DIR, { recursive: true });
  await page.screenshot({
    path: join(process.env.F247_DOT_BROWSER_EVIDENCE_DIR, name),
    fullPage: true,
  });
}

for (const width of [1440, 390])
  test(`default avatar → plugin installation and retained dot setup at ${width}px`, async () => {
    const state = { installed: false, paired: false, enabled: false, tested: false };
    const status = () => ({
      installed: state.installed,
      paired: state.paired,
      subscription: state.paired ? 'active' : 'absent',
      endpointUrl: 'https://dot-fixture.test/mcp',
      replyAt: state.tested ? 100 : null,
      imageAt: null,
      revoked: false,
      ownerUserId: 'owner-1',
      allowedCatIds: [],
    });
    const proof = await openDotEntry(
      width,
      dotEntryApi(state, {
        status,
        instructions: () => '订阅猫咖召唤，配对码 fixture-only。',
        test: (request) => {
          if (request.method() === 'POST') state.tested = true;
          return {
            tests: state.tested
              ? ['A', 'B'].map((id) => ({
                  eventId: id,
                  threadId: `test-${id}`,
                  receivedAt: 1,
                  readAt: 2,
                  replyMessageId: `reply-${id}`,
                }))
              : [],
          };
        },
      }),
    );
    const { page, row } = proof;
    try {
      // Install first; the enable switch is the retained toggle on the installed row.
      await row.locator('[data-plugin-primary-action="install"]').click();
      await row.getByRole('button', { name: '启用dot协作', exact: true }).click();
      assert.equal(
        proof.requests.some((request) => request.endsWith('/set-enabled')),
        false,
        'blocked toggle opens setup without changing Host intent',
      );
      await page.getByRole('button', { name: '准备订阅说明', exact: true }).waitFor();
      await page.getByRole('button', { name: '准备订阅说明', exact: true }).click();
      await page.getByRole('button', { name: '复制订阅说明', exact: true }).waitFor();
      assert.equal(await page.getByRole('button', { name: '复制插件地址', exact: true }).count(), 0);
      await page.getByText('沿用 ChatGPT 已连接的猫咖插件', { exact: false }).waitFor();
      // The Pro entry stays reachable from the same detail instead of a second list row.
      await page.getByText('Personal Chrome', { exact: false }).first().waitFor();
      await screenshot(page, `shared-setup-${width}.png`);
      assert.equal(await page.getByText('收到过原图', { exact: true }).count(), 0);
      // Simulate the separately verified provider callback in the contract fixture.
      state.paired = true;
      await page.reload();
      await row.getByRole('button').filter({ hasText: 'ChatGPT 云端' }).click();
      await page.getByRole('button', { name: '测试两处往返', exact: true }).click();
      await page.getByRole('link', { name: '测试 A', exact: true }).waitFor();
      assert.equal(
        await page.getByRole('link', { name: '测试 B', exact: true }).getAttribute('href'),
        '/thread/test-B',
      );
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
      await screenshot(page, `contract-setup-${width}.png`);
      if (width === 390) {
        await page.getByRole('button', { name: '返回插件列表', exact: true }).click();
        await row.waitFor();
      }
      await row.getByRole('button', { name: '启用dot协作', exact: true }).click();
      await row.getByRole('button', { name: '禁用dot协作', exact: true }).waitFor();
      assert.equal(new URL(page.url()).searchParams.get('from'), 'thread-return');
      // The original receipt's recovery entry must select dot even after a cold
      // catalog load, and must open its detail on mobile without another tap.
      await page.goto(new URL('/settings?s=plugins&from=thread-return#chatgpt-dot', page.url()).href);
      await page.getByText('ChatGPT 云端 · dot 会话', { exact: true }).waitFor();
      assert.equal(await page.locator('[data-mobile-panel="detail"]').isVisible(), true);
      await page.reload();
      await page.getByText('ChatGPT 云端 · dot 会话', { exact: true }).waitFor();
      assert.equal(await page.locator('[data-mobile-panel="detail"]').isVisible(), true);
      if (width === 390) {
        await page.getByRole('button', { name: '返回插件列表', exact: true }).click();
        assert.equal(await page.locator('[data-mobile-panel="list"]').isVisible(), true);
      }
      assert.deepEqual(proof.errors, []);
      assert.deepEqual(proof.unexpected, []);
    } catch (error) {
      console.error(
        JSON.stringify({
          width,
          requests: proof.requests,
          errors: proof.errors,
          unexpected: proof.unexpected,
          body: (await page.locator('body').innerText()).slice(0, 2500),
        }),
      );
      throw error;
    } finally {
      await page.close();
    }
  });

const instructionsWithoutAddress =
  '订阅猫咖的 dot.summoned 事件，attempt_id 为 9d0c3b7a-5e2f-4c1d-8a6b-3f2e1d0c9b8a，pairing_code 为 0123456789abcdef0123456789abcdef。收到召唤后读取原消息，并在原对话回复；不另行通知我。';
// The second attempt issued after the first pairing code expires.
const reissuedWithoutAddress =
  '订阅猫咖的 dot.summoned 事件，attempt_id 为 4e7a2c90-6b1d-4f83-a5c2-9d0e3f6a8b1c，pairing_code 为 fedcba9876543210fedcba9876543210。收到召唤后读取原消息，并在原对话回复；不另行通知我。';

for (const width of [1440, 390])
  test(`installed owner prepares and copies dot instructions without a public address at ${width}px`, async () => {
    const state = { installed: false, paired: false, enabled: false, tested: false };
    // The Host has no public HTTPS address: the dot travels on the ChatGPT connection already installed.
    const status = () => ({
      installed: state.installed,
      paired: false,
      subscription: 'absent',
      endpointUrl: null,
      replyAt: null,
      imageAt: null,
      revoked: false,
      ownerUserId: 'owner-1',
    });
    let issued = 0;
    const proof = await openDotEntry(
      width,
      dotEntryApi(state, {
        status,
        instructions: () => (issued++ === 0 ? instructionsWithoutAddress : reissuedWithoutAddress),
      }),
      ['clipboard-read', 'clipboard-write'],
    );
    const { page, row } = proof;
    try {
      await row.locator('[data-plugin-primary-action="install"]').click();
      await row.getByRole('button', { name: '启用dot协作', exact: true }).click();
      const prepare = page.getByRole('button', { name: '准备订阅说明', exact: true });
      await prepare.waitFor();
      assert.equal(await prepare.isDisabled(), false, 'a missing public address must not disable the entry');
      assert.equal(await page.getByText('云端连接地址尚未配置', { exact: false }).count(), 0);
      await prepare.click();
      const copy = page.getByRole('button', { name: '复制订阅说明', exact: true });
      await copy.waitFor();
      assert.equal(await page.getByRole('button', { name: '复制插件地址', exact: true }).count(), 0);
      assert.equal(
        await page.getByRole('button', { name: '测试两处往返', exact: true }).count(),
        0,
        'instructions alone do not expose the round-trip test before pairing',
      );
      await copy.click();
      await page.getByRole('button', { name: '说明已复制', exact: true }).waitFor();
      assert.equal(await page.evaluate(() => navigator.clipboard.readText()), instructionsWithoutAddress);
      assert.equal(
        proof.requests.some((request) => request.endsWith('/set-enabled')),
        false,
        'enable stays blocked until the subscription and both round trips are verified',
      );
      assert.equal(proof.requests.filter((request) => request === 'POST /api/plugins/chatgpt-dot/prepare').length, 1);
      await screenshot(page, `no-address-setup-${width}.png`);
      // The pairing code expires and the service issues a second attempt. The copied label must not
      // carry over: the clipboard still holds the expired code until the operator copies again.
      await prepare.click();
      await page.getByText(reissuedWithoutAddress, { exact: true }).waitFor();
      assert.equal(
        await page.getByRole('button', { name: '说明已复制', exact: true }).count(),
        0,
        'the re-issued instructions still need copying',
      );
      assert.equal(await page.evaluate(() => navigator.clipboard.readText()), instructionsWithoutAddress);
      await screenshot(page, `no-address-reissued-uncopied-${width}.png`);
      await copy.click();
      await page.getByRole('button', { name: '说明已复制', exact: true }).waitFor();
      assert.equal(await page.evaluate(() => navigator.clipboard.readText()), reissuedWithoutAddress);
      assert.equal(proof.requests.filter((request) => request === 'POST /api/plugins/chatgpt-dot/prepare').length, 2);
      assert.equal(
        proof.requests.some((request) => request.endsWith('/set-enabled')),
        false,
        'a re-issued attempt does not change Host intent either',
      );
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
      await screenshot(page, `no-address-reissued-${width}.png`);
      assert.deepEqual(proof.errors, []);
      assert.deepEqual(proof.unexpected, []);
    } catch (error) {
      console.error(
        JSON.stringify({
          width,
          requests: proof.requests,
          errors: proof.errors,
          unexpected: proof.unexpected,
          body: (await page.locator('body').innerText()).slice(0, 2500),
        }),
      );
      throw error;
    } finally {
      await page.close();
    }
  });
