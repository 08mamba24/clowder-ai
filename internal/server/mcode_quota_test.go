package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/accounts"
	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/runtime"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func setupMCodeQuotaServer(t *testing.T, vault accounts.VaultFile, quotas map[string]accounts.AccountQuota) (*Server, *store.Store, *accounts.Manager, *engine.Engine, string) {
	t.Helper()
	isolateAccountsTestEnv(t)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "readiness.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	runtime.RegisterPluginSpecs([]runtime.AdapterSpec{{ID: "mcode", Binary: "mcode"}})
	accounts.RegisterPluginDrivers([]accounts.AccountDriver{accounts.NewPluginDriver(accounts.PluginDriverConfig{
		ID: "mcode", AccountKind: "account", SupportsQuota: true,
		ReadLiveHook: func(_ context.Context, _ string) ([]accounts.Account, string, bool) {
			return []accounts.Account{{ID: "mini", Adapter: "mcode", InPool: true}}, "mini", true
		},
	})})
	t.Cleanup(func() {
		runtime.RegisterPluginSpecs(nil)
		accounts.RegisterPluginDrivers(nil)
	})

	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg)
	srv := New(st, eng, reg)
	t.Cleanup(func() { srv.Close() })

	vaultPath := filepath.Join(dir, "accounts.json")
	raw, err := json.Marshal(vault)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vaultPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := accounts.NewManager(vaultPath)
	t.Cleanup(func() { mgr.Close() })
	srv.SetAccountsManager(mgr)

	if len(quotas) > 0 {
		now := time.Now().UTC()
		views := make([]accounts.AccountView, 0, len(quotas))
		for id, q := range quotas {
			qCopy := q
			if qCopy.ReadAt == nil {
				qCopy.ReadAt = &now
			}
			views = append(views, accounts.AccountView{
				ID:      id,
				Adapter: "mcode",
				Active:  true,
				Quota:   &qCopy,
			})
		}
		// Seed manager cache via direct observer-less vault persistence + active view update.
		// Write LastQuota into vault so CheckAgentQuotaStatus observes it without touching unexported fields.
		for i := range vault.Accounts {
			if q, ok := quotas[vault.Accounts[i].ID]; ok {
				qCopy := q
				vault.Accounts[i].LastQuota = &qCopy
			}
		}
		raw, err := json.Marshal(vault)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(vaultPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		mgr.List(context.Background()) // Discover the live login; a saved row alone is not authoritative.
		srv.ReconcileQuotaObserverUpdates(context.Background(), views)
	}
	return srv, st, mgr, eng, vaultPath
}

