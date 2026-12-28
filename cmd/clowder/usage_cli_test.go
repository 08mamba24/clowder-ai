package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/usage"
)

func TestUsageCLIQuotasAndSummary(t *testing.T) {
	t.Parallel()
	resetAt := time.Now().Add(3*time.Hour + 25*time.Minute).UTC()
	var seenPath, seenQuery string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		seenQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/usage/quotas":
			_ = json.NewEncoder(w).Encode(usage.QuotasResponse{
				Days:       7,
				FetchedAt:  time.Now().UTC(),
				Refreshing: true,
				Cards: []usage.QuotaCard{
					{
						Provider: "codex",
						Name:     "Codex",
						Plan:     "pro",
						Account:  "dev@example.com",
						Windows: []usage.QuotaWindow{
							{Name: "5小时窗口", UsedPercent: 18, ResetsAt: &resetAt},
							{Name: "周窗口", UsedPercent: 36.5},
						},
					},
					{
						Provider: "agy",
						Name:     "Antigravity",
						Windows: []usage.QuotaWindow{
							{Group: "Gemini Models", Name: "5h", UsedPercent: 15},
						},
					},
					{
						Provider: "deepseek",
						Name:     "DeepSeek",
						Balance:  "¥128.40",
					},
				},
			})
		case "/api/v1/usage/summary":
			_ = json.NewEncoder(w).Encode(usage.SummaryResponse{
				Period:   "today",
				Currency: "CNY",
				USDToCNY: 7.2,
				Totals: usage.Totals{
					Calls:           12,
					Errors:          1,
					InputTokens:     120000,
					OutputTokens:    35000,
					CacheReadTokens: 80000,
					TotalTokens:     235000,
					CacheHitRate:    0.667,
					CostUSD:         1.5,
				},
				ByAgent: []usage.AgentGroup{
					{AgentID: "antigravity", Name: "斑斑", Totals: usage.Totals{Calls: 8, TotalTokens: 180000, CostUSD: 1.0}},
				},
				ByModel: []usage.ModelGroup{
					{Model: "gemini-4-neon", DisplayName: "Gemini 4 Neon", Totals: usage.Totals{Calls: 8, TotalTokens: 180000, CostUSD: 1.0}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	// Default `clowder usage` -> quotas with --provider and --refresh.
	var out bytes.Buffer
	if err := runUsageCLI([]string{"--api", ts.URL, "--provider", "codex", "--refresh"}, "", &out); err != nil {
		t.Fatalf("usage quotas: %v", err)
	}
	if seenPath != "/api/v1/usage/quotas" || !strings.Contains(seenQuery, "days=0") || !strings.Contains(seenQuery, "provider=codex") || !strings.Contains(seenQuery, "refresh=1") {
		t.Fatalf("unexpected request: %s?%s", seenPath, seenQuery)
	}
	got := out.String()
	for _, want := range []string{
		"● Codex [pro] · dev@example.com",
		"5小时窗口：剩余 82%（已用 18%）",
		"周窗口：剩余 63.5%（已用 36.5%）",
		"● Antigravity (agy)",
		"Gemini Models / 5h：剩余 85%（已用 15%）",
		"● DeepSeek · 余额 ¥128.40",
		"正在后台刷新",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("quotas output missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "● CLI 积分与余额") {
		t.Errorf("deepseek must stay standalone without merged CLI credits card:\n%s", got)
	}

	// JSON output mode.
	out.Reset()
	if err := runUsageCLI([]string{"quotas", "--api", ts.URL, "--json"}, "", &out); err != nil {
		t.Fatalf("usage quotas --json: %v", err)
	}
	var decoded usage.QuotasResponse
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid quotas json: %v\n%s", err, out.String())
	}
	if len(decoded.Cards) != 3 {
		t.Fatalf("expected 3 cards, got %d", len(decoded.Cards))
	}

	// Summary subcommand.
	out.Reset()
	if err := runUsageCLI([]string{"summary", "--api", ts.URL, "--period", "today"}, "", &out); err != nil {
		t.Fatalf("usage summary: %v", err)
	}
	if seenPath != "/api/v1/usage/summary" || !strings.Contains(seenQuery, "period=today") {
		t.Fatalf("unexpected summary request: %s?%s", seenPath, seenQuery)
	}
	sumGot := out.String()
	for _, want := range []string{
		"用量统计（today）",
		"12 次调用（失败 1）",
		"235.0K tokens",
		"¥10.80",
		"斑斑（antigravity）",
		"Gemini 4 Neon",
	} {
		if !strings.Contains(sumGot, want) {
			t.Errorf("summary output missing %q:\n%s", want, sumGot)
		}
	}
}

func TestUsageCLIQuotasMergesCreditsAndKeepsPriorityStandalone(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	resetAt := now.Add(2*time.Hour + 30*time.Minute)
	resp := usage.QuotasResponse{
		Cards: []usage.QuotaCard{
			{Provider: "codex", Name: "Codex", Plan: "pro", Windows: []usage.QuotaWindow{{Name: "7 天", UsedPercent: 25}}},
			{Provider: "um-volcengine", Name: "Volcengine Savings Plan", Balance: "¥144.08", Windows: []usage.QuotaWindow{
				{Name: "明细", Display: "¥144.08/¥200 · today -¥5.91 · exp 22d"},
			}},
			{Provider: "um-qoder-intl", Name: "Qoder International", Windows: []usage.QuotaWindow{
				{Name: "积分", UsedPercent: 1.4},
				{Name: "明细", Display: "493/500 left · personal_professional_trial · exp 7d"},
			}},
			{Provider: "um-qoder", Name: "Qoder", Windows: []usage.QuotaWindow{
				{Name: "积分", UsedPercent: 100},
				{Name: "明细", Display: "0/500 left · personal_standard · quota exceeded"},
			}},
			{Provider: "zai", Name: "GLM Coding Plan", Windows: []usage.QuotaWindow{{Name: "5 小时", UsedPercent: 35}}},
			{Provider: "um-qianwen", Name: "Qianwen Token Plan", Windows: []usage.QuotaWindow{
				{Name: "月度", UsedPercent: 95.71449173333335, ResetsAt: &resetAt},
			}},
			{Provider: "um-codebuddy", Name: "CodeBuddy", Windows: []usage.QuotaWindow{
				{Name: "积分", UsedPercent: 15.780769223846153},
				{Name: "明细", Display: "1094.85/1300 left · free"},
			}},
			{Provider: "um-trae", Name: "TRAE", Plan: "Free", Windows: []usage.QuotaWindow{
				{Name: "积分", UsedPercent: 19.459090909090907},
				{Name: "明细", Display: "gift 1771.9/2200 · paid 0/0 · Free"},
			}},
			{Provider: "deepseek", Name: "DeepSeek", Plan: "API", Balance: "¥763.14", Windows: []usage.QuotaWindow{
				{Name: "账户余额", Display: "¥763.14"},
			}},
			{Provider: "um-custom", Name: "Custom Pool", Balance: "$12.00"},
		},
	}

	var out bytes.Buffer
	formatUsageQuotas(&out, resp, now)
	got := out.String()

	standaloneBlock := "● Codex [pro]\n" +
		"  - 7 天：剩余 75%（已用 25%）\n\n" +
		"● Volcengine Savings Plan (um-volcengine) · 余额 ¥144.08\n" +
		"  - 明细：¥144.08/¥200 · today -¥5.91 · exp 22d\n\n" +
		"● GLM Coding Plan (zai)\n" +
		"  - 5 小时：剩余 65%（已用 35%）\n\n" +
		"● DeepSeek [API] · 余额 ¥763.14\n" +
		"  - 账户余额：¥763.14\n\n"
	if !strings.HasPrefix(got, standaloneBlock) {
		t.Fatalf("standalone cards block mismatch:\n%s", got)
	}
	mergedBlock := "● CLI 积分与余额\n" +
		"  - Qoder CN：剩余 0%（已用 100%） · 0/500 left · personal_standard · quota exceeded\n" +
		"  - Qoder 国际版：剩余 98.6%（已用 1.4%） · 493/500 left · personal_professional_trial · exp 7d\n" +
		"  - 千问 QTP：剩余 4.3%（已用 95.7%） · " + formatResetCountdown(resetAt, now) + "\n" +
		"  - CodeBuddy：剩余 84.2%（已用 15.8%） · 1094.85/1300 left · free\n" +
		"  - TRAE：剩余 80.5%（已用 19.5%） · gift 1771.9/2200 · paid 0/0 · Free\n" +
		"  - Custom Pool：余额 $12.00\n"
	if !strings.HasSuffix(got, mergedBlock) {
		t.Fatalf("merged card block mismatch:\n%s", got)
	}
	// Underlying cards stay separate in JSON mode (render-layer grouping only).
	for _, standalone := range []string{"● Qoder", "● Qianwen", "● CodeBuddy", "● TRAE", "● Custom Pool"} {
		if strings.Contains(got, standalone) {
			t.Fatalf("merged providers must not print standalone headers:\n%s", got)
		}
	}
}
