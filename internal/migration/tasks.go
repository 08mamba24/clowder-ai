package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/meow-club/clowder-ai-air/internal/sqliteutil"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// tasks.go exports the v1 open-items report: the conclusion layer of what
// is still unfinished in the v1 runtime at cutover time. It reads v1 task
// hashes, turn-execution obligations and enabled scheduler reminders (with
// their last run-ledger outcome), and renders a machine JSON plus a human
// Markdown report. It intentionally does not migrate work detail: v2 has no
// task system, so unfinished v1 work is re-admitted consciously from this
// list instead of being copied into a shape v2 cannot represent.

// OpenItemsOptions configures one open-items export.
type OpenItemsOptions struct {
	RedisAddr   string // v1 Redis address, e.g. 127.0.0.1:6399
	RedisPrefix string // key prefix used by the v1 runtime, e.g. "cat-cafe"
	SchedulerDB string // optional path to the v1 host scheduler sqlite
}

// OpenItemsReport is the full conclusion-layer snapshot.
type OpenItemsReport struct {
	GeneratedAt string            `json:"generatedAt"`
	RedisAddr   string            `json:"redisAddr,omitempty"`
	SchedulerDB string            `json:"schedulerDb,omitempty"`
	Tasks       []OpenTask        `json:"tasks"`
	Reminders   []OpenReminder    `json:"reminders,omitempty"`
	TurnExec    TurnExecOpenItems `json:"turnExec"`
	Summary     OpenItemsSummary  `json:"summary"`
	Warnings    []string          `json:"warnings,omitempty"`
}

// OpenTask is one non-done v1 task reduced to what a v2-side operator needs
// to re-admit the work consciously.
type OpenTask struct {
	ID                    string         `json:"id"`
	Kind                  string         `json:"kind"`
	Status                string         `json:"status"`
	Title                 string         `json:"title"`
	OwnerCatID            string         `json:"ownerCatId,omitempty"`
	ThreadID              string         `json:"threadId,omitempty"`
	SubjectKey            string         `json:"subjectKey,omitempty"`
	Why                   string         `json:"why,omitempty"`
	CreatedBy             string         `json:"createdBy,omitempty"`
	CreatedAt             string         `json:"createdAt,omitempty"`
	UpdatedAt             string         `json:"updatedAt,omitempty"`
	ExecutionBound        bool           `json:"executionBound,omitempty"`
	PluginWaitExpiresAt   string         `json:"pluginWaitExpiresAt,omitempty"`
	Probe                 string         `json:"probe,omitempty"`
	ResolveMode           string         `json:"resolveMode,omitempty"`
	AwaitingAutomation    bool           `json:"awaitingAutomation,omitempty"`
	AutomationWaitOutcome bool           `json:"automationWaitOutcome,omitempty"`
	Entrusted             *OpenEntrusted `json:"entrusted,omitempty"`
}

// OpenEntrusted carries the entrusted-work conclusion fields.
type OpenEntrusted struct {
	IntendedOutcome  string `json:"intendedOutcome,omitempty"`
	ProgressSummary  string `json:"progressSummary,omitempty"`
	NextStep         string `json:"nextStep,omitempty"`
	ClosureState     string `json:"closureState,omitempty"`
	ClosureCondition string `json:"closureCondition,omitempty"`
}

// OpenReminder is one enabled v1 scheduler reminder (cron or one-shot).
type OpenReminder struct {
	ID             string `json:"id"`
	Label          string `json:"label,omitempty"`
	TriggerType    string `json:"triggerType"`
	Detail         string `json:"detail"`
	Timezone       string `json:"timezone,omitempty"`
	TargetCatID    string `json:"targetCatId,omitempty"`
	ThreadID       string `json:"threadId,omitempty"`
	CreatedBy      string `json:"createdBy,omitempty"`
	LastRunOutcome string `json:"lastRunOutcome,omitempty"`
	LastRunAt      string `json:"lastRunAt,omitempty"`
	LastRunError   string `json:"lastRunError,omitempty"`
}

// TurnExecOpenItems lists unfinished turn-execution obligations.
type TurnExecOpenItems struct {
	Running          []string `json:"running"`
	ResponsePending  []string `json:"responsePending"`
	ContinuationOwed []string `json:"continuationOwed"`
}

