import type { UsageQuotaCard } from "../../lib/api";

// 渲染层合并卡的数据源清单：积分池（qoder-cn / qoder 国际版 / qtp / codebuddy / trae）
// + 余额（deepseek / 火山引擎节省计划 / custom）。顺序与
// internal/usage/quota_group.go 的 QuotaMergeEntries 保持一致（Go 侧测试校验不漂移）。
// 底层卡片仍按 provider 独立存在于 API / 历史 / 耗尽判定中，仅展示时合并。
export type MergedQuotaLabelKey =
  | "qoder_cn"
  | "qoder_intl"
  | "qianwen_qtp"
  | "codebuddy"
  | "trae"
  | "deepseek_balance"
  | "volcengine"
  | "";

export interface MergedQuotaSource {
  provider: string;
  labelKey: MergedQuotaLabelKey;
  kind: "credit" | "balance";
}

export const MERGED_QUOTA_SOURCES: readonly MergedQuotaSource[] = [
  { provider: "um-qoder", labelKey: "qoder_cn", kind: "credit" },
  { provider: "um-qoder-intl", labelKey: "qoder_intl", kind: "credit" },
  { provider: "um-qianwen", labelKey: "qianwen_qtp", kind: "credit" },
  { provider: "um-codebuddy", labelKey: "codebuddy", kind: "credit" },
  { provider: "um-trae", labelKey: "trae", kind: "credit" },
  { provider: "deepseek", labelKey: "deepseek_balance", kind: "balance" },
  { provider: "um-volcengine", labelKey: "volcengine", kind: "balance" },
  { provider: "um-custom", labelKey: "", kind: "balance" },
];

const SOURCE_BY_PROVIDER = new Map(
  MERGED_QUOTA_SOURCES.map((source, order) => [source.provider, { source, order }]),
);

export interface MergedQuotaRow {
  card: UsageQuotaCard;
  source: MergedQuotaSource;
}

export function partitionQuotaCards(cards: UsageQuotaCard[]): {
  merged: MergedQuotaRow[];
  rest: UsageQuotaCard[];
} {
  const hits: { row: MergedQuotaRow; order: number }[] = [];
  const rest: UsageQuotaCard[] = [];
  for (const card of cards) {
    const hit = SOURCE_BY_PROVIDER.get((card.provider || "").trim().toLowerCase());
    if (hit) hits.push({ row: { card, source: hit.source }, order: hit.order });
    else rest.push(card);
  }
  hits.sort((a, b) => a.order - b.order);
  return { merged: hits.map((hit) => hit.row), rest };
}
