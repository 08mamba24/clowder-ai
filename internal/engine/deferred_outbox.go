package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/meow-club/clowder-ai-air/internal/applog"
	"github.com/meow-club/clowder-ai-air/internal/i18n"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

const (
	// DeferredOutboxSettingKey persists deliveries deferred while their target
	// member's quota is exhausted, so recovery survives restarts.
	DeferredOutboxSettingKey = "deferred_outbox"

	deferredOutboxManifestVer = 1
	deferredOutboxMaxAge      = 7 * 24 * time.Hour
	deferredOutboxRetryDelay  = 5 * time.Minute
)

type DeferredOutboxKind string

const (
	DeferredKindDM      DeferredOutboxKind = "dm"
	DeferredKindHandoff DeferredOutboxKind = "handoff"
	DeferredKindSpawn   DeferredOutboxKind = "spawn"
)

// DeferredOutboxEntry captures a DM / handoff / spawn delivery that was deferred
// because the target member is quota-exhausted, preserving enough metadata to
// auto-deliver once the member recovers.
type DeferredOutboxEntry struct {
	ID              string             `json:"id"`
	Kind            DeferredOutboxKind `json:"kind"`
	TargetAgentID   string             `json:"targetAgentId"`
	TargetAgentName string             `json:"targetAgentName,omitempty"`
	FromAgentID     string             `json:"fromAgentId,omitempty"`
	FromAgentName   string             `json:"fromAgentName,omitempty"`
	TopicID         string             `json:"topicId"`
	SourceTopicID   string             `json:"sourceTopicId,omitempty"`
	SourceTopicName string             `json:"sourceTopicName,omitempty"`
	SourceMessageID string             `json:"sourceMessageId,omitempty"`
	SenderName      string             `json:"senderName,omitempty"`
	StopEpoch       uint64             `json:"stopEpoch,omitempty"`
	Reason          string             `json:"reason,omitempty"`
	ResetAt         *time.Time         `json:"resetAt,omitempty"`
	NextAttemptAt   time.Time          `json:"nextAttemptAt"`
	CreatedAt       time.Time          `json:"createdAt"`

	// DM metadata
	DMContent    string `json:"dmContent,omitempty"`
	DMCrossTopic bool   `json:"dmCrossTopic,omitempty"`

	// Handoff metadata
	Mode              string                 `json:"mode,omitempty"`
	HandoffGoal       string                 `json:"handoffGoal,omitempty"`
	HandoffEffort     string                 `json:"handoffEffort,omitempty"`
	ThenNotify        string                 `json:"thenNotify,omitempty"`
	RoutingNote       string                 `json:"routingNote,omitempty"`
	HopDepth          int                    `json:"hopDepth,omitempty"`
	Dispatches        []store.ActionDispatch `json:"dispatches,omitempty"`
	TriggerSenderType store.SenderType       `json:"triggerSenderType,omitempty"`
	TriggerAgentID    string                 `json:"triggerAgentId,omitempty"`
}

type deferredOutboxManifest struct {
	Version int                   `json:"version"`
	Entries []DeferredOutboxEntry `json:"entries"`
}

type quotaDeferReceipt struct {
	Targets  []string
	ResetAt  *time.Time
	Note     string
	Schedule time.Time
}

func deferredOutboxNote(loc i18n.Locale, targetNames []string, resetAt *time.Time, now time.Time) string {
	labels := make([]string, 0, len(targetNames))
	for _, name := range targetNames {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if strings.HasPrefix(name, "@") {
			labels = append(labels, name)
		} else {
			labels = append(labels, "@"+name)
		}
	}
	targetText := strings.Join(labels, "、")
	if i18n.IsEnglish(loc) {
		if targetText == "" {
			targetText = "target"
		}
		if resetAt != nil && resetAt.After(now) {
			return fmt.Sprintf("Deferred %s; will auto-deliver after quota resets at %s", targetText, formatQuotaParkClock(*resetAt, now))
		}
		return fmt.Sprintf("Deferred %s; will auto-deliver after quota recovers", targetText)
	}
	if resetAt != nil && resetAt.After(now) {
		if targetText == "" {
			return fmt.Sprintf("已顺延，预计 %s 恢复后自动送达", formatQuotaParkClock(*resetAt, now))
		}
		return fmt.Sprintf("已顺延 %s，预计 %s 恢复后自动送达", targetText, formatQuotaParkClock(*resetAt, now))
	}
	if targetText == "" {
		return "已顺延，额度恢复后自动送达"
	}
	return fmt.Sprintf("已顺延 %s，额度恢复后自动送达", targetText)
}

