package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/store"
)

// schedules.go imports enabled v1 dynamic reminders (host scheduler
// dynamic_task_defs) into the v2 schedules table.
//
// The v1 host scheduler keeps every timed obligation as a dynamic task def
// whose trigger JSON is either a recurring cron expression or a one-shot
// fireAt timestamp. Only recurring cron triggers map onto v2 schedules; a
// one-shot reminder has no faithful v2 cron equivalent, so it is reported in
// the result (and in the open-items export) instead of being silently
// dropped or distorted into a recurring job. The reminder message becomes
// the v2 schedule prompt, the label becomes the name, and the v1 delivery
// thread is kept as a reuse-mode topic reference: topics imported by
// ImportTranscripts reuse v1 thread IDs, so a migrated reminder fires into
// the same conversation. Import is idempotent per def ID.
const v1SchedulesRODSN = "?mode=ro&_pragma=busy_timeout(1000)&_pragma=query_only(ON)"

// SchedulesImportResult reports what one ImportSchedules run did.
type SchedulesImportResult struct {
	DefsScanned       int               `json:"defsScanned"`
	DisabledSkipped   int               `json:"disabledSkipped"`
	SchedulesImported int               `json:"schedulesImported"`
	SchedulesUpdated  int               `json:"schedulesUpdated"`
	SchedulesSkipped  int               `json:"schedulesSkipped"`
	OneShotReminders  []OneShotReminder `json:"oneShotReminders,omitempty"`
	Errors            []string          `json:"errors,omitempty"`
}

// OneShotReminder is a v1 reminder that cannot become a v2 cron schedule;
// the operator re-creates it consciously after cutover (or drops it).
type OneShotReminder struct {
	ID          string `json:"id"`
	Label       string `json:"label,omitempty"`
	FireAt      string `json:"fireAt"`
	TargetCatID string `json:"targetCatId,omitempty"`
	ThreadID    string `json:"threadId,omitempty"`
}

type v1ReminderTrigger struct {
	Type       string `json:"type"`
	Expression string `json:"expression"`
	Timezone   string `json:"timezone"`
	FireAt     int64  `json:"fireAt"`
}

type v1ReminderParams struct {
	Message     string `json:"message"`
	TargetCatID string `json:"targetCatId"`
}

type v1ReminderDisplay struct {
	Label       string `json:"label"`
	Category    string `json:"category"`
	Description string `json:"description"`
}

type v1DynamicDef struct {
	ID               string
	TemplateID       string
	TriggerRaw       string
	ParamsRaw        string
	DisplayRaw       string
	DeliveryThreadID sql.NullString
	Enabled          int
	CreatedBy        string
}

// TriggerPolicy validates and normalizes one recurring v1 trigger before it
// is written to the v2 store. It returns the timezone to persist ("" lets the
// store apply its default) or an error that rejects the def. Migration
// tooling stays dependency-free: the caller injects the policy, e.g. the CLI
// wires the scheduler cron parser here.
type TriggerPolicy func(triggerType, cronExpr, timezone string) (string, error)

