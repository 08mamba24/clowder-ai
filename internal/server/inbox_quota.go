package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/accounts"
	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/i18n"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

const (
	inboxQuotaDismissedSettingKey = "inbox.quota_pool.dismissed"
	inboxQuotaMiniMaxPoolKey      = "mcode:minimax"
	inboxQuotaMiniMaxPoolLabel    = "MiniMax"
)

// inboxQuotaPoolDismissed records the pool state the user acknowledged. The
// pool stays hidden while resetAt is unchanged and no new exhaustion or
// deferred delivery has appeared since the dismissal.
type inboxQuotaPoolDismissed struct {
	ResetAt         string    `json:"resetAt,omitempty"`
	ExhaustedAgents []string  `json:"exhaustedAgents,omitempty"`
	DeferredCount   int       `json:"deferredCount,omitempty"`
	DismissedAt     time.Time `json:"dismissedAt"`
}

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
	// Native mcode models (no custom_provider billing route) all draw from the
	// single MiniMax login window. Group them by pool instead of by model name;
	// zai/um-qianwen routes are already split off by UsageCardProviderForAgent.
	if adapter == "mcode" && accounts.MCodeExternalQuotaRoute(adapter, a.Model) == "" {
		return inboxQuotaMiniMaxPoolKey, inboxQuotaMiniMaxPoolLabel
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
	pools, err := s.buildInboxQuotaPoolsRaw(ctx)
	if err != nil {
		return nil, err
	}
	return s.filterDismissedInboxQuotaPools(ctx, pools), nil
}

func (s *Server) buildInboxQuotaPoolsRaw(ctx context.Context) ([]InboxQuotaPool, error) {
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

func inboxQuotaResetAtKey(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func inboxQuotaExhaustedAgents(p InboxQuotaPool) []string {
	ids := make([]string, 0, p.ExhaustedCount)
	for _, m := range p.Members {
		if m.Exhausted {
			ids = append(ids, m.AgentID)
		}
	}
	sort.Strings(ids)
	return ids
}

// quotaPoolStateMaskedByDismissal reports whether the pool still matches the
// state the user dismissed. A changed resetAt, a newly exhausted member, or a
// larger deferred queue resurfaces the pool.
func quotaPoolStateMaskedByDismissal(rec inboxQuotaPoolDismissed, p InboxQuotaPool) bool {
	if rec.ResetAt != inboxQuotaResetAtKey(p.ResetAt) {
		return false
	}
	if p.DeferredCount > rec.DeferredCount {
		return false
	}
	acknowledged := make(map[string]struct{}, len(rec.ExhaustedAgents))
	for _, id := range rec.ExhaustedAgents {
		acknowledged[id] = struct{}{}
	}
	for _, id := range inboxQuotaExhaustedAgents(p) {
		if _, ok := acknowledged[id]; !ok {
			return false
		}
	}
	return true
}

func (s *Server) loadInboxQuotaPoolDismissedLocked(ctx context.Context) map[string]inboxQuotaPoolDismissed {
	if s.store == nil {
		return nil
	}
	raw, err := s.store.GetSetting(ctx, inboxQuotaDismissedSettingKey)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("warn: inbox quota dismiss setting read failed: %v", err)
		}
		return nil
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var records map[string]inboxQuotaPoolDismissed
	if err := json.Unmarshal([]byte(raw), &records); err != nil {
		if ctx.Err() == nil {
			log.Printf("warn: inbox quota dismiss setting decode failed: %v", err)
		}
		return nil
	}
	return records
}

func (s *Server) saveInboxQuotaPoolDismissedLocked(ctx context.Context, records map[string]inboxQuotaPoolDismissed) error {
	if s.store == nil {
		return nil
	}
	if len(records) == 0 {
		return s.store.SetSetting(ctx, inboxQuotaDismissedSettingKey, "")
	}
	b, err := json.Marshal(records)
	if err != nil {
		return err
	}
	return s.store.SetSetting(ctx, inboxQuotaDismissedSettingKey, string(b))
}

func (s *Server) filterDismissedInboxQuotaPools(ctx context.Context, pools []InboxQuotaPool) []InboxQuotaPool {
	s.inboxQuotaMu.Lock()
	defer s.inboxQuotaMu.Unlock()
	records := s.loadInboxQuotaPoolDismissedLocked(ctx)
	if len(records) == 0 {
		return pools
	}
	active := make(map[string]struct{}, len(pools))
	for _, p := range pools {
		active[p.Pool] = struct{}{}
	}
	pruned := false
	for key := range records {
		if _, ok := active[key]; !ok {
			delete(records, key)
			pruned = true
		}
	}
	if pruned {
		if err := s.saveInboxQuotaPoolDismissedLocked(ctx, records); err != nil && ctx.Err() == nil {
			log.Printf("warn: inbox quota dismiss prune failed: %v", err)
		}
	}
	out := make([]InboxQuotaPool, 0, len(pools))
	for _, p := range pools {
		if rec, ok := records[p.Pool]; ok && quotaPoolStateMaskedByDismissal(rec, p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

func (s *Server) handleDismissInboxQuotaPool(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Pool string `json:"pool"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	pool := strings.TrimSpace(body.Pool)
	if pool == "" {
		writeErr(w, http.StatusBadRequest, errors.New("pool is required"))
		return
	}
	pools, err := s.buildInboxQuotaPoolsRaw(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	var target *InboxQuotaPool
	for i := range pools {
		if pools[i].Pool == pool {
			target = &pools[i]
			break
		}
	}
	if target == nil {
		writeErr(w, http.StatusNotFound, errors.New("quota pool has no active status"))
		return
	}
	record := inboxQuotaPoolDismissed{
		ResetAt:         inboxQuotaResetAtKey(target.ResetAt),
		ExhaustedAgents: inboxQuotaExhaustedAgents(*target),
		DeferredCount:   target.DeferredCount,
		DismissedAt:     time.Now().UTC(),
	}
	s.inboxQuotaMu.Lock()
	defer s.inboxQuotaMu.Unlock()
	records := s.loadInboxQuotaPoolDismissedLocked(r.Context())
	if records == nil {
		records = map[string]inboxQuotaPoolDismissed{}
	}
	records[pool] = record
	if err := s.saveInboxQuotaPoolDismissedLocked(r.Context(), records); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dismissed": true, "pool": pool})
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
