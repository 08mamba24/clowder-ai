package scheduler

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/applog"
	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

// QuotaCatchUpSettingKey persists the optional quota catch-up toggle and the
// most recent quota-skipped run per schedule.
const QuotaCatchUpSettingKey = "scheduler_quota_catchup"

const quotaCatchUpStateVersion = 1

// QuotaCatchUpPending records one automatic run skipped because all of its
// targets were quota-exhausted, so an enabled deployment can run it once after
// the pool recovers.
type QuotaCatchUpPending struct {
	ScheduleID string     `json:"scheduleId"`
	RunAt      time.Time  `json:"runAt"`
	SkippedAt  time.Time  `json:"skippedAt"`
	ResetAt    *time.Time `json:"resetAt,omitempty"`
}

type quotaCatchUpState struct {
	Version int                   `json:"version"`
	Enabled bool                  `json:"enabled"`
	Pending []QuotaCatchUpPending `json:"pending,omitempty"`
}

func (s *Scheduler) loadQuotaCatchUpStateLocked(ctx context.Context) (quotaCatchUpState, error) {
	raw, err := s.store.GetSetting(ctx, QuotaCatchUpSettingKey)
	if err != nil {
		return quotaCatchUpState{}, err
	}
	if strings.TrimSpace(raw) == "" {
		return quotaCatchUpState{Version: quotaCatchUpStateVersion}, nil
	}
	var st quotaCatchUpState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return quotaCatchUpState{}, err
	}
	if st.Version == 0 {
		st.Version = quotaCatchUpStateVersion
	}
	return st, nil
}

func (s *Scheduler) saveQuotaCatchUpStateLocked(ctx context.Context, st quotaCatchUpState) error {
	st.Version = quotaCatchUpStateVersion
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return s.store.SetSetting(ctx, QuotaCatchUpSettingKey, string(raw))
}

// QuotaCatchUpEnabled reports whether skipped quota rounds auto-run after recovery.
func (s *Scheduler) QuotaCatchUpEnabled(ctx context.Context) bool {
	s.quotaCatchUpMu.Lock()
	defer s.quotaCatchUpMu.Unlock()
	st, err := s.loadQuotaCatchUpStateLocked(ctx)
	if err != nil {
		return false
	}
	return st.Enabled
}

// ListQuotaCatchUpPending returns schedules waiting for a post-recovery catch-up.
func (s *Scheduler) ListQuotaCatchUpPending(ctx context.Context) []QuotaCatchUpPending {
	s.quotaCatchUpMu.Lock()
	defer s.quotaCatchUpMu.Unlock()
	st, err := s.loadQuotaCatchUpStateLocked(ctx)
	if err != nil {
		return nil
	}
	out := make([]QuotaCatchUpPending, len(st.Pending))
	copy(out, st.Pending)
	return out
}

// SetQuotaCatchUpEnabled toggles post-recovery catch-up; disabling clears pending runs.
func (s *Scheduler) SetQuotaCatchUpEnabled(ctx context.Context, enabled bool) error {
	s.quotaCatchUpMu.Lock()
	defer s.quotaCatchUpMu.Unlock()
	st, err := s.loadQuotaCatchUpStateLocked(ctx)
	if err != nil {
		return err
	}
	st.Enabled = enabled
	if !enabled {
		st.Pending = nil
	}
	if err := s.saveQuotaCatchUpStateLocked(ctx, st); err != nil {
		return err
	}
	applog.Info("scheduler", "quota.catchup_toggle", "enabled", enabled)
	return nil
}

