package engine

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/runtime"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func TestQuotaParkThresholdsAndNearResetRetry(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	cls := ClassifiedError{Kind: ErrorKindQuotaExhausted}

	for _, raw := range []string{
		"Individual quota reached. Resets in 1h.",
		"额度已耗尽，3小时后重置",
		"429 Your token-plan 1-month quota has been exhausted. The quota will reset at 01-18 16:00:00 UTC.",
	} {
		if got, ok := quotaNearResetRetryClass(cls, raw, now); ok {
			t.Fatalf("expected long reset window not to short-retry for %q, got %+v", raw, got)
		}
	}
	for _, raw := range []string{
		"Individual quota reached. Resets in 30s.",
		"额度已耗尽，30秒后重置",
		"额度已耗尽，1分钟后重置",
	} {
		got, ok := quotaNearResetRetryClass(cls, raw, now)
		if !ok || got.Kind != ErrorKindRateLimit || !got.Retryable {
			t.Fatalf("expected near reset window to short-retry for %q, got ok=%v %+v", raw, ok, got)
		}
	}

	eng, st := setupTestEngineWithAgents(t, func(context.Context, runtime.RunRequest, func(runtime.Event)) {},
		store.Agent{ID: "worker", Name: "worker", DisplayName: "Worker", Adapter: "mock", Available: true})
	tp := mustTopic(t, st, store.Topic{Title: "park-threshold"})
	tr := &turnRunner{
		e:        eng,
		agent:    store.Agent{ID: "worker", DisplayName: "Worker"},
		task:     queuedTask{topicID: tp.ID},
		channel:  store.ChannelPublic,
		finalCls: cls,
	}
	msg := &store.Message{ID: "interrupted-1"}

	tr.errText = "Individual quota reached. Resets in 1h."
	park, ok := tr.buildQuotaPark(msg)
	if !ok || park.TopicID != tp.ID || park.AgentID != "worker" || park.InterruptedMessageID != msg.ID {
		t.Fatalf("expected long-window quota to park, got ok=%v park=%+v", ok, park)
	}
	if !park.ResetAt.After(time.Now().Add(30 * time.Minute)) {
		t.Fatalf("expected parked resetAt roughly one hour ahead, got %v", park.ResetAt)
	}
	tr.errText = "Individual quota reached. Resets in 1m."
	if _, ok := tr.buildQuotaPark(msg); ok {
		t.Fatal("near reset window must keep short retry instead of parking")
	}
	tr.errText = "quota exceeded without reset time"
	if _, ok := tr.buildQuotaPark(msg); ok {
		t.Fatal("quota error without reset time must not park")
	}
	tr.errText = "Individual quota reached. Resets in 1h."
	tr.channel = store.ChannelDM
	if _, ok := tr.buildQuotaPark(msg); ok {
		t.Fatal("DM channel must not park")
	}
	tr.channel = store.ChannelPublic
	tr.task.parallel = &parallelGroup{}
	if _, ok := tr.buildQuotaPark(msg); ok {
		t.Fatal("parallel quota error must not park")
	}
}

func createInterruptedPublicMessage(t *testing.T, st *store.Store, topicID string) store.Message {
	t.Helper()
	msg, err := st.CreateMessage(context.Background(), store.Message{
		TopicID:    topicID,
		Channel:    store.ChannelPublic,
		SenderType: store.SenderAgent,
		SenderName: "Worker",
		AgentID:    "worker",
		Content:    "部分输出",
		Status:     store.StatusInterrupted,
		ErrorText:  "额度耗尽",
	})
	if err != nil {
		t.Fatal(err)
	}
	return msg
}

