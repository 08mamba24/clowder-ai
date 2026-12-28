package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/store"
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