func TestMCodeExternalQuotaCooldownDoesNotCrossBillingRoutes(t *testing.T) {
	now := time.Now().UTC()
	reset := now.Add(72 * time.Hour)
	srv, _, _, _, _ := setupMCodeQuotaServer(
		t,
		accounts.VaultFile{Accounts: []accounts.Account{{ID: "mini", Adapter: "mcode", InPool: true}}},
		map[string]accounts.AccountQuota{
			"mini": {ReadAt: &now, Windows: []accounts.QuotaWindow{{Name: "weekly", UsedPercent: 100, ResetsAt: &reset}}},
		},
	)
	if !srv.adapterSupportsQuotaProbe("mcode") {
		t.Fatal("fixture must have a MiniMax quota probe")
	}

	agents := []store.Agent{
		{ID: "glm54", Adapter: "mcode", Model: "custom_provider:zhipu-ai-coding-plan/glm-5.4"},
		{ID: "glm54-high", Adapter: "mcode", Model: "custom_provider:zhipu-ai-coding-plan/glm-5.4#high"},
		{ID: "glm53", Adapter: "mcode", Model: "custom_provider:zhipu-ai-coding-plan/glm-5.3"},
		{ID: "gpt", Adapter: "mcode", Model: "custom_provider:openai/gpt-6.2-sol"},
		{ID: "qwen", Adapter: "mcode", Model: "custom_provider:provider-bf746e/qwen4-max"},
		{ID: "qwen-ds", Adapter: "mcode", Model: "custom_provider:provider-bf746e/deepseek-v4.1-flash-1214"},
		{ID: "volc", Adapter: "mcode", Model: "custom_provider:volcengine-ark/deepseek-v4-1-flash-261214"},
		{ID: "m4", Adapter: "mcode", Model: "minimax/MiniMax-M4"},
		{ID: "mm-ds", Adapter: "mcode", Model: "minimax/DeepSeek-Flash"},
	}

	// 1. MiniMax Plan exhaustion marks ONLY native MiniMax models exhausted.
	initial := srv.EvaluateAgentsReadiness(context.Background(), agents)
	for _, a := range initial {
		wantEx := a.ID == "m4" || a.ID == "mm-ds"
		if a.QuotaExhausted != wantEx {
			t.Errorf("initial exhaustion for %s (%s): got %v, want %v (reason=%q)", a.ID, a.Model, a.QuotaExhausted, wantEx, a.QuotaExhaustedReason)
		}
	}

	// 2. Real failure on glm-5.4 uses short provisional cooldown and isolates to glm-5.4 (incl. #high).
	srv.ReportAgentQuotaExhausted(agents[0], "quota exceeded")
	afterGLM := srv.EvaluateAgentsReadiness(context.Background(), agents)
	for _, a := range afterGLM {
		wantEx := a.ID == "glm54" || a.ID == "glm54-high" || a.ID == "m4" || a.ID == "mm-ds"
		if a.QuotaExhausted != wantEx {
			t.Errorf("after glm54 failure for %s: got %v, want %v", a.ID, a.QuotaExhausted, wantEx)
		}
	}
	glmKey := memberQuotaFailureKey(agents[0])
	rec := srv.snapshotQuotaExhaustions(time.Now())[glmKey]
	if !rec.provisional || rec.expiresAt.Sub(rec.recordedAt) != defaultUnverifiableQuotaBackoff[0] {
		t.Errorf("external route used MiniMax probe cooldown: %+v", rec)
	}

	// 3. MiniMax Plan refresh and MiniMax account switch must NOT clear or extend the external route cooldown.
	fresher := now.Add(time.Minute)
	newReset := fresher.Add(96 * time.Hour)
	srv.ReconcileQuotaObserverUpdates(context.Background(), []accounts.AccountView{{
		ID: "mini", Adapter: "mcode", Active: true,
		Quota: &accounts.AccountQuota{ReadAt: &fresher, Windows: []accounts.QuotaWindow{{Name: "weekly", UsedPercent: 0, ResetsAt: &newReset}}},
	}})
	afterRefresh := srv.snapshotQuotaExhaustions(time.Now())[glmKey]
	if !afterRefresh.expiresAt.Equal(rec.expiresAt) || !afterRefresh.provisional {
		t.Errorf("MiniMax refresh mutated external route cooldown: before=%+v after=%+v", rec, afterRefresh)
	}
	srv.ClearAdapterQuotaExhaustions("mcode")
	if _, stillPresent := srv.snapshotQuotaExhaustions(time.Now())[glmKey]; !stillPresent {
		t.Errorf("ClearAdapterQuotaExhaustions(mcode) cleared external route cooldown")
	}

	// 4. Successful turn on glm-5.4 clears its own cooldown immediately.
	srv.ClearAgentQuotaExhausted(agents[0])
	if _, stillPresent := srv.snapshotQuotaExhaustions(time.Now())[glmKey]; stillPresent {
		t.Errorf("ClearAgentQuotaExhausted(glm54) did not clear glm54 cooldown")
	}
}

func TestMCodeNativeRuntimeFailureDoesNotBlockExternalRoutes(t *testing.T) {
	srv, _, _, _, _ := setupMCodeQuotaServer(
		t,
		accounts.VaultFile{Accounts: []accounts.Account{{ID: "mini", Adapter: "mcode", InPool: true}}},
		nil,
	)
	agents := []store.Agent{
		{ID: "m4", Adapter: "mcode", Model: "minimax/MiniMax-M4"},
		{ID: "mm-ds", Adapter: "mcode", Model: "minimax/DeepSeek-Flash"},
		{ID: "gpt", Adapter: "mcode", Model: "custom_provider:openai/gpt-6.2-sol"},
		{ID: "glm54", Adapter: "mcode", Model: "custom_provider:zhipu-ai-coding-plan/glm-5.4"},
	}

	srv.ReportAgentQuotaExhausted(agents[0], "quota exceeded")
	evaluated := srv.EvaluateAgentsReadiness(context.Background(), agents)
	for _, a := range evaluated {
		wantEx := a.ID == "m4" || a.ID == "mm-ds"
		if a.QuotaExhausted != wantEx {
			t.Errorf("after native failure for %s: got %v, want %v", a.ID, a.QuotaExhausted, wantEx)
		}
	}
	// ClearAdapterQuotaExhaustions("mcode") clears native MiniMax failures.
	if !srv.ClearAdapterQuotaExhaustions("mcode") {
		t.Fatal("expected ClearAdapterQuotaExhaustions(mcode) to clear native failure")
	}
	afterClear := srv.EvaluateAgentsReadiness(context.Background(), agents)
	for _, a := range afterClear {
		if a.QuotaExhausted {
			t.Errorf("expected %s cleared after adapter reset, got %+v", a.ID, a)
		}
	}
}

