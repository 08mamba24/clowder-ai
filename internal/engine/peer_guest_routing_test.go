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
	open := mustTopicTitle(t, st, "无 lead 目标")
	openRes, err := eng.SendPeerDM(ctx, PeerDMInput{TopicID: open.ID, FromAgentID: "claude", ToAgentID: "codex", Content: "无 lead 也回主话题"})
	if err != nil || openRes.Message.TopicID != home.ID || !strings.Contains(openRes.Message.Content, "来源话题：无 lead 目标 (") {
		t.Fatalf("unled topic did not use home route: msg=%+v err=%v", openRes.Message, err)
	}
	openMissing := mustTopicTitle(t, st, "无 lead 且无主话题")
	if _, err := eng.SendPeerDM(ctx, PeerDMInput{TopicID: openMissing.ID, FromAgentID: "claude", ToAgentID: "gemini", Content: "必须拒绝"}); err == nil || !strings.Contains(err.Error(), "无法解析") {
		t.Fatalf("unled topic without home must fail explicitly, err=%v", err)
	}
	eng.Wait()
}

func TestMainTopicAnchorPrecedesLatestLeadFallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eng, st := setupTestEngine(t, func(_ context.Context, _ runtime.RunRequest, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "ok"})
	})
	anchor := mustTopicTitle(t, st, "显式锚点")
	anchor.LeadAgentID = "codex"
	anchor, _ = st.UpdateTopic(ctx, anchor)
	latest := mustTopicTitle(t, st, "最新 lead")
	latest.LeadAgentID = "codex"
	latest, _ = st.UpdateTopic(ctx, latest)
	eng.SetMainTopicResolver(func(agentID string) string {
		if agentID == "codex" {
			return anchor.ID
		}
		return ""
	})
	if got, err := eng.resolveMainTopic(ctx, "codex"); err != nil || got != anchor.ID {
		t.Fatalf("explicit anchor was not preferred: got=%q err=%v", got, err)
	}
	eng.SetMainTopicResolver(nil)
	if got, err := eng.resolveMainTopic(ctx, "codex"); err != nil || got != latest.ID {
		t.Fatalf("latest lead fallback mismatch: got=%q want=%q err=%v", got, latest.ID, err)
	}
}

func TestPeerSendWithoutResolverKeepsLegacyTopic(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eng, st := setupTestEngine(t, nil)
	topic := mustTopicTitle(t, st, "无 resolver 兼容")
	topic.LeadAgentID = "claude"
	topic, _ = st.UpdateTopic(ctx, topic)
	got, changed, err := eng.routePeerTarget(ctx, topic, "codex")
	if err != nil || changed || got.ID != topic.ID {
		t.Fatalf("without resolver route changed: got=%+v changed=%v err=%v", got, changed, err)
	}
}

func TestHandoffFallbackIsMarkedGuest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	guestEnv := make(chan string, 1)
	eng, st := setupTestEngine(t, func(_ context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		guestEnv <- req.Env["CLOWDER_GUEST"]
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "只读收口"})
	})
	eng.SetCLIEnv("http://127.0.0.1:3030", "clowder", "")
	eng.SetMainTopicResolver(func(string) string { return "" })
	topic := mustTopicTitle(t, st, "handoff 回落")
	topic.LeadAgentID = "claude"
	topic, _ = st.UpdateTopic(ctx, topic)
	reply := store.Message{
		TopicID: topic.ID, SenderType: store.SenderAgent, AgentID: "claude", Content: "交给 codex",
		Action: &store.ActionIntent{Action: "handoff", Targets: []string{"codex"}, Goal: "只读验收"},
		Status: store.StatusComplete,
	}
	if err := eng.dispatchHandoffToTarget(topic.ID, "codex", reply, "只读验收", "", ModeExecute, "", nil, "", 1); err != nil {
		t.Fatalf("handoff fallback dispatch: %v", err)
	}
	eng.Wait()
	select {
	case got := <-guestEnv:
		if got != "1" {
			t.Fatalf("handoff fallback was not guest, env=%q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for handoff fallback turn")
	}
	home := mustTopicTitle(t, st, "handoff 无 lead 主话题")
	home.LeadAgentID = "gemini"
	home, _ = st.UpdateTopic(ctx, home)
	open := mustTopicTitle(t, st, "handoff 无 lead 来源")
	routed, guest, err := eng.resolveHandoffTargetTopic(ctx, open.ID, "gemini")
	if err != nil || routed != home.ID || guest {
		t.Fatalf("unlead handoff did not route home: routed=%q guest=%v err=%v", routed, guest, err)
	}
	openMissing := mustTopicTitle(t, st, "handoff 无 lead 且无主话题")
	if _, _, err := eng.resolveHandoffTargetTopic(ctx, openMissing.ID, "codex"); err == nil || !strings.Contains(err.Error(), "无法解析") {
		t.Fatalf("unlead handoff without home must fail explicitly, err=%v", err)
	}
}

