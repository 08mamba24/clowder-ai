package server

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/accounts"
	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/i18n"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

// InboxQuotaPoolMember describes one roster member inside a quota pool card.
type InboxQuotaPoolMember struct {
	AgentID       string     `json:"agentId"`
	AgentName     string     `json:"agentName"`
	Exhausted     bool       `json:"exhausted"`
	ResetAt       *time.Time `json:"resetAt,omitempty"`
	Reason        string     `json:"reason,omitempty"`
	DeferredCount int        `json:"deferredCount,omitempty"`
}

// InboxQuotaPool aggregates quota-exhausted members and deferred deliveries per pool.
type InboxQuotaPool struct {
	Pool           string                 `json:"pool"`
	Label          string                 `json:"label"`
	MemberCount    int                    `json:"memberCount"`
	ExhaustedCount int                    `json:"exhaustedCount"`
	DeferredCount  int                    `json:"deferredCount"`
	Members        []InboxQuotaPoolMember `json:"members"`
	ResetAt        *time.Time             `json:"resetAt,omitempty"`
	Summary        string                 `json:"summary"`
	TopicID        string                 `json:"topicId,omitempty"`
	UpdatedAt      time.Time              `json:"updatedAt"`
}

func inboxQuotaPoolIdentity(a store.Agent) (key, label string) {
	adapter := strings.ToLower(strings.TrimSpace(a.Adapter))
	if card := accounts.UsageCardProviderForAgent(adapter, a.Model); card != "" {
		return card, inboxQuotaCardLabel(card)
	}
	if adapter == "" {
		return "unknown", "未知配额池"
	}
	if id := strings.TrimSpace(a.AccountID); id != "" {
		return adapter + ":" + id, adapter + " · " + id
	}
	if model := strings.TrimSpace(a.Model); model != "" {
		return adapter + ":" + model, model
	}
	return adapter, adapter
}

func inboxQuotaCardLabel(card string) string {
	switch card {
	case "zai":
		return "智谱 GLM"
	case "um-qianwen":
		return "千问 QTP"
	case "um-qoder":
		return "Qoder CN"
	case "um-qoder-intl":
		return "Qoder Intl"
	case "um-codebuddy":
		return "CodeBuddy"
	default:
		return card
	}
}

