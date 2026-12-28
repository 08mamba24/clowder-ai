package engine

import (
	"testing"
	"time"
)

func TestClassifyChineseQuotaExhaustionYieldsToThrottling(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		text string
		want RuntimeErrorKind
	}{
		{
			name: "chinese long-window exhaustion",
			text: "429 额度已耗尽，限额将在 18:30 重置",
			want: ErrorKindQuotaExhausted,
		},
		{
			name: "chinese usage cap",
			text: "已达到使用上限，请稍后再试",
			want: ErrorKindQuotaExhausted,
		},
		{
			name: "qianwen token-plan quota exhausted",
			text: "429 Your token-plan 1-month quota has been exhausted. The quota will reset at 01-18 16:00:00 UTC.",
			want: ErrorKindQuotaExhausted,
		},
		{
			name: "chinese concurrency throttle overrides generic quota words",
			text: "并发请求过多，额度上限提示：too many active sessions",
			want: ErrorKindRateLimit,
		},
		{
			name: "chinese rate limit cue overrides generic quota words",
			text: "触发限流，配额不足提示",
			want: ErrorKindRateLimit,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyRuntimeError(nil, tc.text)
			if got.Kind != tc.want {
				t.Fatalf("kind=%q want %q (summary=%q)", got.Kind, tc.want, got.Summary)
			}
		})
	}
}

func TestParseQuotaResetAtAbsoluteRelativeAndTimezone(t *testing.T) {
	t.Parallel()
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, loc)

	t.Run("absolute with timezone", func(t *testing.T) {
		got, ok := ParseQuotaResetAt("额度已耗尽，重置时间 2026-12-28T12:30:00Z", now)
		if !ok {
			t.Fatal("expected parse success")
		}
		want := time.Date(2026, 12, 28, 12, 30, 0, 0, time.UTC)
		if !got.Equal(want) {
			t.Fatalf("got %v want %v", got, want)
		}
	})

	t.Run("full date with space UTC timezone", func(t *testing.T) {
		got, ok := ParseQuotaResetAt("quota exhausted; resets at 2027-01-18 16:00:00 UTC", now)
		if !ok {
			t.Fatal("expected parse success")
		}
		want := time.Date(2027, 1, 18, 16, 0, 0, 0, time.UTC)
		if !got.Equal(want) {
			t.Fatalf("got %v want %v (local +08 misread would be 08:00 UTC)", got, want)
		}
	})

	t.Run("full date with space GMT timezone", func(t *testing.T) {
		got, ok := ParseQuotaResetAt("quota exhausted; resets at 2027-01-18 16:00 GMT", now)
		if !ok {
			t.Fatal("expected parse success")
		}
		want := time.Date(2027, 1, 18, 16, 0, 0, 0, time.UTC)
		if !got.Equal(want) {
			t.Fatalf("got %v want %v", got, want)
		}
	})

	t.Run("full date with space offset timezone", func(t *testing.T) {
		got, ok := ParseQuotaResetAt("quota exhausted; resets at 2027-01-18 16:00:00 +08:00", now)
		if !ok {
			t.Fatal("expected parse success")
		}
		want := time.Date(2027, 1, 18, 16, 0, 0, 0, time.FixedZone("+08:00", 8*3600))
		if !got.Equal(want) {
			t.Fatalf("got %v want %v", got, want)
		}
	})

	t.Run("month-day without year with UTC timezone", func(t *testing.T) {
		got, ok := ParseQuotaResetAt("429 Your token-plan 1-month quota has been exhausted. The quota will reset at 01-18 16:00:00 UTC.", now)
		if !ok {
			t.Fatal("expected parse success")
		}
		want := time.Date(2027, 1, 18, 16, 0, 0, 0, time.UTC)
		if !got.Equal(want) {
			t.Fatalf("got %v want %v", got, want)
		}
	})

	t.Run("month-day without year offset timezone", func(t *testing.T) {
		got, ok := ParseQuotaResetAt("quota exhausted; resets at 01-18 16:00:00 +08:00", now)
		if !ok {
			t.Fatal("expected parse success")
		}
		want := time.Date(2027, 1, 18, 16, 0, 0, 0, time.FixedZone("+08:00", 8*3600))
		if !got.Equal(want) {
			t.Fatalf("got %v want %v", got, want)
		}
	})

	t.Run("relative chinese duration", func(t *testing.T) {
		got, ok := ParseQuotaResetAt("额度已耗尽，3小时25分钟后重置", now)
		if !ok {
			t.Fatal("expected parse success")
		}
		want := now.Add(3*time.Hour + 25*time.Minute)
		if !got.Equal(want) {
			t.Fatalf("got %v want %v", got, want)
		}
	})

	t.Run("relative english duration", func(t *testing.T) {
		got, ok := ParseQuotaResetAt("quota exceeded; resets in 2 hours 30 minutes", now)
		if !ok {
			t.Fatal("expected parse success")
		}
		want := now.Add(2*time.Hour + 30*time.Minute)
		if !got.Equal(want) {
			t.Fatalf("got %v want %v", got, want)
		}
	})

	t.Run("clock rolls over to next day", func(t *testing.T) {
		got, ok := ParseQuotaResetAt("限额将在 09:15 重置", now)
		if !ok {
			t.Fatal("expected parse success")
		}
		want := time.Date(2026, 12, 29, 9, 15, 0, 0, loc)
		if !got.Equal(want) {
			t.Fatalf("got %v want %v", got, want)
		}
	})

	t.Run("month-day in the past rolls to next year", func(t *testing.T) {
		got, ok := ParseQuotaResetAt("将于 1月2日 03:00 重置", now)
		if !ok {
			t.Fatal("expected parse success")
		}
		want := time.Date(2027, 1, 2, 3, 0, 0, 0, loc)
		if !got.Equal(want) {
			t.Fatalf("got %v want %v", got, want)
		}
	})

	t.Run("no reset cue", func(t *testing.T) {
		if _, ok := ParseQuotaResetAt("额度已耗尽，请联系管理员", now); ok {
			t.Fatal("expected no reset time")
		}
	})
}
