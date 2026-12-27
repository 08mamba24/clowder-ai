package engine

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/runtime"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func TestSameTopicDMHandoffWakesIdleSenderInPublic(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var claudePrompt, dmPrompt string
	var handoffErr error

	eng, st := setupEngineWithSelf(t, func(eng *Engine, runCtx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		switch req.AgentID {
		case "codex":
			mu.Lock()
			dmPrompt = req.Prompt
			mu.Unlock()
			_, err := eng.QueueHandoff(runCtx, QueueHandoffInput{
				TopicID: req.Env["CLOWDER_TOPIC_ID"], FromAgentID: "codex", Targets: []string{"claude"},
				Goal: "已查完接口差异，请汇总后向人类汇报",
			})
			mu.Lock()
			handoffErr = err
			mu.Unlock()
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "已完成排查：A 接口缺字段 x"})
		case "claude":
			mu.Lock()
			claudePrompt = req.Prompt
			mu.Unlock()
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "公屏汇总：Codex 已确认 A 接口缺字段 x"})
		default:
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "ok"})
		}
	})
	eng.SetCLIEnv("http://127.0.0.1:3030", "/bin/clowder", "")

	tp := mustTopicTitle(t, st, "同话题私聊交接回公屏")
	res, err := eng.SendPeerDM(context.Background(), PeerDMInput{
		TopicID: tp.ID, FromAgentID: "claude", ToAgentID: "codex", Content: "请帮忙排查一下 A 接口缺字段问题",
	})
	if err != nil || res.Delivered != "woken" {
		t.Fatalf("SendPeerDM: res=%+v err=%v", res, err)
	}
	eng.Wait()

	mu.Lock()
	gotErr, gotDMPrompt, gotClaudePrompt := handoffErr, dmPrompt, claudePrompt
	mu.Unlock()
	if gotErr != nil {
		t.Fatalf("expected same-topic DM QueueHandoff to succeed, got error: %v", gotErr)
	}
	if !strings.Contains(gotDMPrompt, "显式调用 `handoff") {
		t.Fatalf("expected same-topic DM prompt to explain explicit handoff option, got:\n%s", gotDMPrompt)
	}
	// The trigger is the materialized public agent row, so the trigger section carries the
	// public label + goal body. The DM sender still sees the private reply in its history.
	// Pin the label with its full-width parentheses: the topic title also contains "私聊交接".
	if !strings.Contains(gotClaudePrompt, "[明确交接目标] 已查完接口差异，请汇总后向人类汇报") ||
		!strings.Contains(gotClaudePrompt, "（交接）]\n已查完接口差异，请汇总后向人类汇报") ||
		strings.Contains(gotClaudePrompt, "（私聊交接）") ||
		strings.Contains(gotClaudePrompt, "[私聊回复说明]") ||
		!strings.Contains(gotClaudePrompt, "[当前身份]") ||
		!strings.Contains(gotClaudePrompt, "已完成排查：A 接口缺字段 x") {
		t.Fatalf("unexpected claude public prompt:\n%s", gotClaudePrompt)
	}

	var codexDM, claudePub *store.Message
	msgs := mustMessages(t, st, tp.ID)
	for i := range msgs {
		m := &msgs[i]
		if m.AgentID == "codex" && m.Channel == store.ChannelDM {
			codexDM = m
		}
		if m.AgentID == "claude" && m.Channel == store.ChannelPublic {
			claudePub = m
		}
	}
	if codexDM == nil || codexDM.Action == nil || codexDM.Action.Action != "handoff" {
		t.Fatalf("expected codex DM reply with persisted handoff action, got %+v", codexDM)
	}
	src := mustDMHandoffPublicSourceRow(t, msgs, "codex", "handoff", "已查完接口差异，请汇总后向人类汇报", []string{"claude"})
	if claudePub == nil || !strings.Contains(claudePub.Content, "公屏汇总") {
		t.Fatalf("expected claude to reply in public channel after DM handoff, msgs=%+v", msgs)
	}
	if codexDM.ID == src.ID {
		t.Fatalf("public source row must not be the DM reply itself: %+v", src)
	}
	if claudePub.TriggerMessageID != src.ID {
		t.Fatalf("claude public reply must be triggered by the public source row %s, got %q", src.ID, claudePub.TriggerMessageID)
	}
	for _, m := range msgs {
		if m.Channel == store.ChannelPublic && strings.Contains(m.Content, "已完成排查：A 接口缺字段 x") {
			t.Fatalf("DM reply body must stay out of the public timeline: %+v", m)
		}
	}
}

