# AGY Native: fork-local agent-agy archive 0.2.0-alpha.13.local.1 (2026-12-23)

## Why this exists
The fix for official.agent-agy is reviewed but not published: plugin PR zts212653/clowder-ai-plugins#383 (4f50f9b9)
still waits for a maintainer's CI approval that this fork's account cannot give. The operator chose to land the fix on
this fork first. The Host installs exactly the archive it bundles, so the fix ships as a locally built archive with its
own version.

## Sources
- Host base: 373e9a830353ea4645f3afc0960383de34a969f8 (head of #103, approved).
- Plugin: 4f50f9b918bcf91a119df53c42f8c490d8b7c5db (head of #383, approved) plus e85c3653d0c48a66fba47d18c0153ae6b19c5308 on the
  local branch local/agent-agy-origin-archive: version fields only (package.json, plugin.yaml, npm-shrinkwrap.json). #383 is unchanged.

## How the archive was produced
1. `npm run pack:h9-agents -- /tmp/agy-origin-local-pack` in the plugin worktree: the official pack script builds, packs and
   writes a receipt with sha256, sri and contentSri.
2. Only the agent-agy member of that receipt was staged. The other six bundled archives were copied from this repository
   with their receipt rows. A re-pack changes tarball bytes with the npm version (11.19.1 here, 11.16.0 in the plugin CI)
   even where contentSri is equal, and the plugin checkout carries newer claude-code (alpha.13) and codex (alpha.15) than
   this Host bundles.
3. `node packages/api/scripts/stage-bundled-agent-archives.mjs /tmp/agy-origin-local-stage`: the official staging script
   verifies size, sha256 and sri of all seven, writes the archives and the receipt. Then Biome format on the receipt, and
   the superseded 0.2.0-alpha.13 archive was removed: the same file set as #95.

## Archive
- file: clowder-ai-agent-agy-0.2.0-alpha.13.local.1.tgz, 101741 bytes
- sha256: a438a5ccd9208b4d942c56f8f55997ba35613763c0b0b6780fcbc85d97d2de04
- sri: sha512-MfP+ltPqXj4Z4dpeWlli14N0ede3fgsoU6PpA3crTVRUbCLZYBhHZSy+QhSb3zY6v+rg6xn+ohpOIEuv8zF4Dw==
- contentSri: sha512-dDk73dyAY332/pSH6GiEgRLaUJKChBbcxnKzjZ6MN4Cq1R+M/oKrI2ola8m90ScMTMINIi/EmWSL0Uxp8ZQHtA==
- Toolchain: macOS 27.3 arm64, node v24.22.3, npm 11.19.1, pnpm 9.15.4.

## What changed in the registration
Beside the identity fields, the receipt gains `messageImages: true` on the two cli-carrier turn plans (native-cli-turn,
native-cli-read-only). The acp plans already had it. That is the first of the three root causes: the Host would not hand
an image turn to the cli carrier.

## Verification on this machine
- Red / green: on HEAD's archive (alpha.13) the contract assertion fails for cli:native-cli-turn and
  cli:native-cli-read-only; on this archive all four turn plans declare messageImages.
- `pnpm --filter @cat-cafe/api run build`: exit 0. The dist index lists only official.agent-agy/0.2.0-alpha.13.local.1.
- Host, 25 test files (the 13 from the #103 review, the bundled and catalog tests, and the two new cases): 148 tests,
  147 pass, 0 fail, 1 skipped (pre-existing).
- Plugin, packages/agent-agy on e85c3653 with the Host effect guard from this worktree: 182 tests, 181 pass, 0 fail,
  1 skipped (pre-existing).
- The other six archives: no diff. The staging script re-verified their bytes against their receipts.
- A second batch of 10 test files that name official.agent-agy: 84 tests, 83 pass, 1 fail. The failure is
  `recorded native output through the bundled AGY Worker keeps its boundary after trimming` in
  `test/domains/routing/finalized-output-boundary.test.ts`; it fails the same way on 373e9a83 with the previous
  0.2.0-alpha.13 archive (baseline run in the #103 worktree), so it is not introduced by this archive.
- `pnpm lint`: exit 0.
- `pnpm check`: exit 1 in `check:no-plugin-id-in-host`. The guard's findings are line-for-line identical on 373e9a83, in files this commit does not touch. Not fixed here.
- The full public suite was not rerun for this commit. #103 carries the 20-batch evidence for the Host fix, and this
  commit changes no Host source: only the bundled archive, its receipt, tests and these notes.
- The tests above ran on 2a20ba7f26. The final commit differs from it only in these two note files.
- Details: results.json in this directory.

## Lifecycle
- The registry catalog lists official.agent-agy 0.2.0-alpha.7. The Host keeps a bundle over an older registry release of
  the same package, so this archive is what gets selected.
- 0.2.0-alpha.13.local.1 sorts above 0.2.0-alpha.13 and below 0.2.0-alpha.14. The first official prerelease above it takes
  the catalog candidate in place of the bundle (nothing in this repository changes for that). The installed instance
  then moves through the official update path, and that return must be confirmed to carry the fix.
- Exit trigger and cleanup: once upstream publishes the fix, restage from upstream (the reverse of this commit) and drop
  the local version. Tracked as yarn ball 0001797992843965-000180-a6aaae0a (Issues are disabled on this fork).

## Not verified here
- Windows: never run for this fix. The hard-link branch was exercised on macOS only.
- An installed official.agent-agy instance at 0.2.0-alpha.13 is expected to migrate by itself at the first startup after
  deployment. `isBundledArchivePromotion` (manager/initial-plugin-installation.ts:363, wired from index.ts:4911) replaces an
  installed instance with the bundled archive when the plugin is in OFFICIAL_BUNDLED_LOCAL_ARCHIVE_MIGRATIONS
  (official-catalog.ts:139: every bundled definition), the provenance has the same package name and is a local archive or
  the same catalog entry, and the bundled version is higher. An earlier draft of these notes said no automatic path
  existed; the reviewer corrected it. The deployment check is to read the installed version, digest and activation state
  after the restart. Only an instance that does not meet these conditions goes through the explicit update, which needs
  an owner-confirmed release fence and refuses a package whose identity differs from the catalog.
- No live launch: the seven members are rebound and exercised after merge and deployment.

## Review

砚砚62 (gpt-6.2-sol) approved 05df55c9af25c164573d75813aeee8460a04a599 on 2026-12-23: independent rebuild and byte
comparison of the archive, the seven receipts, plugin 182 tests (181 pass, 0 fail, 1 skipped) and Host 14 files 101/101.
One P3, the deployment note above, is corrected by the notes-only commit that follows 05df55c9af; no code changed.
