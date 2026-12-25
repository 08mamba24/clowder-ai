package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// taskFixtureHash is one v1 task hash reduced to the fields the exporter
// reads. Values mirror the real RedisTaskCodec shapes.
func taskFixtureHash(id, status string) map[string]string {
	hash := map[string]string{
		"id": id, "kind": "work", "status": status,
		"title":      "接入截图中的六个 AGY 模型选项",
		"ownerCatId": "astra63",
		"threadId":   "thread_owned_abc",
		"createdBy":  "astra63",
		"createdAt":  "1797177412057",
		"updatedAt":  "1797180155508",
	}
	if status == "todo" {
		hash["subjectKey"] = "entrusted:1960f661"
		hash["entrustedWork"] = `{` +
			`"intendedOutcome":"把截图中的六个 AGY 选项接入猫咖",` +
			`"progress":{"summary":"七位成员已接入","nextStep":"未逐只验证 Hub 聊天"},` +
			`"closure":{"state":"satisfied","condition":"用户执行正式配置后回读准确型号"}` +
			`}`
	}
	if status == "blocked" {
		hash["probe"] = `{"kind":"http_get","url":"https://example.com/health","expectStatus":200}`
		hash["resolveMode"] = "auto"
		hash["executionRef"] = `{"invocationId":"inv-7","parentInvocationId":"inv-6","catId":"astra63","threadId":"thread_owned_abc","sourceMessageId":null}`
		hash["pluginWait"] = `{"pluginInstanceId":"p1","generation":2,"userId":"default-user","catId":"astra63","threadId":"thread_owned_abc","await":{"generation":2,"expiresAt":1799000000000}}`
	}
	return hash
}

func hashToFlatReply(hash map[string]string) string {
	flat := make([]string, 0, len(hash)*2)
	for f, v := range hash {
		flat = append(flat, f, v)
	}
	return respArray(flat...)
}

func openItemsFakeRedis(t *testing.T, tasks map[string]map[string]string) *fakeRedis {
	return startFakeRedis(t, func(args []string) string {
		switch {
		case args[0] == "PING":
			return respSimple("PONG")
		case args[0] == "SCAN":
			keys := make([]string, 0, len(tasks))
			for id := range tasks {
				keys = append(keys, "cat-cafe:task:"+id)
			}
			return respScanReply("0", keys)
		case args[0] == "HGETALL" && strings.HasPrefix(args[1], "cat-cafe:task:"):
			id := strings.TrimPrefix(args[1], "cat-cafe:task:")
			return hashToFlatReply(tasks[id])
		case args[0] == "TYPE" && args[1] == "cat-cafe:turnexec:running":
			return respSimple("set")
		case args[0] == "SMEMBERS" && args[1] == "cat-cafe:turnexec:running":
			return respArray("inv-2", "inv-1")
		case args[0] == "TYPE" && args[1] == "cat-cafe:turnexec:response-pending":
			return respSimple("set")
		case args[0] == "SMEMBERS" && args[1] == "cat-cafe:turnexec:response-pending":
			return respArray("inv-9")
		case args[0] == "TYPE" && strings.HasPrefix(args[1], "cat-cafe:turnexec:"):
			return respSimple("none")
		}
		return respError("ERR unexpected " + strings.Join(args, " "))
	})
}