func TestSameTopicDMHandoffQueuesWhenSenderBusyWithoutDuplicateSteer(t *testing.T) {
	t.Parallel()
	claudeStarted, codexDone, releaseClaude := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var claudeTurns int
	var claudeSteers []string
	var eng *Engine

	eng, st := setupSteerTestEngine(t, func(runCtx context.Context, req runtime.RunRequest, steerCh <-chan string, emit func(runtime.Event)) {
		switch req.AgentID {
		case "claude":
			mu.Lock()
			claudeTurns++
			turn := claudeTurns
			mu.Unlock()
			if turn == 1 {
				close(claudeStarted)
				for {
					select {
					case s := <-steerCh:
						mu.Lock()
						claudeSteers = append(claudeSteers, s)
						mu.Unlock()
					case <-releaseClaude:
						emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "claude 第一轮公屏回复"})
						return
					case <-runCtx.Done():
						return
					}
				}
			}
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "claude 接棒公屏收尾"})
		case "codex":
			if _, err := eng.QueueHandoff(runCtx, QueueHandoffInput{
				TopicID: req.Env["CLOWDER_TOPIC_ID"], FromAgentID: "codex", Targets: []string{"claude"}, Goal: "请在我完成后接回公屏",
			}); err != nil {
				t.Errorf("QueueHandoff in same-topic DM: %v", err)
			}
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "codex 私聊活已干完"})
			close(codexDone)
		default:
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "ok"})
		}
	})
	eng.SetCLIEnv("http://127.0.0.1:3030", "/bin/clowder", "")

	tp := mustTopicTitle(t, st, "发起方忙碌时私聊交接排队")
	mustPost(t, eng, tp.ID, "@claude 先跑主线")
	<-claudeStarted

	if _, err := eng.SendPeerDM(context.Background(), PeerDMInput{
		TopicID: tp.ID, FromAgentID: "claude", ToAgentID: "codex", Content: "顺手补查一下配置",
	}); err != nil {
		t.Fatalf("SendPeerDM: %v", err)
	}
	<-codexDone
	time.Sleep(80 * time.Millisecond)
	close(releaseClaude)
	eng.Wait()

	mu.Lock()
	gotTurns, gotSteers := claudeTurns, append([]string(nil), claudeSteers...)
	mu.Unlock()
	if len(gotSteers) != 0 || gotTurns != 2 {
		t.Fatalf("expected 0 duplicate steers and 2 public turns, got steers=%v turns=%d", gotSteers, gotTurns)
	}

	foundSecondPublic := false
	for _, m := range mustMessages(t, st, tp.ID) {
		if m.AgentID == "claude" && m.Channel == store.ChannelPublic && strings.Contains(m.Content, "接棒公屏收尾") {
			foundSecondPublic = true
		}
	}
	if !foundSecondPublic {
		t.Fatalf("expected queued DM handoff to produce second public reply from claude")
	}
}

func TestSameTopicDMWithoutHandoffStaysQuietWhenSenderIdle(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var claudeRuns int
	eng, st := setupTestEngine(t, func(_ context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		if req.AgentID == "claude" {
			mu.Lock()
			claudeRuns++
			mu.Unlock()
		}
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "私聊简短回复：字段名叫 user_id"})
	})
	eng.SetCLIEnv("http://127.0.0.1:3030", "/bin/clowder", "")

	tp := mustTopicTitle(t, st, "普通私聊保持静默")
	if _, err := eng.SendPeerDM(context.Background(), PeerDMInput{
		TopicID: tp.ID, FromAgentID: "claude", ToAgentID: "codex", Content: "字段名是什么？",
	}); err != nil {
		t.Fatalf("SendPeerDM: %v", err)
	}
	eng.Wait()

	mu.Lock()
	gotClaudeRuns := claudeRuns
	mu.Unlock()
	if gotClaudeRuns != 0 {
		t.Fatalf("expected idle sender not to be woken by plain DM reply, got %d runs", gotClaudeRuns)
	}
	if gotTopic := mustGetTopic(t, st, tp.ID); gotTopic.Status != store.TopicIdle || gotTopic.UnreadCount != 0 {
		t.Fatalf("expected topic idle & 0 unread after plain DM, got status=%s unread=%d", gotTopic.Status, gotTopic.UnreadCount)
	}
	for _, m := range mustMessages(t, st, tp.ID) {
		if m.Channel != store.ChannelDM {
			t.Fatalf("expected all messages to remain in DM channel, got %+v", m)
		}
	}
}