func (s *Server) buildInboxQuotaPools(ctx context.Context) ([]InboxQuotaPool, error) {
	agents, err := s.store.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	evaluated := s.EvaluateAgentsReadiness(ctx, agents)
	var deferred []engine.DeferredOutboxEntry
	if s.engine != nil {
		deferred = s.engine.ListDeferredOutbox(ctx)
	}
	deferredByAgent := map[string]int{}
	deferredTopicByAgent := map[string]string{}
	deferredUpdatedByAgent := map[string]time.Time{}
	for _, entry := range deferred {
		deferredByAgent[entry.TargetAgentID]++
		if _, ok := deferredTopicByAgent[entry.TargetAgentID]; !ok && strings.TrimSpace(entry.TopicID) != "" {
			deferredTopicByAgent[entry.TargetAgentID] = entry.TopicID
		}
		if entry.CreatedAt.After(deferredUpdatedByAgent[entry.TargetAgentID]) {
			deferredUpdatedByAgent[entry.TargetAgentID] = entry.CreatedAt
		}
	}

	loc := i18n.LocaleZhCN
	if s.store != nil {
		loc = s.store.GetResolvedLocale(ctx)
	}
	now := time.Now().UTC()
	runtimeExhaustions := s.snapshotQuotaExhaustions(now)
	poolOrder := []string{}
	pools := map[string]*InboxQuotaPool{}

	for _, ag := range evaluated {
		if !ag.IsCallable() {
			continue
		}
		key, label := inboxQuotaPoolIdentity(ag)
		p, ok := pools[key]
		if !ok {
			p = &InboxQuotaPool{Pool: key, Label: label}
			pools[key] = p
			poolOrder = append(poolOrder, key)
		}
		p.MemberCount++
		member := InboxQuotaPoolMember{
			AgentID:       ag.ID,
			AgentName:     ag.DisplayName,
			Exhausted:     ag.QuotaExhausted,
			ResetAt:       ag.QuotaResetAt,
			Reason:        ag.QuotaExhaustedReason,
			DeferredCount: deferredByAgent[ag.ID],
		}
		p.Members = append(p.Members, member)
		if ag.QuotaExhausted {
			p.ExhaustedCount++
			if ag.QuotaResetAt != nil && ag.QuotaResetAt.After(now) {
				if p.ResetAt == nil || ag.QuotaResetAt.Before(*p.ResetAt) {
					cp := ag.QuotaResetAt.UTC()
					p.ResetAt = &cp
				}
			}
		}
		if c := deferredByAgent[ag.ID]; c > 0 {
			p.DeferredCount += c
			if p.TopicID == "" {
				p.TopicID = deferredTopicByAgent[ag.ID]
			}
		}
		if ag.QuotaExhausted {
			eventAt := now
			if rec, ok := runtimeExhaustions[memberQuotaFailureKey(ag)]; ok && !rec.recordedAt.IsZero() {
				eventAt = rec.recordedAt.UTC()
			}
			if eventAt.After(p.UpdatedAt) {
				p.UpdatedAt = eventAt
			}
		}
		if deferredAt := deferredUpdatedByAgent[ag.ID]; deferredAt.After(p.UpdatedAt) {
			p.UpdatedAt = deferredAt.UTC()
		}
	}

	out := make([]InboxQuotaPool, 0, len(poolOrder))
	for _, key := range poolOrder {
		p := pools[key]
		if p.ExhaustedCount == 0 && p.DeferredCount == 0 {
			continue
		}
		sort.Slice(p.Members, func(i, j int) bool {
			if p.Members[i].Exhausted != p.Members[j].Exhausted {
				return p.Members[i].Exhausted
			}
			return p.Members[i].AgentID < p.Members[j].AgentID
		})
		p.Summary = formatInboxQuotaPoolSummary(loc, p, now)
		if p.UpdatedAt.IsZero() {
			p.UpdatedAt = now
		}
		out = append(out, *p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

func formatInboxQuotaPoolSummary(loc i18n.Locale, p *InboxQuotaPool, now time.Time) string {
	clock := ""
	if p.ResetAt != nil && p.ResetAt.After(now) {
		localNow := now.Local()
		localReset := p.ResetAt.Local()
		if localReset.Year() == localNow.Year() && localReset.YearDay() == localNow.YearDay() {
			clock = localReset.Format("15:04")
		} else {
			clock = localReset.Format("01-02 15:04")
		}
	}
	if i18n.IsEnglish(loc) {
		parts := []string{}
		if p.ExhaustedCount > 0 {
			parts = append(parts, fmt.Sprintf("%d/%d members exhausted", p.ExhaustedCount, p.MemberCount))
		}
		if p.DeferredCount > 0 {
			parts = append(parts, fmt.Sprintf("%d deferred", p.DeferredCount))
		}
		summary := strings.Join(parts, ", ")
		if clock != "" {
			summary += fmt.Sprintf(" · resets %s", clock)
		}
		return summary
	}
	parts := []string{}
	if p.ExhaustedCount > 0 {
		parts = append(parts, fmt.Sprintf("%d/%d 位成员额度耗尽", p.ExhaustedCount, p.MemberCount))
	}
	if p.DeferredCount > 0 {
		parts = append(parts, fmt.Sprintf("%d 项任务已顺延自动送达", p.DeferredCount))
	}
	summary := strings.Join(parts, " · ")
	if clock != "" {
		summary += fmt.Sprintf(" · 预计 %s 恢复", clock)
	}
	return summary
}
