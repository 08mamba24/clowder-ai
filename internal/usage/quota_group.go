package usage

import "strings"

// QuotaMergeEntry identifies one row of the merged CLI credits/balance card.
// Grouping is render-layer only: the underlying cards remain separate in the
// API response, quota history, and exhaustion gating.
type QuotaMergeEntry struct {
	Provider string
	LabelZh  string
}

// QuotaMergeEntries is the single source of truth for the merged card order.
// Keep it in sync with web/src/components/usage/quotaGroup.ts — the Go test
// TestQuotaMergeEntriesMatchWebSourceList fails on provider-list drift.
var QuotaMergeEntries = []QuotaMergeEntry{
	{Provider: "um-qoder", LabelZh: "Qoder CN"},
	{Provider: "um-qoder-intl", LabelZh: "Qoder 国际版"},
	{Provider: "um-qianwen", LabelZh: "千问 QTP"},
	{Provider: "um-codebuddy", LabelZh: "CodeBuddy"},
	{Provider: "um-trae", LabelZh: "TRAE"},
	{Provider: "deepseek", LabelZh: "DeepSeek 余额"},
	{Provider: "um-volcengine", LabelZh: "火山引擎节省计划"},
	{Provider: "um-custom", LabelZh: ""},
}

// QuotaMergeLabel returns the merged-card row label for a provider; ok is false
// when the provider keeps its standalone card. An empty label means the caller
// falls back to the card's own name (um-custom).
func QuotaMergeLabel(provider string) (label string, ok bool) {
	p := strings.ToLower(strings.TrimSpace(provider))
	for _, e := range QuotaMergeEntries {
		if e.Provider == p {
			return e.LabelZh, true
		}
	}
	return "", false
}