func TestSameTopicDMHandoffToThirdAgentStillSteersBusySender(t *testing.T) {
	t.Parallel()
	claudeStarted, releaseClaude := make(chan struct{}), make(chan struct{})
	steeredCh := make(chan string, 1)
	var eng *Engine

	eng, st := setupSteerTestEngine(t, func(runCtx context.Context, req runtime.RunRequest, steerCh <-chan string, emit func(runtime.Event)) {
		switch req.AgentID {
		case "claude":
			close(claudeStarted)
			select {
			case s := <-steerCh:
				steeredCh <- s
			case <-time.After(3 * time.Second):
			case <-runCtx.Done():
				return
			}
			<-releaseClaude
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "claude 已收到通知"})
		case "codex":
			if _, err := eng.QueueHandoff(runCtx, QueueHandoffInput{
				TopicID: req.Env["CLOWDER_TOPIC_ID"], FromAgentID: "codex", Targets: []string{"gemini"}, Goal: "请接力跑前端验证",
			}); err != nil {
				t.Errorf("QueueHandoff to third agent: %v", err)
			}
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "codex 后端部分完成，已转交 gemini"})
		case "gemini":
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "gemini 公屏完成前端验证"})
		default:
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "ok"})
		}
	})
	eng.SetCLIEnv("http://127.0.0.1:3030", "/bin/clowder", "")

	tp := mustTopicTitle(t, st, "私聊交接给第三成员")
	mustPost(t, eng, tp.ID, "@claude 统筹推进")
	<-claudeStarted

	if _, err := eng.SendPeerDM(context.Background(), PeerDMInput{
		TopicID: tp.ID, FromAgentID: "claude", ToAgentID: "codex", Content: "检查完直接转给 gemini 验证",
	}); err != nil {
		t.Fatal(err)
	}

	if s := waitSignal(t, steeredCh, "timed out waiting for busy sender to receive DM reply steer"); !strings.Contains(s, "同伴私聊回复") || !strings.Contains(s, "已转交 gemini") {
		t.Fatalf("unexpected steer content to busy sender: %q", s)
	}
	close(releaseClaude)
	eng.Wait()

	foundGeminiPublic := false
	for _, m := range mustMessages(t, st, tp.ID) {
		if m.AgentID == "gemini" && m.Channel == store.ChannelPublic && m.Status == store.StatusComplete && strings.TrimSpace(m.Content) != "" {
			foundGeminiPublic = true
		}
	}
	if !foundGeminiPublic {
		t.Fatalf("expected gemini to be woken in public channel")
	}
}

func TestCrossTopicDMHandoffStillRejectedWithGuidance(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var gotErr error

	eng, st := setupEngineWithSelf(t, func(eng *Engine, runCtx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		if req.AgentID == "codex" {
			_, err := eng.QueueHandoff(runCtx, QueueHandoffInput{
				TopicID: req.Env["CLOWDER_TOPIC_ID"], FromAgentID: "codex", Targets: []string{"claude"}, Goal: "尝试跨话题触发公屏交接",
			})
			mu.Lock()
			gotErr = err
			mu.Unlock()
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "已通过私聊回复接口字段"})
			return
		}
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "ok"})
	})
	eng.SetCLIEnv("http://127.0.0.1:3030", "/bin/clowder", "")

	topicA := mustTopicTitle(t, st, "来源话题A")
	topicB := mustTopicTitle(t, st, "目标话题B")

	if _, err := eng.SendPeerDM(context.Background(), PeerDMInput{
		TopicID: topicB.ID, FromTopicID: topicA.ID, FromAgentID: "claude", ToAgentID: "codex", Content: "请问字段定好了吗？",
	}); err != nil {
		t.Fatalf("SendPeerDM cross-topic: %v", err)
	}
	eng.Wait()

	mu.Lock()
	errVal := gotErr
	mu.Unlock()
	if errVal == nil || !strings.Contains(errVal.Error(), "peer send --topic") || strings.Contains(errVal.Error(), "回到主对话") {
		t.Fatalf("unexpected cross-topic DM rejection error: %v", errVal)
	}
	for _, m := range mustMessages(t, st, topicB.ID) {
		if m.Channel != store.ChannelDM {
			t.Fatalf("cross-topic DM rejection must not pollute topic B public timeline, got %+v", m)
		}
	}
}