func TestQuotaParkedTurnResumesOnceAndRespectsCancellation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("resumes and does not duplicate", func(t *testing.T) {
		var calls atomic.Int32
		var mu sync.Mutex
		var lastPrompt string
		eng, st := setupTestEngineWithAgents(t, func(_ context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
			calls.Add(1)
			mu.Lock()
			lastPrompt = req.Prompt
			mu.Unlock()
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "续跑完成"})
			emit(runtime.Event{Kind: runtime.EventDone})
		}, store.Agent{ID: "worker", Name: "worker", DisplayName: "Worker", Adapter: "mock", Available: true})
		t.Cleanup(eng.stopQuotaParkTimers)
		eng.SetCLIEnv("http://127.0.0.1:19999", "clowder", "")

		tp := mustTopic(t, st, store.Topic{Title: "park-resume"})
		interrupted := createInterruptedPublicMessage(t, st, tp.ID)
		clock := time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)
		turn := QuotaParkedTurn{
			TopicID:              tp.ID,
			AgentID:              "worker",
			InterruptedMessageID: interrupted.ID,
			ResetAt:              clock,
			CreatedAt:            clock.Add(-time.Hour),
		}
		if err := eng.enqueueQuotaParkedTurn(ctx, turn); err != nil {
			t.Fatal(err)
		}
		turns, err := eng.loadQuotaParkedTurnsLocked(ctx)
		if err != nil || len(turns) != 1 {
			t.Fatalf("expected parked turn persisted, got %+v err=%v", turns, err)
		}

		eng.onQuotaParkedTurnDue(turn)
		waitUntil(t, 3*time.Second, func() bool { return calls.Load() == 1 }, "parked turn resume")
		eng.Wait()

		msgs := mustMessages(t, st, tp.ID)
		continuationCount := 0
		for _, m := range msgs {
			if m.SenderType == store.SenderSystem && strings.Contains(m.Content, "自动续接") {
				continuationCount++
			}
		}
		if continuationCount != 1 {
			t.Fatalf("expected one continuation system message, got %d in %+v", continuationCount, msgs)
		}
		mu.Lock()
		prompt := lastPrompt
		mu.Unlock()
		if !strings.Contains(prompt, "核对当前工作区") || !strings.Contains(prompt, "不要重复") {
			t.Fatalf("expected continuation prompt to guard against duplicate side effects, got:\n%s", prompt)
		}
		turns, err = eng.loadQuotaParkedTurnsLocked(ctx)
		if err != nil || len(turns) != 0 {
			t.Fatalf("expected parked turn cleared after resume, got %+v err=%v", turns, err)
		}

		eng.onQuotaParkedTurnDue(turn)
		eng.Wait()
		if got := calls.Load(); got != 1 {
			t.Fatalf("expected no duplicate resume, got %d calls", got)
		}
	})

	t.Run("superseded by newer public activity", func(t *testing.T) {
		var calls atomic.Int32
		eng, st := setupTestEngineWithAgents(t, func(context.Context, runtime.RunRequest, func(runtime.Event)) {
			calls.Add(1)
		}, store.Agent{ID: "worker", Name: "worker", DisplayName: "Worker", Adapter: "mock", Available: true})
		t.Cleanup(eng.stopQuotaParkTimers)

		tp := mustTopic(t, st, store.Topic{Title: "park-superseded"})
		interrupted := createInterruptedPublicMessage(t, st, tp.ID)
		if _, err := st.CreateMessage(ctx, store.Message{
			TopicID: tp.ID, Channel: store.ChannelPublic, SenderType: store.SenderUser,
			SenderName: "user", Content: "新消息", Status: store.StatusComplete,
		}); err != nil {
			t.Fatal(err)
		}
		turn := QuotaParkedTurn{
			TopicID: tp.ID, AgentID: "worker", InterruptedMessageID: interrupted.ID,
			ResetAt: time.Now().UTC().Add(time.Hour), CreatedAt: time.Now().UTC(),
		}
		if err := eng.enqueueQuotaParkedTurn(ctx, turn); err != nil {
			t.Fatal(err)
		}
		eng.onQuotaParkedTurnDue(turn)
		eng.Wait()
		if got := calls.Load(); got != 0 {
			t.Fatalf("superseded parked turn must not resume, got %d calls", got)
		}
		turns, err := eng.loadQuotaParkedTurnsLocked(ctx)
		if err != nil || len(turns) != 0 {
			t.Fatalf("expected superseded parked turn removed, got %+v err=%v", turns, err)
		}
		if msgs := mustMessages(t, st, tp.ID); len(msgs) != 2 {
			t.Fatalf("expected no continuation message for superseded park, got %+v", msgs)
		}
	})

	t.Run("topic stop epoch cancels", func(t *testing.T) {
		var calls atomic.Int32
		eng, st := setupTestEngineWithAgents(t, func(context.Context, runtime.RunRequest, func(runtime.Event)) {
			calls.Add(1)
		}, store.Agent{ID: "worker", Name: "worker", DisplayName: "Worker", Adapter: "mock", Available: true})
		t.Cleanup(eng.stopQuotaParkTimers)

		tp := mustTopic(t, st, store.Topic{Title: "park-stopped"})
		interrupted := createInterruptedPublicMessage(t, st, tp.ID)
		eng.mu.Lock()
		eng.slotCoord.topicStopEpoch[tp.ID] = 5
		eng.mu.Unlock()
		turn := QuotaParkedTurn{
			TopicID: tp.ID, AgentID: "worker", InterruptedMessageID: interrupted.ID,
			StopEpoch: 4, ResetAt: time.Now().UTC().Add(time.Hour), CreatedAt: time.Now().UTC(),
		}
		if err := eng.enqueueQuotaParkedTurn(ctx, turn); err != nil {
			t.Fatal(err)
		}
		eng.onQuotaParkedTurnDue(turn)
		eng.Wait()
		if got := calls.Load(); got != 0 {
			t.Fatalf("stopped topic parked turn must not resume, got %d calls", got)
		}
		turns, err := eng.loadQuotaParkedTurnsLocked(ctx)
		if err != nil || len(turns) != 0 {
			t.Fatalf("expected stopped parked turn removed, got %+v err=%v", turns, err)
		}
		if msgs := mustMessages(t, st, tp.ID); len(msgs) != 1 {
			t.Fatalf("expected no continuation message for stopped topic, got %+v", msgs)
		}
	})
}

