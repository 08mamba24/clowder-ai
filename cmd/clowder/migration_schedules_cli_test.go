package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/store"
)

func schedulesFixtureDB(t *testing.T, prompt string) string {
	t.Helper()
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
	if _, err := db.Exec(`INSERT INTO dynamic_task_defs
		(id, template_id, trigger_json, params_json, display_json, delivery_thread_id, enabled, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, "dyn-cron", "reminder", `{"type":"cron","expression":"17 9 1 * *","timezone":"Asia/Shanghai"}`,
		`{"message":"`+prompt+`","targetCatId":"cat-a"}`, `{"label":"维护任务"}`,
		"thread_t1", 1, "astra63", "2026-12-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	return path
}

type schedulesCLIResult struct {
	DefsScanned       int `json:"defsScanned"`
	SchedulesImported int `json:"schedulesImported"`
	SchedulesSkipped  int `json:"schedulesSkipped"`
	SchedulesUpdated  int `json:"schedulesUpdated"`
}

func TestMigrateImportSchedulesCLI(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := runMigrateCLI([]string{"import-schedules", "-h"}, "", &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "import-schedules") || !strings.Contains(out.String(), "export-open-items") {
		t.Fatalf("usage not printed: %q", out.String())
	}
	if err := runMigrateCLI([]string{"import-schedules"}, "", io.Discard); err == nil {
		t.Fatal("expected error when scheduler db is missing")
	}

	schedulerPath := schedulesFixtureDB(t, "做双仓维护检查")
	dbPath := filepath.Join(t.TempDir(), "clowder.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	if err := runMigrateCLI([]string{"import-schedules", "--scheduler-db", schedulerPath}, dbPath, &out); err != nil {
		t.Fatal(err)
	}
	var res schedulesCLIResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("decode result %q: %v", out.String(), err)
	}
	if res.SchedulesImported != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}

	out.Reset()
	if err := runMigrateCLI([]string{"import-schedules", schedulerPath}, dbPath, &out); err != nil {
		t.Fatal(err)
	}
	res = schedulesCLIResult{}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("decode re-run result %q: %v", out.String(), err)
	}
	if res.SchedulesSkipped != 1 || res.SchedulesImported != 0 {
		t.Fatalf("re-import should skip: %+v", res)
	}
}

func TestMigrateExportOpenItemsCLIFlags(t *testing.T) {
	t.Parallel()
	if err := runMigrateCLI([]string{"export-open-items"}, "", io.Discard); err == nil {
		t.Fatal("expected usage error without --redis")
	}
	var out bytes.Buffer
	if err := runMigrateCLI([]string{"export-open-items", "-h"}, "", &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "export-open-items") {
		t.Fatalf("usage not printed: %q", out.String())
	}
	// Unroutable address must surface a dial error instead of hanging.
	if err := runMigrateCLI([]string{"export-open-items", "--redis", "127.0.0.1:1"}, "", io.Discard); err == nil {
		t.Fatal("expected dial error for unreachable redis")
	}
}