// mustDMHandoffPublicSourceRow returns the single public agent row that stands in for a
// same-topic DM handoff as the trigger of the target turns, asserting the invariants from
// .spec/dm-handoff-public-source.md §2: public channel, agent sender, complete, content is
// exactly the goal, and the original intent (action / targets / goal) is preserved.
func mustDMHandoffPublicSourceRow(t *testing.T, msgs []store.Message, fromAgentID, action, goal string, targets []string) store.Message {
	t.Helper()
	var rows []store.Message
	for _, m := range msgs {
		if m.Channel == store.ChannelPublic && m.SenderType == store.SenderAgent && m.AgentID == fromAgentID && m.Action != nil {
			rows = append(rows, m)
		}
	}
	if len(rows) != 1 {
		t.Fatalf("expected exactly one public handoff source row from %s, got %d: %+v", fromAgentID, len(rows), rows)
	}
	row := rows[0]
	if row.Action.Action != action || row.Content != goal || row.Action.Goal != goal ||
		strings.Join(row.Action.Targets, ",") != strings.Join(targets, ",") ||
		row.Status != store.StatusComplete || row.SenderName == "" {
		t.Fatalf("unexpected public handoff source row, want action=%s targets=%v goal=%q: %+v", action, targets, goal, row)
	}
	return row
}

func TestSameTopicDMParallelHandoffUsesPublicSourceRow(t *testing.T) {
	t.Parallel()
	const goal, dmBody = "前后端并行推进", "私聊正文：已分好工"
	var mu sync.Mutex
	prompts := map[string]string{}

	eng, st := setupEngineWithSelf(t, func(eng *Engine, runCtx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		mu.Lock()
		prompts[req.AgentID] = req.Prompt
		mu.Unlock()
		switch req.AgentID {
		case "codex":
			if _, err := eng.QueueHandoff(runCtx, QueueHandoffInput{
				TopicID: req.Env["CLOWDER_TOPIC_ID"], FromAgentID: "codex", Targets: []string{"claude", "gemini"}, Goal: goal,
				Parallel: true, ThenNotify: "human",
			}); err != nil {
				t.Errorf("QueueHandoff parallel in same-topic DM: %v", err)
			}
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: dmBody})
		case "gemini":
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "gemini：前端已推进"})
		default:
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "claude：后端已推进"})
		}
	})
	eng.SetCLIEnv("http://127.0.0.1:3030", "/bin/clowder", "")

	tp := mustTopicTitle(t, st, "私聊并行交接公屏触发源")
	if _, err := eng.SendPeerDM(context.Background(), PeerDMInput{
		TopicID: tp.ID, FromAgentID: "claude", ToAgentID: "codex", Content: "帮我分头推进前后端",
	}); err != nil {
		t.Fatalf("SendPeerDM: %v", err)
	}
	eng.Wait()

	msgs := mustMessages(t, st, tp.ID)
	src := mustDMHandoffPublicSourceRow(t, msgs, "codex", "parallel", goal, []string{"claude", "gemini"})
	if src.Action.ThenNotify != "human" {
		t.Fatalf("public source row must keep the original thenNotify, got %+v", src.Action)
	}
	for _, target := range []string{"claude", "gemini"} {
		var reply *store.Message
		for i := range msgs {
			if m := &msgs[i]; m.AgentID == target && m.Channel == store.ChannelPublic {
				reply = m
			}
		}
		if reply == nil || reply.Status != store.StatusComplete || reply.TriggerMessageID != src.ID {
			t.Fatalf("expected %s public reply triggered by the public source row %s, got %+v", target, src.ID, reply)
		}
	}

	mu.Lock()
	claudePrompt, geminiPrompt := prompts["claude"], prompts["gemini"]
	mu.Unlock()
	for name, got := range map[string]string{"claude": claudePrompt, "gemini": geminiPrompt} {
		if !strings.Contains(got, "（交接）]\n"+goal) || strings.Contains(got, "（私聊交接）") {
			t.Fatalf("unexpected %s prompt for parallel handoff from DM:\n%s", name, got)
		}
	}
	// A third-party target is not part of the DM thread: it only receives the goal.
	if strings.Contains(geminiPrompt, dmBody) || strings.Contains(geminiPrompt, "帮我分头推进前后端") {
		t.Fatalf("third-party target must not receive the private DM exchange:\n%s", geminiPrompt)
	}
	// The DM sender keeps its own private thread in history.
	if !strings.Contains(claudePrompt, dmBody) {
		t.Fatalf("DM sender should still see the private reply in its history:\n%s", claudePrompt)
	}
	for _, m := range msgs {
		if m.Channel == store.ChannelPublic && (strings.Contains(m.Content, dmBody) || strings.Contains(m.Content, "帮我分头推进前后端")) {
			t.Fatalf("private DM text leaked into the public timeline: %+v", m)
		}
	}
}