func TestMCodeExternalRouteAllowsHandoffAndAutoReturnWhileMiniMaxExhausted(t *testing.T) {
	isolateAccountsTestEnv(t)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "handoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	runtime.RegisterPluginSpecs([]runtime.AdapterSpec{{ID: "mcode", Binary: "mcode"}})
	accounts.RegisterPluginDrivers([]accounts.AccountDriver{accounts.NewPluginDriver(accounts.PluginDriverConfig{
		ID: "mcode", AccountKind: "account", SupportsQuota: true,
		ReadLiveHook: func(_ context.Context, _ string) ([]accounts.Account, string, bool) {
			return []accounts.Account{{ID: "mini", Adapter: "mcode", InPool: true}}, "mini", true
		},
	})})
	t.Cleanup(func() {
		runtime.RegisterPluginSpecs(nil)
		accounts.RegisterPluginDrivers(nil)
	})

	var mu sync.Mutex
	var topicID string
	var handoffExternalErr, handoffNativeErr error
	var handoffNativeResult engine.QueueHandoffResult
	var returnedToExternal bool

	var eng *engine.Engine
	mock := runtime.NewMockRunner()
	mock.Handler = func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		switch req.AgentID {
		case "worker":
			if strings.Contains(req.Prompt, "验收") {
				mu.Lock()
				returnedToExternal = true
				mu.Unlock()
				emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "已验收完成。"})
				emit(runtime.Event{Kind: runtime.EventDone})
				return
			}
			nRes, nErr := eng.QueueHandoff(ctx, engine.QueueHandoffInput{
				TopicID: topicID, FromAgentID: "worker", Targets: []string{"m4"}, Goal: "原生 MiniMax 应被延迟投递",
			})
			_, eErr := eng.QueueHandoff(ctx, engine.QueueHandoffInput{
				TopicID: topicID, FromAgentID: "worker", Targets: []string{"glm54"}, ThenNotify: "worker", Goal: "智谱应允许交接",
			})
			mu.Lock()
			handoffNativeErr, handoffExternalErr = nErr, eErr
			handoffNativeResult = nRes
			mu.Unlock()
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "已测试交接。"})
			emit(runtime.Event{Kind: runtime.EventDone})
		case "glm54":
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "智谱已完成并回传。"})
			emit(runtime.Event{Kind: runtime.EventDone})
		}
	}
	reg := runtime.NewDefaultRegistry()
	reg.Register("mock", mock)
	reg.Register("mcode", mock)
	eng = engine.New(st, reg)
	srv := New(st, eng, reg)
	t.Cleanup(func() { srv.Close() })

	now := time.Now().UTC()
	reset := now.Add(72 * time.Hour)
	vaultPath := filepath.Join(dir, "accounts.json")
	raw, _ := json.Marshal(accounts.VaultFile{Accounts: []accounts.Account{{
		ID: "mini", Adapter: "mcode", InPool: true,
		LastQuota: &accounts.AccountQuota{ReadAt: &now, Windows: []accounts.QuotaWindow{{Name: "weekly", UsedPercent: 100, ResetsAt: &reset}}},
	}}})
	if err := os.WriteFile(vaultPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := accounts.NewManager(vaultPath)
	t.Cleanup(func() { mgr.Close() })
	srv.SetAccountsManager(mgr)

	ctx := context.Background()
	mgr.List(ctx)
	for _, ag := range []store.Agent{
		{ID: "worker", Name: "worker", DisplayName: "阳砚", Adapter: "mcode", Model: "custom_provider:openai/gpt-6.2-sol", Available: true},
		{ID: "glm54", Name: "glm54", DisplayName: "素狸", Adapter: "mcode", Model: "custom_provider:zhipu-ai-coding-plan/glm-5.4", Available: true},
		{ID: "m4", Name: "m4", DisplayName: "墨橘", Adapter: "mcode", Model: "minimax/MiniMax-M4", Available: true},
	} {
		if _, err := st.CreateAgent(ctx, ag); err != nil {
			t.Fatal(err)
		}
	}
	tp, err := st.CreateTopic(ctx, store.Topic{Title: "mcode 交接验证", LeadAgentID: "worker"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	topicID = tp.ID

	if _, err := eng.PostUserMessage(ctx, engine.PostInput{
		TopicID: topicID, Content: "@worker 开始测试",
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := returnedToExternal
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	mu.Lock()
	nErr, eErr, gotReturn, nRes := handoffNativeErr, handoffExternalErr, returnedToExternal, handoffNativeResult
	mu.Unlock()
	if nErr != nil {
		t.Fatalf("expected native minimax/MiniMax-M4 handoff to be deferred instead of blocked, got %v", nErr)
	}
	if len(nRes.DeferredTargets) != 1 || nRes.DeferredTargets[0] != "m4" || nRes.DeferredNote == "" {
		t.Fatalf("expected deferred receipt for native minimax/MiniMax-M4, got %+v", nRes)
	}
	deferredFound := false
	for _, entry := range eng.ListDeferredOutbox(ctx) {
		if entry.Kind == engine.DeferredKindHandoff && entry.TargetAgentID == "m4" {
			deferredFound = true
			break
		}
	}
	if !deferredFound {
		t.Fatalf("expected deferred outbox entry for exhausted native minimax target m4")
	}
	if eErr != nil {
		t.Fatalf("expected external custom_provider handoff to succeed, got %v", eErr)
	}
	if !gotReturn {
		t.Fatalf("expected --then auto-return to wake external custom_provider member worker")
	}
}
