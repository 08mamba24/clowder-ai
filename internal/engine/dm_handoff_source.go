package engine

import (
	"context"
	"strings"

	"github.com/meow-club/clowder-ai-air/internal/applog"
	"github.com/meow-club/clowder-ai-air/internal/i18n"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

// isSameTopicDMExplicitHandoff reports whether reply is a same-topic DM reply carrying an
// explicit handoff / parallel intent with at least one target. Only such replies spawn
// public target turns, so only they need a public trigger source. Cross-topic DM replies
// (PeerTopicID set) are rejected upstream and never reach settlement with an action; they
// are excluded defensively so their behavior stays unchanged.
func isSameTopicDMExplicitHandoff(reply store.Message) bool {
	if reply.Channel != store.ChannelDM || reply.PeerTopicID != "" || reply.Action == nil {
		return false
	}
	if reply.Action.Action != "handoff" && reply.Action.Action != "parallel" {
		return false
	}
	return len(reply.Action.Targets) > 0
}

// materializeDMHandoffSource writes the public agent row that stands in for a same-topic
// DM reply as the trigger of the handoff / parallel it requested. Target turns and persisted
// queue entries then point at a public-timeline message that external members can read back
// through the public messages API, while the private DM body stays in the DM channel. The
// row carries the handoff goal as content (or the per-target goals when several handoff
// calls merged with different goals) plus a copy of the original intent (targets, thenNotify,
// per-target dispatches), and is published like any other created message.
func (e *Engine) materializeDMHandoffSource(topicID string, speaker store.Agent, reply store.Message) (store.Message, error) {
	act := cloneActionIntent(reply.Action)
	content := strings.TrimSpace(act.Goal)
	if content == "" && len(act.Dispatches) > 0 {
		// Several handoff calls with different goals merge into a parallel intent whose
		// top-level goal is empty; list the per-target goals so the row is not blank.
		content = e.dispatchGoalsSummary(act.Dispatches)
	}
	senderName := strings.TrimSpace(speaker.DisplayName)
	if senderName == "" {
		senderName = strings.TrimSpace(reply.SenderName)
	}
	agentID := reply.AgentID
	if agentID == "" {
		agentID = speaker.ID
	}
	msg, err := e.store.CreateMessage(context.Background(), store.Message{
		TopicID:    topicID,
		Channel:    store.ChannelPublic,
		SenderType: store.SenderAgent,
		SenderName: senderName,
		AgentID:    agentID,
		Content:    content,
		Action:     act,
		Status:     store.StatusComplete,
		HopDepth:   reply.HopDepth,
	})
	if err != nil {
		return store.Message{}, err
	}
	applog.Info("engine", "dm_handoff.source", "topic", applog.ShortID(topicID), "from", agentID,
		"dm", applog.ShortID(reply.ID), "public", applog.ShortID(msg.ID), "action", act.Action)
	e.broker.Publish(topicID, SSEEvent{Type: "message_created", Data: msg})
	return msg, nil
}

// dispatchGoalsSummary renders one "<target>：<goal>" line per dispatch, preferring
// display names and falling back to the agent ID. It is built from handoff goals only,
// never from the private DM body.
func (e *Engine) dispatchGoalsSummary(dispatches []store.ActionDispatch) string {
	ctx := context.Background()
	names := map[string]string{}
	if agents, err := e.listResolvedAgents(ctx); err == nil {
		for _, a := range agents {
			if n := strings.TrimSpace(a.DisplayName); n != "" {
				names[a.ID] = n
			}
		}
	}
	sep := "："
	if i18n.IsEnglish(e.resolvedLocale(ctx)) {
		sep = ": "
	}
	lines := make([]string, 0, len(dispatches))
	for _, d := range dispatches {
		label := names[d.Target]
		if label == "" {
			label = d.Target
		}
		if goal := strings.TrimSpace(d.Goal); goal != "" {
			label += sep + goal
		}
		lines = append(lines, label)
	}
	return strings.Join(lines, "\n")
}

// cloneActionIntent returns an independent copy of a so the materialized row never shares
// slice backing arrays with the in-memory DM reply.
func cloneActionIntent(a *store.ActionIntent) *store.ActionIntent {
	if a == nil {
		return nil
	}
	c := *a
	if a.Targets != nil {
		c.Targets = append([]string(nil), a.Targets...)
	}
	if a.Dispatches != nil {
		c.Dispatches = append(a.Dispatches[:0:0], a.Dispatches...)
	}
	return &c
}
