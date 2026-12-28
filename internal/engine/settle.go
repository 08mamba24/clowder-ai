package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/applog"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func (e *Engine) handlePostCompletion(topicID string, speaker store.Agent, reply store.Message, agents []store.Agent) {
	e.handlePostCompletionWithReturn(topicID, speaker, reply, agents, "", false)
}

func (e *Engine) resolveSingleHandoffReturnTarget(topicID, speakerID string, reply store.Message, explicit string, agents []store.Agent) (string, *store.Agent) {
	candidate := strings.TrimSpace(explicit)
	if candidate == "" && strings.TrimSpace(reply.TriggerMessageID) != "" {
		if parent, err := e.store.GetMessage(context.Background(), reply.TriggerMessageID); err == nil && parent.Action != nil {
			if parent.Action.Action == "handoff" && len(parent.Action.Targets) == 1 && parent.Action.Targets[0] == speakerID {
				candidate = strings.TrimSpace(parent.Action.ThenNotify)
			}
		}
	}
	if candidate == "" || strings.EqualFold(candidate, "human") || candidate == speakerID {
		return "", nil
	}
	for _, a := range agents {
		if a.ID == candidate && a.IsCallable() {
			cp := a
			if a.QuotaExhausted {
				return "", &cp
			}
			return a.ID, &cp
		}
	}
	return "", nil
}

func (e *Engine) maybeReturnSingleHandoff(topicID string, speaker store.Agent, reply store.Message, agents []store.Agent, explicitReturn string, suppressReturn bool) bool {
	if suppressReturn || strings.TrimSpace(reply.PingReason) != "" {
		return false
	}
	liveAgents := agents
	if fresh, err := e.listResolvedAgents(context.Background()); err == nil && len(fresh) > 0 {
		liveAgents = fresh
	}
	returnTo, matched := e.resolveSingleHandoffReturnTarget(topicID, speaker.ID, reply, explicitReturn, liveAgents)
	if returnTo == "" {
		if matched != nil && matched.QuotaExhausted {
			e.resetEndlessNoToolStreak(topicID)
			returnGoal := fmt.Sprintf("验收 %s 的产出，决定下一步推进或向人类统一汇报", speaker.DisplayName)
			receipt, dErr := e.deferHandoffTarget(context.Background(), topicID, speaker, reply, store.ActionIntent{
				Action:  "handoff",
				Targets: []string{matched.ID},
				Goal:    returnGoal,
			}, *matched, ModeExecute, "", reply.HopDepth+1)
			if dErr != nil {
				e.reportDeliveryFailure(topicID, fmt.Sprintf("顺延回传 @%s 失败", matched.ID), dErr, speaker.ID)
				return false
			}
			e.publishSystemNotice(topicID, receipt.Note)
			applog.Info("engine", "handoff.return_deferred", "topic", applog.ShortID(topicID), "from", speaker.ID, "to", matched.ID, "hop", reply.HopDepth+1, "resetAt", receipt.Schedule)
		}
		return false
	}
	if e.isDraining() {
		if onDel := e.getOnDelegate(); onDel != nil {
			onDel(topicID, speaker.ID, reply.ID)
			return true
		}
	}
	e.resetEndlessNoToolStreak(topicID)
	returnGoal := fmt.Sprintf("验收 %s 的产出，决定下一步推进或向人类统一汇报", speaker.DisplayName)
	applog.Info("engine", "handoff.return", "topic", applog.ShortID(topicID), "from", speaker.ID, "to", returnTo, "hop", reply.HopDepth+1)
	if err := e.dispatchHandoffReturn(topicID, returnTo, speaker.DisplayName, returnGoal, reply, reply.HopDepth+1); err != nil {
		e.reportDeliveryFailure(topicID, fmt.Sprintf("回传 @%s 失败", returnTo), err, speaker.ID)
	}
	return true
}

