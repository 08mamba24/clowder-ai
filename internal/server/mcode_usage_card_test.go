package server

import (
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/accounts"
)

func TestUsageQuotaCardsOnlyShowActiveMCodeLogin(t *testing.T) {
	caps := map[string]accounts.AdapterCapability{
		"mcode": {SupportsQuota: true},
		"codex": {SupportsQuota: true},
	}
	for _, tc := range []struct {
		adapter      string
		active, want bool
	}{
		{"mcode", true, true}, {"mcode", false, false}, {"codex", false, true},
	} {
		if got := accountEligibleForUsageQuota(accounts.AccountView{Adapter: tc.adapter, Active: tc.active}, caps); got != tc.want {
			t.Errorf("adapter=%s active=%t: eligible=%t, want %t", tc.adapter, tc.active, got, tc.want)
		}
	}
}
