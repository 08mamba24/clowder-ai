import { createHash } from 'node:crypto';
import { join } from 'node:path';
import { catRegistry } from '@cat-cafe/shared';
import { getRegisteredAcpConfig, isCatAvailable } from '../../../../config/cat-config-loader.js';
import { resolveActiveProjectRoot } from '../../../../utils/active-project-root.js';
import { sessionImplementationKey } from '../../../cats/services/agents/session-contract/implementation-registry.js';
import {
  HostProviderLaunchRejected,
  type HostProviderLaunchRejectedReason,
} from '../../../cats/services/agents/session-contract/types.js';
import { resolveRuntimeMemberSessionRef } from '../agent-adapter-official-clients.js';
import type { AgentAdapterV2HostContext } from '../agent-adapter-session-provider.js';

type Ref = { pluginId: string; contributionId: string };
export type AccountSlot = { operator: string; ref: string; dataRoot: string };

export function agentAdapterAccountContext(ref: Ref, slot: AccountSlot) {
  const key = createHash('sha256')
    .update(JSON.stringify([slot.operator, sessionImplementationKey(ref), slot.ref]))
    .digest('hex');
  return { accountRef: slot.ref, accountHome: join(slot.dataRoot, 'agent-adapter-accounts', key) };
}

export function assertPortableMemberAccess(
  catId: string,
  ref: Ref,
  context?: AgentAdapterV2HostContext,
  profile?: { readOnly: boolean; nativeLaunch?: boolean; scopedMemberMcp?: boolean },
) {
  const reject = (reason: HostProviderLaunchRejectedReason, message: string): never => {
    throw new HostProviderLaunchRejected(message, { reason });
  };
  const role = catRegistry.tryGet(catId)?.config;
  const explicit =
    role?.agentProvider === undefined && role?.carrier === 'acp'
      ? getRegisteredAcpConfig(catId, resolveActiveProjectRoot(), { persistMigrations: false })?.agentProvider
      : role?.agentProvider;
  const legacy = profile && role ? resolveRuntimeMemberSessionRef({ ...role, agentProvider: explicit }) : undefined;
  const choice = legacy ? sessionImplementationKey(legacy) : explicit;
  if (choice !== sessionImplementationKey(ref) || !isCatAvailable(catId))
    reject('member_not_bound', '成员尚未启用或未绑定此 Agent 插件。');
  const policy = context?.toolExecutionPolicy;
  const approvedPolicy =
    !policy ||
    (profile?.readOnly && policy.mode === 'read_only') ||
    (profile?.scopedMemberMcp &&
      policy.mode === 'plugin_native' &&
      policy.memberSession &&
      context?.scopedMemberLaunch);
  // Each refusal names its one cause; a merged sentence hid "this carrier cannot take images" among policy
  // faults. Every cause keeps the `未获准` wording (the unbound member keeps `未绑定`) that callers match on.
  const launch = context?.nativeLaunch;
  if (launch && !profile?.nativeLaunch)
    reject('native_launch_not_admitted', '此 Agent 插件未获准使用成员的原生启动。');
  if (launch?.unsupportedFeatures) {
    if (launch.unsupported?.includes('attachments')) {
      const nouns: Record<string, string> = { image: '图片', file: '文件' };
      const kinds = launch.unsupportedAttachments?.length
        ? [...new Set(launch.unsupportedAttachments.map((type) => nouns[type] ?? type))]
        : ['图片', '文件'];
      reject(
        'attachments_unsupported',
        `此 Agent 插件未获准为当前成员的载体传入${kinds.join('、')}附件，请改用文字描述，或换一个支持附件的成员。`,
      );
    }
    if (launch.unsupported?.includes('cli_config_args'))
      reject('cli_config_args_unsupported', '当前成员配置了 cliConfigArgs 启动参数，此 Agent 插件未获准带这些参数启动。');
    if (launch.unsupported?.includes('required_tools'))
      reject('required_tools_unsupported', '当前会话要求启动前校验工具，此 Agent 插件未获准校验成员要求的工具。');
    reject(
      'launch_features_unsupported',
      '当前会话所需的启动特性（监看、记忆整理、实时伴随或插件原生 MCP），此 Agent 插件未获准提供。',
    );
  }
  if (launch?.requiresDedicatedRuntime)
    reject('dedicated_runtime_unsupported', '当前会话需要专用运行时，此 Agent 插件未获准提供。');
  if (!approvedPolicy) reject('tool_policy_not_admitted', '此 Agent 插件未获准使用成员的工具策略。');
  if (
    !profile &&
    (context?.executionAccount || context?.nativeFileAccount || Object.keys(context?.accountEnv ?? {}).length)
  )
    reject('account_context_not_admitted', '此 Agent 插件未获准使用成员的账号上下文。');
}