func (e *Engine) reportDeliveryFailure(topicID, what string, err error, excludeAgentID string, idleKnown ...bool) {
	idle := len(idleKnown) > 0 && idleKnown[0]
	if len(idleKnown) == 0 {
		e.mu.Lock()
		idle = !e.topicHasBusyLocked(topicID, excludeAgentID)
		e.mu.Unlock()
	}
	applog.Error("engine", "delivery.failed", "topic", applog.ShortID(topicID), "what", what, "err", err)
	text := fmt.Sprintf("%s：%v", what, err)
	e.publishSystemNotice(topicID, text)
	if idle {
		e.updateTopicStatus(topicID, store.TopicError, text)
	}
}

func (e *Engine) dispatchHandoffReturn(topicID, returnTo, senderName, returnGoal string, reply store.Message, hop int) error {
	paused, qErr := e.store.IsTopicQueuePaused(context.Background(), topicID)
	if qErr != nil {
		return fmt.Errorf("read topic queue state: %w", qErr)
	}
	if e.isAgentActive(topicID, returnTo) || paused {
		if _, err := e.enqueuePersistentEntry(context.Background(), store.QueueEntry{
			TopicID:         topicID,
			SourceType:      store.QueueSourceHandoff,
			SourceMessageID: reply.ID,
			SenderName:      senderName,
			Content:         returnGoal,
			PendingTargets:  []string{returnTo},
			Mode:            string(ModeExecute),
			HandoffGoal:     returnGoal,
			HopDepth:        hop,
		}); err != nil {
			return fmt.Errorf("enqueue handoff return to %s: %w", returnTo, err)
		}
		return nil
	}
	if err := e.dispatchTargets(topicID, []string{returnTo}, ModeExecute, reply, false, returnGoal, "", hop, ""); err != nil {
		return fmt.Errorf("dispatch handoff return to %s: %w", returnTo, err)
	}
	return nil
}

// splitExhaustedTargets partitions targetIDs into available vs quota-exhausted agents
// using the live resolved roster so deferral decisions follow fresh readiness.
func (e *Engine) splitExhaustedTargets(ctx context.Context, targetIDs []string) (available []string, exhausted []store.Agent) {
	if ctx == nil {
		ctx = context.Background()
	}
	live, err := e.listResolvedAgents(ctx)
	if err != nil {
		return append([]string(nil), targetIDs...), nil
	}
	byID := make(map[string]store.Agent, len(live))
	for _, ag := range live {
		byID[ag.ID] = ag
	}
	for _, id := range targetIDs {
		if ag, ok := byID[id]; ok && ag.QuotaExhausted {
			exhausted = append(exhausted, ag)
			continue
		}
		available = append(available, id)
	}
	return available, exhausted
}

func (e *Engine) deferHandoffTarget(
	ctx context.Context,
	topicID string,
	speaker store.Agent,
	reply store.Message,
	action store.ActionIntent,
	target store.Agent,
	mode RoutingMode,
	thenNotify string,
	hop int,
) (quotaDeferReceipt, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now().UTC()
	loc := e.resolvedLocale(ctx)
	goal, effort := action.DispatchFor(target.ID)
	receipt := e.quotaDeferralForAgents(loc, []store.Agent{target}, now)
	entry := DeferredOutboxEntry{
		Kind:              DeferredKindHandoff,
		TargetAgentID:     target.ID,
		TargetAgentName:   target.DisplayName,
		FromAgentID:       speaker.ID,
		FromAgentName:     speaker.DisplayName,
		TopicID:           topicID,
		SourceMessageID:   reply.ID,
		SenderName:        speaker.DisplayName,
		StopEpoch:         e.currentTopicStopEpoch(topicID),
		Reason:            target.QuotaExhaustedReason,
		ResetAt:           receipt.ResetAt,
		NextAttemptAt:     receipt.Schedule,
		Mode:              string(mode),
		HandoffGoal:       goal,
		HandoffEffort:     effort,
		ThenNotify:        thenNotify,
		HopDepth:          hop,
		Dispatches:        []store.ActionDispatch{{Target: target.ID, Goal: goal, Effort: effort}},
		TriggerSenderType: reply.SenderType,
		TriggerAgentID:    reply.AgentID,
	}
	if _, err := e.enqueueDeferredOutbox(ctx, entry); err != nil {
		return receipt, err
	}
	applog.Info("engine", "handoff.defer",
		"topic", applog.ShortID(topicID),
		"from", speaker.ID,
		"target", target.ID,
		"mode", string(mode),
		"hop", hop,
		"resetAt", receipt.Schedule,
	)
	return receipt, nil
}

