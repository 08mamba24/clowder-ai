// host-agent-id-exception: #2286 expires 2027-03-31
import { projectLegacyNativeLaunch } from '../../../../../config/native-accounts/codex-ordinary-launch.js';
import type { OpenSessionInput } from '../../../../cats/services/agents/session-contract/types.js';

type HostOptions = NonNullable<OpenSessionInput['hostOptions']>;

/** Host features the admitted carrier plan of this exact turn does not accept. */
export type NativeLaunchUnsupportedFeature =
  | 'scoped_member_mcp'
  | 'memory_curation'
  | 'bounded_watcher'
  | 'panel_watcher'
  | 'live_companion'
  | 'required_tools'
  | 'cli_config_args'
  | 'attachments';

export function projectNativeLaunch(
  catId: string,
  options: HostOptions | undefined,
  adapterChecksRequiredTools = false,
  acceptsNativeImages = false,
  acceptsScopedMemberMcp = false,
  ignoresNativeCliConfig = false,
  hasNativeLaunchPlan = false,
) {
  if (!options) return;
  const legacy = projectLegacyNativeLaunch(options);
  const images = acceptsNativeImages ? options.contentBlocks?.filter((block) => block.type === 'image') : undefined;
  const mode = options.toolExecutionPolicy?.mode;
  const live = options.liveCompanion
    ? {
        call: options.liveCompanion,
        audit: options.auditContext,
        callbackEnv: options.callbackEnv,
        outcome: options.onLiveInputOutcome,
      }
    : undefined;
  const memoryCuration = options.memoryCuration
    ? { purpose: options.memoryCuration, audit: options.auditContext, callbackEnv: options.callbackEnv }
    : undefined;
  const watcher =
    mode === 'watcher' || mode === 'watcher_panel'
      ? ({
          mode,
          bounded: options.boundedWatcher,
          panel: options.panelWatcher,
          audit: options.auditContext,
          callbackEnv: options.callbackEnv,
        } as const)
      : undefined;
  // Message block types the carrier cannot take natively; images count only once the plan declares them.
  const unsupportedAttachments = [
    ...new Set(
      (options.contentBlocks ?? [])
        .filter((block) => block.type !== 'text' && !(acceptsNativeImages && block.type === 'image'))
        .map((block) => block.type),
    ),
  ];
  const unsupported = [
    options.pluginNativeLaunch && !acceptsScopedMemberMcp && 'scoped_member_mcp',
    memoryCuration && (mode !== 'read_only' || options.runtimeInteractionPort || legacy.hasFrozenMcp) && 'memory_curation',
    options.boundedWatcher && mode !== 'watcher' && 'bounded_watcher',
    options.panelWatcher && mode !== 'watcher_panel' && 'panel_watcher',
    live && Boolean(watcher || memoryCuration || mode || legacy.hasFrozenMcp) && 'live_companion',
    !adapterChecksRequiredTools && options.requiredTools?.length && 'required_tools',
    !ignoresNativeCliConfig && options.cliConfigArgs?.length && 'cli_config_args',
    unsupportedAttachments.length > 0 && 'attachments',
  ].filter((feature): feature is NativeLaunchUnsupportedFeature => typeof feature === 'string');
  const unsupportedFeatures = unsupported.length > 0;
  if (
    !unsupportedFeatures &&
    !watcher &&
    !live &&
    !memoryCuration &&
    !legacy.present &&
    !images?.length &&
    !hasNativeLaunchPlan
  )
    return;
  return {
    catId,
    ...((watcher || live || memoryCuration || legacy.dedicated) && {
      requiresDedicatedRuntime: true as const,
    }),
    ...(watcher ? { watcher } : {}),
    ...(live ? { live } : {}),
    ...(memoryCuration ? { memoryCuration } : {}),
    ...legacy.input,
    durableSessionId: options.hostSessionId,
    projectRoot: options.executionAccountProjectRoot,
    workingDirectory: options.workingDirectory,
    executionPreferences: options.executionPreferences,
    ...(images?.length
      ? {
          messageImageInput: {
            images,
            uploadDir: options.uploadDir,
            resolveTrustedImagePath: options.resolveTrustedImagePath,
          },
        }
      : {}),
    reasoningEffortOverride: options.reasoningEffortOverride,
    beforeProviderLaunch: options.beforeProviderLaunch,
    ...(options.assertSessionBindingCurrent
      ? { assertSessionBindingCurrent: options.assertSessionBindingCurrent }
      : {}),
    unsupportedFeatures,
    ...(unsupported.length ? { unsupported } : {}),
    ...(unsupportedAttachments.length ? { unsupportedAttachments } : {}),
  };
}