func openItemsSchedulerFixture(t *testing.T) string {
	path := filepath.Join(t.TempDir(), "evidence.sqlite.scheduler.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE dynamic_task_defs (
		id TEXT PRIMARY KEY, template_id TEXT NOT NULL, trigger_json TEXT NOT NULL,
		params_json TEXT NOT NULL, display_json TEXT NOT NULL, delivery_thread_id TEXT,
		enabled INTEGER NOT NULL DEFAULT 1, created_by TEXT NOT NULL, created_at TEXT NOT NULL
	)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE task_run_ledger (
		id INTEGER PRIMARY KEY AUTOINCREMENT, task_id TEXT NOT NULL, outcome TEXT NOT NULL,
		started_at TEXT NOT NULL, error_summary TEXT
	)`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO dynamic_task_defs
		(id, template_id, trigger_json, params_json, display_json, delivery_thread_id, enabled, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, "dyn-cron", "reminder", `{"type":"cron","expression":"17 9 1 * *","timezone":"Asia/Shanghai"}`,
		`{"message":"做双仓维护","targetCatId":"cat-yanyan61"}`, `{"label":"DSH 双仓上游兼容维护"}`,
		"thread_mvnew", 1, "astra63", "2026-12-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	ledger := []struct {
		outcome, startedAt, errSummary string
	}{{"RUN_FAILED", "2026-12-20T01:00:00Z", "watch script missing"}, {"RUN_DELIVERED", "2026-12-25T01:17:00Z", ""}}
	for _, row := range ledger {
		if _, err := db.Exec(`INSERT INTO task_run_ledger (task_id, outcome, started_at, error_summary) VALUES (?, ?, ?, ?)`,
			"dyn-cron", row.outcome, row.startedAt, row.errSummary); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestMigrationExportOpenItems(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tasks := map[string]map[string]string{
		"t-done":    taskFixtureHash("t-done", "done"),
		"t-todo":    taskFixtureHash("t-todo", "todo"),
		"t-blocked": taskFixtureHash("t-blocked", "blocked"),
	}
	fr := openItemsFakeRedis(t, tasks)
	schedulerPath := openItemsSchedulerFixture(t)

	report, err := ExportOpenItems(ctx, OpenItemsOptions{
		RedisAddr: fr.addr, RedisPrefix: "cat-cafe", SchedulerDB: schedulerPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.TasksScanned != 3 || report.Summary.TasksOpen != 2 {
		t.Fatalf("unexpected counts: %+v", report.Summary)
	}
	if report.Summary.TasksByStatus["done"] != 1 || report.Summary.TasksByStatus["todo"] != 1 || report.Summary.TasksByStatus["blocked"] != 1 {
		t.Fatalf("unexpected status tally: %+v", report.Summary.TasksByStatus)
	}
	if len(report.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %+v", report.Warnings)
	}

	byID := map[string]OpenTask{}
	for _, task := range report.Tasks {
		byID[task.ID] = task
	}
	if len(byID) != 2 {
		t.Fatalf("done task must be excluded: %+v", report.Tasks)
	}
	todo := byID["t-todo"]
	if todo.Entrusted == nil || todo.Entrusted.NextStep != "未逐只验证 Hub 聊天" {
		t.Fatalf("entrusted progress missing: %+v", todo.Entrusted)
	}
	if todo.CreatedAt != "2026-12-13T15:56:52Z" || todo.UpdatedAt != "2026-12-13T16:42:35Z" {
		t.Fatalf("unexpected timestamps: %s %s", todo.CreatedAt, todo.UpdatedAt)
	}
	blocked := byID["t-blocked"]
	if !blocked.ExecutionBound || blocked.PluginWaitExpiresAt == "" {
		t.Fatalf("wait signals missing: %+v", blocked)
	}

	if len(report.TurnExec.Running) != 2 || report.TurnExec.Running[0] != "inv-1" || report.TurnExec.Running[1] != "inv-2" {
		t.Fatalf("running turns unsorted or wrong: %+v", report.TurnExec.Running)
	}
	if len(report.TurnExec.ResponsePending) != 1 || len(report.TurnExec.ContinuationOwed) != 0 {
		t.Fatalf("unexpected turn obligations: %+v", report.TurnExec)
	}
	if len(report.Reminders) != 1 {
		t.Fatalf("expected one enabled reminder: %+v", report.Reminders)
	}
	reminder := report.Reminders[0]
	if reminder.TriggerType != "cron" || reminder.Detail != "17 9 1 * *" || reminder.LastRunOutcome != "RUN_DELIVERED" {
		t.Fatalf("unexpected reminder: %+v", reminder)
	}

	md := RenderOpenItemsMarkdown(report)
	for _, want := range []string{"v1 未完结清单", "[blocked]", "进展：七位成员已接入", "RUN_DELIVERED", "running：inv-1, inv-2"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}

	outDir := t.TempDir()
	jsonPath, mdPath, err := WriteOpenItems(report, outDir)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	var decoded OpenItemsReport
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Summary.TasksOpen != 2 {
		t.Fatalf("json roundtrip mismatch: %+v", decoded.Summary)
	}
	if _, err := os.Stat(mdPath); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationExportOpenItemsRequiresRedis(t *testing.T) {
	t.Parallel()
	if _, err := ExportOpenItems(context.Background(), OpenItemsOptions{}); err == nil {
		t.Fatal("expected error for missing redis address")
	}
}

func TestMigrationExportOpenItemsWarnsOnEmptyScan(t *testing.T) {
	t.Parallel()
	empty := openItemsFakeRedis(t, map[string]map[string]string{})
	report, err := ExportOpenItems(context.Background(), OpenItemsOptions{
		RedisAddr: empty.addr, RedisPrefix: "cat-cafe",
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.TasksScanned != 0 || len(report.Warnings) == 0 {
		t.Fatalf("empty scan must warn about the prefix: %+v", report)
	}
}
