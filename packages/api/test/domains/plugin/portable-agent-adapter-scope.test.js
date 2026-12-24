import assert from 'node:assert/strict';
import { test } from 'node:test';
import { catRegistry } from '@cat-cafe/shared';
import '../../helpers/setup-cat-registry.js';
import { HostProviderLaunchRejected } from '../../../dist/domains/cats/services/agents/session-contract/types.js';
import {
  hasNativeAttachmentBlocks,
  projectNativeLaunch,
} from '../../../dist/domains/plugin/declared/agent-adapter/launch/project-agent-native-launch.js';
import { assertPortableMemberAccess } from '../../../dist/domains/plugin/declared/agent-adapter/portable-agent-adapter-scope.js';

const ref = { pluginId: 'official.agent-agy', contributionId: 'agy' };
// AGY Native members carry no agentProvider: their legacy `google` + `agy` CLI config resolves to the plugin.
const role = 'fixture-agy-native-member';
const explicitRole = 'fixture-explicit-plugin-member';
catRegistry.register(role, { id: role, carrier: 'cli', clientId: 'google', cli: { command: 'agy', outputFormat: 'plainText' } });
catRegistry.register(explicitRole, { id: explicitRole, carrier: 'cli', agentProvider: 'plugin:official.agent-agy/agy' });
const image = { type: 'image', url: '/uploads/fixture.png', mediaType: 'image/png' };
const file = { type: 'file', url: '/uploads/fixture.txt', mediaType: 'text/plain' };
const quote = {
  type: 'context_attachment',
  attachment: {
    v: 1,
    id: 'quote-1',
    kind: 'quote',
    text: 'fixture quoted text',
    source: { kind: 'message', threadId: 't1', messageId: 'm1' },
  },
};
const native = { readOnly: false, nativeLaunch: true };

function refusal(catId, context, profile) {
  try {
    assertPortableMemberAccess(catId, ref, context, profile);
  } catch (error) {
    assert.ok(error instanceof HostProviderLaunchRejected, 'the refusal carries the Host launch rejection type');
    return error;
  }
  assert.fail('expected the launch to be refused');
}

test('the launch projection names each unsupported feature and the message blocks the carrier cannot take', () => {
  const project = (contentBlocks, acceptsNativeImages, options = {}, ignoresNativeCliConfig = false) =>
    projectNativeLaunch(
      role,
      { contentBlocks, hostSessionId: 'session', ...options },
      false,
      acceptsNativeImages,
      false,
      ignoresNativeCliConfig,
      true,
    );

  const text = project([{ type: 'text', text: 'fixture' }], false);
  assert.equal(text.unsupportedFeatures, false);
  assert.equal('unsupported' in text, false);
  assert.equal('unsupportedAttachments' in text, false);
  assert.deepEqual(
    {
      attachments: project([image], false).unsupported,
      kinds: project([image], false).unsupportedAttachments,
      accepted: project([image], true).unsupportedFeatures,
      fileBesideAcceptedImage: project([image, { type: 'text', text: 'fixture' }, file], true).unsupportedAttachments,
      bothRefused: project([image, file], false).unsupportedAttachments,
      deduped: project([image, image], false).unsupportedAttachments,
    },
    {
      attachments: ['attachments'],
      kinds: ['image'],
      accepted: false,
      fileBesideAcceptedImage: ['file'],
      bothRefused: ['image', 'file'],
      deduped: ['image'],
    },
  );
  assert.deepEqual(project([], false, { cliConfigArgs: ['--fixture'] }).unsupported, ['cli_config_args']);
  assert.equal(project([], false, { cliConfigArgs: ['--fixture'] }, true).unsupportedFeatures, false);
  assert.deepEqual(project([], false, { requiredTools: ['fixture'] }).unsupported, ['required_tools']);
});

test('a carrier that cannot take attachments is refused with its own reason instead of a policy fault', () => {
  const launch = (contentBlocks) =>
    projectNativeLaunch(role, { contentBlocks, hostSessionId: 'session' }, false, false, false, false, true);

  const onlyImage = refusal(role, { nativeLaunch: launch([image]) }, native);
  assert.equal(onlyImage.reason, 'attachments_unsupported');
  assert.match(onlyImage.message, /未获准为当前成员的载体传入图片附件/);
  const imageAndFile = refusal(role, { nativeLaunch: launch([image, file]) }, native);
  assert.equal(imageAndFile.reason, 'attachments_unsupported');
  assert.match(imageAndFile.message, /未获准为当前成员的载体传入图片、文件附件/);
  const bare = refusal(role, { nativeLaunch: { unsupportedFeatures: true } }, native);
  assert.equal(bare.reason, 'launch_features_unsupported');
  assert.match(bare.message, /启动特性/);
});