func (e *Engine) settleAfterDeferredAction(topicID string, speakerID string, reply store.Message, fallbackNote string) {
	if reply.Channel == store.ChannelDM {
		e.settleDMTopicWhenIdle(topicID, speakerID)
		return
	}
	e.settleTopicWhenIdleWithReply(topicID, speakerID, fallbackNote, &reply, true)
}

func (e *Engine) publishDeferredHandoffNotice(topicID string, exhausted []store.Agent, now time.Time) quotaDeferReceipt {
	receipt := e.quotaDeferralForAgents(e.resolvedLocale(context.Background()), exhausted, now)
	if receipt.Note != "" {
		e.publishSystemNotice(topicID, receipt.Note)
	}
	return receipt
}

func (e *Engine) resolveHandoffTargetTopic(ctx context.Context, topicID, targetID string) (string, bool, error) {
	topic, err := e.store.GetTopic(ctx, topicID)
	if err != nil {
		return "", false, err
	}
	if strings.TrimSpace(topic.LeadAgentID) == "" {
		if !e.hasMainTopicResolver() {
			return topicID, false, nil
		}
		home, homeErr := e.resolveMainTopic(ctx, targetID)
		if homeErr != nil {
			return "", false, fmt.Errorf("话题「%s」(%s) 没有 lead，无法解析 @%s 的主话题：%w", topic.Title, topic.ID, targetID, homeErr)
		}
		return home, false, nil
	}
	if topic.LeadAgentID == targetID || e.isAgentActive(topicID, targetID) {
		return topicID, false, nil
	}
	home, err := e.resolveMainTopic(ctx, targetID)
	if err != nil {
		if !e.hasMainTopicResolver() {
			return topicID, false, nil
		}
		// Keep the existing same-topic handoff fallback for a governed topic, but
		// let the ActionIntent mark the resulting turn as guest and enforce the
		// read-only tool gate.
		return topicID, true, nil
	}
	return home, false, nil
}

func handoffReturnTarget(thenNotify, targetID string) string {
	thenNotify = strings.TrimSpace(thenNotify)
	if thenNotify == "" || strings.EqualFold(thenNotify, "human") || thenNotify == strings.TrimSpace(targetID) {
		return ""
	}
	return thenNotify
}

