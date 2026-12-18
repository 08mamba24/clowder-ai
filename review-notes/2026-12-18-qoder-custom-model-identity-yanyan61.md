# Qoder custom model identity repair

Source: message:0001797577335200-000164-3b4f2d70, thread_mxsgmygvlfl4wxb0.

The operator selected `bailian/qwen4.0-max-tp` and `bailian/qwen3.8-flash-tp` in Hub,
then both responses remained empty. Runtime boot 29, revision b5bcfc22f, runs qodercn
1.1.51 with protocol 1.4.0. Read-only evidence from the 15:00 invocations:

- Max: native init returned `Qwen-4.0-Max (Alibaba Cloud Model Studio)`;
  QoderInferRequest identified the intended `bailian/qwen4.0-max-tp` custom model.
  Hub incorrectly compared the display name directly with the model ID.
- Flash: the member's own `--list-models` contained no custom entries. Native init
  returned `Auto`, and the native log explicitly recorded fallback to `auto`.
- Both native processes received SIGTERM at 15:01 after the init rejection. The
  persisted response records still said processing although neither was a live
  execution. This patch does not rewrite those historical records or claim that
  their reconciliation has been repaired.

## Implementation and boundaries

For provider/model IDs, read the exact member profile's native `--list-models`
before recording or launching a model prompt. Keep the original ID in `-m`.
The init gate accepts its exact catalog-bound display name as an alternative to
the exact ID. An absent ID, ambiguous display name or catalog failure returns an
actionable error before inference; Auto fallback remains rejected. Built-in model
names retain their existing case-sensitive check. No custom model registry or
credential copy is introduced, and native/Hub configuration is untouched.

Cost: one short-lived read-only native CLI process for each custom-model invocation,
bounded to 20 seconds and 1 MiB of output. No additional process for built-in models.
The native list contains display names and IDs; raw stderr is never published.

Architecture cell: cats / agents / provider adapters.
Map delta: no owner migration; adds a native catalog read before custom-model launch.
Why: a CLI model ID and its init display name are distinct protocol fields.
Canonical source: QoderAgentService.ts#buildQoderEnvOverrides and the exact member's
native --list-models; qoder-custom-model-identity.ts#resolveQoderCustomModelIdentity.
Consumer evidence: `rg -n 'qoderInitGate|resolveQoderCustomModelIdentity|listModels' packages/api/src packages/api/test/qoder*`.
Claim guard: service custom-ID tests plus identity parser tests reject missing,
ambiguous and Auto bindings; cancellation during lookup must record/launch zero prompts.

## Verification

- RED: baseline rejected a catalog-bound Max display name; all three initial
  service regression tests failed for the expected mismatch/missing-preflight reasons.
- GREEN: 146 Qoder service/parser/member-parity/identity tests passed in the
  repository's isolated test-home runner (Redis endpoint disabled).
- Full API build passed; updated API incremental TypeScript check passed.
- Targeted Biome error-level check and git diff --check passed.
- Native read-only lookup: Max's profile maps the ID to the expected display name;
  Flash's profile reports qoder_custom_model_unavailable. No model inference was
  performed by this lookup.

Commands (Node 24):

```sh
pnpm --filter @cat-cafe/api build
cd packages/api
pnpm exec tsc --incremental --tsBuildInfoFile /tmp/clowder-qoder-custom-model.tsbuildinfo --noEmit
node scripts/with-test-home.mjs --env CAT_CAFE_DISABLE_SHARED_STATE_PREFLIGHT=1 node --import tsx --test --test-concurrency=1 test/qoder-agent-service.test.js test/qoder-ndjson-parser.test.js test/qoder-member-parity.test.js test/qoder-custom-model-identity.test.ts
```

Remaining acceptance: independent review; merge and isolated acceptance; explicitly
authorized runtime activation before claiming the operator's next live chat works.
Flash additionally needs the operator to add its custom model through `/model` in
the qoder-flash profile. Native configuration immutability reserves that action to
the operator. The earlier mcode compaction task remains separate and unfinished.
