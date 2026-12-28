package accounts

import "strings"

// usageCardMapping binds a member identity (adapter, optionally narrowed by an
// mcode custom_provider billing route fragment) to the standalone quota card
// (QuotaService cache key, e.g. "zai" or a usage-monitor mirror "um-*") that
// mirrors the external billing pool the member draws from.
//
// Entries are opt-in: an adapter absent from the table has no card evidence and
// keeps its existing probe/backoff paths unchanged. The fallback is
// intentionally silent — readiness evaluates every member on every sweep, so a
// per-member warning for unmapped adapters would be log spam.
type usageCardMapping struct {
	// adapter is matched case-insensitively against the member's adapter ID.
	adapter string
	// route, when non-empty, additionally requires the mcode custom_provider
	// billing route (MCodeExternalQuotaRoute) to contain this fragment, so one
	// adapter can map different model routes to different cards.
	route string
	// card is the QuotaService card provider key consumed by
	// QuotaService.DirectCardExhaustion ("zai", "um-qoder", ...).
	card string
}

// usageCardMappings is the single source of truth for member→usage-card bridges.
//
//   - mcode custom_provider routes to the Zhipu GLM Coding Plan bill outside the
//     MiniMax login probe; the standalone "zai" card mirrors that plan. The
//     provider-bf746e alias resolves to the Qianwen Token Plan endpoint
//     (https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1 in the mcode
//     config), so every model served under that alias — qwen4-max,
//     deepseek-v4.1-flash-1214, ... — bills the um-qianwen card. The route
//     fragment, not the model name, is the billing boundary: one alias may
//     serve several products off the same plan.
//   - qoder-cn / qoder / codebuddy members bill the vendor credit pools mirrored
//     by the local usage-monitor snapshot cards (um-*). Each pool is a single
//     credit bucket (one "cr" window per snapshot row), so adapter-level
//     entries — not per-model ones — are the faithful granularity.
//
// Qoder CN and international are separate credit pools with their own snapshot
// rows: "qoder-cn" maps to um-qoder and bare "qoder" maps to um-qoder-intl, so
// an exhausted CN pool never blocks intl members and vice versa.
var usageCardMappings = []usageCardMapping{
	{adapter: "mcode", route: "zhipu-ai-coding-plan", card: "zai"},
	{adapter: "mcode", route: "provider-bf746e", card: "um-qianwen"},
	{adapter: "qoder-cn", card: "um-qoder"},
	{adapter: "qoder", card: "um-qoder-intl"},
	{adapter: "codebuddy", card: "um-codebuddy"},
}

// UsageCardProviderForAgent maps a member's (adapter, model) to the quota card
// provider whose cached card mirrors the external billing pool the member draws
// from; it returns "" when no mapping exists. Callers treat "" as "no card
// evidence" and keep their existing probe/backoff paths.
func UsageCardProviderForAgent(adapter, model string) string {
	adp := strings.ToLower(strings.TrimSpace(adapter))
	if adp == "" {
		return ""
	}
	for _, m := range usageCardMappings {
		if m.adapter != adp {
			continue
		}
		if m.route != "" && !strings.Contains(MCodeExternalQuotaRoute(adp, model), m.route) {
			continue
		}
		return m.card
	}
	return ""
}
