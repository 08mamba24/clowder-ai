package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/runtime"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func TestPeerSendRoutingLeadSlotHomeAndMissingHome(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eng, st := setupTestEngine(t, func(_ context.Context, _ runtime.RunRequest, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "收到"})
	})
	eng.SetCLIEnv("http://127.0.0.1:3030", "clowder", "")
	leadTopic := mustTopicTitle(t, st, "路由目标")
	leadTopic.LeadAgentID = "claude"
	leadTopic, _ = st.UpdateTopic(ctx, leadTopic)
	home := mustTopicTitle(t, st, "Codex 主话题")
	home.LeadAgentID = "codex"
	home, _ = st.UpdateTopic(ctx, home)
	eng.SetMainTopicResolver(func(agentID string) string {
		if agentID == "codex" {
			return home.ID
		}
		return ""
	})

	// A lead target remains in the requested topic.
	leadRes, err := eng.SendPeerDM(ctx, PeerDMInput{TopicID: leadTopic.ID, FromAgentID: "codex", ToAgentID: "claude", Content: "给统筹"})
	if err != nil {
		t.Fatalf("lead target: %v", err)
	}
	if leadRes.Message.TopicID != leadTopic.ID || leadRes.CrossTopic {
		t.Fatalf("lead target was rerouted: %+v", leadRes)
	}

	// An already active non-lead target also remains in the requested topic.
	eng.mu.Lock()
	eng.slots[slotKey{topicID: leadTopic.ID, agentID: "codex"}] = &agentSlot{busy: true}
	eng.mu.Unlock()
	routed, changed, err := eng.routePeerTarget(ctx, leadTopic, "codex")
	if err != nil || changed || routed.ID != leadTopic.ID {
		t.Fatalf("active slot target changed route: topic=%+v changed=%v err=%v", routed, changed, err)
	}
	eng.mu.Lock()
	delete(eng.slots, slotKey{topicID: leadTopic.ID, agentID: "codex"})
	eng.mu.Unlock()

	// An idle non-lead target is delivered to its resolved home topic with a source anchor.
	homeRes, err := eng.SendPeerDM(ctx, PeerDMInput{TopicID: leadTopic.ID, FromAgentID: "claude", ToAgentID: "codex", Content: "查一下"})
	if err != nil {
		t.Fatalf("home route: %v", err)
	}
	if homeRes.Message.TopicID != home.ID || !homeRes.CrossTopic || !strings.Contains(homeRes.Message.Content, "来源话题：路由目标 (") {
		t.Fatalf("unexpected home route: %+v", homeRes.Message)
	}

	// Missing home resolution fails before persisting a target-side wake.
	missing := mustTopicTitle(t, st, "无主话题目标")
	missing.LeadAgentID = "claude"
	missing, _ = st.UpdateTopic(ctx, missing)
	if _, err := eng.SendPeerDM(ctx, PeerDMInput{TopicID: missing.ID, FromAgentID: "claude", ToAgentID: "gemini", Content: "应报错"}); err == nil || !strings.Contains(err.Error(), "无法解析") {
		t.Fatalf("missing home must fail explicitly, err=%v", err)
	}
	eng.Wait()
}

func TestScheduleAndEventWakeNonLeadAsGuest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	guestEnv := make(chan string, 2)
	eng, st := setupTestEngine(t, func(_ context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		guestEnv <- req.Env["CLOWDER_GUEST"]
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "只读完成"})
	})
	eng.SetCLIEnv("http://127.0.0.1:3030", "clowder", "")
	topic := mustTopicTitle(t, st, "Guest 唤醒")
	topic.LeadAgentID = "claude"
	topic, _ = st.UpdateTopic(ctx, topic)

	if _, _, err := eng.TriggerSchedule(ctx, store.Schedule{
		ID: "sched-guest", Name: "Guest 定时", Prompt: "检查状态", AgentIDs: []string{"codex"},
		TopicMode: store.ScheduleTopicReuse, TopicID: topic.ID, Enabled: true,
	}, true, time.Now(), ""); err != nil {
		t.Fatalf("schedule trigger: %v", err)
	}
	if _, err := eng.IngestEvent(ctx, EventInput{
		SourceID: "event-guest", SourceName: "Guest 事件", Local: true, TopicID: topic.ID,
		Targets: []string{"codex"}, Mode: store.EventModeWake, Body: "事件检查",
	}); err != nil {
		t.Fatalf("event trigger: %v", err)
	}
	eng.Wait()
	for i := 0; i < 2; i++ {
		select {
		case got := <-guestEnv:
			if got != "1" {
				t.Fatalf("wake %d was not marked guest, env=%q", i, got)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for guest wake %d", i)
		}
	}
}

func TestGuestDispatchToolsRejectedLeadAndSlotAllowed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eng, st := setupTestEngine(t, func(_ context.Context, _ runtime.RunRequest, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "ok"})
	})
	topic := mustTopicTitle(t, st, "Guest 工具边界")
	topic.LeadAgentID = "claude"
	topic, _ = st.UpdateTopic(ctx, topic)

	eng.mu.Lock()
	eng.slots[slotKey{topicID: topic.ID, agentID: "codex"}] = &agentSlot{busy: true, activeGuest: true}
	eng.mu.Unlock()
	if _, err := eng.QueueHandoff(ctx, QueueHandoffInput{TopicID: topic.ID, FromAgentID: "codex", Targets: []string{"claude"}, Goal: "禁止派单"}); err == nil || !strings.Contains(err.Error(), "guest") {
		t.Fatalf("guest handoff was accepted: %v", err)
	}
	if _, err := eng.SpawnSubtopic(ctx, SpawnSubtopicRequest{SourceTopicID: topic.ID, Title: "禁止派生", FromAgent: true, FromAgentID: "codex"}); err == nil || !strings.Contains(err.Error(), "guest") {
		t.Fatalf("guest spawn was accepted: %v", err)
	}
	eng.mu.Lock()
	delete(eng.slots, slotKey{topicID: topic.ID, agentID: "codex"})
	eng.slots[slotKey{topicID: topic.ID, agentID: "claude"}] = &agentSlot{busy: true}
	eng.mu.Unlock()
	if _, err := eng.QueueHandoff(ctx, QueueHandoffInput{TopicID: topic.ID, FromAgentID: "claude", Targets: []string{"codex"}, Goal: "lead 可派单"}); err != nil {
		t.Fatalf("lead handoff rejected: %v", err)
	}
	eng.mu.Lock()
	delete(eng.slots, slotKey{topicID: topic.ID, agentID: "claude"})
	eng.slots[slotKey{topicID: topic.ID, agentID: "codex"}] = &agentSlot{busy: true}
	eng.mu.Unlock()
	if _, err := eng.QueueHandoff(ctx, QueueHandoffInput{TopicID: topic.ID, FromAgentID: "codex", Targets: []string{"claude"}, Goal: "slot 可派单"}); err != nil {
		t.Fatalf("slot holder handoff rejected: %v", err)
	}
	eng.mu.Lock()
	delete(eng.slots, slotKey{topicID: topic.ID, agentID: "codex"})
	eng.mu.Unlock()
}