func TestHandoffAppendQueueDoesNotInferGuestFromAction(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	runReq := make(chan runtime.RunRequest, 1)
	eng, st := setupTestEngine(t, func(_ context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		runReq <- req
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "追加完成"})
	})
	eng.SetCLIEnv("http://127.0.0.1:3030", "clowder", "")
	eng.SetMainTopicResolver(func(string) string { return "" })
	topic := mustTopicTitle(t, st, "追加 handoff 恢复")
	topic.LeadAgentID = "claude"
	topic, _ = st.UpdateTopic(ctx, topic)
	trigger := store.Message{TopicID: topic.ID, SenderType: store.SenderAgent, Action: &store.ActionIntent{Action: "handoff", Targets: []string{"codex"}}, Status: store.StatusComplete}
	eng.mu.Lock()
	eng.slots[slotKey{topicID: topic.ID, agentID: "codex"}] = &agentSlot{busy: true}
	eng.mu.Unlock()
	dispatch := &store.ActionDispatch{Target: "codex", Goal: "追加", Effort: "high"}
	if err := eng.dispatchHandoffToTarget(topic.ID, "codex", trigger, "追加", "", ModeExecute, "", dispatch, "", 1); err != nil {
		t.Fatalf("queue append handoff: %v", err)
	}
	qs, err := st.GetTopicQueueState(ctx, topic.ID)
	if err != nil || len(qs.Items) != 1 || qs.Items[0].HandoffGuest || qs.Items[0].HandoffEffort != "high" {
		t.Fatalf("append queue guest marker = %+v err=%v", qs.Items, err)
	}
	eng.mu.Lock()
	delete(eng.slots, slotKey{topicID: topic.ID, agentID: "codex"})
	eng.mu.Unlock()
	eng.tryDrainTopic(topic.ID)
	eng.Wait()
	select {
	case req := <-runReq:
		if req.Env["CLOWDER_GUEST"] != "" || req.ReasoningEffort != "high" {
			t.Fatalf("recovered append handoff changed turn metadata: guest=%q effort=%q", req.Env["CLOWDER_GUEST"], req.ReasoningEffort)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for recovered append handoff")
	}
}

