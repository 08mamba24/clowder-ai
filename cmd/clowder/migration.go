package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/meow-club/clowder-ai-air/internal/migration"
	"github.com/meow-club/clowder-ai-air/internal/scheduler"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func runMigrateCLI(args []string, db string, out io.Writer) error {
	const usage = "clowder migrate detect [dir] [--include-profiles] | start [dir] | import-providers <dir> | import-avatar <dir> <catId> <agentId> | import-transcripts <dir> | import-schedules <scheduler.sqlite> | export-open-items --redis <addr> [--prefix <p>] [--scheduler-db <path>] [--out <dir>]"
	if len(args) == 0 || isHelpFlag(args[0]) || args[0] == "help" {
		fmt.Fprintln(out, usage)
		return nil
	}
	if args[0] == "import-transcripts" {
		return runImportTranscriptsCLI(args[1:], db, out, usage)
	}
	if args[0] == "import-schedules" {
		return runImportSchedulesCLI(args[1:], db, out, usage)
	}
	if args[0] == "export-open-items" {
		return runExportOpenItemsCLI(args[1:], out, usage)
	}
	if args[0] == "import-avatar" {
		return runImportAvatarCLI(args[1:], db, out, usage)
	}
	switch args[0] {
	case "detect", "start", "import-providers":
	default:
		return fmt.Errorf("usage: %s", usage)
	}
	dir := ""
	includeProfiles := false
	rest := args[1:]
	for i := 0; i < len(rest); i++ {
		if rest[i] == "--" {
			after := rest[i+1:]
			if len(after) > 1 || (len(after) == 1 && dir != "") {
				return fmt.Errorf("usage: %s", usage)
			}
			if len(after) == 1 {
				dir = after[0]
			}
			break
		}
		if isHelpFlag(rest[i]) {
			fmt.Fprintln(out, usage)
			return nil
		}
		switch rest[i] {
		case "--json":
			continue
		case "--include-profiles":
			includeProfiles = true
		case "--path", "--source":
			if i+1 >= len(rest) || dir != "" {
				return fmt.Errorf("usage: %s", usage)
			}
			i++
			dir = rest[i]
		default:
			if dir != "" {
				return fmt.Errorf("usage: %s", usage)
			}
			dir = rest[i]
		}
	}
	if dir != "" {
		var err error
		dir, err = filepath.Abs(dir)
		if err != nil {
			return err
		}
	}
	body := map[string]string{"sourceDir": dir}
	switch args[0] {
	case "detect":
		return encodeIndentedJSON(out, migration.DetectWithOptions(dir, migration.DetectOptions{IncludeProfiles: includeProfiles}))
	case "start":
		return writeAPIResult(db, "", out, "POST", "migration/start", body)
	case "import-providers":
		if dir == "" {
			return fmt.Errorf("missing source directory")
		}
		payload, _ := json.Marshal(body)
		return runApproveProposeCLI([]string{"--action", "migration.import_providers", "--payload", string(payload)}, db, out)
	}
	return fmt.Errorf("usage: %s", usage)
}

func runImportAvatarCLI(args []string, db string, out io.Writer, usage string) error {
	var pos []string
	var apiFlag string
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if isHelpFlag(args[i]) {
			fmt.Fprintln(out, usage)
			return nil
		}
		switch args[i] {
		case "--json":
			continue
		case "--api", "-api":
			if i+1 >= len(args) {
				return fmt.Errorf("missing value for %s", args[i])
			}
			i++
			apiFlag = args[i]
		default:
			pos = append(pos, args[i])
		}
	}
	if len(pos) != 3 {
		return fmt.Errorf("usage: %s", usage)
	}
	dir, err := filepath.Abs(pos[0])
	if err != nil {
		return err
	}
	catID := strings.TrimSpace(pos[1])
	agentID := strings.TrimSpace(pos[2])
	prep, err := migration.PrepareCatAvatar(dir, catID)
	if err != nil {
		return err
	}
	resp := map[string]any{
		"agentId": agentID,
		"status":  prep.Status,
		"bytes":   prep.Bytes,
	}
	if prep.Width > 0 {
		resp["width"] = prep.Width
	}
	if prep.Height > 0 {
		resp["height"] = prep.Height
	}
	if prep.Hint != "" {
		resp["hint"] = prep.Hint
	}
	if prep.DataURL != "" {
		base := resolvePeerAPIURL(apiFlag, db)
		if base == "" {
			return fmt.Errorf("missing CLOWDER_API_URL")
		}
		if err := patchAgentFields(base, agentID, map[string]any{"avatar": prep.DataURL}, nil); err != nil {
			return err
		}
	}
	return encodeIndentedJSON(out, resp)
}