// OpenItemsSummary aggregates counts for a quick glance.
type OpenItemsSummary struct {
	TasksScanned          int            `json:"tasksScanned"`
	TasksOpen             int            `json:"tasksOpen"`
	TasksByStatus         map[string]int `json:"tasksByStatus,omitempty"`
	TasksByKind           map[string]int `json:"tasksByKind,omitempty"`
	RemindersEnabled      int            `json:"remindersEnabled"`
	TurnsRunning          int            `json:"turnsRunning"`
	TurnsResponsePending  int            `json:"turnsResponsePending"`
	TurnsContinuationOwed int            `json:"turnsContinuationOwed"`
}

// ExportOpenItems reads v1 Redis and (optionally) the v1 host scheduler
// database and renders the open-items report.
func ExportOpenItems(ctx context.Context, opts OpenItemsOptions) (OpenItemsReport, error) {
	report := OpenItemsReport{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		RedisAddr:   opts.RedisAddr,
		SchedulerDB: opts.SchedulerDB,
		TurnExec:    TurnExecOpenItems{Running: []string{}, ResponsePending: []string{}, ContinuationOwed: []string{}},
		Summary:     OpenItemsSummary{TasksByStatus: map[string]int{}, TasksByKind: map[string]int{}},
	}
	if strings.TrimSpace(opts.RedisAddr) == "" {
		return report, fmt.Errorf("missing redis address")
	}
	prefix := strings.TrimSpace(opts.RedisPrefix)
	if prefix == "" {
		prefix = "cat-cafe"
	}

	c, err := dialRedisRO(opts.RedisAddr)
	if err != nil {
		return report, err
	}
	defer c.Close()

	keys, err := c.scanAll(prefix + ":task:*")
	if err != nil {
		return report, err
	}
	for _, key := range keys {
		data, err := c.hgetall(key)
		if err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("%s: %v", key, err))
			continue
		}
		if data["id"] == "" {
			continue
		}
		report.Summary.TasksScanned++
		status := data["status"]
		if status == "" {
			status = "todo"
		}
		kind := data["kind"]
		if kind == "" {
			kind = "work"
		}
		report.Summary.TasksByStatus[status]++
		report.Summary.TasksByKind[kind]++
		if status == "done" {
			continue
		}
		report.Tasks = append(report.Tasks, buildOpenTask(data))
	}
	if report.Summary.TasksScanned == 0 {
		report.Warnings = append(report.Warnings, fmt.Sprintf("前缀 %q 下没有找到任何任务键；确认 --prefix 是否为 v1 运行时的键前缀（默认 cat-cafe）", prefix))
	}
	sort.Slice(report.Tasks, func(i, j int) bool {
		if report.Tasks[i].UpdatedAt != report.Tasks[j].UpdatedAt {
			return report.Tasks[i].UpdatedAt > report.Tasks[j].UpdatedAt
		}
		return report.Tasks[i].ID < report.Tasks[j].ID
	})

	for _, suffix := range []struct {
		field *[]string
		key   string
	}{
		{&report.TurnExec.Running, ":turnexec:running"},
		{&report.TurnExec.ResponsePending, ":turnexec:response-pending"},
		{&report.TurnExec.ContinuationOwed, ":turnexec:sleep-continuation-owed"},
	} {
		members, err := c.members(prefix + suffix.key)
		if err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("%s: %v", suffix.key, err))
			continue
		}
		sort.Strings(members)
		*suffix.field = members
	}
	report.Summary.TurnsRunning = len(report.TurnExec.Running)
	report.Summary.TurnsResponsePending = len(report.TurnExec.ResponsePending)
	report.Summary.TurnsContinuationOwed = len(report.TurnExec.ContinuationOwed)

	if strings.TrimSpace(opts.SchedulerDB) != "" {
		reminders, err := loadOpenReminders(ctx, opts.SchedulerDB)
		if err != nil {
			return report, err
		}
		report.Reminders = reminders
		report.Summary.RemindersEnabled = len(reminders)
	}

	if report.Tasks == nil {
		report.Tasks = []OpenTask{}
	}
	report.Summary.TasksOpen = len(report.Tasks)
	return report, nil
}

