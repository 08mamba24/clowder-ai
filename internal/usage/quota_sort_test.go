package usage

import "testing"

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
		{Provider: "um-qianwen", Name: "Qianwen Token Plan", Windows: []QuotaWindow{{Name: "月度", UsedPercent: 51}}},
		{Provider: "um-qoder", Name: "Qoder", Windows: []QuotaWindow{{Name: "积分", UsedPercent: 42.2}}},
		{Provider: "um-codebuddy", Name: "CodeBuddy", Windows: []QuotaWindow{{Name: "积分", UsedPercent: 0}}},
		{Provider: "um-trae", Name: "TRAE", Plan: "Free", Windows: []QuotaWindow{{Name: "积分", UsedPercent: 19.9}}},
		{Provider: "um-volcengine", Name: "Volcengine Savings Plan", Balance: "¥190.18"},
	}

	sortQuotaCards(in)

	want := []string{
		"codex", "agy", "deepseek", "mcode", "zai", "um-qianwen", "um-volcengine",
		"grok", "um-qoder", "um-codebuddy", "um-trae",
		"gemini",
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

	want := []string{"grok", "zai", "um-codebuddy", "um-qianwen"}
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
