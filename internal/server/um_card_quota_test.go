package server

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/i18n"
	"github.com/meow-club/clowder-ai-air/internal/store"
	"github.com/meow-club/clowder-ai-air/internal/usage"
)

// setupUmCardServer wires a minimal Server whose quota cards are seeded directly
// in tests (no network, no usage-monitor file access), mirroring the zai test.
func setupUmCardServer(t *testing.T) (*Server, *usage.QuotaService) {
	t.Helper()
	isolateAccountsTestEnv(t)
	st, err := store.Open(filepath.Join(t.TempDir(), "um-card-quota.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := &Server{store: st}
	qs := usage.NewQuotaService(st)
	t.Cleanup(func() { qs.Close() })
	srv.quotas = qs
	return srv, qs
}

// Regression for the missed usage-monitor cards: a qoder-cn member whose
// um-qoder credit pool reads 100% with no reset time (observed live as six
// "You have reached your credit usage limit" turn.fail records for 露珀,
// adapter=qoder-cn, on 2026-12-28) must be marked QuotaExhausted, surface in
// CollectExhaustedPeerHints, and unmark once the card recovers.
func TestUsageMonitorCardExhaustionMarksQoderMembers(t *testing.T) {
	srv, qs := setupUmCardServer(t)
	ctx := context.Background()
	now := time.Now().UTC()

	lupo := store.Agent{ID: "6e98416f", Name: "lupo", DisplayName: "露珀", Adapter: "qoder-cn", Model: "qfmodel", Available: true}
	minimax := store.Agent{ID: "3fe97169", Name: "moju", DisplayName: "墨橘", Adapter: "mcode", Model: "minimax/MiniMax-M4", Available: true}

	qs.SeedDirectCard(usage.QuotaCard{
		Provider: "um-qoder", Name: "Qoder", Account: "usage-monitor",
		Windows: []usage.QuotaWindow{{Name: "积分", UsedPercent: 100}},
	}, now)

	evaluated := srv.EvaluateAgentsReadiness(ctx, []store.Agent{lupo, minimax})
	marked := evaluated[0]
	if !marked.QuotaExhausted {
		t.Fatalf("expected qoder-cn member marked exhausted from um-qoder card, got %+v", marked)
	}
	if marked.QuotaResetAt != nil {
		t.Fatalf("expected QuotaResetAt=nil without a window reset time, got %v", marked.QuotaResetAt)
	}
	if marked.QuotaExhaustedReason != "额度已耗尽" {
		t.Fatalf("expected plain exhausted reason without a time hint, got %q", marked.QuotaExhaustedReason)
	}
	if marked.RuntimeUnavailable {
		t.Fatalf("exhausted member stays callable for explicit @mentions, got %+v", marked)
	}
	if evaluated[1].QuotaExhausted {
		t.Fatalf("mcode MiniMax member must not inherit um-qoder exhaustion: %+v", evaluated[1])
	}

	hints := engine.CollectExhaustedPeerHints("67281a3d", evaluated, i18n.LocaleZhCN)
	if len(hints) != 1 || hints[0].AgentID != "6e98416f" || !strings.Contains(hints[0].Reason, "额度已耗尽") {
		t.Fatalf("expected lupo in exhausted peer hints, got %+v", hints)
	}

	// Card recovery (vendor top-up / window reset) clears the mark automatically.
	qs.SeedDirectCard(usage.QuotaCard{
		Provider: "um-qoder", Name: "Qoder", Account: "usage-monitor",
		Windows: []usage.QuotaWindow{{Name: "积分", UsedPercent: 42.2}},
	}, now.Add(time.Minute))
	recovered := srv.EvaluateAgentsReadiness(ctx, []store.Agent{lupo})
	if recovered[0].QuotaExhausted {
		t.Fatalf("expected qoder-cn member unmarked after um-qoder card recovered, got %+v", recovered[0])
	}
	if hints := engine.CollectExhaustedPeerHints("67281a3d", recovered, i18n.LocaleZhCN); len(hints) != 0 {
		t.Fatalf("expected no exhausted peer hints after recovery, got %+v", hints)
	}
}

func TestUsageMonitorCardCoversCodebuddyButNotBrokenCards(t *testing.T) {
	srv, qs := setupUmCardServer(t)
	ctx := context.Background()
	now := time.Now().UTC()

	codebuddy := store.Agent{ID: "2b23f12f", Name: "songmo", DisplayName: "松墨", Adapter: "codebuddy", Model: "deepseek-v4.1-flash", Available: true}
	lupo := store.Agent{ID: "6e98416f", Name: "lupo", DisplayName: "露珀", Adapter: "qoder-cn", Model: "qfmodel", Available: true}

	// Negative control: a card carrying a read error carries no exhaustion evidence.
	qs.SeedDirectCard(usage.QuotaCard{
		Provider: "um-qoder", Name: "Qoder", Account: "usage-monitor",
		Error:   "无法读取 usage-monitor 快照: boom",
		Windows: []usage.QuotaWindow{{Name: "积分", UsedPercent: 100}},
	}, now)
	if srv.EvaluateAgentsReadiness(ctx, []store.Agent{lupo})[0].QuotaExhausted {
		t.Fatalf("card with a read error must not mark members exhausted")
	}

	// A window-less card (balance-only pools) carries no exhaustion evidence either.
	qs.SeedDirectCard(usage.QuotaCard{Provider: "um-qoder", Name: "Qoder", Account: "usage-monitor"}, now)
	if srv.EvaluateAgentsReadiness(ctx, []store.Agent{lupo})[0].QuotaExhausted {
		t.Fatalf("window-less card must not mark members exhausted")
	}

	// codebuddy members reflect their own credit-pool card (99.5 threshold inclusive).
	qs.SeedDirectCard(usage.QuotaCard{
		Provider: "um-codebuddy", Name: "CodeBuddy", Account: "usage-monitor",
		Windows: []usage.QuotaWindow{{Name: "积分", UsedPercent: 99.7}},
	}, now)
	marked := srv.EvaluateAgentsReadiness(ctx, []store.Agent{codebuddy})[0]
	if !marked.QuotaExhausted || marked.QuotaResetAt != nil || marked.QuotaExhaustedReason != "额度已耗尽" {
		t.Fatalf("expected codebuddy member marked exhausted from um-codebuddy card, got %+v", marked)
	}

	// Exhaustion stays scoped to the mapped card: um-codebuddy says nothing about qoder.
	if srv.EvaluateAgentsReadiness(ctx, []store.Agent{lupo})[0].QuotaExhausted {
		t.Fatalf("um-codebuddy exhaustion must not leak onto qoder-cn members")
	}
}

func TestRuntimeResetAtOverrideClearsAfterHealthyCardRefreshAndLagWindow(t *testing.T) {
	t.Parallel()
	qs := usage.NewQuotaService(nil)
	t.Cleanup(qs.Close)
	srv := &Server{quotas: qs}
	agent := store.Agent{ID: "lupo", Name: "lupo", DisplayName: "露珀", Adapter: "qoder-cn", Model: "qfmodel", Available: true}

	recordedAt := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	resetAt := recordedAt.Add(21 * 24 * time.Hour)
	exhaustions := map[agentQuotaFailureKey]agentQuotaExhaustion{
		memberQuotaFailureKey(agent): {
			recordedAt: recordedAt,
			expiresAt:  resetAt,
			resetAt:    &resetAt,
		},
	}
	healthy := func(used float64) usage.QuotaCard {
		return usage.QuotaCard{
			Provider: "um-qoder", Name: "Qoder", Account: "usage-monitor",
			Windows: []usage.QuotaWindow{{Name: "积分", UsedPercent: used}},
		}
	}

	// A healthy mirror read before the runtime failure is stale inside the lag window,
	// so the explicit upstream resetAt still wins for that brief window.
	qs.SeedDirectCard(healthy(20), recordedAt.Add(-2*time.Minute))
	got := srv.evaluateSingleAgentQuota(agent, i18n.LocaleZhCN, recordedAt.Add(5*time.Minute), exhaustions)
	if !got.QuotaExhausted || got.QuotaResetAt == nil || !got.QuotaResetAt.Equal(resetAt) {
		t.Fatalf("expected runtime resetAt to override stale healthy card inside lag window, got %+v", got)
	}

	// A healthy card refreshed after the failure (e.g. vendor top-up) clears exhaustion
	// immediately even though the parsed resetAt is weeks away.
	qs.SeedDirectCard(healthy(15), recordedAt.Add(2*time.Minute))
	got = srv.evaluateSingleAgentQuota(agent, i18n.LocaleZhCN, recordedAt.Add(3*time.Minute), exhaustions)
	if got.QuotaExhausted || got.QuotaResetAt != nil {
		t.Fatalf("expected refreshed healthy card to clear runtime exhaustion, got %+v", got)
	}

	// Even when a stale healthy snapshot is never refreshed, the runtime override is
	// capped to the lag window and must not mask the healthy card for the whole resetAt.
	qs.SeedDirectCard(healthy(15), recordedAt.Add(-5*time.Minute))
	got = srv.evaluateSingleAgentQuota(agent, i18n.LocaleZhCN, recordedAt.Add(16*time.Minute), exhaustions)
	if got.QuotaExhausted || got.QuotaResetAt != nil {
		t.Fatalf("expected runtime override to expire after card lag window, got %+v", got)
	}
}