func TestDeferredOutboxDeliversDMAfterRecoveryOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var calls atomic.Int32
	var mu sync.Mutex
	var prompt string
	eng, st := setupTestEngineWithAgents(t, func(_ context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		calls.Add(1)
		mu.Lock()
		prompt = req.Prompt
		mu.Unlock()
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "收到私聊"})
		emit(runtime.Event{Kind: runtime.EventDone})
	},
		store.Agent{ID: "sender", Name: "sender", DisplayName: "Sender", Adapter: "mock", Available: true},
		store.Agent{ID: "worker", Name: "worker", DisplayName: "Worker", Adapter: "mock", Available: true},
	)
	t.Cleanup(eng.stopDeferredOutboxTimers)
	eng.SetCLIEnv("http://127.0.0.1:19999", "clowder", "")

	var exhausted atomic.Bool
	exhausted.Store(true)
	resetAt := time.Now().UTC().Add(time.Hour)
	eng.SetAgentReadinessResolver(func(_ context.Context, agents []store.Agent) []store.Agent {
		out := append([]store.Agent(nil), agents...)
		if exhausted.Load() {
			for i := range out {
				if out[i].ID == "worker" {
					out[i].QuotaExhausted = true
					out[i].QuotaExhaustedReason = "额度已耗尽"
					cp := resetAt
					out[i].QuotaResetAt = &cp
				}
			}
		}
		return out
	})

	tp := mustTopic(t, st, store.Topic{Title: "deferred-dm"})
	res, err := eng.SendPeerDM(ctx, PeerDMInput{TopicID: tp.ID, FromAgentID: "sender", ToAgentID: "worker", Content: "请处理"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Delivered != "deferred" || !strings.Contains(res.Note, "顺延") {
		t.Fatalf("expected deferred receipt, got %+v", res)
	}
	if calls.Load() != 0 {
		t.Fatalf("exhausted target must not wake before recovery, got %d calls", calls.Load())
	}
	entries := eng.ListDeferredOutbox(ctx)
	if len(entries) != 1 || entries[0].Kind != DeferredKindDM || entries[0].TargetAgentID != "worker" || entries[0].DMContent != "请处理" {
		t.Fatalf("unexpected deferred entries: %+v", entries)
	}

	// A non-forced attempt while still exhausted keeps the entry queued.
	eng.processDeferredOutboxEntry(ctx, entries[0].ID, false)
	if got := len(eng.ListDeferredOutbox(ctx)); got != 1 {
		t.Fatalf("still-exhausted target must keep deferred entry, got %d", got)
	}
	if calls.Load() != 0 {
		t.Fatalf("still-exhausted target must not receive DM, got %d calls", calls.Load())
	}

	exhausted.Store(false)
	eng.FlushDeferredOutboxForAgent(ctx, "worker")
	waitUntil(t, 3*time.Second, func() bool { return calls.Load() == 1 && len(eng.ListDeferredOutbox(ctx)) == 0 }, "deferred DM delivery")
	eng.Wait()
	mu.Lock()
	gotPrompt := prompt
	mu.Unlock()
	if !strings.Contains(gotPrompt, "请处理") {
		t.Fatalf("expected deferred DM content delivered to target prompt, got:\n%s", gotPrompt)
	}

	eng.FlushDeferredOutboxForAgent(ctx, "worker")
	eng.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected deferred DM delivered once, got %d calls", got)
	}
}

