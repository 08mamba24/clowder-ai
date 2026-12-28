package engine

import (
	"strings"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/i18n"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

// A um-card-exhausted member (same shape the server evaluation produces) must be
// rejected by the delegation gates: handoff / topic spawn --to / peer DM all
// funnel through findExhaustedAgents + quotaExhaustedDelegationError.
func TestQuotaGateRejectsUsageMonitorExhaustedMembers(t *testing.T) {
	lupo := store.Agent{ID: "6e98416f", Name: "lupo", DisplayName: "露珀", Adapter: "qoder-cn", QuotaExhausted: true, QuotaExhaustedReason: "额度已耗尽"}
	healthy := store.Agent{ID: "2b23f12f", Name: "songmo", DisplayName: "松墨", Adapter: "codebuddy"}
	agents := []store.Agent{lupo, healthy}

	exhausted := findExhaustedAgents([]string{"6e98416f"}, agents)
	if len(exhausted) != 1 || exhausted[0].ID != "6e98416f" {
		t.Fatalf("expected the gate to catch lupo, got %+v", exhausted)
	}
	err := quotaExhaustedDelegationError(exhausted, i18n.LocaleZhCN)
	if err == nil || !strings.Contains(err.Error(), "露珀") {
		t.Fatalf("expected delegation gate error naming lupo, got %v", err)
	}

	if got := findExhaustedAgents([]string{"2b23f12f"}, agents); len(got) != 0 {
		t.Fatalf("healthy member must pass the gate, got %+v", got)
	}
}
