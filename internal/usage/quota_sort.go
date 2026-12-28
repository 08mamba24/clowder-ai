package usage

import (
	"sort"
	"strings"
)

// sortQuotaCards stably orders quota cards into three visual tiers:
//
//	0: active paid subscriptions and API balances
//	1: free credit pools (Qoder / CodeBuddy / TRAE) and free/unsubscribed accounts (e.g. free Grok)
//	2: lapsed or unlogged/error cards with no usable quota data (e.g. expired Gemini CLI / QTP)
//
// Within each tier, subscribed services follow the shared plan priority
// (Kimi Code → GLM → DeepSeek → Codex → Antigravity → MiniMax → Volcengine)
// and all other cards keep their existing relative order.
func sortQuotaCards(cards []QuotaCard) {
	if len(cards) <= 1 {
		return
	}
	sort.SliceStable(cards, func(i, j int) bool {
		ti, tj := quotaCardSortTier(cards[i]), quotaCardSortTier(cards[j])
		if ti != tj {
			return ti < tj
		}
		return quotaCardPriority(cards[i]) < quotaCardPriority(cards[j])
	})
}

var quotaCardPriorityRanks = map[string]int{
	"kimi":          0,
	"zai":           1,
	"deepseek":      2,
	"codex":         3,
	"agy":           4,
	"mcode":         5,
	"um-volcengine": 6,
}

func quotaCardPriority(c QuotaCard) int {
	if rank, ok := quotaCardPriorityRanks[strings.ToLower(strings.TrimSpace(c.Provider))]; ok {
		return rank
	}
	return len(quotaCardPriorityRanks)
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