func (e *Engine) dispatchHandoffToTarget(topicID, targetID string, reply store.Message, goal, effort string, mode RoutingMode, thenNotify string, dispatch *store.ActionDispatch, routingNote string, hop int) error {
	if dispatch != nil {
		goal = dispatch.Goal
		effort = dispatch.Effort
	}
	targetTopicID, handoffGuest, err := e.resolveHandoffTargetTopic(context.Background(), topicID, targetID)
	if err != nil {
		return err
	}
	if targetTopicID == topicID {
		paused, qErr := e.store.IsTopicQueuePaused(context.Background(), topicID)
		if qErr != nil {
			return fmt.Errorf("read target topic queue state: %w", qErr)
		}
		if e.isAgentActive(topicID, targetID) || paused {
			summary := strings.TrimSpace(goal)
			if summary == "" {
				summary = summarizeSteerPreview(reply.Content, nil)
			}
			if _, qErr := e.enqueuePersistentEntry(context.Background(), store.QueueEntry{
				TopicID: topicID, SourceType: store.QueueSourceHandoff,
				SourceMessageID: reply.ID, SenderName: reply.SenderName,
				Content: summary, PendingTargets: []string{targetID},
				Mode: string(mode), HandoffGoal: goal, HandoffEffort: effort, RoutingNote: routingNote, ThenNotify: thenNotify, HandoffGuest: handoffGuest, HopDepth: hop,
			}); qErr != nil {
				return fmt.Errorf("enqueue handoff to %s: %w", targetID, qErr)
			}
			return nil
		}
		if handoffGuest {
			e.updateTopicStatus(topicID, store.TopicWorking, fmt.Sprintf("%s 干活中", targetID))
			return e.enqueue(queuedTask{topicID: topicID, agentID: targetID, trigger: reply, handoffGoal: goal, effortOverride: effort, routingNote: routingNote, returnToAgentID: handoffReturnTarget(thenNotify, targetID), hopDepth: hop, guest: true})
		}
		if dispatch != nil {
			return e.dispatchTargetsWithDispatches(topicID, []string{targetID}, mode, reply, false, goal, effort, routingNote, hop, thenNotify, nil, []store.ActionDispatch{*dispatch})
		}
		return e.dispatchTargetsWithOptions(topicID, []string{targetID}, mode, reply, false, goal, effort, routingNote, hop, thenNotify, nil)
	}
	// A cross-topic handoff must not try to return control from the target's
	// home topic. The coordinator return belongs to the source topic, where a
	// same-topic target can carry it exactly once.
	thenNotify = ""
	paused, qErr := e.store.IsTopicQueuePaused(context.Background(), targetTopicID)
	if qErr != nil {
		return fmt.Errorf("read target topic queue state: %w", qErr)
	}
	if e.isAgentActive(targetTopicID, targetID) || paused {
		if _, qErr := e.enqueuePersistentEntry(context.Background(), store.QueueEntry{
			TopicID: targetTopicID, SourceType: store.QueueSourceHandoff,
			SenderName: reply.SenderName, Content: goal,
			PendingTargets: []string{targetID}, Mode: string(mode),
			HandoffGoal: goal, HandoffEffort: effort, RoutingNote: routingNote, ThenNotify: thenNotify, HandoffGuest: handoffGuest, HopDepth: hop,
		}); qErr != nil {
			return fmt.Errorf("enqueue routed handoff to %s: %w", targetID, qErr)
		}
		return nil
	}
	trigger := reply
	trigger.TopicID = targetTopicID
	if dispatch != nil {
		return e.dispatchTargetsWithDispatches(targetTopicID, []string{targetID}, mode, trigger, false, goal, effort, routingNote, hop, thenNotify, nil, []store.ActionDispatch{*dispatch})
	}
	return e.dispatchTargetsWithOptions(targetTopicID, []string{targetID}, mode, trigger, false, goal, effort, routingNote, hop, thenNotify, nil)
}

