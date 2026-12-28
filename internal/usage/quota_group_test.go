package usage

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestQuotaMergeLabel(t *testing.T) {
	t.Parallel()
	if label, ok := QuotaMergeLabel("um-qoder-intl"); !ok || label != "Qoder 国际版" {
		t.Fatalf("um-qoder-intl label = (%q, %v)", label, ok)
	}
	if label, ok := QuotaMergeLabel("  UM-Volcengine "); !ok || label != "火山引擎节省计划" {
		t.Fatalf("um-volcengine label = (%q, %v)", label, ok)
	}
	if label, ok := QuotaMergeLabel("um-custom"); !ok || label != "" {
		t.Fatalf("um-custom label = (%q, %v), want empty fallback label", label, ok)
	}
	for _, prov := range []string{"codex", "zai", "claude", ""} {
		if _, ok := QuotaMergeLabel(prov); ok {
			t.Errorf("%q must stay standalone", prov)
		}
	}
}

// TestQuotaMergeEntriesMatchWebSourceList locks the Go and Web render-layer
// source lists together: any provider added/removed/reordered on one side
// breaks this test instead of silently splitting the merged card.
func TestQuotaMergeEntriesMatchWebSourceList(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "components", "usage", "quotaGroup.ts"))
	if err != nil {
		t.Fatalf("read web quotaGroup.ts: %v", err)
	}
	src := string(raw)
	start := -1
	if idx := regexp.MustCompile(`export const MERGED_QUOTA_SOURCES`).FindStringIndex(src); idx != nil {
		start = idx[0]
	}
	if start < 0 {
		t.Fatal("MERGED_QUOTA_SOURCES block not found in quotaGroup.ts")
	}
	end := regexp.MustCompile(`\];`).FindStringIndex(src[start:])
	if end == nil {
		t.Fatal("MERGED_QUOTA_SOURCES terminator not found")
	}
	block := src[start : start+end[0]]
	matches := regexp.MustCompile(`provider:\s*"([^"]+)"`).FindAllStringSubmatch(block, -1)

	got := make([]string, 0, len(matches))
	for _, m := range matches {
		got = append(got, m[1])
	}
	if len(got) != len(QuotaMergeEntries) {
		t.Fatalf("web providers %v != go entries %d", got, len(QuotaMergeEntries))
	}
	for i, e := range QuotaMergeEntries {
		if got[i] != e.Provider {
			t.Fatalf("order mismatch at %d: web %q != go %q (web=%v)", i, got[i], e.Provider, got)
		}
	}
}
