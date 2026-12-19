import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath, pathToFileURL } from 'node:url';
import '../helpers/setup-cat-registry.js';

const { custodyRecognitionPolicyVersion, custodyRecognitionSourceUrl } = await import(
  '../../dist/domains/growing/CustodyOpportunityRuntime.js'
);

const recognitionSources = [
  '../cats/services/context/IntentParser',
  './CustodyOfferService',
  './CustodyOpportunitySourceProjection',
  './EntrustedWorkSourceSignals',
];
const skill = 'cat-cafe-skills/custody-recognition/SKILL.md';

// Same pinned format as the runtime: every input is length-prefixed so file boundaries cannot shift.
function expectedVersion(files) {
  const hash = createHash('sha256');
  for (const file of files) hash.update(String(file.length)).update('\0').update(file);
  return `custody-recognition-v1:${hash.digest('hex')}`;
}

async function writeLayout(root, extension, salt) {
  const sources = recognitionSources.map((_, index) => Buffer.from(`export const policy${index} = '${salt}';\n`));
  for (const [index, source] of recognitionSources.entries()) {
    const path = join(root, 'domains/growing', `${source}${extension}`);
    await mkdir(dirname(path), { recursive: true });
    await writeFile(path, sources[index]);
  }
  await mkdir(dirname(join(root, skill)), { recursive: true });
  const skillFile = Buffer.from(`# Custody Recognition ${salt}\n`);
  await writeFile(join(root, skill), skillFile);
  return [...sources, skillFile];
}

for (const [label, extension] of [
  ['source run', '.ts'],
  ['built run', '.js'],
]) {
  test(`a ${label} pins the ${extension} siblings beside the loaded module`, async (t) => {
    const root = await mkdtemp(join(tmpdir(), 'f310-custody-policy-'));
    t.after(() => rm(root, { recursive: true, force: true }));
    const files = await writeLayout(root, extension, label);
    const moduleUrl = pathToFileURL(join(root, 'domains/growing', `CustodyOpportunityRuntime${extension}`));
    assert.equal(await custodyRecognitionPolicyVersion(root, moduleUrl), expectedVersion(files));
  });
}

test('without an injected module URL the policy version still hashes the compiled module tree', async () => {
  const apiRoot = fileURLToPath(new URL('../../', import.meta.url));
  const files = await Promise.all([
    ...recognitionSources.map((source) => readFile(join(apiRoot, 'dist/domains/growing', `${source}.js`))),
    readFile(join(apiRoot, '../..', skill)),
  ]);
  assert.equal(await custodyRecognitionPolicyVersion(join(apiRoot, '../..')), expectedVersion(files));
});

test('a sibling specifier follows the extension of the loaded module', () => {
  const source = pathToFileURL(join('/srv/domains/growing', 'CustodyOpportunityRuntime.ts'));
  assert.equal(
    custodyRecognitionSourceUrl(source, './CustodyOfferService.js').href,
    pathToFileURL('/srv/domains/growing/CustodyOfferService.ts').href,
  );
  assert.equal(
    custodyRecognitionSourceUrl(source, '../cats/services/context/IntentParser.js').href,
    pathToFileURL('/srv/domains/cats/services/context/IntentParser.ts').href,
  );
  const built = pathToFileURL(join('/srv/domains/growing', 'CustodyOpportunityRuntime.js'));
  assert.equal(
    custodyRecognitionSourceUrl(built, './CustodyOfferService.js').href,
    pathToFileURL('/srv/domains/growing/CustodyOfferService.js').href,
  );
  assert.equal(
    custodyRecognitionSourceUrl(source, './CustodyOfferService.mjs').href,
    pathToFileURL('/srv/domains/growing/CustodyOfferService.mjs').href,
  );
});