func (e *Engine) handlePostCompletionWithReturn(topicID string, speaker store.Agent, reply store.Message, agents []store.Agent, returnToAgentID string, suppressReturn bool) {
	// A same-topic DM reply must never become the trigger of a public handoff turn:
	// external members can only read the public timeline back. Swap in a materialized
	// public agent row carrying the same intent before dispatching or enqueueing.
	if isSameTopicDMExplicitHandoff(reply) {
		pub, err := e.materializeDMHandoffSource(topicID, speaker, reply)
		if err != nil {
			e.reportDeliveryFailure(topicID, fmt.Sprintf("交接 @%s 失败", strings.Join(reply.Action.Targets, ",")), fmt.Errorf("materialize public handoff source: %w", err), speaker.ID)
			return
		}
		reply = pub
	}
	// Explicit actions.
	if reply.Action != nil {
		switch reply.Action.Action {
		case "handoff":
			if len(reply.Action.Targets) == 0 {
				e.settleTopicWhenIdleWithReply(topicID, speaker.ID, "", &reply, true)
				return
			}
			if e.isDraining() {
				if onDel := e.getOnDelegate(); onDel != nil {
					onDel(topicID, speaker.ID, reply.ID)
					return
				}
			}
			applog.Info("engine", "handoff", "topic", applog.ShortID(topicID), "from", speaker.ID, "to", reply.Action.Targets[0], "mode", "handoff", "hop", reply.HopDepth+1)
			e.resetEndlessNoToolStreak(topicID)
			handoffTarget := reply.Action.Targets[0]
			_, exhaustedHandoff := e.splitExhaustedTargets(context.Background(), reply.Action.Targets[:1])
			if len(exhaustedHandoff) > 0 {
				if _, _, routeErr := e.resolveHandoffTargetTopic(context.Background(), topicID, handoffTarget); routeErr != nil {
					e.reportDeliveryFailure(topicID, fmt.Sprintf("交接 @%s 失败", handoffTarget), routeErr, speaker.ID)
					return
				}
				receipt, dErr := e.deferHandoffTarget(context.Background(), topicID, speaker, reply, *reply.Action, exhaustedHandoff[0], ModeExecute, reply.Action.ThenNotify, reply.HopDepth+1)
				if dErr != nil {
					e.reportDeliveryFailure(topicID, fmt.Sprintf("顺延交接 @%s 失败", handoffTarget), dErr, speaker.ID)
					return
				}
				e.publishSystemNotice(topicID, receipt.Note)
				e.settleAfterDeferredAction(topicID, speaker.ID, reply, receipt.Note)
				return
			}
			if err := e.dispatchHandoffToTarget(topicID, handoffTarget, reply, reply.Action.Goal, reply.Action.Effort, ModeExecute, reply.Action.ThenNotify, nil, "", reply.HopDepth+1); err != nil {
				e.reportDeliveryFailure(topicID, fmt.Sprintf("交接 @%s 失败", handoffTarget), err, speaker.ID)
			}
			return
		case "parallel":
			if len(reply.Action.Targets) == 0 {
				e.settleTopicWhenIdleWithReply(topicID, speaker.ID, "", &reply, true)
				return
			}
			if e.isDraining() {
				if onDel := e.getOnDelegate(); onDel != nil {
					onDel(topicID, speaker.ID, reply.ID)
					return
				}
			}
			then := strings.TrimSpace(reply.Action.ThenNotify)
			if then == "" {
				then = speaker.ID
			}
			applog.Info("engine", "handoff", "topic", applog.ShortID(topicID), "from", speaker.ID, "to", strings.Join(reply.Action.Targets, ","), "mode", "parallel", "then", then, "hop", reply.HopDepth+1)
			e.resetEndlessNoToolStreak(topicID)
			available, exhausted := e.splitExhaustedTargets(context.Background(), reply.Action.Targets)
			var deferred []store.Agent
			if len(exhausted) > 0 {
				// Available targets already wake `then` when they finish (single return or
				// parallel barrier). Deferred targets must not carry ThenNotify too, or the
				// coordinator would be woken a second time when recovery delivers them.
				deferredThen := then
				if len(available) > 0 {
					deferredThen = ""
				}
				for _, target := range exhausted {
					if _, _, routeErr := e.resolveHandoffTargetTopic(context.Background(), topicID, target.ID); routeErr != nil {
						e.reportDeliveryFailure(topicID, fmt.Sprintf("交接 @%s 失败", target.ID), routeErr, speaker.ID)
						continue
					}
					if _, dErr := e.deferHandoffTarget(context.Background(), topicID, speaker, reply, *reply.Action, target, ModeIdeate, deferredThen, reply.HopDepth+1); dErr != nil {
						e.reportDeliveryFailure(topicID, fmt.Sprintf("顺延交接 @%s 失败", target.ID), dErr, speaker.ID)
						continue
					}
					deferred = append(deferred, target)
				}
				if len(deferred) > 0 {
					receipt := e.publishDeferredHandoffNotice(topicID, deferred, time.Now().UTC())
					if len(available) == 0 {
						e.settleAfterDeferredAction(topicID, speaker.ID, reply, receipt.Note)
						return
					}
				} else if len(available) == 0 {
					return
				}
			}
			if len(available) > 0 {
				routedTopics := make(map[string]string, len(available))
				guestTargets := make(map[string]bool, len(available))
				allSameTopic := true
				dispatchByTarget := make(map[string]store.ActionDispatch, len(reply.Action.Dispatches))
				for _, dispatch := range reply.Action.Dispatches {
					dispatchByTarget[dispatch.Target] = dispatch
				}
				for _, target := range available {
					routed, handoffGuest, routeErr := e.resolveHandoffTargetTopic(context.Background(), topicID, target)
					if routeErr != nil {
						e.reportDeliveryFailure(topicID, fmt.Sprintf("交接 @%s 失败", target), routeErr, speaker.ID)
						allSameTopic = false
						continue
					}
					routedTopics[target] = routed
					guestTargets[target] = handoffGuest
					if routed != topicID || handoffGuest {
						allSameTopic = false
					}
				}
				if allSameTopic {
					var dispatches []store.ActionDispatch
					if len(reply.Action.Dispatches) > 0 {
						availableSet := make(map[string]struct{}, len(available))
						for _, id := range available {
							availableSet[id] = struct{}{}
						}
						for _, d := range reply.Action.Dispatches {
							if _, ok := availableSet[d.Target]; ok {
								dispatches = append(dispatches, d)
							}
						}
					}
					if err := e.dispatchTargetsWithDispatches(topicID, available, ModeIdeate, reply, false, reply.Action.Goal, reply.Action.Effort, "", reply.HopDepth+1, then, nil, dispatches); err != nil {
						e.reportDeliveryFailure(topicID, "并行交接失败", err, speaker.ID)
					}
					return
				}
				returnAssigned := false
				for _, target := range available {
					if routedTopics[target] == "" {
						continue
					}
					dispatch := store.ActionDispatch{Target: target, Goal: reply.Action.Goal, Effort: reply.Action.Effort}
					if specific, ok := dispatchByTarget[target]; ok {
						dispatch = specific
					}
					targetThen := ""
					if !returnAssigned && routedTopics[target] == topicID && !guestTargets[target] {
						targetThen = then
						returnAssigned = true
					}
					if err := e.dispatchHandoffToTarget(topicID, target, reply, dispatch.Goal, dispatch.Effort, ModeIdeate, targetThen, &dispatch, "", reply.HopDepth+1); err != nil {
						e.reportDeliveryFailure(topicID, fmt.Sprintf("交接 @%s 失败", target), err, speaker.ID)
					}
				}
			}
			return

		}
	}

	// Single-target handoff with --then auto-returns control to coordinator/caller on clean finish.
	if e.maybeReturnSingleHandoff(topicID, speaker, reply, agents, returnToAgentID, suppressReturn) {
		return
	}

	// Default rule: endless mode hands baton back to coordinator; otherwise quiet idle.
	if e.continueEndlessIfActive(topicID, speaker.ID, &reply) {
		return
	}
	e.settleTopicWhenIdleWithReply(topicID, speaker.ID, "", &reply, true)
}

