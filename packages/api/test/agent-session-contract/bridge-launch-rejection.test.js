import assert from 'node:assert/strict';
import { test } from 'node:test';
import { HostProviderLaunchRejected } from '../../dist/domains/cats/services/agents/session-contract/types.js';
import { collect, fixture, options } from './fake-session-provider.js';

async function refused(error) {
  const { bridge, provider } = fixture();
  provider.support.continuityEvidence = 'pre_send';
  provider.beforeVerdictError = error;
  const messages = await collect(
    bridge.invokeWithContinuityPreflight({ settle: () => assert.fail('a refused launch must not settle') }, options()),
  );
  assert.deepEqual(messages.map(({ type }) => type), ['error', 'done']);
  return messages;
}

test('a refused native launch reaches the caller with its own cause as the error code', async () => {
  const message = '此 Agent 插件未获准为当前成员的载体传入图片附件，请改用文字描述，或换一个支持附件的成员。';
  const [error, done] = await refused(new HostProviderLaunchRejected(message, { reason: 'attachments_unsupported' }));
  assert.equal(error.errorCode, 'attachments_unsupported');
  assert.equal(error.error, message);
  assert.equal(done.errorCode, 'attachments_unsupported');
  // The Windows finalizer keys an unconfirmed teardown on the generic code; a refusal is confirmed.
  assert.equal(done.providerTeardown, undefined);
});

test('a refusal without a cause, and any other failure, keep the generic code', async () => {
  for (const [error, text] of [
    [new HostProviderLaunchRejected('Agent launch policy has no admitted plan'), 'Agent launch policy has no admitted plan'],
    [new Error('transport failed'), 'transport failed'],
  ]) {
    const [failure, done] = await refused(error);
    assert.equal(failure.errorCode, 'session_contract_failed', text);
    assert.equal(failure.error, text);
    assert.equal(done.errorCode, 'session_contract_failed', text);
  }
});
