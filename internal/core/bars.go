package core

import (
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Timespans are the bar sizes of the aggregates endpoint.
var Timespans = []string{"minute", "hour", "day", "week", "month"}

var rangeForm = regexp.MustCompile(`(?i)^(ytd|\+?\d+[dwmy]|\d{4}-\d{2}-\d{2})$`)

// StartDate returns the first day of a range: ytd, a relative form such as 3m, or a date.
// It exits with a usage error for other text.
func StartDate(text string, today time.Time) time.Time {
	if strings.EqualFold(text, "ytd") {
		return time.Date(today.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	}
	resolved, err := ResolveDate(text, today)
	if err == nil {
		if t, perr := time.Parse(time.DateOnly, resolved); perr == nil {
			return t
		}
	}
	Dief(ExitUsage, "error: RANGE must be ytd, a form such as 5d, 3m, or 1y, or a date YYYY-MM-DD. Got %q.", text)
	return time.Time{}
}

// BarSize returns the multiplier and timespan of the bars for a range of days days.
func BarSize(days int) (int, string) {
	switch {
	case days <= 2:
		return 5, "minute"
	case days <= 14:
		return 1, "hour"
	case days <= 400:
		return 1, "day"
	case days <= 1900:
		return 1, "week"
	}
	return 1, "month"
}

// SplitRange returns the symbols and the range of words. A last word such as 1y,
// 6m, ytd, or a date is the range. Without one, the range is defaultRange.
func SplitRange(words []string, defaultRange string) ([]string, string) {
	rng := defaultRange
	if len(words) > 1 && rangeForm.MatchString(words[len(words)-1]) {
		rng, words = words[len(words)-1], words[:len(words)-1]
	}
	symbols := make([]string, len(words))
	for i, w := range words {
		symbols[i] = strings.ToUpper(w)
	}
	return symbols, rng
}

// CheckForward exits with a usage error when value is set and is not an http or https URL.
func CheckForward(flag, value string) {
	if value == "" {
		return
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		Dief(ExitUsage, "error: %s must be an http:// or https:// URL.", flag)
	}
}