func TestDeferredOutboxDropsEntryWhenTopicStopped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var calls atomic.Int32
	eng, st := setupTestEngineWithAgents(t, func(context.Context, runtime.RunRequest, func(runtime.Event)) {
		calls.Add(1)
	},
		store.Agent{ID: "sender", Name: "sender", DisplayName: "Sender", Adapter: "mock", Available: true},
		store.Agent{ID: "worker", Name: "worker", DisplayName: "Worker", Adapter: "mock", Available: true},
	)
	t.Cleanup(eng.stopDeferredOutboxTimers)
	eng.SetAgentReadinessResolver(func(_ context.Context, agents []store.Agent) []store.Agent {
		out := append([]store.Agent(nil), agents...)
		for i := range out {
			if out[i].ID == "worker" {
				out[i].QuotaExhausted = true
				out[i].QuotaExhaustedReason = "额度已耗尽"
			}
		}
		return out
	})
	tp := mustTopic(t, st, store.Topic{Title: "deferred-stopped"})
	if _, err := eng.SendPeerDM(ctx, PeerDMInput{TopicID: tp.ID, FromAgentID: "sender", ToAgentID: "worker", Content: "旧消息"}); err != nil {
		t.Fatal(err)
	}
	entries := eng.ListDeferredOutbox(ctx)
	if len(entries) != 1 {
		t.Fatalf("expected one deferred entry, got %+v", entries)
	}
	eng.mu.Lock()
	eng.slotCoord.topicStopEpoch[tp.ID]++
	eng.mu.Unlock()
	eng.SetAgentReadinessResolver(nil)
	eng.FlushDeferredOutboxForAgent(ctx, "worker")
	eng.Wait()
	if calls.Load() != 0 {
		t.Fatalf("stopped topic must not deliver deferred DM, got %d calls", calls.Load())
	}
	if got := len(eng.ListDeferredOutbox(ctx)); got != 0 {
		t.Fatalf("stopped topic deferred entry must be removed, got %d", got)
	}
}

