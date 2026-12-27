package accounts

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestMCodeExternalQuotaRoute(t *testing.T) {
	cases := []struct {
		adapter string
		model   string
		want    string
	}{
		{"mcode", "minimax/MiniMax-M4", ""},
		{"mcode", "minimax/MiniMax-M3#none-thinking", ""},
		{"mcode", "minimax/MiniMax-M3.1-Flash", ""},
		{"mcode", "minimax/DeepSeek-Flash", ""},
		{"mcode", "", ""},
		{"mcode", "custom_provider:zhipu-ai-coding-plan/glm-5.4", "custom_provider:zhipu-ai-coding-plan/glm-5.4"},
		{"mcode", "custom_provider:zhipu-ai-coding-plan/glm-5.4#high", "custom_provider:zhipu-ai-coding-plan/glm-5.4"},
		{" MCODE ", "Custom_Provider:OpenAI/GPT-6.2-sol#medium", "custom_provider:openai/gpt-6.2-sol"},
		{"codex", "custom_provider:openai/gpt-6.2-sol", ""},
	}
	for _, tc := range cases {
		if got := MCodeExternalQuotaRoute(tc.adapter, tc.model); got != tc.want {
			t.Errorf("MCodeExternalQuotaRoute(%q, %q) = %q, want %q", tc.adapter, tc.model, got, tc.want)
		}
	}
}

func TestMCodeQuotaStaysWithTheBillingRoute(t *testing.T) {
	now := time.Now()
	reset := now.Add(time.Hour)
	mgr := NewManager(filepath.Join(t.TempDir(), "accounts.json"))
	defer mgr.Close()
	mgr.mu.Lock()
	err := mgr.writeVaultLocked(VaultFile{
		AutoSwitch: map[string]bool{"mcode": true},
		Accounts: []Account{
			{ID: "mini", Adapter: "mcode", InPool: true},
			{ID: "saved", Adapter: "mcode", InPool: true},
		},
	})
	mgr.cachedLiveIDs = map[string]string{"mcode": "mini"}
	mgr.quotas = map[string]AccountQuota{"mini": {
		ReadAt: &now, Windows: []QuotaWindow{{Name: "weekly", UsedPercent: 100, ResetsAt: &reset}},
	}}
	mgr.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if st := mgr.CheckAgentQuotaStatus("mcode", "saved", "minimax/MiniMax-M4", now); st.ReadAt != nil || st.Exhausted {
		t.Fatalf("saved login quota must be unknown: %+v", st)
	}
	for _, tc := range []struct {
		model  string
		native bool
	}{
		{"minimax/MiniMax-M4", true},
		{"minimax/MiniMax-M3#none-thinking", true},
		{"minimax/MiniMax-M3.1-Flash", true},
		{"minimax/DeepSeek-Flash", true},
		{"", true},
		{"custom_provider:zhipu-ai-coding-plan/glm-5.4", false},
		{"custom_provider:zhipu-ai-coding-plan/glm-5.3", false},
		{"custom_provider:zhipu-ai-coding-plan/glm-5.3-flash", false},
		{"custom_provider:openai/gpt-6.2-sol", false},
		{"custom_provider:openai/gpt-6.3-astra", false},
		{"custom_provider:volcengine-ark/deepseek-v4-1-flash-261214", false},
		{"custom_provider:provider-bf746e/qwen4-max", false},
		{"custom_provider:provider-bf746e/deepseek-v4.1-flash-1214", false},
	} {
		t.Run(tc.model, func(t *testing.T) {
			for _, binding := range []string{"", "mini"} {
				st := mgr.CheckAgentQuotaStatus("mcode", binding, tc.model, now)
				if st.Exhausted != tc.native || (st.ResetAt != nil) != tc.native || (st.ReadAt != nil) != tc.native {
					t.Errorf("binding %q: native=%t, got %+v", binding, tc.native, st)
				}
			}
			if !tc.native {
				if sw, ok := mgr.MaybeAutoSwitchForModel(context.Background(), "mcode", tc.model, true); ok || sw != nil {
					t.Errorf("expected external route %q to skip MiniMax auto-switch, got %+v", tc.model, sw)
				}
			}
		})
	}
}
