package server

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/runtime"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

// TestPublicMessagesExposeDMHandoffSourceRow pins the HTTP contract external members rely
// on when they verify a handoff: GET /topics/{id}/messages?compact=1 (the listing that hides
// DM rows) must return both the target's public turn and, under its triggerMessageId, a
// public agent row carrying the original handoff intent. Before the engine materialized that
// row, the trigger pointed at the private DM reply and the lookup failed closed.
func TestPublicMessagesExposeDMHandoffSourceRow(t *testing.T) {
	t.Parallel()
	const goal, dmBody = "请汇总后向人类汇报", "私聊正文：已查完"

	st, err := store.Open(filepath.Join(t.TempDir(), "clowder.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	for _, a := range []store.Agent{
		{ID: "claude", Name: "claude", DisplayName: "Claude", Adapter: "mock", Aliases: []string{"claude"}, Available: true},
		{ID: "codex", Name: "codex", DisplayName: "Codex", Adapter: "mock", Aliases: []string{"codex"}, Available: true},
	} {
		if _, err := st.CreateAgent(ctx, a); err != nil {
			t.Fatalf("create agent %s: %v", a.ID, err)
		}
	}

	var eng *engine.Engine
	mock := runtime.NewMockRunner()
	mock.Handler = func(runCtx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		switch req.AgentID {
		case "codex":
			if _, err := eng.QueueHandoff(runCtx, engine.QueueHandoffInput{
				TopicID: req.Env["CLOWDER_TOPIC_ID"], FromAgentID: "codex", Targets: []string{"claude"}, Goal: goal,
			}); err != nil {
				t.Errorf("QueueHandoff in same-topic DM: %v", err)
			}
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: dmBody})
		case "claude":
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "公屏汇总"})
		}
	}
	reg := runtime.NewDefaultRegistry()
	reg.Register("mock", mock)
	eng = engine.New(st, reg)
	eng.SetCLIEnv("http://127.0.0.1:3030", "/bin/clowder", "")
	srv := New(st, eng, reg)
	t.Cleanup(func() { _ = srv.Close() })

	tp, err := st.CreateTopic(ctx, store.Topic{Title: "私聊交接公屏触发源"}, nil)
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	if _, err := eng.SendPeerDM(ctx, engine.PeerDMInput{
		TopicID: tp.ID, FromAgentID: "claude", ToAgentID: "codex", Content: "请帮忙排查一下",
	}); err != nil {
		t.Fatalf("SendPeerDM: %v", err)
	}
	eng.Wait()

	var resp struct {
		Messages []map[string]any `json:"messages"`
	}
	doJSON(t, srv.Handler(), http.MethodGet, "/api/v1/topics/"+tp.ID+"/messages?compact=1&limit=50", nil, http.StatusOK, &resp, withLocal)

	str := func(m map[string]any, key string) string {
		s, _ := m[key].(string)
		return s
	}
	var turn, source map[string]any
	for _, m := range resp.Messages {
		if strings.Contains(str(m, "content"), dmBody) {
			t.Fatalf("compact listing must not expose the private DM body: %v", m)
		}
		if m["agentId"] == "claude" && m["channel"] == "public" {
			turn = m
		}
	}
	if turn == nil {
		t.Fatalf("expected claude's public turn in the compact listing, got %v", resp.Messages)
	}
	triggerID := str(turn, "triggerMessageId")
	if triggerID == "" {
		t.Fatalf("public turn has no triggerMessageId: %v", turn)
	}
	for _, m := range resp.Messages {
		if m["id"] == triggerID {
			source = m
		}
	}
	if source == nil {
		t.Fatalf("trigger %s of claude's public turn is not in the compact (public-only) listing: %v", triggerID, resp.Messages)
	}
	action, _ := source["action"].(map[string]any)
	targets, _ := action["targets"].([]any)
	if str(source, "channel") != "public" || str(source, "senderType") != "agent" || str(source, "agentId") != "codex" ||
		str(action, "action") != "handoff" || str(source, "content") != goal || len(targets) != 1 || targets[0] != "claude" {
		t.Fatalf("public trigger row does not carry the original handoff intent: %v", source)
	}
}