// ImportSchedules copies enabled recurring v1 reminders from the v1 host
// scheduler database into the v2 schedules table, preserving def IDs.
func ImportSchedules(ctx context.Context, st *store.Store, schedulerDBPath string, triggerPolicy TriggerPolicy) (SchedulesImportResult, error) {
	res := SchedulesImportResult{}
	if strings.TrimSpace(schedulerDBPath) == "" {
		return res, errors.New("missing v1 scheduler database path")
	}
	if !exists(schedulerDBPath, false) {
		return res, fmt.Errorf("scheduler database not found: %s", schedulerDBPath)
	}
	db, err := sql.Open("sqlite", v1SQLiteFileURI(schedulerDBPath)+v1SchedulesRODSN)
	if err != nil {
		return res, fmt.Errorf("open v1 scheduler db: %w", err)
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT id, template_id, trigger_json, params_json, display_json,
		delivery_thread_id, enabled, created_by
		FROM dynamic_task_defs ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return res, fmt.Errorf("query dynamic_task_defs: %w", err)
	}
	defer rows.Close()
	defs := []v1DynamicDef{}
	for rows.Next() {
		var def v1DynamicDef
		if err := rows.Scan(&def.ID, &def.TemplateID, &def.TriggerRaw, &def.ParamsRaw, &def.DisplayRaw,
			&def.DeliveryThreadID, &def.Enabled, &def.CreatedBy); err != nil {
			return res, err
		}
		defs = append(defs, def)
	}
	if err := rows.Err(); err != nil {
		return res, err
	}

	for _, def := range defs {
		res.DefsScanned++
		if def.Enabled != 1 {
			res.DisabledSkipped++
			continue
		}
		var trig v1ReminderTrigger
		if err := json.Unmarshal([]byte(def.TriggerRaw), &trig); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: trigger: %v", def.ID, err))
			continue
		}
		var params v1ReminderParams
		_ = json.Unmarshal([]byte(def.ParamsRaw), &params)
		var display v1ReminderDisplay
		_ = json.Unmarshal([]byte(def.DisplayRaw), &display)

		switch trig.Type {
		case "cron":
			if err := importCronSchedule(ctx, st, def, trig, params, display, triggerPolicy, &res); err != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", def.ID, err))
			}
		case "once":
			res.OneShotReminders = append(res.OneShotReminders, OneShotReminder{
				ID:          def.ID,
				Label:       display.Label,
				FireAt:      time.UnixMilli(trig.FireAt).UTC().Format(time.RFC3339),
				TargetCatID: params.TargetCatID,
				ThreadID:    def.DeliveryThreadID.String,
			})
		default:
			res.Errors = append(res.Errors, fmt.Sprintf("%s: unknown trigger type %q", def.ID, trig.Type))
		}
	}
	return res, nil
}

func importCronSchedule(ctx context.Context, st *store.Store, def v1DynamicDef, trig v1ReminderTrigger,
	params v1ReminderParams, display v1ReminderDisplay, triggerPolicy TriggerPolicy, res *SchedulesImportResult) error {
	tz := strings.TrimSpace(trig.Timezone)
	if triggerPolicy != nil {
		normalized, pErr := triggerPolicy(trig.Type, strings.TrimSpace(trig.Expression), tz)
		if pErr != nil {
			return pErr
		}
		tz = normalized
	}
	sched := store.Schedule{
		ID:           def.ID,
		Name:         truncateRunes(strings.TrimSpace(display.Label), maxImportTitleRunes),
		CronExpr:     strings.TrimSpace(trig.Expression),
		Timezone:     tz,
		Prompt:       strings.TrimSpace(params.Message),
		TopicMode:    store.ScheduleTopicReuse,
		TopicID:      strings.TrimSpace(def.DeliveryThreadID.String),
		FreshSession: true,
		Enabled:      true,
	}
	if sched.Prompt == "" {
		sched.Prompt = strings.TrimSpace(display.Description)
	}
	if sched.Prompt == "" {
		return errors.New("reminder has neither params.message nor display.description")
	}
	if strings.TrimSpace(params.TargetCatID) != "" {
		sched.AgentIDs = []string{strings.TrimSpace(params.TargetCatID)}
	} else {
		sched.AgentIDs = []string{}
	}

	existing, err := st.GetSchedule(ctx, sched.ID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		if _, err := st.CreateSchedule(ctx, sched); err != nil {
			return err
		}
		res.SchedulesImported++
	case err != nil:
		return err
	default:
		if schedulesEqual(existing, sched) {
			res.SchedulesSkipped++
			return nil
		}
		existing.Name = sched.Name
		existing.CronExpr = sched.CronExpr
		existing.Timezone = sched.Timezone
		existing.Prompt = sched.Prompt
		existing.AgentIDs = sched.AgentIDs
		existing.TopicMode = sched.TopicMode
		existing.TopicID = sched.TopicID
		existing.Enabled = true
		if _, err := st.UpdateSchedule(ctx, existing); err != nil {
			return err
		}
		res.SchedulesUpdated++
	}
	return nil
}

func schedulesEqual(a store.Schedule, b store.Schedule) bool {
	return a.Name == b.Name && a.CronExpr == b.CronExpr && a.Timezone == b.Timezone &&
		a.Prompt == b.Prompt && a.TopicMode == b.TopicMode && a.TopicID == b.TopicID &&
		a.Enabled == b.Enabled && strings.Join(a.AgentIDs, ",") == strings.Join(b.AgentIDs, ",")
}
