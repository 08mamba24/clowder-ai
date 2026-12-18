import type { AtomicCutoverManifest, CutoverFinding, CutoverSurfaceEntry } from './tool-cutover.js';
import { digestGovernanceValue } from './tool-governance-bootstrap.js';

type CompositionInput = {
  before: readonly CutoverSurfaceEntry[];
  after: readonly CutoverSurfaceEntry[];
  manifests: readonly AtomicCutoverManifest[];
  protectedTargetSha?: string;
};

type CutoverResource = AtomicCutoverManifest['resource'];

function resourceFamilies(resource: CutoverResource): readonly string[] {
  return resource.kind === 'family' ? [resource.resourceFamily] : resource.resourceFamilies;
}

function sameResource(left: CutoverResource, right: CutoverResource): boolean {
  if (left.kind === 'family') return right.kind === 'family' && left.resourceFamily === right.resourceFamily;
  return (
    right.kind === 'tightly-coupled-group' &&
    left.groupName === right.groupName &&
    left.evidenceRef === right.evidenceRef &&
    left.resourceFamilies.length === right.resourceFamilies.length &&
    left.resourceFamilies.every((family) => right.resourceFamilies.includes(family)) &&
    right.resourceFamilies.every((family) => left.resourceFamilies.includes(family))
  );
}

function hasFamilyDelta(input: CompositionInput, family: string): boolean {
  const before = new Map(
    input.before.filter((entry) => entry.resourceFamily === family).map((entry) => [entry.name, entry]),
  );
  const after = new Map(
    input.after.filter((entry) => entry.resourceFamily === family).map((entry) => [entry.name, entry]),
  );
  return (
    [...after.keys()].some((name) => !before.has(name)) ||
    [...before.values()].some((entry) => {
      const current = after.get(entry.name);
      return !current || entry.runtimeProfiles.some((profile) => !current.runtimeProfiles.includes(profile));
    })
  );
}

function validComposition(value: unknown): value is NonNullable<AtomicCutoverManifest['composition']> {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return false;
  const record = value as Record<string, unknown>;
  return (
    JSON.stringify(Object.keys(record).sort()) ===
      JSON.stringify(['historicalManifestDigests', 'protectedTargetSha']) &&
    typeof record.protectedTargetSha === 'string' &&
    /^[a-f0-9]{40}$/.test(record.protectedTargetSha) &&
    Array.isArray(record.historicalManifestDigests) &&
    record.historicalManifestDigests.length > 0 &&
    record.historicalManifestDigests.every(
      (digest) => typeof digest === 'string' && /^sha256:[a-f0-9]{64}$/.test(digest),
    ) &&
    new Set(record.historicalManifestDigests).size === record.historicalManifestDigests.length
  );
}

function historicalMatches(
  input: CompositionInput,
  digest: string,
  manifestIndex: number,
  resource: CutoverResource,
): number[] {
  return input.manifests.flatMap((historical, index) =>
    index !== manifestIndex &&
    historical.composition === undefined &&
    sameResource(historical.resource, resource) &&
    digestGovernanceValue(historical) === digest
      ? [index]
      : [],
  );
}

function resolveHistoricalIndexes(
  input: CompositionInput,
  composition: NonNullable<AtomicCutoverManifest['composition']>,
  manifestIndex: number,
  resource: CutoverResource,
): number[] | undefined {
  const historicalIndexes: number[] = [];
  for (const digest of composition.historicalManifestDigests) {
    const matches = historicalMatches(input, digest, manifestIndex, resource);
    const [historicalIndex] = matches;
    if (matches.length !== 1 || historicalIndex === undefined) return undefined;
    historicalIndexes.push(historicalIndex);
  }
  return historicalIndexes;
}

export function resolveCutoverCompositions(input: CompositionInput): {
  historicalManifestIndexes: ReadonlySet<number>;
  findings: readonly CutoverFinding[];
} {
  const historicalManifestIndexes = new Set<number>();
  const findings: CutoverFinding[] = [];
  input.manifests.forEach((manifest, manifestIndex) => {
    if (manifest.composition === undefined) return;
    const invalid = (message: string) => findings.push({ code: 'invalid-cutover-composition', manifestIndex, message });
    if (!validComposition(manifest.composition)) {
      invalid('Cutover composition requires a closed exact-target contract');
      return;
    }
    const composition = manifest.composition;
    if (manifest.rollbackRevision !== composition.protectedTargetSha) {
      invalid('Cutover composition rollback revision must equal its exact protected target');
      return;
    }
    const historicalIndexes = resolveHistoricalIndexes(input, composition, manifestIndex, manifest.resource);
    if (!historicalIndexes) {
      invalid('Cutover composition must identify one unchanged historical manifest of the same resource per digest');
      return;
    }
    // A landed aggregate remains evidence, but cannot keep authorizing future transitions.
    if (!resourceFamilies(manifest.resource).some((family) => hasFamilyDelta(input, family))) return;
    if (!input.protectedTargetSha || composition.protectedTargetSha !== input.protectedTargetSha) {
      invalid('Active cutover composition does not match the exact protected target');
      return;
    }
    historicalIndexes.forEach((index) => {
      historicalManifestIndexes.add(index);
    });
  });
  return { historicalManifestIndexes, findings };
}
