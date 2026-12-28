package scheduler

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/store"
)

func TestQuotaCatchUpToggleAndPendingBookkeeping(t *testing.T) {
	t.Parallel()
	st, _, sched := setupSchedulerTest(t)
	ctx := context.Background()

	if sched.QuotaCatchUpEnabled(ctx) {
		t.Fatal("quota catch-up must default to disabled")
	}
	sc := store.Schedule{ID: "sched-1", Name: "nightly", Enabled: true}
	runAt := time.Date(2026, 12, 28, 1, 0, 0, 0, time.UTC)
	sched.recordQuotaCatchUpSkip(ctx, sc, runAt, nil)
	if got := sched.ListQuotaCatchUpPending(ctx); len(got) != 0 {
		t.Fatalf("disabled catch-up must not record pending, got %+v", got)
	}

	if err := sched.SetQuotaCatchUpEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if !sched.QuotaCatchUpEnabled(ctx) {
		t.Fatal("expected catch-up enabled")
	}
	sched.recordQuotaCatchUpSkip(ctx, sc, runAt, nil)
	// Recording the same schedule again replaces the previous pending entry.
	sched.recordQuotaCatchUpSkip(ctx, sc, runAt.Add(time.Hour), nil)
	pending := sched.ListQuotaCatchUpPending(ctx)
	if len(pending) != 1 || pending[0].ScheduleID != sc.ID || !pending[0].RunAt.Equal(runAt.Add(time.Hour)) {
		t.Fatalf("unexpected pending: %+v", pending)
	}

	if err := sched.SetQuotaCatchUpEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got := sched.ListQuotaCatchUpPending(ctx); len(got) != 0 {
		t.Fatalf("disabling catch-up must clear pending, got %+v", got)
	}

	// Persistence survives a scheduler reload.
	if err := sched.SetQuotaCatchUpEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	reloaded := New(st, nil)
	if !reloaded.QuotaCatchUpEnabled(ctx) {
		t.Fatal("expected catch-up toggle persisted")
	}
}

func TestSchedulerQuotaPrecheckSkipsAllExhaustedAndCatchesUpWhenEnabled(t *testing.T) {
	t.Parallel()
	st, eng, sched := setupSchedulerTest(t)
	ctx := context.Background()

	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	sched.setNowFn(func() time.Time { return now })
	sched.tickEvery = time.Hour

	var exhausted atomic.Bool
	exhausted.Store(true)
	resetAt := now.Add(2 * time.Hour)
	eng.SetAgentReadinessResolver(func(_ context.Context, agents []store.Agent) []store.Agent {
		out := make([]store.Agent, len(agents))
		copy(out, agents)
		if exhausted.Load() {
			for i := range out {
				if out[i].ID == "mock" {
					out[i].QuotaExhausted = true
					cp := resetAt
					out[i].QuotaResetAt = &cp
					out[i].QuotaExhaustedReason = "配额或额度已用尽"
				}
			}
		}
		return out
	})

	due := now.Add(-30 * time.Second)
	sc, err := st.CreateSchedule(ctx, store.Schedule{
		Name:         "quota-skipped",
		CronExpr:     "0 10 * * *",
		Timezone:     "UTC",
		Prompt:       "run when quota recovers",
		AgentIDs:     []string{"mock"},
		TopicMode:    store.ScheduleTopicReuse,
		FreshSession: true,
		Enabled:      true,
		NextRunAt:    &due,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sched.SetQuotaCatchUpEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}

	// All targets exhausted: skip the round, mark check state skipped, no message.
	sched.tick(ctx)
	sched.waitPendingFires()
	eng.Wait()

	got, err := st.GetSchedule(ctx, sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastRunAt != nil {
		t.Fatalf("all-exhausted schedule must not run, got LastRunAt=%v", got.LastRunAt)
	}
	if got.LastCheckStatus != "skipped" || !strings.Contains(got.LastCheckSummary, "顺延至") {
		t.Fatalf("expected skipped check state with deferral summary, got status=%q summary=%q", got.LastCheckStatus, got.LastCheckSummary)
	}
	if got.LastStatus == "error" {
		t.Fatalf("quota skip must not set error status")
	}
	pending := sched.ListQuotaCatchUpPending(ctx)
	if len(pending) != 1 || pending[0].ScheduleID != sc.ID {
		t.Fatalf("expected pending catch-up, got %+v", pending)
	}

	// Still exhausted on the next tick: pending stays, nothing fires.
	sched.tick(ctx)
	sched.waitPendingFires()
	eng.Wait()
	if len(sched.ListQuotaCatchUpPending(ctx)) != 1 {
		t.Fatal("pending catch-up should remain while quota exhausted")
	}

	// Quota recovers: catch-up runs once and pending is cleared.
	exhausted.Store(false)
	sched.tick(ctx)
	sched.waitPendingFires()
	eng.Wait()

	got = waitScheduleTerminal(t, st, sc.ID)
	if got.LastRunAt == nil {
		t.Fatal("expected catch-up run after quota recovery")
	}
	if got.LastStatus != "ok" {
		t.Fatalf("expected catch-up run status ok, got %q (err=%q)", got.LastStatus, got.LastError)
	}
	if len(sched.ListQuotaCatchUpPending(ctx)) != 0 {
		t.Fatal("expected pending catch-up cleared after firing")
	}
}

func waitScheduleTerminal(t *testing.T, st *store.Store, scheduleID string) store.Schedule {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		got, err := st.GetSchedule(context.Background(), scheduleID)
		if err != nil {
			t.Fatal(err)
		}
		if got.LastStatus != "" && got.LastStatus != "running" {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("schedule status stayed %q", got.LastStatus)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSchedulerQuotaCatchUpDisabledDoesNotAutoRun(t *testing.T) {
	t.Parallel()
	st, eng, sched := setupSchedulerTest(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	sched.setNowFn(func() time.Time { return now })

	due := now.Add(-30 * time.Second)
	sc, err := st.CreateSchedule(ctx, store.Schedule{
		Name: "quota-skip-no-catchup", CronExpr: "0 10 * * *", Timezone: "UTC",
		Prompt: "run", AgentIDs: []string{"mock"}, TopicMode: store.ScheduleTopicReuse,
		FreshSession: true, Enabled: true, NextRunAt: &due,
	})
	if err != nil {
		t.Fatal(err)
	}
	resetAt := now.Add(2 * time.Hour)
	eng.SetAgentReadinessResolver(func(_ context.Context, agents []store.Agent) []store.Agent {
		out := make([]store.Agent, len(agents))
		copy(out, agents)
		for i := range out {
			out[i].QuotaExhausted = true
			cp := resetAt
			out[i].QuotaResetAt = &cp
		}
		return out
	})
	sched.tick(ctx)
	sched.waitPendingFires()
	eng.Wait()

	// Recovery with catch-up off must not trigger the skipped round.
	eng.SetAgentReadinessResolver(nil)
	sched.tick(ctx)
	sched.waitPendingFires()
	eng.Wait()
	got, err := st.GetSchedule(ctx, sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastRunAt != nil {
		t.Fatalf("catch-up disabled must not run skipped schedule, got LastRunAt=%v", got.LastRunAt)
	}
	if len(sched.ListQuotaCatchUpPending(ctx)) != 0 {
		t.Fatal("disabled mode must not keep pending entries")
	}
}