func TestDMQueueFullHintMergesBurst(t *testing.T) {
	t.Parallel()
	eng, st := setupTestEngineWithAgents(t, func(context.Context, runtime.RunRequest, func(runtime.Event)) {})
	tp := mustTopic(t, st, store.Topic{Title: "dm-hint-merge"})
	eng.noteDMQueueFull(tp.ID, "worker", "Sender", "m1")
	eng.noteDMQueueFull(tp.ID, "worker", "Sender", "m2")
	eng.noteDMQueueFull(tp.ID, "other", "Sender", "m3")

	waitUntil(t, 2*time.Second, func() bool {
		msgs, _ := st.ListMessages(context.Background(), tp.ID, 0)
		for _, m := range msgs {
			if m.SenderType == store.SenderSystem && strings.Contains(m.Content, "队列已满") && strings.Contains(m.Content, "共 3 条") {
				return true
			}
		}
		return false
	}, "merged DM queue full system notice")

	msgs := mustMessages(t, st, tp.ID)
	noticeCount := 0
	for _, m := range msgs {
		if m.SenderType == store.SenderSystem && strings.Contains(m.Content, "队列已满") {
			noticeCount++
			if !strings.Contains(m.Content, "@worker×2") || !strings.Contains(m.Content, "@other×1") {
				t.Fatalf("unexpected merged DM queue notice: %q", m.Content)
			}
		}
	}
	if noticeCount != 1 {
		t.Fatalf("expected exactly one merged DM queue notice, got %d", noticeCount)
	}
}

func TestMixedParallelHandoffDoesNotWakeCoordinatorTwice(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var mu sync.Mutex
	claudeCalls := 0
	geminiCalls := 0
	var topicID string
	var exhausted atomic.Bool
	exhausted.Store(true)
	eng, st := setupEngineWithSelf(t, func(eng *Engine, _ context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		switch req.AgentID {
		case "claude":
			mu.Lock()
			claudeCalls++
			call := claudeCalls
			mu.Unlock()
			if call == 1 {
				if _, err := eng.QueueHandoff(ctx, QueueHandoffInput{
					TopicID: topicID, FromAgentID: "claude", Targets: []string{"codex", "gemini"},
					Goal: "各自核验", ThenNotify: "claude", Parallel: true,
				}); err != nil {
					t.Errorf("QueueHandoff mixed parallel failed: %v", err)
				}
			}
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "已收口"})
		case "codex":
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "codex ok"})
		case "gemini":
			mu.Lock()
			geminiCalls++
			mu.Unlock()
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "gemini ok"})
		}
	})
	t.Cleanup(eng.stopDeferredOutboxTimers)
	eng.SetAgentReadinessResolver(func(_ context.Context, agents []store.Agent) []store.Agent {
		out := append([]store.Agent(nil), agents...)
		if exhausted.Load() {
			for i := range out {
				if out[i].ID == "gemini" {
					out[i].QuotaExhausted = true
					out[i].QuotaExhaustedReason = "额度已耗尽"
				}
			}
		}
		return out
	})
	tp := mustTopic(t, st, store.Topic{Title: "mixed-parallel-then", LeadAgentID: "claude"})
	topicID = tp.ID

	mustPostWait(t, eng, tp.ID, "@claude 开始并行")
	waitUntil(t, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return claudeCalls == 2
	}, "coordinator wake after available target")
	eng.Wait()
	entries := eng.ListDeferredOutbox(ctx)
	if len(entries) != 1 || entries[0].TargetAgentID != "gemini" {
		t.Fatalf("expected deferred gemini entry, got %+v", entries)
	}
	if entries[0].ThenNotify != "" {
		t.Fatalf("mixed parallel deferred target must drop ThenNotify to avoid duplicate wake, got %q", entries[0].ThenNotify)
	}

	exhausted.Store(false)
	eng.FlushDeferredOutboxForAgent(ctx, "gemini")
	waitUntil(t, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return geminiCalls == 1 && len(eng.ListDeferredOutbox(ctx)) == 0
	}, "deferred gemini delivery")
	eng.Wait()
	mu.Lock()
	claudeFinal := claudeCalls
	mu.Unlock()
	if claudeFinal != 2 {
		t.Fatalf("coordinator must not be woken again by deferred target, got %d calls", claudeFinal)
	}
}

