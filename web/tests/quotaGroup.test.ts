import assert from "node:assert/strict";
import test from "node:test";
import {
  MERGED_QUOTA_SOURCES,
  partitionQuotaCards,
} from "../src/components/usage/quotaGroup.ts";

const card = (provider: string, extra: Record<string, unknown> = {}) => ({
  provider,
  name: provider,
  windows: [],
  ...extra,
});

test("partitionQuotaCards orders credits and balances by the shared source list", () => {
  const { merged, rest } = partitionQuotaCards([
    card("um-trae"),
    card("zai"),
    card("deepseek"),
    card("um-qoder-intl"),
    card("codex"),
    card("um-volcengine"),
    card("um-qoder"),
    card("um-custom"),
    card("um-qianwen"),
    card("um-codebuddy"),
  ]);

  assert.deepEqual(
    merged.map((r) => r.card.provider),
    [
      "um-qoder",
      "um-qoder-intl",
      "um-qianwen",
      "um-codebuddy",
      "um-trae",
      "um-custom",
    ],
  );
  assert.deepEqual(rest.map((c) => c.provider), ["zai", "deepseek", "codex", "um-volcengine"]);
});

test("partitionQuotaCards tolerates case/whitespace and keeps duplicate-account rows stable", () => {
  const { merged, rest } = partitionQuotaCards([
    card("  UM-Qoder-Intl ", { accountId: "acc-1" }),
    card("um-unknown"),
    card("DEEPSEEK", { accountId: "acc-2" }),
    card("deepseek", { accountId: "acc-3" }),
  ]);

  assert.deepEqual(
    merged.map((r) => [r.card.provider.trim(), r.card.accountId]),
    [["UM-Qoder-Intl", "acc-1"]],
  );
  assert.deepEqual(
    rest.map((c) => [c.provider, c.accountId]),
    [["um-unknown", undefined], ["DEEPSEEK", "acc-2"], ["deepseek", "acc-3"]],
  );
});

test("merged source rows carry distinct label keys for qoder cn/intl and qtp", () => {
  const byProvider = new Map(MERGED_QUOTA_SOURCES.map((s) => [s.provider, s]));
  assert.equal(byProvider.get("um-qoder")?.labelKey, "qoder_cn");
  assert.equal(byProvider.get("um-qoder-intl")?.labelKey, "qoder_intl");
  assert.equal(byProvider.get("um-qianwen")?.labelKey, "qianwen_qtp");
  assert.equal(byProvider.get("um-codebuddy")?.kind, "credit");
  assert.equal(byProvider.get("um-custom")?.labelKey, "");
  assert.equal(byProvider.get("deepseek"), undefined);
  assert.equal(byProvider.get("um-volcengine"), undefined);
});
