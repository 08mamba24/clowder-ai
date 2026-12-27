package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/sqliteutil"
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
// the v2 schedule prompt and the label becomes the name. The v1 delivery
// thread and target member are validated against the v2 database before
// being referenced: a missing topic or member is dropped with a warning
// instead of leaving the schedule pointing at nothing (a dangling reuse
// topic makes every fire fail hard in v2).
//
// An existing v2 schedule is never overwritten: identical defs are skipped,
// diverging defs are reported as conflicts with the v2 values kept, so a
// re-run can neither clobber v2-side edits nor force-re-enable a schedule
// an operator has disabled. Import is idempotent per def ID.
const v1SchedulesRODSN = "?mode=ro&_pragma=busy_timeout(1000)&_pragma=query_only(ON)"

// SchedulesImportResult reports what one ImportSchedules run did.
type SchedulesImportResult struct {
	DefsScanned       int                `json:"defsScanned"`
	DisabledSkipped   int                `json:"disabledSkipped"`
	SchedulesImported int                `json:"schedulesImported"`
	SchedulesSkipped  int                `json:"schedulesSkipped"`
	Conflicts         []ScheduleConflict `json:"conflicts,omitempty"`
	OneShotReminders  []OneShotReminder  `json:"oneShotReminders,omitempty"`
	Warnings          []string           `json:"warnings,omitempty"`
	Errors            []string           `json:"errors,omitempty"`
}

// ScheduleConflict is an enabled def whose content differs from an existing
// v2 schedule with the same ID. The v2 row is kept untouched; the operator
// resolves the divergence consciously.
type ScheduleConflict struct {
	ID           string   `json:"id"`
	Name         string   `json:"name,omitempty"`
	FieldsDiffer []string `json:"fieldsDiffer"`
	Note         string   `json:"note"`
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
// is written to the v2 store. It returns the timezone to persist ("" lets
// the store apply its default), an optional non-fatal warning (e.g. a
// fallback timezone) and an error that rejects the def. Migration tooling
// stays dependency-free: the caller injects the policy, e.g. the CLI wires
// the scheduler cron parser here.
type TriggerPolicy func(triggerType, cronExpr, timezone string) (tz string, warning string, err error)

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
	db, err := sql.Open("sqlite", sqliteutil.FileURI(schedulerDBPath)+v1SchedulesRODSN)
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
		normalized, warning, pErr := triggerPolicy(trig.Type, strings.TrimSpace(trig.Expression), tz)
		if pErr != nil {
			return pErr
		}
		if warning != "" {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: %s", def.ID, warning))
		}
		tz = normalized
	}
	sched := store.Schedule{
		ID:           def.ID,
		Name:         store.TruncateRunes(strings.TrimSpace(display.Label), maxImportTitleRunes),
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

	// v2 fires a reuse-mode schedule with a dangling topic ID into a hard
	// error on every run, so a reference that does not exist in this v2
	// database is dropped with a warning rather than imported.
	if sched.TopicID != "" {
		// The transcripts importer gives topics store-generated IDs and keeps
		// the v1 identity in external_key, so the schedule must reference the
		// real v2 topic ID — looking the v1 thread ID up directly would never
		// match and would drop every delivery-topic reference.
		found, err := st.GetTopicByExternalKey(ctx, v1ThreadExternalKey(sched.TopicID))
		switch {
		case err == nil:
			sched.TopicID = found.ID
		case errors.Is(err, store.ErrNotFound):
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: 交付话题 %s 在 v2 库不存在（按 v1thread external_key 查找），已丢弃引用（首次触发时 v2 自动创建并绑定话题；先跑 import-transcripts 再导入可保留原话题）", sched.ID, sched.TopicID))
			sched.TopicID = ""
		default:
			return err
		}
	}
	keptAgents := make([]string, 0, len(sched.AgentIDs))
	for _, agentID := range sched.AgentIDs {
		if _, err := st.GetAgent(ctx, agentID); errors.Is(err, store.ErrNotFound) {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: 成员 %s 在 v2 库不存在，已从日程移除", sched.ID, agentID))
			continue
		} else if err != nil {
			return err
		}
		keptAgents = append(keptAgents, agentID)
	}
	sched.AgentIDs = keptAgents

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
		// Never overwrite a v2 row: an update path would clobber v2-side edits
		// and force-re-enable a schedule the operator disabled (same failure
		// class the upstream review flagged on the transcripts rebuild).
		if schedulesEqual(existing, sched) {
			res.SchedulesSkipped++
			return nil
		}
		res.Conflicts = append(res.Conflicts, ScheduleConflict{
			ID:           sched.ID,
			Name:         existing.Name,
			FieldsDiffer: scheduleDiffFields(existing, sched),
			Note:         "v2 现值已保留；如需按 v1 覆盖，请在 v2 侧修改或删除该日程后重跑导入",
		})
	}
	return nil
}

func scheduleDiffFields(a store.Schedule, b store.Schedule) []string {
	var out []string
	add := func(differs bool, name string) {
		if differs {
			out = append(out, name)
		}
	}
	add(a.Name != b.Name, "name")
	add(a.CronExpr != b.CronExpr, "cronExpr")
	add(a.Timezone != b.Timezone, "timezone")
	add(a.Prompt != b.Prompt, "prompt")
	add(a.TopicMode != b.TopicMode, "topicMode")
	add(a.TopicID != b.TopicID, "topicId")
	add(a.FreshSession != b.FreshSession, "freshSession")
	add(a.Enabled != b.Enabled, "enabled")
	add(strings.Join(a.AgentIDs, ",") != strings.Join(b.AgentIDs, ","), "agentIds")
	return out
}

func schedulesEqual(a store.Schedule, b store.Schedule) bool {
	return len(scheduleDiffFields(a, b)) == 0
}
