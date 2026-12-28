package engine

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/meow-club/clowder-ai-air/internal/i18n"
	"github.com/meow-club/clowder-ai-air/internal/runtime"
)

func TestSummarizePingReason(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		reason string
		loc    i18n.Locale
		want   string
	}{
		{
			name:   "short Chinese passes through untouched",
			reason: "刷新窗口选 7 天还是 30 天？",
			loc:    i18n.LocaleZhCN,
			want:   "刷新窗口选 7 天还是 30 天？",
		},
		{
			name:   "short English passes through untouched",
			reason: "Pick 7 or 30 days?",
			loc:    i18n.LocaleEn,
			want:   "Pick 7 or 30 days?",
		},
		{
			name:   "incident reason drops trailing parenthetical to fit 30 runes",
			reason: "Loop V2 过审，5 项拍板待你回字母 P1–P5（拍板卡在本话题）",
			loc:    i18n.LocaleZhCN,
			want:   "Loop V2 过审，5 项拍板待你回字母 P1–P5",
		},
		{
			name:   "multi sentence picks first fitting sentence",
			reason: "这是一段非常非常非常非常非常非常非常长的背景说明文字需要先看完。请回字母 A 或 B。",
			loc:    i18n.LocaleZhCN,
			want:   "请回字母 A 或 B。",
		},
		{
			name:   "overlong Chinese keeps head only and marks ellipsis",
			reason: "请确认是否要把这次灰度发布推送到全部线上节点以及回滚预案是否需要同步更新到运维手册里",
			loc:    i18n.LocaleZhCN,
			want:   "请确认是否要把这次灰度发布推送到全部线上节点以及回滚预案是…",
		},
		{
			name:   "overlong English keeps head only and marks ellipsis",
			reason: "Please decide whether we ship Option A or Option B for the release today.",
			loc:    i18n.LocaleEn,
			want:   "Please decide whether we ship Option A or Option B for the …",
		},
		{
			name:   "empty and whitespace collapse to empty",
			reason: "   \n\t ",
			loc:    i18n.LocaleZhCN,
			want:   "",
		},
		{
			name:   "collapses inner whitespace before measuring",
			reason: "请确认\n\n  方案 A",
			loc:    i18n.LocaleZhCN,
			want:   "请确认 方案 A",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := summarizePingReason(tc.reason, tc.loc)
			if got != tc.want {
				t.Fatalf("summarizePingReason(%q) = %q, want %q", tc.reason, got, tc.want)
			}
			limit := pingSummaryMaxRunesZh
			if i18n.IsEnglish(tc.loc) {
				limit = pingSummaryMaxRunesEn
			}
			if got != "" && utf8.RuneCountInString(got) > limit {
				t.Fatalf("summary %q has %d runes, limit %d", got, utf8.RuneCountInString(got), limit)
			}
		})
	}
}

func TestSummarizePingReasonOverlongDoesNotSpliceTail(t *testing.T) {
	t.Parallel()
	reason := "开头部分的结论请人类先确认。" + strings.Repeat("中间技术细节", 20) + "结尾必须保留的关键信息XYZ"
	got := summarizePingReason(reason, i18n.LocaleZhCN)
	if utf8.RuneCountInString(got) > pingSummaryMaxRunesZh {
		t.Fatalf("summary %q exceeds %d runes", got, pingSummaryMaxRunesZh)
	}
	if got != "开头部分的结论请人类先确认。" {
		t.Fatalf("expected first complete sentence %q, got %q", "开头部分的结论请人类先确认。", got)
	}
	noPunct := "没有任何标点符号的超长原因" + strings.Repeat("细节", 20) + "尾部关键XYZ"
	gotNoPunct := summarizePingReason(noPunct, i18n.LocaleZhCN)
	if !strings.HasSuffix(gotNoPunct, "…") {
		t.Fatalf("expected ellipsis suffix, got %q", gotNoPunct)
	}
	if strings.Contains(gotNoPunct, "XYZ") {
		t.Fatalf("head-only truncation must not splice tail content: %q", gotNoPunct)
	}
}

func TestPingHumanNoteCarriesPlainSummary(t *testing.T) {
	t.Parallel()
	eng, st := setupEngineWithSelf(t, func(eng *Engine, ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "ok"})
	})
	ctx := context.Background()
	tp := mustTopicTitle(t, st, "ping 卡片标题")

	reason := "Loop V2 过审，5 项拍板待你回字母 P1–P5（拍板卡在本话题）"
	if _, err := eng.PingHuman(ctx, PingHumanInput{TopicID: tp.ID, FromAgentID: "codex", Reason: reason}); err != nil {
		t.Fatalf("ping human: %v", err)
	}
	got := mustGetTopic(t, st, tp.ID)
	if want := "Codex @了你：Loop V2 过审，5 项拍板待你回字母 P1–P5"; got.NeedsReplyNote != want {
		t.Fatalf("NeedsReplyNote = %q, want %q", got.NeedsReplyNote, want)
	}
	if got.StatusNote != got.NeedsReplyNote {
		t.Fatalf("StatusNote = %q, want %q", got.StatusNote, got.NeedsReplyNote)
	}
	summary := strings.TrimPrefix(got.NeedsReplyNote, "Codex @了你：")
	if utf8.RuneCountInString(summary) > pingSummaryMaxRunesZh {
		t.Fatalf("card summary %q exceeds %d runes", summary, pingSummaryMaxRunesZh)
	}

	if _, err := eng.PingHuman(ctx, PingHumanInput{TopicID: tp.ID, FromAgentID: "codex", Reason: "选 7 天还是 30 天？"}); err != nil {
		t.Fatalf("short ping human: %v", err)
	}
	short := mustGetTopic(t, st, tp.ID)
	if want := "Codex @了你：选 7 天还是 30 天？"; short.NeedsReplyNote != want {
		t.Fatalf("short NeedsReplyNote = %q, want %q", short.NeedsReplyNote, want)
	}

	if err := st.SetLocalePref(ctx, i18n.PrefEn); err != nil {
		t.Fatalf("set locale pref: %v", err)
	}
	enReason := "Please decide whether we ship Option A or Option B for the release today."
	if _, err := eng.PingHuman(ctx, PingHumanInput{TopicID: tp.ID, FromAgentID: "codex", Reason: enReason}); err != nil {
		t.Fatalf("en ping human: %v", err)
	}
	enTopic := mustGetTopic(t, st, tp.ID)
	if !strings.HasPrefix(enTopic.NeedsReplyNote, "Codex mentioned you: ") {
		t.Fatalf("en NeedsReplyNote = %q, want English prefix", enTopic.NeedsReplyNote)
	}
	enSummary := strings.TrimPrefix(enTopic.NeedsReplyNote, "Codex mentioned you: ")
	if utf8.RuneCountInString(enSummary) > pingSummaryMaxRunesEn {
		t.Fatalf("en card summary %q exceeds %d runes", enSummary, pingSummaryMaxRunesEn)
	}
	if !strings.HasSuffix(enSummary, "…") {
		t.Fatalf("en card summary %q should be head-truncated with ellipsis", enSummary)
	}
}
