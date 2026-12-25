package migration

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/store"
)

// writeSchedulerFixture creates a minimal v1 host scheduler sqlite with the
// dynamic_task_defs columns the importer reads.
func writeSchedulerFixture(t *testing.T, defs []map[string]any) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "evidence.sqlite.scheduler.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE dynamic_task_defs (
		id TEXT PRIMARY KEY,
		template_id TEXT NOT NULL,
		trigger_json TEXT NOT NULL,
		params_json TEXT NOT NULL,
		display_json TEXT NOT NULL,
		delivery_thread_id TEXT,
		enabled INTEGER NOT NULL DEFAULT 1,
		created_by TEXT NOT NULL,
		created_at TEXT NOT NULL
	)`)
	if err != nil {
		t.Fatal(err)
	}
	for _, def := range defs {
		if _, err := db.Exec(`INSERT INTO dynamic_task_defs
			(id, template_id, trigger_json, params_json, display_json, delivery_thread_id, enabled, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, def["id"], def["templateId"], def["trigger"], def["params"], def["display"],
			def["thread"], def["enabled"], def["createdBy"], "2026-12-01T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func schedulerFixtureDefs(prompt string) []map[string]any {
	return []map[string]any{
		{
			"id": "dyn-cron", "templateId": "reminder", "enabled": 1, "createdBy": "astra63",
			"trigger": `{"type":"cron","expression":"17 9 1 * *","timezone":"Asia/Shanghai"}`,
			"params":  `{"message":"` + prompt + `","targetCatId":"cat-a"}`,
			"display": `{"label":"DSH 双仓上游兼容维护","category":"repo"}`,
			"thread":  "thread_t1",
		},
		{
			"id": "dyn-once", "templateId": "reminder", "enabled": 1, "createdBy": "mcode-glm54",
			"trigger": `{"type":"once","fireAt":1799213502722}`,
			"params":  `{"message":"三选一处置 hotfix PR","targetCatId":"cat-b"}`,
			"display": `{"label":"Hotfix 升级 review"}`,
			"thread":  "thread_t2",
		},
		{
			"id": "dyn-off", "templateId": "reminder", "enabled": 0, "createdBy": "astra63",
			"trigger": `{"type":"cron","expression":"0 10 * * *","timezone":"Asia/Shanghai"}`,
			"params":  `{"message":"停用任务"}`,
			"display": `{"label":"已停用"}`,
			"thread":  nil,
		},
		{
			"id": "dyn-bad", "templateId": "reminder", "enabled": 1, "createdBy": "astra63",
			"trigger": `{"type":"weird"}`,
			"params":  `{"message":"x"}`,
			"display": `{"label":"坏触发"}`,
			"thread":  nil,
		},
	}
}

// testTriggerPolicy mirrors the CLI-injected scheduler policy without
// importing the scheduler package (keeps the migration dependency graph flat).
func testTriggerPolicy(triggerType, cronExpr, timezone string) (string, string, error) {
	fields := strings.Fields(cronExpr)
	if len(fields) != 5 {
		return "", "", fmt.Errorf("cron %q: expected 5 cron fields, got %d", cronExpr, len(fields))
	}
	if strings.Contains(timezone, "Mars") {
		return "Asia/Shanghai", "时区 " + timezone + " 无效，回落到 Asia/Shanghai", nil
	}
	return timezone, "", nil
}