func TestSameTopicDMHandoffQueuedSourceIsPublicRow(t *testing.T) {
	t.Parallel()
	claudeStarted, releaseClaude := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var claudePrompts []string
	var steers []string
	var eng *Engine

	eng, st := setupSteerTestEngine(t, func(runCtx context.Context, req runtime.RunRequest, steerCh <-chan string, emit func(runtime.Event)) {
		switch req.AgentID {
		case "claude":
			mu.Lock()
			claudePrompts = append(claudePrompts, req.Prompt)
			turn := len(claudePrompts)
			mu.Unlock()
			if turn == 1 {
				close(claudeStarted)
				select {
				case s := <-steerCh:
					mu.Lock()
					steers = append(steers, s)
					mu.Unlock()
				case <-releaseClaude:
				case <-runCtx.Done():
					return
				}
			}
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "claude 公屏回复"})
		case "codex":
			if _, err := eng.QueueHandoff(runCtx, QueueHandoffInput{
				TopicID: req.Env["CLOWDER_TOPIC_ID"], FromAgentID: "codex", Targets: []string{"claude"}, Goal: "目标忙时排队后接棒",
			}); err != nil {
				t.Errorf("QueueHandoff in same-topic DM: %v", err)
			}
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "codex 私聊干完"})
		default:
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "ok"})
		}
	})

	tp := mustTopicTitle(t, st, "私聊交接排队源为公屏行")
	mustPost(t, eng, tp.ID, "@claude 先跑主线")
	<-claudeStarted
	if _, err := eng.SendPeerDM(context.Background(), PeerDMInput{
		TopicID: tp.ID, FromAgentID: "claude", ToAgentID: "codex", Content: "顺手查一下配置",
	}); err != nil {
		t.Fatalf("SendPeerDM: %v", err)
	}

	// claude is busy, so the handoff is persisted as a queue entry whose source must
	// already be the public row (queue.go then returns it as-is on materialization).
	ctx := context.Background()
	var entry store.QueueEntry
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		qs, err := st.GetTopicQueueState(ctx, tp.ID)
		if err != nil {
			t.Fatalf("GetTopicQueueState: %v", err)
		}
		if len(qs.Items) == 1 {
			entry = qs.Items[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for the DM handoff to be queued, items=%+v", qs.Items)
		}
	}
	if entry.SourceType != store.QueueSourceHandoff || strings.Join(entry.PendingTargets, ",") != "claude" || entry.SourceMessageID == "" {
		t.Fatalf("unexpected queued DM handoff entry: %+v", entry)
	}
	srcMsg, err := st.GetMessage(ctx, entry.SourceMessageID)
	if err != nil {
		t.Fatalf("GetMessage(source): %v", err)
	}
	src := mustDMHandoffPublicSourceRow(t, []store.Message{srcMsg}, "codex", "handoff", "目标忙时排队后接棒", []string{"claude"})
	materialized, err := eng.materializeQueueMessage(ctx, entry)
	if err != nil || materialized.ID != src.ID || materialized.Channel != store.ChannelPublic {
		t.Fatalf("materializeQueueMessage must return the public source row %s, got %+v err=%v", src.ID, materialized, err)
	}

	close(releaseClaude)
	eng.Wait()

	msgs := mustMessages(t, st, tp.ID)
	src = mustDMHandoffPublicSourceRow(t, msgs, "codex", "handoff", "目标忙时排队后接棒", []string{"claude"})
	mu.Lock()
	gotPrompts, gotSteers := append([]string(nil), claudePrompts...), append([]string(nil), steers...)
	mu.Unlock()
	if len(gotSteers) != 0 || len(gotPrompts) != 2 {
		t.Fatalf("expected 0 duplicate steers and 2 claude public turns, got steers=%v turns=%d", gotSteers, len(gotPrompts))
	}
	if !strings.Contains(gotPrompts[1], "（交接）]\n目标忙时排队后接棒") || strings.Contains(gotPrompts[1], "（私聊交接）") {
		t.Fatalf("unexpected queued-turn prompt:\n%s", gotPrompts[1])
	}
	var second *store.Message
	for i := range msgs {
		if m := &msgs[i]; m.AgentID == "claude" && m.Channel == store.ChannelPublic && m.TriggerMessageID == src.ID {
			second = m
		}
	}
	if second == nil || !strings.Contains(second.Content, "claude 公屏回复") {
		t.Fatalf("expected the queued handoff to wake claude from the public source row, msgs=%+v", msgs)
	}
}

