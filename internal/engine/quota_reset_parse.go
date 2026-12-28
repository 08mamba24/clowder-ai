package engine

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	quotaResetDateTimeRe = regexp.MustCompile(
		`(\d{4}[-/]\d{1,2}[-/]\d{1,2}[T ]\d{1,2}:\d{2}(?::\d{2})?(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?)`,
	)
	quotaResetMonthDayRe = regexp.MustCompile(
		`(\d{1,2})月(\d{1,2})日?\s*(\d{1,2}):(\d{2})(?::(\d{2}))?`,
	)
	quotaResetMonthDayTimeRe = regexp.MustCompile(
		`(?i)(\d{1,2})[-/](\d{1,2})\s+(\d{1,2}):(\d{2})(?::(\d{2}))?(?:\s*(UTC|GMT|Z|[+-]\d{2}:?\d{2}))?`,
	)
	quotaResetClockRe = regexp.MustCompile(
		`(?i)(?:resets?\s+(?:at|on)?\s*|available\s+at\s*|将在\s*|将于\s*|限额将在\s*|限额将于\s*|重置(?:时间)?(?:为|是|：|:)?\s*|恢复(?:时间)?(?:为|是|：|:)?\s*)(\d{1,2}):(\d{2})(?::(\d{2}))?(?:\s*(am|pm))?`,
	)
	quotaResetEnglishRelativeRe = regexp.MustCompile(
		`(?i)(?:resets?|refresh(?:es)?|available|try\s+again|retry)\s+(?:in|after)\s+`,
	)
	quotaResetDurationTokenRe = regexp.MustCompile(
		`(?i)(\d+(?:\.\d+)?)\s*(days?|d|hours?|hrs?|h|minutes?|mins?|m|seconds?|secs?|s)`,
	)
	quotaResetChineseDurationRe = regexp.MustCompile(
		`((?:\d+(?:\.\d+)?\s*(?:天|日|小时|分钟|秒|时|分))+)\s*(?:后|之后)\s*(?:重置|恢复|重新|再次|可用|继续|重试|再试)`,
	)
	quotaResetChineseTokenRe = regexp.MustCompile(
		`(\d+(?:\.\d+)?)\s*(天|日|小时|分钟|秒|时|分)`,
	)
)

// ParseQuotaResetAt extracts a quota reset timestamp from upstream error text.
// It recognizes absolute timestamps (local wall-clock, RFC3339, Chinese month-day),
// clock-time reset notices, and relative durations in English ("resets in 1h2m") or
// Chinese ("1小时20分钟后重置"). The returned time is in now's location for wall-clock
// formats; callers decide whether a past timestamp is still relevant.
func ParseQuotaResetAt(raw string, now time.Time) (time.Time, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return time.Time{}, false
	}
	if now.IsZero() {
		now = time.Now()
	}
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}

	if m := quotaResetDateTimeRe.FindStringSubmatch(text); len(m) > 1 {
		if t, ok := parseQuotaResetDateTime(m[1], loc); ok {
			return t, true
		}
	}
	if m := quotaResetMonthDayTimeRe.FindStringSubmatch(text); len(m) > 6 {
		month, _ := strconv.Atoi(m[1])
		day, _ := strconv.Atoi(m[2])
		hour, _ := strconv.Atoi(m[3])
		minute, _ := strconv.Atoi(m[4])
		second := 0
		if m[5] != "" {
			second, _ = strconv.Atoi(m[5])
		}
		if zone, zoneOK := quotaResetZone(m[6], loc); zoneOK {
			year := now.In(zone).Year()
			if t, ok := buildQuotaResetLocalTime(year, month, day, hour, minute, second, zone); ok {
				if t.Before(now.Add(-12 * time.Hour)) {
					t = time.Date(year+1, time.Month(month), day, hour, minute, second, 0, zone)
				}
				return t, true
			}
		}
	}
	if m := quotaResetMonthDayRe.FindStringSubmatch(text); len(m) > 3 {
		month, _ := strconv.Atoi(m[1])
		day, _ := strconv.Atoi(m[2])
		hour, _ := strconv.Atoi(m[3])
		minute, _ := strconv.Atoi(m[4])
		second := 0
		if len(m) > 5 && m[5] != "" {
			second, _ = strconv.Atoi(m[5])
		}
		if t, ok := buildQuotaResetLocalTime(now.Year(), month, day, hour, minute, second, loc); ok {
			if t.Before(now.Add(-12 * time.Hour)) {
				t = time.Date(now.Year()+1, time.Month(month), day, hour, minute, second, 0, loc)
			}
			return t, true
		}
	}
	if m := quotaResetClockRe.FindStringSubmatch(text); len(m) > 2 {
		hour, _ := strconv.Atoi(m[1])
		minute, _ := strconv.Atoi(m[2])
		second := 0
		if len(m) > 3 && m[3] != "" {
			second, _ = strconv.Atoi(m[3])
		}
		meridiem := ""
		if len(m) > 4 {
			meridiem = strings.ToLower(strings.TrimSpace(m[4]))
		}
		if meridiem == "pm" && hour < 12 {
			hour += 12
		} else if meridiem == "am" && hour == 12 {
			hour = 0
		}
		if hour >= 0 && hour <= 23 && minute >= 0 && minute <= 59 && second >= 0 && second <= 59 {
			t := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, second, 0, loc)
			if !t.After(now) {
				t = t.Add(24 * time.Hour)
			}
			return t, true
		}
	}
	if m := quotaResetEnglishRelativeRe.FindStringSubmatchIndex(text); len(m) > 1 {
		if d, ok := parseQuotaResetDurationTokens(text[m[1]:], quotaResetDurationTokenRe, false); ok {
			return now.Add(d), true
		}
	}
	if m := quotaResetChineseDurationRe.FindStringSubmatch(text); len(m) > 1 {
		if d, ok := parseQuotaResetDurationTokens(m[1], quotaResetChineseTokenRe, true); ok {
			return now.Add(d), true
		}
	}
	return time.Time{}, false
}