func (e *Engine) topicHasBusyLocked(topicID, excludeAgentID string) bool {
	if e.slotCoord.pendingParallelFinals[topicID] > 0 {
		return true
	}
	for k, s := range e.slots {
		if k.topicID != topicID {
			continue
		}
		if excludeAgentID != "" && k.agentID == excludeAgentID {
			if len(s.queue) > 0 {
				return true
			}
			continue
		}
		if s.busy || len(s.queue) > 0 {
			return true
		}
	}
	for k, list := range e.remoteSlots {
		if k.topicID != topicID || len(list) == 0 {
			continue
		}
		if excludeAgentID != "" && k.agentID == excludeAgentID {
			continue
		}
		return true
	}
	return false
}

// settleWorkingTopicIfIdle runs as a safety net when the last slot for a topic drains
// (preventing a parallel sibling race where both slots see each other busy before
// returning to drainSlot). It only transitions if the topic is still in `working`.
func (e *Engine) settleWorkingTopicIfIdle(topicID string) {
	ctx := context.Background()
	tp, err := e.store.GetTopic(ctx, topicID)
	if err != nil || tp.Archived || tp.Status != store.TopicWorking {
		return
	}
	e.mu.Lock()
	_, timerPending := e.endless.timers[topicID]
	stillBusy := e.topicHasBusyLocked(topicID, "") || timerPending
	e.mu.Unlock()
	if stillBusy {
		return
	}
	if e.continueEndlessIfActive(topicID, "", nil) {
		return
	}
	if tp.NeedsReplyNote != "" {
		if updated, err := e.store.UpdateTopicStatus(ctx, topicID, store.TopicNeedsReply, tp.NeedsReplyNote, tp.NeedsReplyNote); err == nil {
			e.publishTopicUpdated(updated)
		}
	} else {
		if updated, err := e.store.UpdateTopicStatus(ctx, topicID, store.TopicIdle, "", ""); err == nil {
			e.publishTopicUpdated(updated)
			e.maybeNotifySpawnReturnOnIdle(ctx, updated, "", nil)
		}
	}
}

