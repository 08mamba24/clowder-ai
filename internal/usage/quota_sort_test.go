package usage

import (
	"context"
	"testing"
	"time"
)

func TestSortQuotaCardsPlacesFreeAndUnloggedLast(t *testing.T) {
	t.Parallel()
	in := []QuotaCard{
		{Provider: "codex", Name: "Codex", Plan: "Pro Lite", Windows: []QuotaWindow{{Name: "7 天", UsedPercent: 60}}},
		{Provider: "agy", Name: "Antigravity", Windows: []QuotaWindow{{Name: "5 小时", UsedPercent: 15}}},
		{Provider: "deepseek", Name: "DeepSeek", Plan: "API", Balance: "¥791.13"},
		{Provider: "grok", Name: "Grok", Windows: []QuotaWindow{{Name: "7 天", UsedPercent: 0}}},
		{Provider: "gemini", Name: "Gemini CLI", Plan: "Google OAuth", Error: "OAuth 访问令牌已过期，下次运行时将自动刷新"},
		{Provider: "mcode", Name: "MiniMax Code", Windows: []QuotaWindow{{Name: "5 小时", UsedPercent: 9}}},
		{Provider: "zai", Name: "GLM Coding Plan", Windows: []QuotaWindow{{Name: "5 小时", UsedPercent: 35}}},
		{Provider: "kimi", Name: "Kimi Code", Plan: "Kimi Code", Windows: []QuotaWindow{{Name: "5 小时", UsedPercent: 12}}},
		{Provider: "um-qianwen", Name: "Qianwen Token Plan", Windows: []QuotaWindow{{Name: "月度", UsedPercent: 51}}},
		{Provider: "um-qoder", Name: "Qoder", Windows: []QuotaWindow{{Name: "积分", UsedPercent: 42.2}}},
		{Provider: "um-qoder-intl", Name: "Qoder International", Windows: []QuotaWindow{{Name: "积分", UsedPercent: 1.4}}},
		{Provider: "um-codebuddy", Name: "CodeBuddy", Windows: []QuotaWindow{{Name: "积分", UsedPercent: 0}}},
		{Provider: "um-trae", Name: "TRAE", Plan: "Free", Windows: []QuotaWindow{{Name: "积分", UsedPercent: 19.9}}},
		{Provider: "um-volcengine", Name: "Volcengine Savings Plan", Balance: "¥190.18"},
	}

	sortQuotaCards(in)

	want := []string{
		"kimi", "zai", "deepseek", "codex", "agy", "mcode", "um-volcengine", "um-qianwen",
		"um-qoder", "um-qoder-intl", "um-codebuddy", "um-trae",
		"grok", "gemini",
	}
	if len(in) != len(want) {
		t.Fatalf("len=%d want %d", len(in), len(want))
	}
	for i, w := range want {
		if in[i].Provider != w {
			got := make([]string, len(in))
			for j, c := range in {
				got[j] = c.Provider
			}
			t.Fatalf("order mismatch at %d: got %v, want %v", i, got, want)
		}
	}
}

func TestSortQuotaCardsKeepsPaidGrokAndStalePaidCardsUpFront(t *testing.T) {
	t.Parallel()
	in := []QuotaCard{
		{Provider: "um-codebuddy", Name: "CodeBuddy", Windows: []QuotaWindow{{Name: "积分", UsedPercent: 0}}},
		{Provider: "um-qianwen", Name: "Qianwen Token Plan", Lapsed: true, Error: "登录已过期"},
		{Provider: "grok", Name: "Grok", Plan: "SuperGrok", Windows: []QuotaWindow{{Name: "7 天", UsedPercent: 10}}},
		{Provider: "zai", Name: "GLM Coding Plan", Error: "usage-monitor 已 6 分钟未更新", Windows: []QuotaWindow{{Name: "5 小时", UsedPercent: 12}}},
	}

	sortQuotaCards(in)

	want := []string{"zai", "grok", "um-codebuddy", "um-qianwen"}
	for i, w := range want {
		if in[i].Provider != w {
			got := make([]string, len(in))
			for j, c := range in {
				got[j] = c.Provider
			}
			t.Fatalf("order mismatch: got %v, want %v", got, want)
		}
	}
}

type stubSortAccountSource struct{ cards []QuotaCard }

func (s stubSortAccountSource) AccountQuotaCards() []QuotaCard {
	out := make([]QuotaCard, len(s.cards))
	copy(out, s.cards)
	return out
}

func (s stubSortAccountSource) RefreshAccountQuotas(_ context.Context, _, _ string, _ bool, _ time.Duration, _ bool) {
}

func TestEmitUpdatedSortsMergedAccountAndMirrorCards(t *testing.T) {
	t.Parallel()
	qs := NewQuotaService(nil)
	defer qs.Close()
	qs.usageMonitorPathFn = func() string { return "" }

	now := time.Now().UTC()
	qs.SetAccountQuotaSource(stubSortAccountSource{cards: []QuotaCard{
		{Provider: "codex", Name: "Codex", Plan: "Pro Lite", Windows: []QuotaWindow{{Name: "7 天", UsedPercent: 60}}},
		{Provider: "grok", Name: "Grok", Windows: []QuotaWindow{{Name: "7 天", UsedPercent: 0}}},
		{Provider: "gemini", Name: "Gemini CLI", Plan: "Google OAuth", Error: "OAuth 访问令牌已过期"},
		{Provider: "mcode", Name: "MiniMax Code", Windows: []QuotaWindow{{Name: "5 小时", UsedPercent: 9}}},
	}})
	qs.mu.Lock()
	qs.cached["zai"] = QuotaCard{Provider: "zai", Name: "GLM", Windows: []QuotaWindow{{Name: "5 小时", UsedPercent: 35}}}
	qs.cached["um-qoder"] = QuotaCard{Provider: "um-qoder", Name: "Qoder", Windows: []QuotaWindow{{Name: "积分", UsedPercent: 42}}}
	qs.cached["um-volcengine"] = QuotaCard{Provider: "um-volcengine", Name: "Vol", Balance: "¥190.18"}
	qs.mu.Unlock()

	var emitted QuotasResponse
	qs.SetOnUpdated(func(resp QuotasResponse) { emitted = resp })
	qs.emitUpdated(now)

	want := []string{"zai", "codex", "mcode", "um-volcengine", "um-qoder", "grok", "gemini"}
	if len(emitted.Cards) != len(want) {
		t.Fatalf("emitted len=%d want %d", len(emitted.Cards), len(want))
	}
	for i, w := range want {
		if emitted.Cards[i].Provider != w {
			got := make([]string, len(emitted.Cards))
			for j, c := range emitted.Cards {
				got[j] = c.Provider
			}
			t.Fatalf("emitUpdated order mismatch: got %v, want %v", got, want)
		}
	}
}