func parseQuotaResetDateTime(raw string, loc *time.Location) (time.Time, bool) {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "/", "-"))
	if len(s) < 16 {
		return time.Time{}, false
	}
	if strings.ContainsAny(s, "Zz") || strings.Contains(s, "+") || (strings.Contains(s, "-") && len(s) > 19 && strings.ContainsAny(s[19:], "+-")) {
		// Normalize "YYYY-MM-DD HH:MM:SS+0800" to RFC3339-friendly form.
		norm := strings.Replace(s, " ", "T", 1)
		if re := regexp.MustCompile(`([+-]\d{2})(\d{2})$`); re.MatchString(norm) {
			norm = re.ReplaceAllString(norm, "$1:$2")
		}
		norm = strings.Replace(strings.Replace(norm, "z", "Z", 1), "t", "T", 1)
		if t, err := time.Parse(time.RFC3339Nano, norm); err == nil {
			return t, true
		}
		if t, err := time.Parse(time.RFC3339, norm); err == nil {
			return t, true
		}
	}
	norm := strings.Replace(s, "T", " ", 1)
	layouts := []string{
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, norm, loc); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func quotaResetZone(raw string, fallback *time.Location) (*time.Location, bool) {
	tz := strings.ToUpper(strings.TrimSpace(raw))
	switch tz {
	case "":
		return fallback, true
	case "UTC", "GMT", "Z":
		return time.UTC, true
	}
	sign := 1
	if strings.HasPrefix(tz, "-") {
		sign = -1
	}
	digits := strings.NewReplacer("+", "", "-", "", ":", "").Replace(tz)
	if len(digits) != 4 {
		return nil, false
	}
	hours, err := strconv.Atoi(digits[:2])
	if err != nil {
		return nil, false
	}
	minutes, err := strconv.Atoi(digits[2:])
	if err != nil || hours > 23 || minutes > 59 {
		return nil, false
	}
	return time.FixedZone(tz, sign*(hours*3600+minutes*60)), true
}

func buildQuotaResetLocalTime(year, month, day, hour, minute, second int, loc *time.Location) (time.Time, bool) {
	if month < 1 || month > 12 || day < 1 || day > 31 || hour < 0 || hour > 23 || minute < 0 || minute > 59 || second < 0 || second > 59 {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(month), day, hour, minute, second, 0, loc)
	if t.Month() != time.Month(month) || t.Day() != day {
		return time.Time{}, false
	}
	return t, true
}

func parseQuotaResetDurationTokens(raw string, re *regexp.Regexp, chinese bool) (time.Duration, bool) {
	matches := re.FindAllStringSubmatchIndex(raw, -1)
	if len(matches) == 0 {
		return 0, false
	}
	var total time.Duration
	prevEnd := 0
	consumed := 0
	for _, m := range matches {
		if consumed > 0 {
			between := raw[prevEnd:m[0]]
			if !isQuotaDurationSeparator(between, chinese) {
				break
			}
		} else if gap := strings.TrimSpace(raw[:m[0]]); chinese && gap != "" {
			// Chinese durations should start at the captured phrase boundary.
			break
		}
		numStr := raw[m[2]:m[3]]
		unit := strings.ToLower(strings.TrimSpace(raw[m[4]:m[5]]))
		n, err := strconv.ParseFloat(numStr, 64)
		if err != nil || n <= 0 {
			break
		}
		mult := time.Second
		switch unit {
		case "d", "day", "days", "天", "日":
			mult = 24 * time.Hour
		case "h", "hr", "hrs", "hour", "hours", "小时", "时":
			mult = time.Hour
		case "m", "min", "mins", "minute", "minutes", "分钟", "分":
			mult = time.Minute
		case "s", "sec", "secs", "second", "seconds", "秒":
			mult = time.Second
		default:
			return 0, false
		}
		total += time.Duration(n * float64(mult))
		prevEnd = m[1]
		consumed++
	}
	if consumed == 0 || total <= 0 {
		return 0, false
	}
	return total, true
}

func isQuotaDurationSeparator(s string, chinese bool) bool {
	if chinese {
		s = strings.TrimSpace(s)
		return s == "" || strings.ContainsAny(s, "零〇 ")
	}
	lower := strings.ToLower(strings.TrimSpace(s))
	return lower == "" || lower == "and" || strings.Trim(lower, " ,") == ""
}