// settleTopicWhenIdle transitions the topic once no other agents are running or queued.
// If any agent explicitly called PingHuman during the round (`NeedsReplyNote != ""`),
// it lands on `needs_reply` so parallel siblings never overwrite a peer's `@human` ping.
// Otherwise it lands quietly on `idle` while preserving any `error` state.
func (e *Engine) settleTopicWhenIdle(topicID, finishingAgentID, fallbackNote string) {
	e.settleTopicWhenIdleWithReply(topicID, finishingAgentID, fallbackNote, nil, true)
}

func (e *Engine) settleDMTopicWhenIdle(topicID, finishingAgentID string) {
	e.settleTopicWhenIdleWithReply(topicID, finishingAgentID, "", nil, false)
}

func (e *Engine) settleTopicWhenIdleWithReply(topicID, finishingAgentID, fallbackNote string, replyHint *store.Message, allowSpawnReturn bool) {
	e.mu.Lock()
	otherBusy := e.topicHasBusyLocked(topicID, finishingAgentID)
	e.mu.Unlock()

	ctx := context.Background()
	tp, err := e.store.GetTopic(ctx, topicID)
	if err != nil || tp.Archived {
		return
	}
	if otherBusy {
		// Broadcast refreshed unreadCount even while sibling agents are still running.
		e.publishTopicUpdated(tp)
		return
	}
	if tp.NeedsReplyNote != "" {
		if updated, err := e.store.UpdateTopicStatus(ctx, topicID, store.TopicNeedsReply, tp.NeedsReplyNote, tp.NeedsReplyNote); err == nil {
			e.publishTopicUpdated(updated)
		}
	} else if tp.Status != store.TopicError {
		if updated, err := e.store.UpdateTopicStatus(ctx, topicID, store.TopicIdle, fallbackNote, ""); err == nil {
			e.publishTopicUpdated(updated)
			if allowSpawnReturn {
				e.maybeNotifySpawnReturnOnIdle(ctx, updated, finishingAgentID, replyHint)
			}
		}
	}
}

func (e *Engine) updateTopicStatus(topicID string, status store.TopicStatus, note string) {
	ctx := context.Background()
	tp, err := e.store.GetTopic(ctx, topicID)
	if err != nil || tp.Archived {
		return
	}
	if updated, err := e.store.UpdateTopicStatus(ctx, topicID, status, note, tp.NeedsReplyNote); err == nil {
		e.publishTopicUpdated(updated)
	}
}
