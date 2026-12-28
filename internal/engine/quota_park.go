package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/applog"
	"github.com/meow-club/clowder-ai-air/internal/i18n"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

const (
	// QuotaParkedTurnsSettingKey persists turns parked after a long-window quota
	// exhaustion so they survive process restarts and resume once the window resets.
	QuotaParkedTurnsSettingKey = "quota_parked_turns"

	quotaParkNearResetWindow = 2 * time.Minute
	quotaParkedManifestVer   = 1
	quotaParkMaxAge          = 24 * time.Hour
)

// QuotaParkedTurn records a public turn that stopped on a long-window quota
// exhaustion and should automatically resume at ResetAt.
type QuotaParkedTurn struct {
	TopicID              string    `json:"topicId"`
	AgentID              string    `json:"agentId"`
	InterruptedMessageID string    `json:"interruptedMessageId,omitempty"`
	ReturnToAgentID      string    `json:"returnToAgentId,omitempty"`
	HopDepth             int       `json:"hopDepth,omitempty"`
	StopEpoch            uint64    `json:"stopEpoch,omitempty"`
	ResetAt              time.Time `json:"resetAt"`
	CreatedAt            time.Time `json:"createdAt"`
}

type quotaParkedManifest struct {
	Version int               `json:"version"`
	Turns   []QuotaParkedTurn `json:"turns"`
}

func quotaParkedKey(turn QuotaParkedTurn) slotKey {
	return slotKey{topicID: turn.TopicID, agentID: turn.AgentID}
}

func formatQuotaParkClock(resetAt, now time.Time) string {
	localNow := now.Local()
	localReset := resetAt.Local()
	if localReset.Year() == localNow.Year() && localReset.YearDay() == localNow.YearDay() {
		return localReset.Format("15:04")
	}
	return localReset.Format("01-02 15:04")
}

func quotaParkedNotice(loc i18n.Locale, resetAt, now time.Time) string {
	clock := formatQuotaParkClock(resetAt, now)
	return i18n.Pick(
		loc,
		fmt.Sprintf("额度耗尽，已顺延至 %s 自动续跑", clock),
		fmt.Sprintf("Quota exhausted; parked and will auto-resume at %s", clock),
	)
}

func quotaParkedRoutingNote(loc i18n.Locale) string {
	return i18n.Pick(loc, "额度恢复自动续接", "Auto-resumed after quota reset")
}

func quotaParkedContinuationContent(loc i18n.Locale, agentDisplayName string, resetAt, now time.Time) string {
	name := strings.TrimSpace(agentDisplayName)
	if name == "" {
		name = "Agent"
	}
	clock := formatQuotaParkClock(resetAt, now)
	return i18n.Pick(
		loc,
		fmt.Sprintf(
			"额度已恢复（原定 %s），自动续接 @%s 因额度耗尽中断的回合：请先核对当前工作区文件、历史消息与已产生结果，不要重复执行已完成或带副作用的操作（如提交、删除、发版），直接从断点继续完成剩余工作；若已完成请简短汇报。",
			clock, name,
		),
		fmt.Sprintf(
			"Quota restored (scheduled %s); automatically resuming @%s's turn interrupted by quota exhaustion. First check the current workspace files, conversation history, and existing outputs. Do not repeat completed or side-effectful operations (such as commits, deletions, or releases). Continue directly from where you left off, or report briefly if the work is already complete.",
			clock, name,
		),
	)
}

func (e *Engine) stopQuotaParkTimers() {
	e.quotaParkMu.Lock()
	for k, timer := range e.quotaParkTimers {
		if timer != nil {
			timer.Stop()
		}
		delete(e.quotaParkTimers, k)
	}
	e.quotaParkMu.Unlock()
}

func (e *Engine) loadQuotaParkedTurnsLocked(ctx context.Context) ([]QuotaParkedTurn, error) {
	raw, err := e.store.GetSetting(ctx, QuotaParkedTurnsSettingKey)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var m quotaParkedManifest
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, fmt.Errorf("decode quota parked turns: %w", err)
	}
	return m.Turns, nil
}