func TestSameTopicDMMultiGoalHandoffSourceListsPerTargetGoals(t *testing.T) {
	t.Parallel()
	const dmBody = "私聊正文：已分好工"
	var mu sync.Mutex
	prompts := map[string]string{}
	codexTurns := 0

	eng, st := setupEngineWithSelf(t, func(eng *Engine, runCtx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		mu.Lock()
		prompts[req.AgentID] = req.Prompt
		mu.Unlock()
		switch req.AgentID {
		case "codex":
			mu.Lock()
			codexTurns++
			first := codexTurns == 1
			mu.Unlock()
			if first {
				// Two handoffs with different goals merge into one parallel dispatch whose
				// top-level goal is empty and whose per-target goals live in Dispatches.
				for _, in := range []QueueHandoffInput{
					{TopicID: req.Env["CLOWDER_TOPIC_ID"], FromAgentID: "codex", Targets: []string{"claude"}, Goal: "汇总后端", ThenNotify: "human"},
					{TopicID: req.Env["CLOWDER_TOPIC_ID"], FromAgentID: "codex", Targets: []string{"gemini"}, Goal: "验证前端"},
				} {
					if _, err := eng.QueueHandoff(runCtx, in); err != nil {
						t.Errorf("QueueHandoff in same-topic DM: %v", err)
					}
				}
			}
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: dmBody})
		case "gemini":
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "gemini：前端已验证"})
		default:
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "claude：后端已汇总"})
		}
	})
	eng.SetCLIEnv("http://127.0.0.1:3030", "/bin/clowder", "")

	tp := mustTopicTitle(t, st, "私聊多目标交接正文逐目标列出")
	if _, err := eng.SendPeerDM(context.Background(), PeerDMInput{
		TopicID: tp.ID, FromAgentID: "claude", ToAgentID: "codex", Content: "帮我分头推进",
	}); err != nil {
		t.Fatalf("SendPeerDM: %v", err)
	}
	eng.Wait()

	mu.Lock()
	gotCodexTurns := codexTurns
	mu.Unlock()
	if gotCodexTurns != 1 {
		t.Fatalf("expected codex to run exactly one DM turn, got %d", gotCodexTurns)
	}
	msgs := mustMessages(t, st, tp.ID)
	var src *store.Message
	for i := range msgs {
		if m := &msgs[i]; m.Channel == store.ChannelPublic && m.AgentID == "codex" && m.Action != nil {
			if src != nil {
				t.Fatalf("expected a single public source row from codex, got %+v and %+v", src, m)
			}
			src = m
		}
	}
	if src == nil || src.Action.Action != "parallel" || src.Action.Goal != "" || len(src.Action.Dispatches) != 2 {
		t.Fatalf("expected a parallel source row with per-target dispatches and no top-level goal, got %+v", src)
	}
	const wantContent = "Claude：汇总后端\nGemini：验证前端"
	if src.Content != wantContent {
		t.Fatalf("source row must list the per-target goals, want %q got %q", wantContent, src.Content)
	}
	for _, target := range []string{"claude", "gemini"} {
		var reply *store.Message
		for i := range msgs {
			if m := &msgs[i]; m.AgentID == target && m.Channel == store.ChannelPublic && m.TriggerMessageID == src.ID {
				reply = m
			}
		}
		if reply == nil || reply.Status != store.StatusComplete {
			t.Fatalf("expected %s public reply triggered by the source row %s, got %+v", target, src.ID, reply)
		}
	}

	mu.Lock()
	claudePrompt, geminiPrompt := prompts["claude"], prompts["gemini"]
	mu.Unlock()
	const wantTrigger = "（交接）]\n" + wantContent
	for name, got := range map[string]string{"claude": claudePrompt, "gemini": geminiPrompt} {
		if !strings.Contains(got, wantTrigger) || strings.Contains(got, "（私聊交接）") {
			t.Fatalf("unexpected %s prompt:\n%s", name, got)
		}
	}
	// The third-party target never sees the private DM exchange.
	if strings.Contains(geminiPrompt, dmBody) || strings.Contains(geminiPrompt, "帮我分头推进") {
		t.Fatalf("third-party target must not receive the private DM exchange:\n%s", geminiPrompt)
	}
	// Each target still receives its own goal, not the other one.
	if !strings.Contains(claudePrompt, "[明确交接目标] 汇总后端") || strings.Contains(claudePrompt, "[明确交接目标] 验证前端") ||
		!strings.Contains(geminiPrompt, "[明确交接目标] 验证前端") || strings.Contains(geminiPrompt, "[明确交接目标] 汇总后端") {
		t.Fatalf("per-target goals were not kept apart:\nclaude:\n%s\ngemini:\n%s", claudePrompt, geminiPrompt)
	}
	for _, m := range msgs {
		if m.Channel == store.ChannelPublic && strings.Contains(m.Content, dmBody) {
			t.Fatalf("DM reply body must stay out of the public timeline: %+v", m)
		}
	}
}