func TestTopicStopPurgesDeferredOutboxAndParkedTurnsImmediately(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	eng, st := setupTestEngineWithAgents(t, func(context.Context, runtime.RunRequest, func(runtime.Event)) {},
		store.Agent{ID: "sender", Name: "sender", DisplayName: "Sender", Adapter: "mock", Available: true},
		store.Agent{ID: "worker", Name: "worker", DisplayName: "Worker", Adapter: "mock", Available: true},
	)
	t.Cleanup(eng.stopDeferredOutboxTimers)
	t.Cleanup(eng.stopQuotaParkTimers)
	eng.SetAgentReadinessResolver(func(_ context.Context, agents []store.Agent) []store.Agent {
		out := append([]store.Agent(nil), agents...)
		for i := range out {
			if out[i].ID == "worker" {
				out[i].QuotaExhausted = true
				out[i].QuotaExhaustedReason = "额度已耗尽"
			}
		}
		return out
	})

	seedTopicState := func(title string) store.Topic {
		tp := mustTopic(t, st, store.Topic{Title: title})
		if _, err := eng.SendPeerDM(ctx, PeerDMInput{TopicID: tp.ID, FromAgentID: "sender", ToAgentID: "worker", Content: "顺延消息 " + title}); err != nil {
			t.Fatal(err)
		}
		interrupted := createInterruptedPublicMessage(t, st, tp.ID)
		turn := QuotaParkedTurn{
			TopicID:              tp.ID,
			AgentID:              "worker",
			InterruptedMessageID: interrupted.ID,
			ResetAt:              time.Now().UTC().Add(21 * 24 * time.Hour),
			CreatedAt:            time.Now().UTC(),
		}
		if err := eng.enqueueQuotaParkedTurn(ctx, turn); err != nil {
			t.Fatal(err)
		}
		return tp
	}

	stopped := seedTopicState("stop-purge")
	archived := seedTopicState("archive-purge")
	if got := len(eng.ListDeferredOutbox(ctx)); got != 2 {
		t.Fatalf("expected two deferred entries before stop, got %d", got)
	}

	eng.Cancel(stopped.ID, "")
	if got := len(eng.ListDeferredOutbox(ctx)); got != 1 || eng.ListDeferredOutbox(ctx)[0].TopicID != archived.ID {
		t.Fatalf("Cancel must purge only stopped topic deferred entries, got %+v", eng.ListDeferredOutbox(ctx))
	}
	turns, err := eng.loadQuotaParkedTurnsLocked(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 || turns[0].TopicID != archived.ID {
		t.Fatalf("Cancel must purge only stopped topic parked turns, got %+v", turns)
	}

	if _, err := eng.ArchiveTopic(ctx, archived.ID); err != nil {
		t.Fatal(err)
	}
	if got := len(eng.ListDeferredOutbox(ctx)); got != 0 {
		t.Fatalf("ArchiveTopic must purge deferred entries immediately, got %+v", eng.ListDeferredOutbox(ctx))
	}
	turns, err = eng.loadQuotaParkedTurnsLocked(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 0 {
		t.Fatalf("ArchiveTopic must purge parked turns immediately, got %+v", turns)
	}
}

func TestDMQueueFullHintUsesMemberDisplayName(t *testing.T) {
	t.Parallel()
	eng, st := setupTestEngineWithAgents(t, func(context.Context, runtime.RunRequest, func(runtime.Event)) {},
		store.Agent{ID: "worker", Name: "worker", DisplayName: "墨橘", Adapter: "mock", Available: true},
	)
	tp := mustTopic(t, st, store.Topic{Title: "dm-hint-display-name"})
	eng.noteDMQueueFull(tp.ID, "worker", "Sender", "m1")
	waitUntil(t, 2*time.Second, func() bool {
		msgs, _ := st.ListMessages(context.Background(), tp.ID, 0)
		for _, m := range msgs {
			if m.SenderType == store.SenderSystem && strings.Contains(m.Content, "@墨橘×1") {
				return true
			}
		}
		return false
	}, "DM queue full notice uses display name")
}