test('host-serialized context_attachment blocks are accepted without flagging unsupported native attachments', () => {
  const project = (contentBlocks, acceptsNativeImages = false) =>
    projectNativeLaunch(
      role,
      { contentBlocks, hostSessionId: 'session' },
      false,
      acceptsNativeImages,
      false,
      false,
      true,
    );

  const quoteOnly = project([quote]);
  assert.equal(quoteOnly.unsupportedFeatures, false);
  assert.equal('unsupported' in quoteOnly, false);
  assert.equal('unsupportedAttachments' in quoteOnly, false);
  assert.doesNotThrow(() => assertPortableMemberAccess(role, ref, { nativeLaunch: quoteOnly }, native));

  const quoteWithText = project([{ type: 'text', text: 'follow up' }, quote]);
  assert.equal(quoteWithText.unsupportedFeatures, false);
  assert.doesNotThrow(() => assertPortableMemberAccess(role, ref, { nativeLaunch: quoteWithText }, native));

  const quoteWithImageAllowed = project([quote, image], true);
  assert.equal(quoteWithImageAllowed.unsupportedFeatures, false);

  const quoteWithFile = refusal(role, { nativeLaunch: project([quote, file]) }, native);
  assert.equal(quoteWithFile.reason, 'attachments_unsupported');
  assert.deepEqual(project([quote, file]).unsupportedAttachments, ['file']);
  assert.match(quoteWithFile.message, /未获准为当前成员的载体传入文件附件/);

  const quoteWithUnsupportedImage = refusal(role, { nativeLaunch: project([quote, image], false) }, native);
  assert.equal(quoteWithUnsupportedImage.reason, 'attachments_unsupported');
  assert.deepEqual(project([quote, image], false).unsupportedAttachments, ['image']);

  assert.equal(hasNativeAttachmentBlocks(undefined), false);
  assert.equal(hasNativeAttachmentBlocks([{ type: 'text', text: 'hi' }]), false);
  assert.equal(hasNativeAttachmentBlocks([quote]), false);
  assert.equal(hasNativeAttachmentBlocks([{ type: 'text', text: 'hi' }, quote]), false);
  assert.equal(hasNativeAttachmentBlocks([quote, file]), true);
  assert.equal(hasNativeAttachmentBlocks([quote, image]), true);
  assert.equal(hasNativeAttachmentBlocks([{ type: 'code', code: 'x' }]), true);
});

test('each other launch refusal names one cause and keeps its reviewable wording', () => {
  const byFeature = {
    cli_config_args: ['cli_config_args_unsupported', /cliConfigArgs/],
    required_tools: ['required_tools_unsupported', /工具/],
    scoped_member_mcp: ['launch_features_unsupported', /启动特性/],
    memory_curation: ['launch_features_unsupported', /启动特性/],
  };
  for (const [feature, [reason, message]] of Object.entries(byFeature)) {
    const error = refusal(role, { nativeLaunch: { unsupportedFeatures: true, unsupported: [feature] } }, native);
    assert.equal(error.reason, reason, feature);
    assert.match(error.message, message, feature);
  }
  const dedicated = refusal(role, { nativeLaunch: { requiresDedicatedRuntime: true } }, native);
  assert.equal(dedicated.reason, 'dedicated_runtime_unsupported');
  assert.match(dedicated.message, /未获准/);
  const toolPolicy = refusal(role, { nativeLaunch: {}, toolExecutionPolicy: { mode: 'read_only' } }, native);
  assert.equal(toolPolicy.reason, 'tool_policy_not_admitted');
  assert.match(toolPolicy.message, /未获准使用成员的工具策略/);
  const nativeLaunch = refusal(explicitRole, { nativeLaunch: {} }, undefined);
  assert.equal(nativeLaunch.reason, 'native_launch_not_admitted');
  assert.match(nativeLaunch.message, /未获准使用成员的原生启动/);
  const account = refusal(explicitRole, { executionAccount: { id: 'fixture-account' } }, undefined);
  assert.equal(account.reason, 'account_context_not_admitted');
  assert.match(account.message, /未获准使用成员的账号上下文/);
});

test('every refusal keeps the wording that existing callers match on', () => {
  const refused = [
    refusal('fixture-unbound-member', { nativeLaunch: { unsupportedFeatures: false } }, native),
    refusal(explicitRole, { nativeLaunch: {} }, undefined),
    refusal(
      role,
      { nativeLaunch: { unsupportedFeatures: true, unsupported: ['attachments'], unsupportedAttachments: ['image'] } },
      native,
    ),
    refusal(role, { nativeLaunch: { unsupportedFeatures: true, unsupported: ['cli_config_args'] } }, native),
    refusal(role, { nativeLaunch: { unsupportedFeatures: true, unsupported: ['required_tools'] } }, native),
    refusal(role, { nativeLaunch: { unsupportedFeatures: true, unsupported: ['bounded_watcher'] } }, native),
    refusal(role, { nativeLaunch: { requiresDedicatedRuntime: true } }, native),
    refusal(role, { nativeLaunch: {}, toolExecutionPolicy: { mode: 'read_only' } }, native),
    refusal(explicitRole, { executionAccount: { id: 'fixture-account' } }, undefined),
  ];
  // The session-contract and transport suites recognise a refused launch by this wording, not by a code.
  assert.equal(new Set(refused.map(({ reason }) => reason)).size, 9);
  for (const error of refused)
    assert.match(error.message, error.reason === 'member_not_bound' ? /未绑定/ : /未获准/, error.reason);
});

test('an admitted native launch passes, while an unbound member is named', () => {
  assertPortableMemberAccess(
    role,
    ref,
    { nativeLaunch: { unsupportedFeatures: false }, toolExecutionPolicy: { mode: 'read_only' } },
    { readOnly: true, nativeLaunch: true },
  );
  const unbound = refusal('fixture-unbound-member', { nativeLaunch: { unsupportedFeatures: false } }, native);
  assert.equal(unbound.reason, 'member_not_bound');
  assert.match(unbound.message, /未绑定/);
});