func (e *Engine) quotaDeferralForAgents(loc i18n.Locale, agents []store.Agent, now time.Time) quotaDeferReceipt {
	var receipt quotaDeferReceipt
	if len(agents) == 0 {
		receipt.Schedule = now.Add(deferredOutboxRetryDelay)
		return receipt
	}
	var earliest *time.Time
	names := make([]string, 0, len(agents))
	for _, ag := range agents {
		names = append(names, ag.DisplayName)
		receipt.Targets = append(receipt.Targets, ag.ID)
		if ag.QuotaResetAt != nil && ag.QuotaResetAt.After(now) {
			cp := ag.QuotaResetAt.UTC()
			if earliest == nil || cp.Before(*earliest) {
				earliest = &cp
			}
		}
	}
	receipt.ResetAt = earliest
	if earliest != nil {
		receipt.Schedule = *earliest
	} else {
		receipt.Schedule = now.Add(deferredOutboxRetryDelay)
	}
	receipt.Note = deferredOutboxNote(loc, names, earliest, now)
	return receipt
}

func (e *Engine) currentTopicStopEpoch(topicID string) uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.slotCoord.topicStopEpoch[strings.TrimSpace(topicID)]
}

func (e *Engine) stopDeferredOutboxTimers() {
	e.deferredOutboxMu.Lock()
	for id, timer := range e.deferredOutboxTimers {
		if timer != nil {
			timer.Stop()
		}
		delete(e.deferredOutboxTimers, id)
	}
	e.deferredOutboxMu.Unlock()
}

func (e *Engine) loadDeferredOutboxLocked(ctx context.Context) ([]DeferredOutboxEntry, error) {
	raw, err := e.store.GetSetting(ctx, DeferredOutboxSettingKey)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var m deferredOutboxManifest
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, fmt.Errorf("decode deferred outbox: %w", err)
	}
	return m.Entries, nil
}

func (e *Engine) saveDeferredOutboxLocked(ctx context.Context, entries []DeferredOutboxEntry) error {
	if len(entries) == 0 {
		return e.store.DeleteSetting(ctx, DeferredOutboxSettingKey)
	}
	raw, err := json.Marshal(deferredOutboxManifest{Version: deferredOutboxManifestVer, Entries: entries})
	if err != nil {
		return err
	}
	return e.store.SetSetting(ctx, DeferredOutboxSettingKey, string(raw))
}

func (e *Engine) scheduleDeferredOutboxTimerLocked(entry DeferredOutboxEntry) {
	if e.deferredOutboxTimers == nil {
		e.deferredOutboxTimers = map[string]*time.Timer{}
	}
	if old := e.deferredOutboxTimers[entry.ID]; old != nil {
		old.Stop()
	}
	wait := time.Until(entry.NextAttemptAt)
	if wait < 0 {
		wait = 0
	}
	id := entry.ID
	e.deferredOutboxTimers[id] = time.AfterFunc(wait, func() {
		e.onDeferredOutboxDue(id)
	})
}

func (e *Engine) enqueueDeferredOutbox(ctx context.Context, entry DeferredOutboxEntry) (DeferredOutboxEntry, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	entry.TargetAgentID = strings.TrimSpace(entry.TargetAgentID)
	entry.TopicID = strings.TrimSpace(entry.TopicID)
	if entry.Kind == "" || entry.TargetAgentID == "" || entry.TopicID == "" {
		return DeferredOutboxEntry{}, nil
	}
	now := time.Now().UTC()
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = now
	}
	if entry.NextAttemptAt.IsZero() {
		if entry.ResetAt != nil && entry.ResetAt.After(now) {
			entry.NextAttemptAt = entry.ResetAt.UTC()
		} else {
			entry.NextAttemptAt = now.Add(deferredOutboxRetryDelay)
		}
	}
	if entry.ID == "" {
		entry.ID = "do_" + uuid.NewString()[:12]
	}
	e.deferredOutboxMu.Lock()
	entries, err := e.loadDeferredOutboxLocked(ctx)
	if err != nil {
		e.deferredOutboxMu.Unlock()
		return DeferredOutboxEntry{}, err
	}
	out := make([]DeferredOutboxEntry, 0, len(entries)+1)
	for _, existing := range entries {
		if existing.ID == entry.ID {
			continue
		}
		out = append(out, existing)
	}
	out = append(out, entry)
	if err := e.saveDeferredOutboxLocked(ctx, out); err != nil {
		e.deferredOutboxMu.Unlock()
		return DeferredOutboxEntry{}, err
	}
	e.scheduleDeferredOutboxTimerLocked(entry)
	e.deferredOutboxMu.Unlock()
	applog.Info("engine", "quota.defer",
		"kind", string(entry.Kind),
		"topic", applog.ShortID(entry.TopicID),
		"target", entry.TargetAgentID,
		"resetAt", entry.NextAttemptAt,
		"reason", entry.Reason,
	)
	return entry, nil
}