func runImportTranscriptsCLI(args []string, db string, out io.Writer, usage string) error {
	dir := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			if i+1 < len(args) {
				dir = args[i+1]
			}
			break
		}
		if isHelpFlag(args[i]) {
			fmt.Fprintln(out, usage)
			return nil
		}
		switch args[i] {
		case "--from", "-from":
			if i+1 >= len(args) || dir != "" {
				return fmt.Errorf("usage: %s", usage)
			}
			i++
			dir = args[i]
		default:
			if dir != "" {
				return fmt.Errorf("usage: %s", usage)
			}
			dir = args[i]
		}
	}
	if dir == "" {
		return fmt.Errorf("usage: %s", usage)
	}
	if db == "" {
		return errors.New("missing database path")
	}
	if db != ":memory:" {
		if info, err := os.Stat(db); err != nil || info.IsDir() {
			return fmt.Errorf("database not found: %s (start the instance once, or pass the db path)", db)
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	st, err := store.Open(db)
	if err != nil {
		return err
	}
	defer st.Close()
	res, err := migration.ImportTranscripts(context.Background(), st, abs)
	if err != nil {
		return err
	}
	if err := encodeIndentedJSON(out, res); err != nil {
		return err
	}
	if res.Sessions == 0 {
		return fmt.Errorf("no v1 session directories found under %s; a wrong source directory would otherwise pass silently", abs)
	}
	if len(res.SessionErrors) > 0 {
		return fmt.Errorf("import reported %d session error(s); see sessionErrors in the output above", len(res.SessionErrors))
	}
	return nil
}

// runImportSchedulesCLI imports enabled recurring v1 reminders from the v1
// host scheduler database into the v2 schedules table.
func runImportSchedulesCLI(args []string, db string, out io.Writer, usage string) error {
	path := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			if i+1 < len(args) {
				path = args[i+1]
			}
			break
		}
		if isHelpFlag(args[i]) {
			fmt.Fprintln(out, usage)
			return nil
		}
		switch args[i] {
		case "--json":
			continue
		case "--scheduler-db", "-scheduler-db":
			if i+1 >= len(args) || path != "" {
				return fmt.Errorf("usage: %s", usage)
			}
			i++
			path = args[i]
		default:
			if path != "" {
				return fmt.Errorf("usage: %s", usage)
			}
			path = args[i]
		}
	}
	if path == "" {
		return fmt.Errorf("usage: %s", usage)
	}
	if db == "" {
		return errors.New("missing database path")
	}
	if db != ":memory:" {
		if info, err := os.Stat(db); err != nil || info.IsDir() {
			return fmt.Errorf("database not found: %s (start the instance once, or pass the db path)", db)
		}
	}
	st, err := store.Open(db)
	if err != nil {
		return err
	}
	defer st.Close()
	// The scheduler package owns cron/timezone validation; injecting it here
	// keeps internal/migration free of the scheduler dependency chain.
	triggerPolicy := func(_, cronExpr, timezone string) (string, string, error) {
		if _, err := scheduler.ParseCron(cronExpr); err != nil {
			return "", "", fmt.Errorf("cron %q: %w", cronExpr, err)
		}
		if _, _, err := scheduler.ValidateTimezone(timezone); err != nil {
			return scheduler.DefaultTimezone, fmt.Sprintf("时区 %q 无效，回落到 %s", timezone, scheduler.DefaultTimezone), nil
		}
		return timezone, "", nil
	}
	res, err := migration.ImportSchedules(context.Background(), st, path, triggerPolicy)
	if err != nil {
		return err
	}
	if err := encodeIndentedJSON(out, res); err != nil {
		return err
	}
	if len(res.Errors) > 0 {
		return fmt.Errorf("import reported %d error(s); see errors in the output above", len(res.Errors))
	}
	return nil
}