func TestParallelSameTopicFallbackIsGuest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	guestEnv := make(chan string, 2)
	eng, st := setupTestEngine(t, func(_ context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		guestEnv <- req.Env["CLOWDER_GUEST"]
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "只读完成"})
	})
	eng.SetCLIEnv("http://127.0.0.1:3030", "clowder", "")
	eng.SetMainTopicResolver(func(string) string { return "" })
	topic := mustTopicTitle(t, st, "并行 handoff 回落")
	topic.LeadAgentID = "claude"
	topic, _ = st.UpdateTopic(ctx, topic)
	speaker, err := st.GetAgent(ctx, "claude")
	if err != nil {
		t.Fatalf("load speaker: %v", err)
	}
	agents, err := st.ListAgents(ctx)
	if err != nil {
		t.Fatalf("list agents: %v", err)
	}
	reply := store.Message{
		TopicID: topic.ID, SenderType: store.SenderAgent, AgentID: speaker.ID, Content: "并行交给 codex",
		Action: &store.ActionIntent{
			Action: "parallel", Targets: []string{"codex"},
			ThenNotify: "human",
			Dispatches: []store.ActionDispatch{{Target: "codex", Goal: "只读验收", Effort: "high"}},
		}, Status: store.StatusComplete,
	}
	eng.handlePostCompletionWithReturn(topic.ID, speaker, reply, agents, "", false)
	select {
	case got := <-guestEnv:
		if got != "1" {
			t.Fatalf("parallel fallback was not guest, env=%q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for parallel fallback turn")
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

func TestDeferredHandoffRecoveryReappliesHomeRoute(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	runReq := make(chan runtime.RunRequest, 1)
	eng, st := setupTestEngine(t, func(_ context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		runReq <- req
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "home route recovered"})
	})
	t.Cleanup(eng.stopDeferredOutboxTimers)
	eng.SetCLIEnv("http://127.0.0.1:3030", "clowder", "")
	source := mustTopic(t, st, store.Topic{Title: "顺延来源", LeadAgentID: "claude"})
	home := mustTopic(t, st, store.Topic{Title: "Codex 主话题", LeadAgentID: "codex"})
	eng.SetMainTopicResolver(func(agentID string) string {
		if agentID == "codex" {
			return home.ID
		}
		return ""
	})
	exhausted := true
	eng.SetAgentReadinessResolver(func(_ context.Context, agents []store.Agent) []store.Agent {
		out := append([]store.Agent(nil), agents...)
		if exhausted {
			for i := range out {
				if out[i].ID == "codex" {
					out[i].QuotaExhausted = true
					out[i].QuotaExhaustedReason = "额度已耗尽"
				}
			}
		}
		return out
	})
	speaker, err := st.GetAgent(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	agents, err := st.ListAgents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reply := store.Message{
		TopicID: source.ID, SenderType: store.SenderAgent, AgentID: speaker.ID,
		Content: "恢复后回主话题", Status: store.StatusComplete,
		Action: &store.ActionIntent{Action: "handoff", Targets: []string{"codex"}, Goal: "回主话题"},
	}
	reply, err = st.CreateMessage(ctx, reply)
	if err != nil {
		t.Fatal(err)
	}
	eng.handlePostCompletionWithReturn(source.ID, speaker, reply, agents, "", false)
	entries := eng.ListDeferredOutbox(ctx)
	if len(entries) != 1 || entries[0].Kind != DeferredKindHandoff || entries[0].TopicID != source.ID {
		t.Fatalf("expected one deferred handoff from source topic, got %+v", entries)
	}
	exhausted = false
	eng.FlushDeferredOutboxForAgent(ctx, "codex")
	select {
	case req := <-runReq:
		if req.Env["CLOWDER_TOPIC_ID"] != home.ID {
			t.Fatalf("recovered handoff ran outside target home topic: env=%v", req.Env)
		}
		if req.Env["CLOWDER_GUEST"] != "" {
			t.Fatalf("normal home route must not be guest: env=%v", req.Env)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for recovered home-routed handoff")
	}
	eng.Wait()
	if got := len(eng.ListDeferredOutbox(ctx)); got != 0 {
		t.Fatalf("delivered handoff remained deferred: %d", got)
	}
}

func TestDeferredParallelHandoffRecoveryReappliesHomeRoute(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	runReq := make(chan runtime.RunRequest, 1)
	eng, st := setupTestEngine(t, func(_ context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		runReq <- req
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "parallel home route recovered"})
	})
	t.Cleanup(eng.stopDeferredOutboxTimers)
	eng.SetCLIEnv("http://127.0.0.1:3030", "clowder", "")
	source := mustTopic(t, st, store.Topic{Title: "并行顺延来源", LeadAgentID: "claude"})
	home := mustTopic(t, st, store.Topic{Title: "Codex 并行主话题", LeadAgentID: "codex"})
	eng.SetMainTopicResolver(func(agentID string) string {
		if agentID == "codex" {
			return home.ID
		}
		return ""
	})
	eng.SetAgentReadinessResolver(func(_ context.Context, agents []store.Agent) []store.Agent {
		out := append([]store.Agent(nil), agents...)
		for i := range out {
			if out[i].ID == "codex" {
				out[i].QuotaExhausted = true
				out[i].QuotaExhaustedReason = "额度已耗尽"
			}
		}
		return out
	})
	speaker, err := st.GetAgent(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	agents, err := st.ListAgents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reply := store.Message{
		TopicID: source.ID, SenderType: store.SenderAgent, AgentID: speaker.ID,
		Content: "并行恢复后回主话题", Status: store.StatusComplete,
		Action: &store.ActionIntent{Action: "parallel", Targets: []string{"codex"}, ThenNotify: "human"},
	}
	reply, err = st.CreateMessage(ctx, reply)
	if err != nil {
		t.Fatal(err)
	}
	eng.handlePostCompletionWithReturn(source.ID, speaker, reply, agents, "", false)
	if entries := eng.ListDeferredOutbox(ctx); len(entries) != 1 || entries[0].Kind != DeferredKindHandoff {
		t.Fatalf("expected one deferred parallel handoff, got %+v", entries)
	}
	eng.SetAgentReadinessResolver(nil)
	eng.FlushDeferredOutboxForAgent(ctx, "codex")
	select {
	case req := <-runReq:
		if req.Env["CLOWDER_TOPIC_ID"] != home.ID || req.Env["CLOWDER_GUEST"] != "" {
			t.Fatalf("parallel recovery lost home route or guest state: env=%v", req.Env)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for recovered parallel home-routed handoff")
	}
	eng.Wait()
}

func TestExhaustedHandoffWithoutHomeIsRejectedBeforeDeferral(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eng, st := setupTestEngine(t, func(_ context.Context, _ runtime.RunRequest, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "must not run"})
	})
	t.Cleanup(eng.stopDeferredOutboxTimers)
	eng.SetMainTopicResolver(func(string) string { return "" })
	source := mustTopic(t, st, store.Topic{Title: "无 lead 顺延来源"})
	eng.SetAgentReadinessResolver(func(_ context.Context, agents []store.Agent) []store.Agent {
		out := append([]store.Agent(nil), agents...)
		for i := range out {
			if out[i].ID == "codex" {
				out[i].QuotaExhausted = true
				out[i].QuotaExhaustedReason = "额度已耗尽"
			}
		}
		return out
	})
	speaker, err := st.GetAgent(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	agents, err := st.ListAgents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reply := store.Message{
		TopicID: source.ID, SenderType: store.SenderAgent, AgentID: speaker.ID,
		Content: "无主话题不应顺延", Status: store.StatusComplete,
		Action: &store.ActionIntent{Action: "handoff", Targets: []string{"codex"}},
	}
	eng.handlePostCompletionWithReturn(source.ID, speaker, reply, agents, "", false)
	if entries := eng.ListDeferredOutbox(ctx); len(entries) != 0 {
		t.Fatalf("unresolvable exhausted handoff must not enter deferred outbox: %+v", entries)
	}
	msgs, err := st.ListMessages(ctx, source.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, msg := range msgs {
		if msg.SenderType == store.SenderSystem && strings.Contains(msg.Content, "无法解析") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected observable rejection notice, messages=%+v", msgs)
	}
}

func TestMixedParallelHandoffThenNotifyOnlySameTopicTarget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eng, st := setupTestEngine(t, func(_ context.Context, _ runtime.RunRequest, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "queued"})
	})
	source := mustTopic(t, st, store.Topic{Title: "混合路由来源", LeadAgentID: "claude"})
	home := mustTopic(t, st, store.Topic{Title: "Codex 混合主话题", LeadAgentID: "codex"})
	eng.SetMainTopicResolver(func(agentID string) string {
		if agentID == "codex" {
			return home.ID
		}
		return ""
	})
	if _, err := st.SetTopicQueuePaused(ctx, source.ID, true, "test source pause"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetTopicQueuePaused(ctx, home.ID, true, "test home pause"); err != nil {
		t.Fatal(err)
	}
	speaker, err := st.GetAgent(ctx, "gemini")
	if err != nil {
		t.Fatal(err)
	}
	agents, err := st.ListAgents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reply := store.Message{
		TopicID: source.ID, SenderType: store.SenderAgent, AgentID: speaker.ID,
		Content: "混合并行", Status: store.StatusComplete,
		Action: &store.ActionIntent{
			Action: "parallel", Targets: []string{"claude", "codex"}, ThenNotify: "gemini",
		},
	}
	eng.handlePostCompletionWithReturn(source.ID, speaker, reply, agents, "", false)
	sourceQueue, err := st.GetTopicQueueState(ctx, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	homeQueue, err := st.GetTopicQueueState(ctx, home.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sourceQueue.Items) != 1 || len(homeQueue.Items) != 1 {
		t.Fatalf("expected one queued target per routed topic, source=%+v home=%+v", sourceQueue.Items, homeQueue.Items)
	}
	if sourceQueue.Items[0].ThenNotify != "gemini" {
		t.Fatalf("same-topic target must carry the sole coordinator return: %+v", sourceQueue.Items[0])
	}
	if homeQueue.Items[0].ThenNotify != "" {
		t.Fatalf("cross-topic target must not carry coordinator return: %+v", homeQueue.Items[0])
	}
}

func TestParallelGuestHandoffRetainsSingleThenNotify(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eng, st := setupTestEngine(t, func(_ context.Context, _ runtime.RunRequest, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "guest queued"})
	})
	eng.SetMainTopicResolver(func(string) string { return "" })
	source := mustTopic(t, st, store.Topic{Title: "guest 并行来源", LeadAgentID: "claude"})
	if _, err := st.SetTopicQueuePaused(ctx, source.ID, true, "test guest pause"); err != nil {
		t.Fatal(err)
	}
	eng.SetAgentReadinessResolver(func(_ context.Context, agents []store.Agent) []store.Agent {
		out := append([]store.Agent(nil), agents...)
		for i := range out {
			if out[i].ID == "gemini" {
				out[i].QuotaExhausted = true
				out[i].QuotaExhaustedReason = "额度已耗尽"
			}
		}
		return out
	})
	speaker, err := st.GetAgent(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	agents, err := st.ListAgents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reply := store.Message{
		TopicID: source.ID, SenderType: store.SenderAgent, AgentID: speaker.ID,
		Content: "guest 并行交接", Status: store.StatusComplete,
		Action: &store.ActionIntent{Action: "parallel", Targets: []string{"codex", "gemini"}, ThenNotify: "claude"},
	}
	eng.handlePostCompletionWithReturn(source.ID, speaker, reply, agents, "", false)
	queue, err := st.GetTopicQueueState(ctx, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(queue.Items) != 1 || queue.Items[0].PendingTargets[0] != "codex" || queue.Items[0].ThenNotify != "claude" || !queue.Items[0].HandoffGuest {
		t.Fatalf("guest target must retain the sole then return: %+v", queue.Items)
	}
	entries := eng.ListDeferredOutbox(ctx)
	if len(entries) != 1 || entries[0].TargetAgentID != "gemini" || entries[0].ThenNotify != "" {
		t.Fatalf("exhausted sibling must remain deferred without duplicate then: %+v", entries)
	}
}