func buildOpenTask(data map[string]string) OpenTask {
	task := OpenTask{
		ID:          data["id"],
		Kind:        orDefault(data["kind"], "work"),
		Status:      orDefault(data["status"], "todo"),
		Title:       data["title"],
		OwnerCatID:  data["ownerCatId"],
		ThreadID:    data["threadId"],
		SubjectKey:  data["subjectKey"],
		Why:         data["why"],
		CreatedBy:   data["createdBy"],
		CreatedAt:   formatV1Millis(data["createdAt"]),
		UpdatedAt:   formatV1Millis(data["updatedAt"]),
		Probe:       data["probe"],
		ResolveMode: data["resolveMode"],
	}
	if data["executionRef"] != "" {
		task.ExecutionBound = true
	}
	if data["pluginWait"] != "" {
		var wait struct {
			Await struct {
				ExpiresAt int64 `json:"expiresAt"`
			} `json:"await"`
		}
		if err := json.Unmarshal([]byte(data["pluginWait"]), &wait); err == nil && wait.Await.ExpiresAt > 0 {
			task.PluginWaitExpiresAt = time.UnixMilli(wait.Await.ExpiresAt).UTC().Format(time.RFC3339)
		}
	}
	if data["automationState"] != "" {
		var auto map[string]any
		if err := json.Unmarshal([]byte(data["automationState"]), &auto); err == nil {
			_, task.AwaitingAutomation = auto["await"]
			_, task.AutomationWaitOutcome = auto["waitOutcome"]
		}
	}
	if data["entrustedWork"] != "" {
		var entrusted struct {
			IntendedOutcome string `json:"intendedOutcome"`
			Progress        struct {
				Summary  string `json:"summary"`
				NextStep string `json:"nextStep"`
			} `json:"progress"`
			Closure struct {
				State     string `json:"state"`
				Condition string `json:"condition"`
			} `json:"closure"`
		}
		if err := json.Unmarshal([]byte(data["entrustedWork"]), &entrusted); err == nil {
			task.Entrusted = &OpenEntrusted{
				IntendedOutcome:  entrusted.IntendedOutcome,
				ProgressSummary:  entrusted.Progress.Summary,
				NextStep:         entrusted.Progress.NextStep,
				ClosureState:     entrusted.Closure.State,
				ClosureCondition: entrusted.Closure.Condition,
			}
		}
	}
	return task
}