func (e *Engine) saveQuotaParkedTurnsLocked(ctx context.Context, turns []QuotaParkedTurn) error {
	if len(turns) == 0 {
		return e.store.DeleteSetting(ctx, QuotaParkedTurnsSettingKey)
	}
	raw, err := json.Marshal(quotaParkedManifest{Version: quotaParkedManifestVer, Turns: turns})
	if err != nil {
		return err
	}
	return e.store.SetSetting(ctx, QuotaParkedTurnsSettingKey, string(raw))
}

func (e *Engine) scheduleQuotaParkTimerLocked(turn QuotaParkedTurn) {
	if e.quotaParkTimers == nil {
		e.quotaParkTimers = map[slotKey]*time.Timer{}
	}
	key := quotaParkedKey(turn)
	if old := e.quotaParkTimers[key]; old != nil {
		old.Stop()
	}
	wait := time.Until(turn.ResetAt)
	if wait < 0 {
		wait = 0
	}
	rec := turn
	e.quotaParkTimers[key] = time.AfterFunc(wait, func() {
		e.onQuotaParkedTurnDue(rec)
	})
}

func (e *Engine) enqueueQuotaParkedTurn(ctx context.Context, turn QuotaParkedTurn) error {
	if ctx == nil {
		ctx = context.Background()
	}
	turn.TopicID = strings.TrimSpace(turn.TopicID)
	turn.AgentID = strings.TrimSpace(turn.AgentID)
	if turn.TopicID == "" || turn.AgentID == "" || turn.ResetAt.IsZero() {
		return nil
	}
	e.quotaParkMu.Lock()
	defer e.quotaParkMu.Unlock()
	turns, err := e.loadQuotaParkedTurnsLocked(ctx)
	if err != nil {
		return err
	}
	key := quotaParkedKey(turn)
	out := make([]QuotaParkedTurn, 0, len(turns)+1)
	for _, existing := range turns {
		if quotaParkedKey(existing) == key {
			continue
		}
		out = append(out, existing)
	}
	out = append(out, turn)
	if err := e.saveQuotaParkedTurnsLocked(ctx, out); err != nil {
		return err
	}
	e.scheduleQuotaParkTimerLocked(turn)
	return nil
}

func (e *Engine) removeQuotaParkedTurn(ctx context.Context, key slotKey) {
	if ctx == nil {
		ctx = context.Background()
	}
	e.quotaParkMu.Lock()
	defer e.quotaParkMu.Unlock()
	if timer := e.quotaParkTimers[key]; timer != nil {
		timer.Stop()
		delete(e.quotaParkTimers, key)
	}
	turns, err := e.loadQuotaParkedTurnsLocked(ctx)
	if err != nil {
		return
	}
	out := make([]QuotaParkedTurn, 0, len(turns))
	for _, existing := range turns {
		if quotaParkedKey(existing) != key {
			out = append(out, existing)
		}
	}
	_ = e.saveQuotaParkedTurnsLocked(ctx, out)
}

func (e *Engine) purgeQuotaParkedTurnsForTopic(ctx context.Context, topicID string) {
	if e == nil || e.store == nil {
		return
	}
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	e.quotaParkMu.Lock()
	turns, err := e.loadQuotaParkedTurnsLocked(ctx)
	if err != nil {
		e.quotaParkMu.Unlock()
		return
	}
	kept := make([]QuotaParkedTurn, 0, len(turns))
	removed := make([]QuotaParkedTurn, 0)
	for _, turn := range turns {
		if turn.TopicID == topicID {
			removed = append(removed, turn)
			continue
		}
		kept = append(kept, turn)
	}
	if len(removed) == 0 {
		e.quotaParkMu.Unlock()
		return
	}
	if err := e.saveQuotaParkedTurnsLocked(ctx, kept); err != nil {
		e.quotaParkMu.Unlock()
		applog.Warn("engine", "quota_park.purge_failed", "topic", applog.ShortID(topicID), "err", err)
		return
	}
	for _, turn := range removed {
		key := quotaParkedKey(turn)
		if timer := e.quotaParkTimers[key]; timer != nil {
			timer.Stop()
			delete(e.quotaParkTimers, key)
		}
	}
	e.quotaParkMu.Unlock()
	applog.Info("engine", "quota_park.purged", "topic", applog.ShortID(topicID), "count", len(removed), "reason", "topic stopped")
}