// runExportOpenItemsCLI exports the v1 open-items report (unfinished tasks,
// turn-execution obligations and enabled scheduler reminders) as JSON and,
// with --out, as Markdown + JSON files.
func runExportOpenItemsCLI(args []string, out io.Writer, usage string) error {
	var redisAddr, prefix, schedulerDB, outDir string
	prefix = "cat-cafe"
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			return fmt.Errorf("usage: %s", usage)
		}
		if isHelpFlag(args[i]) {
			fmt.Fprintln(out, usage)
			return nil
		}
		name, val, hasEq := strings.Cut(args[i], "=")
		consume := func() (string, int, error) {
			if hasEq {
				return val, i, nil
			}
			if i+1 >= len(args) {
				return "", 0, fmt.Errorf("missing value for %s", name)
			}
			return args[i+1], i + 1, nil
		}
		switch name {
		case "--json":
			continue
		case "--redis", "-redis":
			v, next, err := consume()
			if err != nil {
				return err
			}
			redisAddr, i = v, next
		case "--prefix", "-prefix":
			v, next, err := consume()
			if err != nil {
				return err
			}
			prefix, i = v, next
		case "--scheduler-db", "-scheduler-db":
			v, next, err := consume()
			if err != nil {
				return err
			}
			schedulerDB, i = v, next
		case "--out", "-out":
			v, next, err := consume()
			if err != nil {
				return err
			}
			outDir, i = v, next
		default:
			return fmt.Errorf("usage: %s", usage)
		}
	}
	if redisAddr == "" {
		return fmt.Errorf("usage: %s", usage)
	}
	report, err := migration.ExportOpenItems(context.Background(), migration.OpenItemsOptions{
		RedisAddr:   redisAddr,
		RedisPrefix: prefix,
		SchedulerDB: schedulerDB,
	})
	if err != nil {
		return err
	}
	if outDir == "" {
		return encodeIndentedJSON(out, report)
	}
	jsonPath, mdPath, err := migration.WriteOpenItems(report, outDir)
	if err != nil {
		return err
	}
	summary := map[string]any{
		"generatedAt":           report.GeneratedAt,
		"tasksScanned":          report.Summary.TasksScanned,
		"tasksOpen":             report.Summary.TasksOpen,
		"remindersEnabled":      report.Summary.RemindersEnabled,
		"turnsRunning":          report.Summary.TurnsRunning,
		"turnsResponsePending":  report.Summary.TurnsResponsePending,
		"turnsContinuationOwed": report.Summary.TurnsContinuationOwed,
		"warnings":              len(report.Warnings),
		"files":                 []string{jsonPath, mdPath},
	}
	return encodeIndentedJSON(out, summary)
}

func writeAPIResult(db, apiFlag string, out io.Writer, method, path string, body any) error {
	base := resolvePeerAPIURL(apiFlag, db)
	if base == "" {
		return fmt.Errorf("missing CLOWDER_API_URL")
	}
	var result json.RawMessage
	if err := pluginHTTPJSON(method, base+"/api/v1/"+path, body, &result); err != nil {
		return err
	}
	return encodeIndentedJSON(out, result)
}
