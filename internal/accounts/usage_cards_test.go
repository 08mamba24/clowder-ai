package accounts

import "testing"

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
		{"opaque provider alias stays unmapped", "mcode", "custom_provider:provider-bf746e/qwen4-max", ""},
		{"same alias serving another product stays unmapped", "mcode", "custom_provider:provider-bf746e/deepseek-v4.1-flash-1214", ""},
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