func (e *Engine) requeueDeferredOutbox(ctx context.Context, entry DeferredOutboxEntry, next time.Time) {
	entry.NextAttemptAt = next.UTC()
	_, _ = e.enqueueDeferredOutbox(ctx, entry)
}

func (e *Engine) removeDeferredOutbox(ctx context.Context, id string) {
	if ctx == nil {
		ctx = context.Background()
	}
	e.deferredOutboxMu.Lock()
	defer e.deferredOutboxMu.Unlock()
	if timer := e.deferredOutboxTimers[id]; timer != nil {
		timer.Stop()
		delete(e.deferredOutboxTimers, id)
	}
	entries, err := e.loadDeferredOutboxLocked(ctx)
	if err != nil {
		return
	}
	out := make([]DeferredOutboxEntry, 0, len(entries))
	for _, existing := range entries {
		if existing.ID != id {
			out = append(out, existing)
		}
	}
	_ = e.saveDeferredOutboxLocked(ctx, out)
}

func (e *Engine) takeDeferredOutbox(ctx context.Context, id string) (DeferredOutboxEntry, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	e.deferredOutboxMu.Lock()
	defer e.deferredOutboxMu.Unlock()
	if timer := e.deferredOutboxTimers[id]; timer != nil {
		timer.Stop()
		delete(e.deferredOutboxTimers, id)
	}
	entries, err := e.loadDeferredOutboxLocked(ctx)
	if err != nil {
		return DeferredOutboxEntry{}, false
	}
	var found DeferredOutboxEntry
	ok := false
	out := make([]DeferredOutboxEntry, 0, len(entries))
	for _, existing := range entries {
		if existing.ID == id {
			found = existing
			ok = true
			continue
		}
		out = append(out, existing)
	}
	if !ok {
		return DeferredOutboxEntry{}, false
	}
	_ = e.saveDeferredOutboxLocked(ctx, out)
	return found, true
}

func (e *Engine) purgeDeferredOutboxForTopic(ctx context.Context, topicID string) {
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
	e.deferredOutboxMu.Lock()
	entries, err := e.loadDeferredOutboxLocked(ctx)
	if err != nil {
		e.deferredOutboxMu.Unlock()
		return
	}
	kept := make([]DeferredOutboxEntry, 0, len(entries))
	removed := make([]DeferredOutboxEntry, 0)
	for _, entry := range entries {
		if entry.TopicID == topicID {
			removed = append(removed, entry)
			continue
		}
		kept = append(kept, entry)
	}
	if len(removed) == 0 {
		e.deferredOutboxMu.Unlock()
		return
	}
	if err := e.saveDeferredOutboxLocked(ctx, kept); err != nil {
		e.deferredOutboxMu.Unlock()
		applog.Warn("engine", "quota_outbox.purge_failed", "topic", applog.ShortID(topicID), "err", err)
		return
	}
	for _, entry := range removed {
		if timer := e.deferredOutboxTimers[entry.ID]; timer != nil {
			timer.Stop()
			delete(e.deferredOutboxTimers, entry.ID)
		}
	}
	e.deferredOutboxMu.Unlock()
	applog.Info("engine", "quota_outbox.purged", "topic", applog.ShortID(topicID), "count", len(removed), "reason", "topic stopped")
}

