package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestACPOptionsHelperProcess acts as a mock ACP server whose thinking-effort
// tier table is refreshed by the response of the model switch — the shape that
// exposed the silent first-turn effort drop fixed in this package.
func TestACPOptionsHelperProcess(t *testing.T) {
	t.Parallel()
	if os.Getenv("GO_WANT_ACP_OPTIONS_HELPER") == "" {
		return
	}
	defer os.Exit(0)

	writeMsg := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = os.Stdout.Write(append(b, '\n'))
	}

	staleConfigOptions := []map[string]any{
		{
			"id":           "model",
			"name":         "Model",
			"category":     "model",
			"currentValue": "glm-5.4",
			"options":      []map[string]any{{"value": "glm-5.4"}, {"value": "MiniMax-M4"}},
		},
		{
			"id":           "thinkingEffort",
			"name":         "Thinking effort",
			"category":     "thought_level",
			"currentValue": "max",
			"options":      []map[string]any{{"value": "low"}, {"value": "high"}, {"value": "max"}},
		},
	}
	refreshedConfigOptions := []map[string]any{
		{
			"id":           "model",
			"name":         "Model",
			"category":     "model",
			"currentValue": "MiniMax-M4",
			"options":      []map[string]any{{"value": "glm-5.4"}, {"value": "MiniMax-M4"}},
		},
		{
			"id":           "thinkingEffort",
			"name":         "Thinking effort",
			"category":     "thought_level",
			"currentValue": "default",
			"options": []map[string]any{
				{"value": "low"}, {"value": "medium"}, {"value": "high"},
				{"value": "xhigh"}, {"value": "max"}, {"value": "default"},
			},
		},
	}

	modelSwitched := false
	effortWrite := ""
	markerFile := os.Getenv("ACP_OPTIONS_MARKER_FILE")

	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				SessionID string          `json:"sessionId"`
				ConfigID  string          `json:"configId"`
				Value     json.RawMessage `json:"value"`
			} `json:"params"`
		}
		if json.Unmarshal([]byte(line), &req) != nil {
			continue
		}

		switch req.Method {
		case "initialize":
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"protocolVersion": 1},
			})
		case "session/new":
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"sessionId":     "sess-effort-1",
					"configOptions": staleConfigOptions,
				},
			})
		case "session/set_config_option":
			var wanted string
			_ = json.Unmarshal(req.Params.Value, &wanted)
			if req.Params.ConfigID == "model" {
				modelSwitched = true
			}
			if req.Params.ConfigID == "thinkingEffort" {
				effortWrite = wanted
			}
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"sessionId":     req.Params.SessionID,
					"configOptions": refreshedConfigOptions,
				},
			})
		case "session/prompt":
			_ = os.WriteFile(markerFile, []byte("modelSwitched="+boolStr(modelSwitched)+";effortWrite="+effortWrite), 0600)
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": "sess-effort-1",
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": "ok"},
					},
				},
			})
			writeMsg(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"stopReason": "end_turn"},
			})
		}
	}
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// TestACPEffortTierAppliedAfterModelSwitchInFirstTurn pins the fix for the
// silent first-turn effort drop: when the requested model is switched in the
// same turn, the effort tier must be resolved against the REFRESHED option
// table published by the switch response — not against the snapshot captured
// at session/new.
func TestACPEffortTierAppliedAfterModelSwitchInFirstTurn(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	marker := filepath.Join(tmpDir, "effort.marker")

	r := &ACPRunner{
		Binary: os.Args[0],
		Args:   []string{"-test.run=TestACPOptionsHelperProcess"},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	handle, err := r.Run(ctx, RunRequest{
		Cwd:             tmpDir,
		Prompt:          "hi",
		Model:           "MiniMax-M4",
		ReasoningEffort: "xhigh",
		Env: map[string]string{
			"GO_WANT_ACP_OPTIONS_HELPER": "effort_switch",
			"ACP_OPTIONS_MARKER_FILE":    marker,
		},
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range handle.Events() {
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for Events() to close")
	}

	raw, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("expected the helper to reach session/prompt (marker missing): %v", err)
	}
	if !strings.Contains(string(raw), "modelSwitched=true") {
		t.Fatalf("expected the mock to see the model switch, got %q", string(raw))
	}
	if !strings.Contains(string(raw), "effortWrite=xhigh") {
		t.Fatalf("declared effort xhigh was silently dropped on the first turn: marker=%q", string(raw))
	}
}