// loadOpenReminders lists enabled scheduler defs with their last run-ledger
// outcome so the report shows both the obligation and its recent health.
func loadOpenReminders(ctx context.Context, path string) ([]OpenReminder, error) {
	if !exists(path, false) {
		return nil, fmt.Errorf("scheduler database not found: %s", path)
	}
	db, err := sql.Open("sqlite", sqliteutil.FileURI(path)+v1SchedulesRODSN)
	if err != nil {
		return nil, fmt.Errorf("open v1 scheduler db: %w", err)
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT d.id, d.trigger_json, d.params_json, d.display_json,
		d.delivery_thread_id, d.created_by,
		(SELECT l.outcome FROM task_run_ledger l WHERE l.task_id = d.id ORDER BY l.id DESC LIMIT 1),
		(SELECT l.started_at FROM task_run_ledger l WHERE l.task_id = d.id ORDER BY l.id DESC LIMIT 1),
		(SELECT l.error_summary FROM task_run_ledger l WHERE l.task_id = d.id ORDER BY l.id DESC LIMIT 1)
		FROM dynamic_task_defs d WHERE d.enabled = 1
		ORDER BY d.created_at ASC, d.id ASC`)
	if err != nil {
		return nil, fmt.Errorf("query dynamic_task_defs: %w", err)
	}
	defer rows.Close()
	out := []OpenReminder{}
	for rows.Next() {
		var (
			id, triggerRaw, paramsRaw, displayRaw, createdBy string
			thread, outcome, startedAt, errorSummary         sql.NullString
		)
		if err := rows.Scan(&id, &triggerRaw, &paramsRaw, &displayRaw, &thread, &createdBy,
			&outcome, &startedAt, &errorSummary); err != nil {
			return nil, err
		}
		reminder := OpenReminder{ID: id, CreatedBy: createdBy, ThreadID: thread.String,
			LastRunOutcome: outcome.String, LastRunAt: startedAt.String, LastRunError: errorSummary.String}
		var trig v1ReminderTrigger
		if err := json.Unmarshal([]byte(triggerRaw), &trig); err == nil {
			reminder.TriggerType = trig.Type
			reminder.Timezone = trig.Timezone
			if trig.Type == "cron" {
				reminder.Detail = trig.Expression
			} else if trig.Type == "once" && trig.FireAt > 0 {
				reminder.Detail = time.UnixMilli(trig.FireAt).UTC().Format(time.RFC3339)
			}
		}
		var params v1ReminderParams
		if err := json.Unmarshal([]byte(paramsRaw), &params); err == nil {
			reminder.TargetCatID = params.TargetCatID
		}
		var display v1ReminderDisplay
		if err := json.Unmarshal([]byte(displayRaw), &display); err == nil {
			reminder.Label = display.Label
		}
		out = append(out, reminder)
	}
	return out, rows.Err()
}

func orDefault(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func formatV1Millis(raw string) string {
	ms, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

// RenderOpenItemsMarkdown renders the human-readable checklist.
func RenderOpenItemsMarkdown(r OpenItemsReport) string {
	var b strings.Builder
	b.WriteString("# v1 未完结清单（open items）\n\n")
	fmt.Fprintf(&b, "- 生成时间：%s\n", r.GeneratedAt)
	if r.RedisAddr != "" {
		fmt.Fprintf(&b, "- Redis：%s\n", r.RedisAddr)
	}
	if r.SchedulerDB != "" {
		fmt.Fprintf(&b, "- 调度库：%s\n", r.SchedulerDB)
	}
	b.WriteString("\n## 概览\n\n")
	fmt.Fprintf(&b, "- 扫描任务 %d 个，未完结 %d 个\n", r.Summary.TasksScanned, r.Summary.TasksOpen)
	if len(r.Summary.TasksByStatus) > 0 {
		statuses := make([]string, 0, len(r.Summary.TasksByStatus))
		for s := range r.Summary.TasksByStatus {
			statuses = append(statuses, s)
		}
		sort.Strings(statuses)
		parts := make([]string, 0, len(statuses))
		for _, s := range statuses {
			parts = append(parts, fmt.Sprintf("%s %d", s, r.Summary.TasksByStatus[s]))
		}
		fmt.Fprintf(&b, "  - 未完结按状态：%s\n", strings.Join(parts, " / "))
	}
	fmt.Fprintf(&b, "- 调度提醒（enabled）%d 个\n", r.Summary.RemindersEnabled)
	fmt.Fprintf(&b, "- turn 执行：running %d / response-pending %d / sleep-continuation-owed %d\n",
		r.Summary.TurnsRunning, r.Summary.TurnsResponsePending, r.Summary.TurnsContinuationOwed)

	b.WriteString("\n## 未完结任务\n\n")
	if len(r.Tasks) == 0 {
		b.WriteString("（无）\n")
	}
	for _, t := range r.Tasks {
		fmt.Fprintf(&b, "### [%s] %s\n\n", t.Status, oneLine(t.Title))
		fmt.Fprintf(&b, "- id：%s；kind：%s；owner：%s；thread：%s\n", t.ID, t.Kind, t.OwnerCatID, t.ThreadID)
		if t.SubjectKey != "" {
			fmt.Fprintf(&b, "- subject：%s\n", t.SubjectKey)
		}
		if t.CreatedAt != "" || t.UpdatedAt != "" {
			fmt.Fprintf(&b, "- 创建：%s；更新：%s\n", t.CreatedAt, t.UpdatedAt)
		}
		if t.Why != "" {
			fmt.Fprintf(&b, "- why：%s\n", oneLine(t.Why))
		}
		if t.Entrusted != nil {
			if t.Entrusted.IntendedOutcome != "" {
				fmt.Fprintf(&b, "- 目标：%s\n", oneLine(t.Entrusted.IntendedOutcome))
			}
			if t.Entrusted.ProgressSummary != "" {
				fmt.Fprintf(&b, "- 进展：%s\n", oneLine(t.Entrusted.ProgressSummary))
			}
			if t.Entrusted.NextStep != "" {
				fmt.Fprintf(&b, "- 下一步：%s\n", oneLine(t.Entrusted.NextStep))
			}
			if t.Entrusted.ClosureState != "" {
				fmt.Fprintf(&b, "- 收口：%s（%s）\n", t.Entrusted.ClosureState, oneLine(t.Entrusted.ClosureCondition))
			}
		}
		waits := []string{}
		if t.ExecutionBound {
			waits = append(waits, "切换时有在途执行绑定")
		}
		if t.PluginWaitExpiresAt != "" {
			waits = append(waits, "pluginWait 至 "+t.PluginWaitExpiresAt)
		}
		if t.AwaitingAutomation {
			waits = append(waits, "automation await 挂起")
		}
		if t.AutomationWaitOutcome {
			waits = append(waits, "automation waitOutcome 待投递")
		}
		if t.Probe != "" {
			waits = append(waits, "probe："+oneLine(t.Probe))
		}
		if t.ResolveMode != "" {
			waits = append(waits, "resolveMode："+t.ResolveMode)
		}
		if len(waits) > 0 {
			fmt.Fprintf(&b, "- 等待：%s\n", strings.Join(waits, "；"))
		}
		b.WriteString("\n")
	}

	b.WriteString("## 调度提醒（enabled）\n\n")
	if len(r.Reminders) == 0 {
		b.WriteString("（无）\n")
	}
	for _, m := range r.Reminders {
		fmt.Fprintf(&b, "### %s\n\n", oneLine(m.Label))
		fmt.Fprintf(&b, "- id：%s；触发：%s %s；时区：%s\n", m.ID, m.TriggerType, m.Detail, m.Timezone)
		if m.TargetCatID != "" || m.ThreadID != "" {
			fmt.Fprintf(&b, "- 目标：%s；thread：%s\n", m.TargetCatID, m.ThreadID)
		}
		if m.LastRunOutcome != "" {
			fmt.Fprintf(&b, "- 末次执行：%s（%s）\n", m.LastRunOutcome, m.LastRunAt)
		}
		if m.LastRunError != "" {
			fmt.Fprintf(&b, "- 末次错误：%s\n", oneLine(m.LastRunError))
		}
		b.WriteString("\n")
	}

	b.WriteString("## turn 执行未完结\n\n")
	fmt.Fprintf(&b, "- running：%s\n", idsOrNone(r.TurnExec.Running))
	fmt.Fprintf(&b, "- response-pending：%s\n", idsOrNone(r.TurnExec.ResponsePending))
	fmt.Fprintf(&b, "- sleep-continuation-owed：%s\n", idsOrNone(r.TurnExec.ContinuationOwed))

	if len(r.Warnings) > 0 {
		b.WriteString("\n## 采集警告\n\n")
		for _, w := range r.Warnings {
			fmt.Fprintf(&b, "- %s\n", w)
		}
	}
	return b.String()
}

func idsOrNone(ids []string) string {
	if len(ids) == 0 {
		return "（无）"
	}
	return strings.Join(ids, ", ")
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// WriteOpenItems writes the JSON and Markdown artifacts of one export into
// outDir and returns their paths.
func WriteOpenItems(r OpenItemsReport, outDir string) (jsonPath string, mdPath string, err error) {
	if strings.TrimSpace(outDir) == "" {
		return "", "", fmt.Errorf("missing output directory")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", "", err
	}
	jsonBytes, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", "", err
	}
	jsonPath = filepath.Join(outDir, "open-items.json")
	if err := os.WriteFile(jsonPath, append(jsonBytes, '\n'), 0o644); err != nil {
		return "", "", err
	}
	mdPath = filepath.Join(outDir, "open-items.md")
	if err := os.WriteFile(mdPath, []byte(RenderOpenItemsMarkdown(r)), 0o644); err != nil {
		return "", "", err
	}
	return jsonPath, mdPath, nil
}