func TestMigrationImportSchedules(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	schedulerPath := writeSchedulerFixture(t, schedulerFixtureDefs("做双仓维护检查"))
	dbPath := filepath.Join(t.TempDir(), "clowder.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	res, err := ImportSchedules(ctx, st, schedulerPath, testTriggerPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if res.DefsScanned != 4 || res.DisabledSkipped != 1 {
		t.Fatalf("unexpected scan result: %+v", res)
	}
	if res.SchedulesImported != 1 || len(res.OneShotReminders) != 1 || len(res.Errors) != 1 {
		t.Fatalf("unexpected import result: %+v", res)
	}
	if res.OneShotReminders[0].ID != "dyn-once" || res.OneShotReminders[0].FireAt != "2027-01-06T05:31:42Z" {
		t.Fatalf("unexpected one-shot: %+v", res.OneShotReminders[0])
	}

	// References that do not exist in this v2 database are dropped with
	// warnings instead of leaving the schedule dangling.
	if len(res.Warnings) != 2 {
		t.Fatalf("expected topic+agent warnings, got: %+v", res.Warnings)
	}
	sched, err := st.GetSchedule(ctx, "dyn-cron")
	if err != nil {
		t.Fatal(err)
	}
	if sched.CronExpr != "17 9 1 * *" || sched.Timezone != "Asia/Shanghai" {
		t.Fatalf("unexpected cron: %+v", sched)
	}
	if sched.Prompt != "做双仓维护检查" || sched.Name != "DSH 双仓上游兼容维护" {
		t.Fatalf("unexpected content: %+v", sched)
	}
	if len(sched.AgentIDs) != 0 || sched.TopicID != "" {
		t.Fatalf("dangling references must be dropped: %+v", sched)
	}
	if !sched.Enabled || sched.TopicMode != store.ScheduleTopicReuse {
		t.Fatalf("unexpected scheduling: %+v", sched)
	}

	// Re-running against the same v2 database must skip, not duplicate.
	res2, err := ImportSchedules(ctx, st, schedulerPath, testTriggerPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if res2.SchedulesImported != 0 || res2.SchedulesSkipped != 1 || len(res2.Conflicts) != 0 {
		t.Fatalf("re-import should skip: %+v", res2)
	}

	// A v2-side edit must never be clobbered: divergence becomes a conflict
	// and the v2 values (including a disabled flag) survive.
	existing, err := st.GetSchedule(ctx, "dyn-cron")
	if err != nil {
		t.Fatal(err)
	}
	existing.Prompt = "v2 侧重写后的提示词"
	existing.Enabled = false
	if _, err := st.UpdateSchedule(ctx, existing); err != nil {
		t.Fatal(err)
	}
	changed := writeSchedulerFixture(t, schedulerFixtureDefs("做双仓维护检查，含回归"))
	res3, err := ImportSchedules(ctx, st, changed, testTriggerPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if res3.SchedulesImported != 0 || len(res3.Conflicts) != 1 {
		t.Fatalf("changed content must become a conflict: %+v", res3)
	}
	if got := res3.Conflicts[0]; got.ID != "dyn-cron" || !containsString(got.FieldsDiffer, "prompt") || !containsString(got.FieldsDiffer, "enabled") {
		t.Fatalf("unexpected conflict: %+v", got)
	}
	survived, err := st.GetSchedule(ctx, "dyn-cron")
	if err != nil {
		t.Fatal(err)
	}
	if survived.Prompt != "v2 侧重写后的提示词" || survived.Enabled {
		t.Fatalf("v2-side edit must survive re-import: %+v", survived)
	}

	// Missing scheduler database is a hard error.
	if _, err := ImportSchedules(ctx, st, filepath.Join(t.TempDir(), "nope.sqlite"), testTriggerPolicy); err == nil {
		t.Fatal("expected error for missing scheduler db")
	}
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func TestMigrationImportSchedulesKeepsExistingRefs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	schedulerPath := writeSchedulerFixture(t, schedulerFixtureDefs("做双仓维护检查"))
	dbPath := filepath.Join(t.TempDir(), "clowder.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// The imported topic owns a store-generated ID; the v1 delivery thread is
	// bound through external_key. The schedule must reference the real ID.
	if _, err := st.CreateTopic(ctx, store.Topic{ID: "tp-real-1", Title: "原交付话题", ExternalKey: "clowder:v1thread:thread_t1"}, nil); err != nil {
		t.Fatal(err)
	}
	res, err := ImportSchedules(ctx, st, schedulerPath, testTriggerPolicy)
	if err != nil {
		t.Fatal(err)
	}
	sched, err := st.GetSchedule(ctx, "dyn-cron")
	if err != nil {
		t.Fatal(err)
	}
	if sched.TopicID != "tp-real-1" {
		t.Fatalf("existing topic must be kept: %+v", sched)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "cat-a") {
		t.Fatalf("only the missing agent should warn: %+v", res.Warnings)
	}
}

func TestMigrationImportSchedulesValidation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	defs := []map[string]any{
		{
			"id": "dyn-badcron", "templateId": "reminder", "enabled": 1, "createdBy": "a",
			"trigger": `{"type":"cron","expression":"definitely not cron","timezone":"Asia/Shanghai"}`,
			"params":  `{"message":"x"}`,
			"display": `{"label":"坏 cron"}`,
			"thread":  nil,
		},
		{
			"id": "dyn-empty", "templateId": "reminder", "enabled": 1, "createdBy": "a",
			"trigger": `{"type":"cron","expression":"0 9 * * *","timezone":"Mars/Olympus"}`,
			"params":  `{"message":""}`,
			"display": `{"label":"空内容","description":""}`,
			"thread":  nil,
		},
	}
	path := writeSchedulerFixture(t, defs)
	dbPath := filepath.Join(t.TempDir(), "clowder.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	res, err := ImportSchedules(ctx, st, path, testTriggerPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if res.SchedulesImported != 0 || len(res.Errors) != 2 {
		t.Fatalf("both defs must be reported as errors: %+v", res)
	}
	if !strings.HasPrefix(res.Errors[0], "dyn-badcron: cron") {
		t.Fatalf("unexpected first error: %q", res.Errors[0])
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "Mars/Olympus") {
		t.Fatalf("invalid timezone must warn, not fall back silently: %+v", res.Warnings)
	}
}