func (e *Engine) purgeDeferredStateForStoppedTopic(topicID string) {
	topicID = strings.TrimSpace(topicID)
	if e == nil || topicID == "" {
		return
	}
	ctx := context.Background()
	e.purgeDeferredOutboxForTopic(ctx, topicID)
	e.purgeQuotaParkedTurnsForTopic(ctx, topicID)
}

// ListDeferredOutbox returns the current deferred delivery queue snapshot.
func (e *Engine) ListDeferredOutbox(ctx context.Context) []DeferredOutboxEntry {
	if e == nil || e.store == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	e.deferredOutboxMu.Lock()
	entries, err := e.loadDeferredOutboxLocked(ctx)
	e.deferredOutboxMu.Unlock()
	if err != nil || len(entries) == 0 {
		return nil
	}
	out := append([]DeferredOutboxEntry(nil), entries...)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

// RecoverDeferredOutbox reloads persisted deferred deliveries after a restart
// and schedules each pending attempt (overdue entries run promptly).
func (e *Engine) RecoverDeferredOutbox(ctx context.Context) int {
	if e == nil || e.store == nil {
		return 0
	}
	if ctx == nil {
		ctx = context.Background()
	}
	e.deferredOutboxMu.Lock()
	entries, err := e.loadDeferredOutboxLocked(ctx)
	if err != nil {
		e.deferredOutboxMu.Unlock()
		applog.Warn("engine", "quota_outbox.recover_failed", "err", err)
		return 0
	}
	now := time.Now().UTC()
	kept := make([]DeferredOutboxEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.ID == "" || entry.TargetAgentID == "" || entry.TopicID == "" || entry.Kind == "" {
			continue
		}
		if !entry.CreatedAt.IsZero() && now.Sub(entry.CreatedAt) > deferredOutboxMaxAge {
			continue
		}
		if entry.NextAttemptAt.IsZero() {
			entry.NextAttemptAt = now
		}
		kept = append(kept, entry)
	}
	_ = e.saveDeferredOutboxLocked(ctx, kept)
	for _, entry := range kept {
		e.scheduleDeferredOutboxTimerLocked(entry)
	}
	e.deferredOutboxMu.Unlock()
	if len(kept) > 0 {
		applog.Info("engine", "quota_outbox.recovered", "entries", len(kept))
	}
	return len(kept)
}

func (e *Engine) onDeferredOutboxDue(id string) {
	e.processDeferredOutboxEntry(context.Background(), id, false)
}

// FlushDeferredOutboxForAgent attempts immediate delivery of any deferred
// deliveries targeting agentID (called after the member successfully finishes a turn).
func (e *Engine) FlushDeferredOutboxForAgent(ctx context.Context, agentID string) {
	if e == nil || strings.TrimSpace(agentID) == "" {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	entries := e.ListDeferredOutbox(ctx)
	for _, entry := range entries {
		if entry.TargetAgentID != strings.TrimSpace(agentID) {
			continue
		}
		e.processDeferredOutboxEntry(ctx, entry.ID, true)
	}
}

func (e *Engine) processDeferredOutboxEntry(ctx context.Context, id string, force bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	e.mu.Lock()
	stopping := e.handover.shuttingDown || e.handover.resetPending || e.handover.draining
	e.mu.Unlock()
	if stopping {
		return
	}
	// Peek first so still-exhausted entries can be rescheduled without churn.
	e.deferredOutboxMu.Lock()
	entries, err := e.loadDeferredOutboxLocked(ctx)
	e.deferredOutboxMu.Unlock()
	if err != nil {
		return
	}
	var current *DeferredOutboxEntry
	for i := range entries {
		if entries[i].ID == id {
			cp := entries[i]
			current = &cp
			break
		}
	}
	if current == nil {
		return
	}
	entry := *current

	e.mu.Lock()
	currentEpoch := e.slotCoord.topicStopEpoch[entry.TopicID]
	e.mu.Unlock()
	if entry.StopEpoch != currentEpoch {
		e.removeDeferredOutbox(ctx, id)
		applog.Info("engine", "quota_outbox.dropped", "id", id, "kind", string(entry.Kind), "topic", applog.ShortID(entry.TopicID), "target", entry.TargetAgentID, "reason", "topic stopped")
		return
	}
	tp, tpErr := e.store.GetTopic(ctx, entry.TopicID)
	if tpErr != nil || tp.Archived {
		e.removeDeferredOutbox(ctx, id)
		applog.Info("engine", "quota_outbox.dropped", "id", id, "kind", string(entry.Kind), "topic", applog.ShortID(entry.TopicID), "target", entry.TargetAgentID, "reason", "topic archived")
		return
	}
	ag, agErr := e.getResolvedAgent(ctx, entry.TargetAgentID)
	if agErr != nil || !ag.IsCallable() {
		e.removeDeferredOutbox(ctx, id)
		applog.Info("engine", "quota_outbox.dropped", "id", id, "kind", string(entry.Kind), "topic", applog.ShortID(entry.TopicID), "target", entry.TargetAgentID, "reason", "agent unavailable")
		return
	}
	now := time.Now().UTC()
	if !force && ag.QuotaExhausted {
		next := now.Add(deferredOutboxRetryDelay)
		if ag.QuotaResetAt != nil && ag.QuotaResetAt.After(now) {
			next = ag.QuotaResetAt.UTC()
		}
		if next.Before(now.Add(time.Second)) {
			next = now.Add(time.Minute)
		}
		entry.NextAttemptAt = next
		if ag.QuotaResetAt != nil && ag.QuotaResetAt.After(now) {
			cp := ag.QuotaResetAt.UTC()
			entry.ResetAt = &cp
		}
		e.deferredOutboxMu.Lock()
		all, lErr := e.loadDeferredOutboxLocked(ctx)
		if lErr == nil {
			for i := range all {
				if all[i].ID == entry.ID {
					all[i] = entry
				}
			}
			_ = e.saveDeferredOutboxLocked(ctx, all)
			e.scheduleDeferredOutboxTimerLocked(entry)
		}
		e.deferredOutboxMu.Unlock()
		applog.Info("engine", "quota_outbox.rescheduled", "id", id, "kind", string(entry.Kind), "target", entry.TargetAgentID, "nextAt", entry.NextAttemptAt)
		return
	}
	if force && ag.QuotaExhausted {
		// A successful turn proves the member just recovered; deliver now instead
		// of waiting for a possibly stale readiness cache to refresh.
		entry.ResetAt = nil
	}
	taken, ok := e.takeDeferredOutbox(ctx, id)
	if !ok {
		return
	}
	if err := e.deliverDeferredOutboxEntry(ctx, taken); err != nil {
		if errors.Is(err, ErrQueueFull) {
			next := time.Now().UTC().Add(time.Minute)
			e.requeueDeferredOutbox(ctx, taken, next)
			applog.Warn("engine", "quota_outbox.queue_full", "id", id, "kind", string(taken.Kind), "topic", applog.ShortID(taken.TopicID), "target", taken.TargetAgentID)
			if taken.Kind == DeferredKindDM {
				e.noteDMQueueFull(taken.TopicID, taken.TargetAgentID, taken.FromAgentName, taken.SourceMessageID)
			}
			return
		}
		if errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "shutting down") {
			e.requeueDeferredOutbox(ctx, taken, time.Now().UTC().Add(time.Minute))
			return
		}
		if taken.Kind == DeferredKindHandoff {
			e.reportDeliveryFailure(taken.TopicID, fmt.Sprintf("恢复交接 @%s 失败", taken.TargetAgentID), err, taken.FromAgentID)
		}
		applog.Warn("engine", "quota_outbox.deliver_failed", "id", id, "kind", string(taken.Kind), "topic", applog.ShortID(taken.TopicID), "target", taken.TargetAgentID, "err", err)
		return
	}
	applog.Info("engine", "quota_outbox.delivered", "id", id, "kind", string(taken.Kind), "topic", applog.ShortID(taken.TopicID), "target", taken.TargetAgentID)
}

func (e *Engine) deliverDeferredOutboxEntry(ctx context.Context, entry DeferredOutboxEntry) error {
	tp, err := e.store.GetTopic(ctx, entry.TopicID)
	if err != nil {
		return err
	}
	if tp.Archived {
		return nil
	}
	switch entry.Kind {
	case DeferredKindDM:
		dmMsg, err := e.store.GetMessage(ctx, entry.SourceMessageID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				// Fall back to constructing a lightweight trigger row from preserved metadata.
				dmMsg, err = e.store.CreateMessage(ctx, store.Message{
					TopicID:          entry.TopicID,
					Channel:          store.ChannelDM,
					SenderType:       store.SenderAgent,
					SenderName:       entry.FromAgentName,
					AgentID:          entry.FromAgentID,
					RecipientAgentID: entry.TargetAgentID,
					Content:          entry.DMContent,
					Status:           store.StatusComplete,
				})
				if err != nil {
					return err
				}
				e.broker.Publish(entry.TopicID, SSEEvent{Type: "message_created", Data: dmMsg})
			} else {
				return err
			}
		}
		fromAgent := store.Agent{ID: entry.FromAgentID, DisplayName: entry.FromAgentName}
		fromTopic := store.Topic{ID: entry.TopicID, Title: tp.Title}
		if entry.DMCrossTopic {
			fromTopic = store.Topic{ID: entry.SourceTopicID, Title: entry.SourceTopicName}
			if entry.SourceTopicID != "" {
				if ft, fErr := e.store.GetTopic(ctx, entry.SourceTopicID); fErr == nil {
					fromTopic = ft
				}
			}
		}
		steerText := formatPeerDMSteerText(e.resolvedLocale(ctx), fromAgent, fromTopic, dmMsg.Content, entry.DMCrossTopic)
		replyToTopicID := ""
		replyToTopicTitle := ""
		if entry.DMCrossTopic {
			replyToTopicID = fromTopic.ID
			replyToTopicTitle = fromTopic.Title
		}
		task := queuedTask{
			topicID:           entry.TopicID,
			agentID:           entry.TargetAgentID,
			trigger:           dmMsg,
			replyChannel:      store.ChannelDM,
			replyToAgentID:    entry.FromAgentID,
			replyToTopicID:    replyToTopicID,
			replyToTopicTitle: replyToTopicTitle,
		}
		_, err = e.dispatchPeerDMTask(task, steerText, dmMsg.ID)
		return err
	case DeferredKindHandoff:
		trigger, err := e.resolveDeferredTriggerMessage(ctx, entry)
		if err != nil {
			return err
		}
		mode := RoutingMode(entry.Mode)
		if mode != ModeIdeate {
			mode = ModeExecute
		}
		var dispatches []store.ActionDispatch
		if len(entry.Dispatches) > 0 {
			for _, d := range entry.Dispatches {
				if d.Target == entry.TargetAgentID {
					dispatches = []store.ActionDispatch{d}
					break
				}
			}
		}
		if len(dispatches) == 0 && (entry.HandoffGoal != "" || entry.HandoffEffort != "") {
			dispatches = []store.ActionDispatch{{Target: entry.TargetAgentID, Goal: entry.HandoffGoal, Effort: entry.HandoffEffort}}
		}
		var dispatch *store.ActionDispatch
		if len(dispatches) == 1 {
			dispatch = &dispatches[0]
		}
		return e.dispatchHandoffToTarget(
			entry.TopicID,
			entry.TargetAgentID,
			trigger,
			entry.HandoffGoal,
			entry.HandoffEffort,
			mode,
			entry.ThenNotify,
			dispatch,
			entry.RoutingNote,
			entry.HopDepth,
		)
	case DeferredKindSpawn:
		trigger, err := e.resolveDeferredTriggerMessage(ctx, entry)
		if err != nil {
			return err
		}
		mode := RoutingMode(entry.Mode)
		if mode != ModeIdeate {
			mode = ModeExecute
		}
		return e.dispatchTargets(entry.TopicID, []string{entry.TargetAgentID}, mode, trigger, false, "", entry.RoutingNote, entry.HopDepth, "")
	default:
		return fmt.Errorf("unknown deferred outbox kind %q", entry.Kind)
	}
}

func (e *Engine) resolveDeferredTriggerMessage(ctx context.Context, entry DeferredOutboxEntry) (store.Message, error) {
	if strings.TrimSpace(entry.SourceMessageID) != "" {
		if msg, err := e.store.GetMessage(ctx, entry.SourceMessageID); err == nil {
			if entry.TriggerSenderType != "" {
				msg.SenderType = entry.TriggerSenderType
			}
			if entry.TriggerAgentID != "" {
				msg.AgentID = entry.TriggerAgentID
			}
			return msg, nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return store.Message{}, err
		}
	}
	return store.Message{}, fmt.Errorf("deferred trigger message %q not found", entry.SourceMessageID)
}