// RecoverQuotaParkedTurns reloads persisted parked turns after a restart and
// schedules each to resume at its reset time (overdue entries resume promptly).
func (e *Engine) RecoverQuotaParkedTurns(ctx context.Context) int {
	if ctx == nil {
		ctx = context.Background()
	}
	e.quotaParkMu.Lock()
	turns, err := e.loadQuotaParkedTurnsLocked(ctx)
	if err != nil {
		e.quotaParkMu.Unlock()
		applog.Warn("engine", "quota_park.recover_failed", "err", err)
		return 0
	}
	now := time.Now().UTC()
	kept := make([]QuotaParkedTurn, 0, len(turns))
	for _, turn := range turns {
		if turn.TopicID == "" || turn.AgentID == "" || turn.ResetAt.IsZero() {
			continue
		}
		if now.Sub(turn.ResetAt) > quotaParkMaxAge {
			continue
		}
		kept = append(kept, turn)
	}
	_ = e.saveQuotaParkedTurnsLocked(ctx, kept)
	for _, turn := range kept {
		e.scheduleQuotaParkTimerLocked(turn)
	}
	e.quotaParkMu.Unlock()
	if len(kept) > 0 {
		applog.Info("engine", "quota_park.recovered", "turns", len(kept))
	}
	return len(kept)
}

func (e *Engine) onQuotaParkedTurnDue(turn QuotaParkedTurn) {
	ctx := context.Background()
	e.mu.Lock()
	stopping := e.handover.shuttingDown || e.handover.resetPending
	e.mu.Unlock()
	if stopping {
		return
	}
	key := quotaParkedKey(turn)
	e.quotaParkMu.Lock()
	turns, err := e.loadQuotaParkedTurnsLocked(ctx)
	if err != nil {
		e.quotaParkMu.Unlock()
		return
	}
	found := false
	for _, existing := range turns {
		if quotaParkedKey(existing) == key && existing.ResetAt.Equal(turn.ResetAt) {
			found = true
			break
		}
	}
	if !found {
		if timer := e.quotaParkTimers[key]; timer != nil {
			timer.Stop()
			delete(e.quotaParkTimers, key)
		}
		e.quotaParkMu.Unlock()
		return
	}
	delete(e.quotaParkTimers, key)
	e.quotaParkMu.Unlock()
	e.resumeQuotaParkedTurn(ctx, turn)
}

