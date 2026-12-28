package engine

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/meow-club/clowder-ai-air/internal/i18n"
)

const (
	pingSummaryMaxRunesZh = 30
	pingSummaryMaxRunesEn = 60
)

// summarizePingReason condenses an agent-supplied ping reason into a single
// human-readable line for Inbox cards. Reasons that already fit pass through
// untouched; longer ones keep the first complete sentence that fits (or the
// head of the first sentence) instead of splicing head+tail fragments.
func summarizePingReason(reason string, loc i18n.Locale) string {
	limit := pingSummaryMaxRunesZh
	if i18n.IsEnglish(loc) {
		limit = pingSummaryMaxRunesEn
	}
	collapsed := strings.Join(strings.Fields(reason), " ")
	if collapsed == "" {
		return ""
	}
	if utf8.RuneCountInString(collapsed) <= limit {
		return collapsed
	}
	sentences := splitPingSummarySentences(reason)
	for _, sentence := range sentences {
		if utf8.RuneCountInString(sentence) <= limit {
			return sentence
		}
		if base := stripTrailingParenthetical(sentence); base != "" && utf8.RuneCountInString(base) <= limit {
			return base
		}
	}
	head := collapsed
	if len(sentences) > 0 {
		head = sentences[0]
		if base := stripTrailingParenthetical(head); base != "" {
			head = base
		}
	}
	return truncateHeadRunes(head, limit)
}

func splitPingSummarySentences(text string) []string {
	runes := []rune(text)
	var out []string
	var b strings.Builder
	flush := func() {
		part := strings.Join(strings.Fields(b.String()), " ")
		part = trimPingListMarker(part)
		if part != "" {
			out = append(out, part)
		}
		b.Reset()
	}
	for i, r := range runes {
		if r == '\n' || r == '\r' {
			flush()
			continue
		}
		b.WriteRune(r)
		switch r {
		case '。', '！', '？', '；', '!', '?', ';':
			flush()
		case '.':
			if i+1 >= len(runes) || unicode.IsSpace(runes[i+1]) {
				flush()
			}
		}
	}
	flush()
	return out
}

func trimPingListMarker(s string) string {
	for {
		trimmed := strings.TrimSpace(s)
		cut := false
		for _, prefix := range []string{"- ", "* ", "• ", "· ", "> ", "# "} {
			if strings.HasPrefix(trimmed, prefix) {
				s = strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
				cut = true
				break
			}
		}
		if !cut {
			return trimmed
		}
	}
}

func stripTrailingParenthetical(s string) string {
	s = strings.TrimSpace(s)
	for {
		trimmed := strings.TrimSpace(s)
		if strings.HasSuffix(trimmed, "）") {
			if idx := strings.LastIndex(trimmed, "（"); idx > 0 {
				s = strings.TrimSpace(trimmed[:idx])
				continue
			}
		}
		if strings.HasSuffix(trimmed, ")") {
			if idx := strings.LastIndex(trimmed, "("); idx > 0 {
				s = strings.TrimSpace(trimmed[:idx])
				continue
			}
		}
		return trimmed
	}
}

func truncateHeadRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return string(runes)
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}
