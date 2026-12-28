package usage

import (
	"sort"
	"strings"
)

// sortQuotaCards stably orders quota cards into three visual tiers:
//
//	0: active paid subscriptions and API balances (preserve existing relative order)
//	1: free credit pools (Qoder / CodeBuddy / TRAE) and free/unsubscribed accounts (e.g. free Grok)
//	2: lapsed or unlogged/error cards with no usable quota data (e.g. expired Gemini CLI / QTP)
func sortQuotaCards(cards []QuotaCard) {
	if len(cards) <= 1 {
		return
	}
	sort.SliceStable(cards, func(i, j int) bool {
		return quotaCardSortTier(cards[i]) < quotaCardSortTier(cards[j])
	})
}

func quotaCardSortTier(c QuotaCard) int {
	hasData := len(c.Windows) > 0 || strings.TrimSpace(c.Balance) != ""
	if c.Lapsed || (strings.TrimSpace(c.Error) != "" && !hasData) {
		return 2
	}

	prov := strings.ToLower(strings.TrimSpace(c.Provider))
	plan := strings.ToLower(strings.TrimSpace(c.Plan))
	switch prov {
	case "um-qoder", "um-qoder-intl", "um-codebuddy", "um-trae":
		return 1
	case "grok":
		if plan == "" || plan == "free" {
			return 2
		}
	}
	if plan == "free" {
		return 1
	}
	return 0
}
