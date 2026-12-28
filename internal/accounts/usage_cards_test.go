package accounts

import (
	"strings"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/usage"
)

func TestUsageCardProviderForAgent(t *testing.T) {
	cases := []struct {
		name    string
		adapter string
		model   string
		want    string
	}{
		{"qoder adapter maps to um-qoder", "qoder-cn", "qfmodel", "um-qoder"},
		{"qoder adapter match is case-insensitive", "Qoder-CN", "QFModel", "um-qoder"},
		{"codebuddy adapter maps to um-codebuddy", "codebuddy", "kimi-k3.2-flash", "um-codebuddy"},
		{"zhipu coding-plan route maps to zai", "mcode", "custom_provider:zhipu-ai-coding-plan/glm-5.4", "zai"},
		{"zhipu route ignores reasoning-effort suffix", "mcode", "custom_provider:zhipu-ai-coding-plan/glm-5.3#high", "zai"},
		{"native minimax route stays unmapped", "mcode", "minimax/MiniMax-M4", ""},
		{"non-zhipu custom provider stays unmapped", "mcode", "custom_provider:openai/gpt-6.2-sol", ""},
		{"volcengine ark route stays unmapped", "mcode", "custom_provider:volcengine-ark/deepseek-v4-1-flash-261214", ""},
		{"bf746e alias bills the Qianwen Token Plan card", "mcode", "custom_provider:provider-bf746e/qwen4-max", "um-qianwen"},
		{"bf746e mapping follows the alias, not the model product", "mcode", "custom_provider:provider-bf746e/deepseek-v4.1-flash-1214", "um-qianwen"},
		{"bf746e route match is case-insensitive", "mcode", "custom_provider:Provider-BF746E/Qwen4-Max", "um-qianwen"},
		{"intl qoder maps to its own um-qoder-intl card", "qoder", "auto", "um-qoder-intl"},
		{"intl qoder adapter match is case-insensitive", "Qoder", "auto", "um-qoder-intl"},
		{"empty adapter stays unmapped", "", "custom_provider:zhipu-ai-coding-plan/glm-5.4", ""},
		{"unknown adapter stays unmapped", "codex", "gpt-6.2-sol", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := UsageCardProviderForAgent(tc.adapter, tc.model); got != tc.want {
				t.Fatalf("UsageCardProviderForAgent(%q, %q) = %q, want %q", tc.adapter, tc.model, got, tc.want)
			}
		})
	}
}

// TestUsageCardMappingsCardsAreRegisteredQuotaProviders keeps the accounts
// mapping table and the usage mirror registry in lockstep: renaming a card key
// on either side must turn this test red instead of silently orphaning the
// bridge (no card found → member silently falls out of exhaustion gating).
// BuiltinQuotaSpecs already appends the usage-monitor mirror specs, and no
// non-mirror builtin ProviderID carries the "um-" prefix, so membership in
// that exported list is exactly "registered by usageMonitorMirrors".
func TestUsageCardMappingsCardsAreRegisteredQuotaProviders(t *testing.T) {
	registered := map[string]bool{}
	for _, sp := range usage.BuiltinQuotaSpecs() {
		if id := strings.ToLower(strings.TrimSpace(sp.ProviderID)); id != "" {
			registered[id] = true
		}
	}
	for _, m := range usageCardMappings {
		card := strings.ToLower(strings.TrimSpace(m.card))
		if !strings.HasPrefix(card, "um-") {
			continue
		}
		if !registered[card] {
			t.Errorf("usageCardMappings entry (adapter=%q route=%q) references card %q, which is not a registered usage-monitor mirror ProviderID", m.adapter, m.route, m.card)
		}
	}
}