func (s *Scheduler) recordQuotaCatchUpSkip(ctx context.Context, sc store.Schedule, runAt time.Time, exhausted []engine.ScheduleExhaustedTarget) {
	s.quotaCatchUpMu.Lock()
	defer s.quotaCatchUpMu.Unlock()
	st, err := s.loadQuotaCatchUpStateLocked(ctx)
	if err != nil {
		return
	}
	if !st.Enabled {
		return
	}
	var resetAt *time.Time
	for _, ex := range exhausted {
		if ex.ResetAt != nil && ex.ResetAt.After(time.Now().UTC()) {
			cp := *ex.ResetAt
			if resetAt == nil || cp.Before(*resetAt) {
				resetAt = &cp
			}
		}
	}
	next := make([]QuotaCatchUpPending, 0, len(st.Pending)+1)
	for _, p := range st.Pending {
		if p.ScheduleID != sc.ID {
			next = append(next, p)
		}
	}
	next = append(next, QuotaCatchUpPending{
		ScheduleID: sc.ID,
		RunAt:      runAt.UTC(),
		SkippedAt:  time.Now().UTC(),
		ResetAt:    resetAt,
	})
	st.Pending = next
	if err := s.saveQuotaCatchUpStateLocked(ctx, st); err != nil {
		return
	}
	applog.Info("scheduler", "quota.catchup_recorded", "id", applog.ShortID(sc.ID), "name", sc.Name, "runAt", runAt.UTC().Format(time.RFC3339))
}

func (s *Scheduler) removeQuotaCatchUpPending(ctx context.Context, scheduleID string) {
	s.quotaCatchUpMu.Lock()
	defer s.quotaCatchUpMu.Unlock()
	st, err := s.loadQuotaCatchUpStateLocked(ctx)
	if err != nil || len(st.Pending) == 0 {
		return
	}
	next := make([]QuotaCatchUpPending, 0, len(st.Pending))
	for _, p := range st.Pending {
		if p.ScheduleID != scheduleID {
			next = append(next, p)
		}
	}
	if len(next) == len(st.Pending) {
		return
	}
	st.Pending = next
	_ = s.saveQuotaCatchUpStateLocked(ctx, st)
}

// processQuotaCatchUps fires at most one pending catch-up per schedule once its
// targets are no longer quota-exhausted.
func (s *Scheduler) processQuotaCatchUps(ctx context.Context, list []store.Schedule) {
	s.quotaCatchUpMu.Lock()
	st, err := s.loadQuotaCatchUpStateLocked(ctx)
	if err != nil || !st.Enabled || len(st.Pending) == 0 {
		s.quotaCatchUpMu.Unlock()
		return
	}
	s.quotaCatchUpMu.Unlock()

	byID := make(map[string]store.Schedule, len(list))
	for _, sc := range list {
		byID[sc.ID] = sc
	}
	now := s.now().UTC()
	for _, pending := range s.ListQuotaCatchUpPending(ctx) {
		sc, ok := byID[pending.ScheduleID]
		if !ok || !sc.Enabled {
			s.removeQuotaCatchUpPending(ctx, pending.ScheduleID)
			continue
		}
		if sc.LastStatus == "running" || (sc.NextRunAt != nil && !sc.NextRunAt.IsZero() && !now.Before(sc.NextRunAt.UTC())) {
			continue
		}
		if s.engine == nil {
			continue
		}
		activeTopicID := strings.TrimSpace(sc.TopicID)
		if activeTopicID == "" {
			activeTopicID = strings.TrimSpace(sc.LastTopicID)
		}
		if activeTopicID != "" && len(s.engine.ActiveAgents(activeTopicID)) > 0 {
			continue
		}
		precheck, pErr := s.engine.PrecheckScheduleQuota(ctx, sc)
		if pErr != nil || len(precheck.TargetIDs) == 0 {
			if pErr == nil && len(precheck.TargetIDs) == 0 {
				s.removeQuotaCatchUpPending(ctx, pending.ScheduleID)
			}
			continue
		}
		if len(precheck.Exhausted) > 0 && len(precheck.AvailableIDs) == 0 {
			continue
		}
		s.removeQuotaCatchUpPending(ctx, pending.ScheduleID)
		applog.Info("scheduler", "quota.catchup_fire", "id", applog.ShortID(sc.ID), "name", sc.Name, "skippedRunAt", pending.RunAt.Format(time.RFC3339))
		s.fireWg.Add(1)
		go func(sched store.Schedule) {
			defer s.fireWg.Done()
			_, _ = s.fireSchedule(context.Background(), sched, false, false, s.now().UTC())
		}(sc)
	}
}
