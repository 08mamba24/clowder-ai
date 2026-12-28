package companion

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMainTopicIDForAgentUsesExplicitAnchorThenCompanionFallback(t *testing.T) {
	dir := t.TempDir()
	raw := `{"mainAgentId":"codex","topicId":"companion-topic","mainTopicIds":{"codex":"anchored-topic"}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(dir, nil, nil, nil)
	if got := mgr.MainTopicIDForAgent("codex"); got != "anchored-topic" {
		t.Fatalf("explicit anchor = %q, want anchored-topic", got)
	}
	if got := mgr.MainTopicIDForAgent("unknown"); got != "" {
		t.Fatalf("unknown agent anchor = %q, want empty", got)
	}

	raw = `{"mainAgentId":"codex","topicId":"companion-topic"}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr = NewManager(dir, nil, nil, nil)
	if got := mgr.MainTopicIDForAgent("codex"); got != "companion-topic" {
		t.Fatalf("companion fallback = %q, want companion-topic", got)
	}
}
