package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/accounts"
	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/store"
	"github.com/meow-club/clowder-ai-air/internal/usage"
)

func TestInboxQuotaPoolsAggregateMembersDeferredAndReset(t *testing.T) {
	t.Parallel()
	srv, st, eng, _ := newTestServer(t,
		store.Agent{ID: "ds-a", Name: "ds-a", DisplayName: "DSA", Adapter: "deepseek", Model: "deepseek-chat", Available: true},
		store.Agent{ID: "ds-b", Name: "ds-b", DisplayName: "DSB", Adapter: "deepseek", Model: "deepseek-chat", Available: true},
		store.Agent{ID: "claude-a", Name: "claude-a", DisplayName: "ClaudeA", Adapter: "claude", Model: "sonnet", Available: true},
	)
	ctx := context.Background()
	agents, err := st.ListAgents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var target store.Agent
	for _, a := range agents {
		if a.ID == "ds-a" {
			target = a
		}
	}
	srv.ReportAgentQuotaExhausted(target, "额度已耗尽，重置时间 2099-01-02T03:04:05Z")

	// Seed a deferred outbox entry targeting the exhausted agent.
	manifest, err := json.Marshal(map[string]any{
		"version": 1,
		"entries": []map[string]any{{
			"id": "obx-1", "kind": "dm", "targetAgentId": "ds-a",
			"targetAgentName": "DSA", "topicId": "topic-quota-1",
			"nextAttemptAt": time.Now().UTC().Format(time.RFC3339),
			"createdAt":     time.Now().UTC().Format(time.RFC3339),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, engine.DeferredOutboxSettingKey, string(manifest)); err != nil {
		t.Fatal(err)
	}
	_ = eng

	rec := doReq(t, srv.Handler(), http.MethodGet, "/api/v1/inbox", nil, withLocal)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var snap struct {
		QuotaPools []InboxQuotaPool `json:"quotaPools"`
	}
	mustDecodeJSON(t, rec.Body.Bytes(), &snap)
	if len(snap.QuotaPools) != 1 {
		t.Fatalf("expected one active quota pool, got %+v", snap.QuotaPools)
	}
	pool := snap.QuotaPools[0]
	if pool.MemberCount != 2 || pool.ExhaustedCount != 1 || pool.DeferredCount != 1 {
		t.Fatalf("unexpected counts: %+v", pool)
	}
	if pool.TopicID != "topic-quota-1" {
		t.Fatalf("expected deferred topicId, got %q", pool.TopicID)
	}
	if pool.ResetAt == nil || !pool.ResetAt.Equal(time.Date(2099, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("unexpected resetAt: %v", pool.ResetAt)
	}
	if !strings.Contains(pool.Summary, "1/2") || !strings.Contains(pool.Summary, "顺延") {
		t.Fatalf("unexpected summary: %q", pool.Summary)
	}
	if len(pool.Members) != 2 || !pool.Members[0].Exhausted || pool.Members[0].AgentID != "ds-a" || pool.Members[0].DeferredCount != 1 {
		t.Fatalf("unexpected members: %+v", pool.Members)
	}
}

func TestInboxQuotaPoolUpdatedAtUsesLatestDeferredAndSkipsNonCallable(t *testing.T) {
	t.Parallel()
	srv, st, _, _ := newTestServer(t,
		store.Agent{ID: "q-on", Name: "q-on", DisplayName: "QOn", Adapter: "deepseek", Model: "deepseek-chat", Available: true},
		store.Agent{ID: "q-off", Name: "q-off", DisplayName: "QOff", Adapter: "deepseek", Model: "deepseek-chat", Available: false},
	)
	ctx := context.Background()
	t1 := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	t2 := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	manifest, err := json.Marshal(map[string]any{
		"version": 1,
		"entries": []map[string]any{
			{
				"id": "obx-old", "kind": "dm", "targetAgentId": "q-on",
				"targetAgentName": "QOn", "topicId": "topic-old",
				"nextAttemptAt": t1.Format(time.RFC3339),
				"createdAt":     t1.Format(time.RFC3339),
			},
			{
				"id": "obx-new", "kind": "dm", "targetAgentId": "q-on",
				"targetAgentName": "QOn", "topicId": "topic-new",
				"nextAttemptAt": t2.Format(time.RFC3339),
				"createdAt":     t2.Format(time.RFC3339),
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, engine.DeferredOutboxSettingKey, string(manifest)); err != nil {
		t.Fatal(err)
	}

	rec := doReq(t, srv.Handler(), http.MethodGet, "/api/v1/inbox", nil, withLocal)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var snap struct {
		QuotaPools []InboxQuotaPool `json:"quotaPools"`
	}
	mustDecodeJSON(t, rec.Body.Bytes(), &snap)
	if len(snap.QuotaPools) != 1 {
		t.Fatalf("expected one active quota pool, got %+v", snap.QuotaPools)
	}
	pool := snap.QuotaPools[0]
	if pool.MemberCount != 1 || pool.DeferredCount != 2 || len(pool.Members) != 1 || pool.Members[0].AgentID != "q-on" {
		t.Fatalf("disabled members must be excluded from pool denominator/members: %+v", pool)
	}
	if !pool.UpdatedAt.Equal(t2) {
		t.Fatalf("pool UpdatedAt=%v want latest deferred createdAt %v (not member CreatedAt)", pool.UpdatedAt, t2)
	}
}

func TestInboxQuotaPoolIdentityGroupsByRealPool(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		agent store.Agent
		key   string
		label string
	}{
		{"minimax m4", store.Agent{Adapter: "mcode", Model: "minimax/MiniMax-M4"}, "mcode:minimax", "MiniMax"},
		{"minimax m3 thinking suffix", store.Agent{Adapter: "mcode", Model: "minimax/MiniMax-M3#none-thinking"}, "mcode:minimax", "MiniMax"},
		{"minimax m3.1", store.Agent{Adapter: "mcode", Model: "minimax/MiniMax-M3.1-Flash"}, "mcode:minimax", "MiniMax"},
		{"minimax deepseek flash", store.Agent{Adapter: "mcode", Model: "minimax/DeepSeek-Flash"}, "mcode:minimax", "MiniMax"},
		{"mcode zai glm", store.Agent{Adapter: "mcode", Model: "custom_provider:zhipu-ai-coding-plan/glm-5.4"}, "zai", "智谱 GLM"},
		{"mcode qianwen", store.Agent{Adapter: "mcode", Model: "custom_provider:provider-bf746e/deepseek-v4.1-flash-1214"}, "um-qianwen", "千问 QTP"},
		{"qoder intl", store.Agent{Adapter: "qoder", Model: "dfmodel"}, "um-qoder-intl", "Qoder Intl"},
		{"qoder cn", store.Agent{Adapter: "qoder-cn", Model: "qfmodel"}, "um-qoder", "Qoder CN"},
		{"codebuddy", store.Agent{Adapter: "codebuddy", Model: "deepseek-v4.1-flash"}, "um-codebuddy", "CodeBuddy"},
		{"mcode unmapped external route", store.Agent{Adapter: "mcode", Model: "custom_provider:volcengine-ark/deepseek-v4-1-flash-261214"}, "mcode:custom_provider:volcengine-ark/deepseek-v4-1-flash-261214", "custom_provider:volcengine-ark/deepseek-v4-1-flash-261214"},
	}
	for _, tc := range cases {
		key, label := inboxQuotaPoolIdentity(tc.agent)
		if key != tc.key || label != tc.label {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", tc.name, key, label, tc.key, tc.label)
		}
	}
	if key, _ := inboxQuotaPoolIdentity(store.Agent{Adapter: "mcode", Model: "custom_provider:volcengine-ark/deepseek-v4-1-flash-261214"}); key == inboxQuotaMiniMaxPoolKey {
		t.Fatalf("unmapped mcode external route must not merge into MiniMax login pool")
	}
}

func TestInboxQuotaPoolsCollapseMCodeMiniMaxModelsAcrossPools(t *testing.T) {
	now := time.Now().UTC()
	reset := now.Add(2 * time.Hour).Truncate(time.Second)
	srv, st, _, _, _ := setupMCodeQuotaServer(
		t,
		accounts.VaultFile{Accounts: []accounts.Account{{ID: "mini", Adapter: "mcode", InPool: true}}},
		map[string]accounts.AccountQuota{
			"mini": {ReadAt: &now, Windows: []accounts.QuotaWindow{{Name: "5 小时", UsedPercent: 100, ResetsAt: &reset}}},
		},
	)
	srv.quotas.SeedDirectCard(usage.QuotaCard{
		Provider: "zai", Name: "GLM Coding Plan",
		Windows: []usage.QuotaWindow{{Name: "5 小时", UsedPercent: 100, ResetsAt: &reset}},
	}, now)
	srv.quotas.SeedDirectCard(usage.QuotaCard{
		Provider: "um-qianwen", Name: "Qwen Token Plan", Account: "usage-monitor",
		Windows: []usage.QuotaWindow{{Name: "5 小时", UsedPercent: 100, ResetsAt: &reset}},
	}, now)

	ctx := context.Background()
	seeds := []store.Agent{
		{ID: "moju", Name: "moju", DisplayName: "墨橘", Adapter: "mcode", Model: "minimax/MiniMax-M4", Available: true},
		{ID: "miju", Name: "miju", DisplayName: "蜜橘", Adapter: "mcode", Model: "minimax/MiniMax-M3#none-thinking", Available: true},
		{ID: "qingju", Name: "qingju", DisplayName: "青橘", Adapter: "mcode", Model: "minimax/MiniMax-M3.1-Flash", Available: true},
		{ID: "qianmo", Name: "qianmo", DisplayName: "浅墨", Adapter: "mcode", Model: "minimax/DeepSeek-Flash", Available: true},
		{ID: "suli", Name: "suli", DisplayName: "素狸", Adapter: "mcode", Model: "custom_provider:zhipu-ai-coding-plan/glm-5.4", Available: true},
		{ID: "chili", Name: "chili", DisplayName: "赤狸", Adapter: "mcode", Model: "custom_provider:zhipu-ai-coding-plan/glm-5.3", Available: true},
		{ID: "yunmo", Name: "yunmo", DisplayName: "云墨", Adapter: "mcode", Model: "custom_provider:provider-bf746e/deepseek-v4.1-flash-1214", Available: true},
	}
	for _, a := range seeds {
		if _, err := st.CreateAgent(ctx, a); err != nil {
			t.Fatalf("create agent %s: %v", a.ID, err)
		}
	}
	createdAt := now.Add(-time.Minute).Format(time.RFC3339)
	manifest, err := json.Marshal(map[string]any{
		"version": 1,
		"entries": []map[string]any{
			{
				"id": "obx-m4", "kind": "dm", "targetAgentId": "moju",
				"targetAgentName": "墨橘", "topicId": "topic-m4",
				"nextAttemptAt": createdAt, "createdAt": createdAt,
			},
			{
				"id": "obx-m3", "kind": "dm", "targetAgentId": "miju",
				"targetAgentName": "蜜橘", "topicId": "topic-m3",
				"nextAttemptAt": createdAt, "createdAt": createdAt,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, engine.DeferredOutboxSettingKey, string(manifest)); err != nil {
		t.Fatal(err)
	}

	rec := doReq(t, srv.Handler(), http.MethodGet, "/api/v1/inbox", nil, withLocal)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var snap struct {
		QuotaPools []InboxQuotaPool `json:"quotaPools"`
	}
	mustDecodeJSON(t, rec.Body.Bytes(), &snap)
	if len(snap.QuotaPools) != 3 {
		t.Fatalf("expected 3 pools (MiniMax/zai/um-qianwen), got %d: %+v", len(snap.QuotaPools), snap.QuotaPools)
	}
	byPool := map[string]InboxQuotaPool{}
	for _, p := range snap.QuotaPools {
		byPool[p.Pool] = p
	}
	minimax, ok := byPool["mcode:minimax"]
	if !ok {
		t.Fatalf("missing merged MiniMax pool, got %+v", snap.QuotaPools)
	}
	if minimax.Label != "MiniMax" || minimax.MemberCount != 4 || minimax.ExhaustedCount != 4 || minimax.DeferredCount != 2 {
		t.Fatalf("unexpected MiniMax pool aggregation: %+v", minimax)
	}
	if minimax.ResetAt == nil || !minimax.ResetAt.Equal(reset) {
		t.Fatalf("unexpected MiniMax resetAt: %v want %v", minimax.ResetAt, reset)
	}
	if len(minimax.Members) != 4 {
		t.Fatalf("expected all 4 MiniMax models in one pool, got %+v", minimax.Members)
	}
	zai, ok := byPool["zai"]
	if !ok || zai.MemberCount != 2 || zai.ExhaustedCount != 2 {
		t.Fatalf("zai GLM pool must stay separate with 2 members: %+v", byPool)
	}
	qianwen, ok := byPool["um-qianwen"]
	if !ok || qianwen.MemberCount != 1 || qianwen.ExhaustedCount != 1 {
		t.Fatalf("qianwen pool must stay separate: %+v", byPool)
	}
}

func TestInboxQuotaPoolDismissReappearsOnNewDeferralAndPrunes(t *testing.T) {
	srv, st, _, _ := newTestServer(t,
		store.Agent{ID: "m4", Name: "m4", DisplayName: "墨橘", Adapter: "mcode", Model: "minimax/MiniMax-M4", Available: true},
		store.Agent{ID: "m3", Name: "m3", DisplayName: "蜜橘", Adapter: "mcode", Model: "minimax/MiniMax-M3", Available: true},
		store.Agent{ID: "zai", Name: "zai", DisplayName: "素狸", Adapter: "mcode", Model: "custom_provider:zhipu-ai-coding-plan/glm-5.4", Available: true},
	)
	ctx := context.Background()
	base := time.Now().UTC().Add(-time.Minute)
	setDeferred := func(ids ...string) {
		entries := make([]map[string]any, 0, len(ids))
		for _, id := range ids {
			entries = append(entries, map[string]any{
				"id": "obx-" + id, "kind": "dm", "targetAgentId": id,
				"targetAgentName": id, "topicId": "topic-" + id,
				"nextAttemptAt": base.Format(time.RFC3339),
				"createdAt":     base.Format(time.RFC3339),
			})
		}
		raw, err := json.Marshal(map[string]any{"version": 1, "entries": entries})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetSetting(ctx, engine.DeferredOutboxSettingKey, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	getPools := func() []InboxQuotaPool {
		t.Helper()
		rec := doReq(t, srv.Handler(), http.MethodGet, "/api/v1/inbox", nil, withLocal)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var snap struct {
			QuotaPools []InboxQuotaPool `json:"quotaPools"`
		}
		mustDecodeJSON(t, rec.Body.Bytes(), &snap)
		return snap.QuotaPools
	}
	dismiss := func(pool string, want int) {
		t.Helper()
		rec := doReq(t, srv.Handler(), http.MethodPost, "/api/v1/inbox/quota-pools/dismiss", map[string]any{"pool": pool}, withLocal)
		if rec.Code != want {
			t.Fatalf("dismiss %q status=%d want=%d body=%s", pool, rec.Code, want, rec.Body.String())
		}
	}

	setDeferred("m4", "zai")
	if pools := getPools(); len(pools) != 2 {
		t.Fatalf("expected 2 pools before dismiss, got %+v", pools)
	}
	dismiss("mcode:minimax", http.StatusOK)
	pools := getPools()
	if len(pools) != 1 || pools[0].Pool != "zai" {
		t.Fatalf("dismissed MiniMax pool must stay hidden, got %+v", pools)
	}
	// Repeated refresh with unchanged state keeps it hidden.
	pools = getPools()
	if len(pools) != 1 || pools[0].Pool != "zai" {
		t.Fatalf("dismissal must persist across refreshes, got %+v", pools)
	}
	dismiss("", http.StatusBadRequest)
	dismiss("unknown-pool", http.StatusNotFound)

	// A new deferred delivery on the same pool resurfaces the card.
	setDeferred("m4", "m3", "zai")
	pools = getPools()
	var minimax *InboxQuotaPool
	for i := range pools {
		if pools[i].Pool == "mcode:minimax" {
			minimax = &pools[i]
		}
	}
	if minimax == nil || minimax.DeferredCount != 2 {
		t.Fatalf("new deferred delivery must resurface MiniMax pool with count 2, got %+v", pools)
	}

	// Once the pool disappears entirely, the stale dismissal is pruned and a later cycle starts visible.
	setDeferred("zai")
	if pools := getPools(); len(pools) != 1 || pools[0].Pool != "zai" {
		t.Fatalf("expected only zai pool after MiniMax deferral drained, got %+v", pools)
	}
	raw, err := st.GetSetting(ctx, inboxQuotaDismissedSettingKey)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(raw) != "" {
		t.Fatalf("stale dismissal should be pruned after pool disappears, got %q", raw)
	}
	setDeferred("m4", "zai")
	if pools := getPools(); len(pools) != 2 {
		t.Fatalf("new cycle should show pools again after prune, got %+v", pools)
	}
}

func TestInboxQuotaPoolDismissReappearsOnResetAtOrNewExhaustion(t *testing.T) {
	srv, st, _, _ := newTestServer(t,
		store.Agent{ID: "zai-1", Name: "zai-1", DisplayName: "素狸", Adapter: "mcode", Model: "custom_provider:zhipu-ai-coding-plan/glm-5.4", Available: true},
	)
	ctx := context.Background()
	now := time.Now().UTC()
	r1 := now.Add(2 * time.Hour).Truncate(time.Second)
	r2 := now.Add(4 * time.Hour).Truncate(time.Second)
	seedCard := func(reset time.Time) {
		srv.quotas.SeedDirectCard(usage.QuotaCard{
			Provider: "zai", Name: "GLM Coding Plan",
			Windows: []usage.QuotaWindow{{Name: "5 小时", UsedPercent: 100, ResetsAt: &reset}},
		}, time.Now().UTC())
	}
	getPools := func() []InboxQuotaPool {
		t.Helper()
		rec := doReq(t, srv.Handler(), http.MethodGet, "/api/v1/inbox", nil, withLocal)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var snap struct {
			QuotaPools []InboxQuotaPool `json:"quotaPools"`
		}
		mustDecodeJSON(t, rec.Body.Bytes(), &snap)
		return snap.QuotaPools
	}
	dismissZai := func() {
		t.Helper()
		rec := doReq(t, srv.Handler(), http.MethodPost, "/api/v1/inbox/quota-pools/dismiss", map[string]any{"pool": "zai"}, withLocal)
		if rec.Code != http.StatusOK {
			t.Fatalf("dismiss zai status=%d body=%s", rec.Code, rec.Body.String())
		}
	}

	seedCard(r1)
	pools := getPools()
	if len(pools) != 1 || pools[0].Pool != "zai" || pools[0].ResetAt == nil || !pools[0].ResetAt.Equal(r1) {
		t.Fatalf("expected zai pool at r1, got %+v", pools)
	}
	dismissZai()
	if pools := getPools(); len(pools) != 0 {
		t.Fatalf("dismissed zai pool must be hidden, got %+v", pools)
	}

	// Changed resetAt means a new window: resurface.
	seedCard(r2)
	pools = getPools()
	if len(pools) != 1 || pools[0].Pool != "zai" || pools[0].ResetAt == nil || !pools[0].ResetAt.Equal(r2) {
		t.Fatalf("resetAt change must resurface zai pool at r2, got %+v", pools)
	}
	dismissZai()

	// A newly exhausted member joining the same pool resurfaces it.
	if _, err := st.CreateAgent(ctx, store.Agent{
		ID: "zai-2", Name: "zai-2", DisplayName: "赤狸", Adapter: "mcode",
		Model: "custom_provider:zhipu-ai-coding-plan/glm-5.3", Available: true,
	}); err != nil {
		t.Fatal(err)
	}
	pools = getPools()
	if len(pools) != 1 || pools[0].Pool != "zai" || pools[0].ExhaustedCount != 2 {
		t.Fatalf("new exhausted member must resurface zai pool, got %+v", pools)
	}
}

func TestQuotaPoolStateMaskedByDismissal(t *testing.T) {
	t.Parallel()
	reset := time.Date(2099, 1, 2, 3, 4, 5, 0, time.UTC)
	pool := InboxQuotaPool{
		Pool: "zai", DeferredCount: 1, ResetAt: &reset,
		Members: []InboxQuotaPoolMember{
			{AgentID: "a", Exhausted: true},
			{AgentID: "b", Exhausted: false},
		},
	}
	ack := inboxQuotaPoolDismissed{
		ResetAt:         inboxQuotaResetAtKey(pool.ResetAt),
		ExhaustedAgents: inboxQuotaExhaustedAgents(pool),
		DeferredCount:   pool.DeferredCount,
	}
	if !quotaPoolStateMaskedByDismissal(ack, pool) {
		t.Fatal("unchanged pool state must stay masked")
	}
	if !quotaPoolStateMaskedByDismissal(ack, InboxQuotaPool{
		Pool: "zai", DeferredCount: 0, ResetAt: &reset,
		Members: []InboxQuotaPoolMember{{AgentID: "a", Exhausted: true}},
	}) {
		t.Fatal("draining deferred work must not resurface a dismissed pool")
	}
	otherReset := reset.Add(time.Hour)
	if quotaPoolStateMaskedByDismissal(ack, InboxQuotaPool{
		Pool: "zai", DeferredCount: 1, ResetAt: &otherReset,
		Members: []InboxQuotaPoolMember{{AgentID: "a", Exhausted: true}},
	}) {
		t.Fatal("changed resetAt must resurface the pool")
	}
	if quotaPoolStateMaskedByDismissal(ack, InboxQuotaPool{
		Pool: "zai", DeferredCount: 1, ResetAt: nil,
		Members: []InboxQuotaPoolMember{{AgentID: "a", Exhausted: true}},
	}) {
		t.Fatal("resetAt clearing must resurface the pool")
	}
	if quotaPoolStateMaskedByDismissal(ack, InboxQuotaPool{
		Pool: "zai", DeferredCount: 2, ResetAt: &reset,
		Members: []InboxQuotaPoolMember{{AgentID: "a", Exhausted: true}},
	}) {
		t.Fatal("new deferred delivery must resurface the pool")
	}
	if quotaPoolStateMaskedByDismissal(ack, InboxQuotaPool{
		Pool: "zai", DeferredCount: 1, ResetAt: &reset,
		Members: []InboxQuotaPoolMember{{AgentID: "a", Exhausted: true}, {AgentID: "b", Exhausted: true}},
	}) {
		t.Fatal("newly exhausted member must resurface the pool")
	}
}
