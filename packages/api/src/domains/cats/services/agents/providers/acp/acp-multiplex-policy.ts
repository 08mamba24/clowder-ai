/**
 * Fork-owned multiplexing policy, kept next to the ACP providers.
 *
 * DSH background turns and ZCode native warm sessions outlive a Hub lease, so a
 * single carrier cannot serve them concurrently: their attempt-scoped authority
 * needs a fresh carrier. Catalog config therefore cannot opt either provider
 * back into multiplexing.
 */
import type { AcpVariantConfig } from '../../../../../../config/cat-config-loader.js';
import { isDshHarnessCommand } from './dsh-acp-bootstrap.js';
import { isZcodeHarnessCommand } from './zcode/zcode-acp-bootstrap.js';

export function resolveEffectiveAcpSupportsMultiplexing(
  acpConfig: Pick<AcpVariantConfig, 'command' | 'supportsMultiplexing'>,
): boolean {
  if (isDshHarnessCommand(acpConfig.command) || isZcodeHarnessCommand(acpConfig.command)) return false;
  return acpConfig.supportsMultiplexing === true;
}