func (e *Engine) resumeQuotaParkedTurn(ctx context.Context, turn QuotaParkedTurn) {
	key := quotaParkedKey(turn)
	e.mu.Lock()
	stopping := e.handover.shuttingDown || e.handover.resetPending
	currentEpoch := e.slotCoord.topicStopEpoch[turn.TopicID]
	e.mu.Unlock()
	if stopping {
		return
	}
	if turn.StopEpoch != currentEpoch {
		e.removeQuotaParkedTurn(ctx, key)
		applog.Info("engine", "quota_park.skipped", "topic", applog.ShortID(turn.TopicID), "agent", turn.AgentID, "reason", "topic stopped")
		return
	}
	tp, err := e.store.GetTopic(ctx, turn.TopicID)
	if err != nil || tp.Archived {
		e.removeQuotaParkedTurn(ctx, key)
		return
	}
	ag, err := e.getResolvedAgent(ctx, turn.AgentID)
	if err != nil || !ag.IsCallable() {
		e.removeQuotaParkedTurn(ctx, key)
		applog.Info("engine", "quota_park.skipped", "topic", applog.ShortID(turn.TopicID), "agent", turn.AgentID, "reason", "agent unavailable")
		return
	}
	now := time.Now().UTC()
	if ag.QuotaExhausted {
		nextAt := turn.ResetAt
		if ag.QuotaResetAt != nil && ag.QuotaResetAt.After(now) {
			nextAt = ag.QuotaResetAt.UTC()
		} else if !nextAt.After(now.Add(time.Minute)) {
			nextAt = now.Add(2 * time.Minute)
		}
		if nextAt.After(now) {
			rescheduled := turn
			rescheduled.ResetAt = nextAt
			_ = e.enqueueQuotaParkedTurn(ctx, rescheduled)
			applog.Info("engine", "quota_park.rescheduled", "topic", applog.ShortID(turn.TopicID), "agent", turn.AgentID, "resetAt", nextAt)
		}
		return
	}
	if e.hasSlotBusyOrQueued(turn.TopicID, turn.AgentID) {
		e.removeQuotaParkedTurn(ctx, key)
		applog.Info("engine", "quota_park.skipped", "topic", applog.ShortID(turn.TopicID), "agent", turn.AgentID, "reason", "slot busy")
		return
	}
	if pending, qErr := e.hasPendingQueueTarget(ctx, turn.TopicID, turn.AgentID); qErr != nil || pending {
		e.removeQuotaParkedTurn(ctx, key)
		return
	}
	if !e.quotaParkStillRelevant(ctx, turn) {
		e.removeQuotaParkedTurn(ctx, key)
		applog.Info("engine", "quota_park.skipped", "topic", applog.ShortID(turn.TopicID), "agent", turn.AgentID, "reason", "superseded")
		return
	}

	e.removeQuotaParkedTurn(ctx, key)
	loc := e.resolvedLocale(ctx)
	routingNote := quotaParkedRoutingNote(loc)
	sysMsg, err := e.store.CreateMessage(ctx, store.Message{
		TopicID:     turn.TopicID,
		Channel:     store.ChannelPublic,
		SenderType:  store.SenderSystem,
		SenderName:  i18n.Pick(loc, "系统", "System"),
		Content:     quotaParkedContinuationContent(loc, ag.DisplayName, turn.ResetAt, now),
		RoutingNote: routingNote,
		Status:      store.StatusComplete,
		HopDepth:    turn.HopDepth,
	})
	if err != nil {
		applog.Warn("engine", "quota_park.resume_msg_failed", "topic", applog.ShortID(turn.TopicID), "agent", turn.AgentID, "err", err)
		return
	}
	e.broker.Publish(turn.TopicID, SSEEvent{Type: "message_created", Data: sysMsg})
	e.updateTopicStatus(
		turn.TopicID,
		store.TopicWorking,
		i18n.Pick(
			loc,
			fmt.Sprintf("%s 额度恢复后自动续接中", ag.DisplayName),
			fmt.Sprintf("%s auto-resuming after quota reset", ag.DisplayName),
		),
	)
	if err := e.enqueue(queuedTask{
		topicID:            turn.TopicID,
		agentID:            turn.AgentID,
		trigger:            sysMsg,
		returnToAgentID:    turn.ReturnToAgentID,
		routingNote:        routingNote,
		hopDepth:           turn.HopDepth,
		resumedSourceMsgID: turn.InterruptedMessageID,
	}); err != nil {
		applog.Warn("engine", "quota_park.enqueue_failed", "topic", applog.ShortID(turn.TopicID), "agent", turn.AgentID, "err", err)
		return
	}
	applog.Info("engine", "quota_park.resumed", "topic", applog.ShortID(turn.TopicID), "agent", turn.AgentID, "resetAt", turn.ResetAt)
}

func (e *Engine) quotaParkStillRelevant(ctx context.Context, turn QuotaParkedTurn) bool {
	msgs, err := e.store.ListMessages(ctx, turn.TopicID, 0)
	if err != nil {
		return false
	}
	var parkedSeq int64
	found := turn.InterruptedMessageID == ""
	for _, m := range msgs {
		if turn.InterruptedMessageID != "" && m.ID == turn.InterruptedMessageID {
			parkedSeq = m.Seq
			found = true
			break
		}
	}
	if !found {
		return false
	}
	for _, m := range msgs {
		if turn.InterruptedMessageID != "" && m.Seq <= parkedSeq {
			continue
		}
		if m.Channel != store.ChannelPublic {
			continue
		}
		if m.SenderType == store.SenderSystem || m.SenderType == store.SenderEvent {
			continue
		}
		// Any newer user/schedule/agent activity supersedes the parked turn.
		if slices.Contains([]store.SenderType{store.SenderUser, store.SenderSchedule, store.SenderAgent}, m.SenderType) {
			return false
		}
	}
	return true
}