func TestIsSameTopicDMExplicitHandoffGuard(t *testing.T) {
	t.Parallel()
	handoff := &store.ActionIntent{Action: "handoff", Targets: []string{"claude"}}
	cases := []struct {
		name string
		msg  store.Message
		want bool
	}{
		{"same-topic DM handoff", store.Message{Channel: store.ChannelDM, Action: handoff}, true},
		{"same-topic DM parallel", store.Message{Channel: store.ChannelDM, Action: &store.ActionIntent{Action: "parallel", Targets: []string{"claude", "gemini"}}}, true},
		{"DM handoff without targets", store.Message{Channel: store.ChannelDM, Action: &store.ActionIntent{Action: "handoff"}}, false},
		{"DM reply without action", store.Message{Channel: store.ChannelDM}, false},
		{"DM reply with unrelated action", store.Message{Channel: store.ChannelDM, Action: &store.ActionIntent{Action: "emit", Targets: []string{"claude"}}}, false},
		{"cross-topic DM handoff", store.Message{Channel: store.ChannelDM, PeerTopicID: "topic-b", Action: handoff}, false},
		{"public handoff", store.Message{Channel: store.ChannelPublic, Action: handoff}, false},
	}
	for _, tc := range cases {
		if got := isSameTopicDMExplicitHandoff(tc.msg); got != tc.want {
			t.Errorf("%s: isSameTopicDMExplicitHandoff = %v, want %v", tc.name, got, tc.want)
		}
	}
}
