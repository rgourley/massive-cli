package core

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var relativeDate = regexp.MustCompile(`^(\+?)(\d+)([dwmy])$`)

// Today returns the local date at midnight UTC, so date arithmetic has no clock part.
func Today() time.Time {
	y, m, d := time.Now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// ResolveDate converts a relative date to YYYY-MM-DD. It returns other values unchanged.
//
// Relative forms: today, yesterday, tomorrow, and <N>d, <N>w, <N>m, <N>y for N
// days, weeks, months, or years before today. A leading + (+30d) gives a date
// after today. A month step on the 29th to the 31st goes to the last day of a
// shorter month.
func ResolveDate(value string, today time.Time) (string, error) {
	text := strings.ToLower(value)
	switch text {
	case "today":
		return today.Format(time.DateOnly), nil
	case "yesterday":
		return today.AddDate(0, 0, -1).Format(time.DateOnly), nil
	case "tomorrow":
		return today.AddDate(0, 0, 1).Format(time.DateOnly), nil
	}
	m := relativeDate.FindStringSubmatch(text)
	if m == nil {
		return value, nil
	}
	sign := -1
	if m[1] == "+" {
		sign = 1
	}
	count, err := strconv.Atoi(m[2])
	if err != nil || count > 100000 {
		return "", fmt.Errorf("%q gives a date out of range", value)
	}
	var out time.Time
	switch m[3] {
	case "d":
		out = today.AddDate(0, 0, sign*count)
	case "w":
		out = today.AddDate(0, 0, sign*count*7)
	default:
		step := count
		if m[3] == "y" {
			step *= 12
		}
		months := today.Year()*12 + int(today.Month()) - 1 + sign*step
		year, month := months/12, months%12+1
		last := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()
		out = time.Date(year, time.Month(month), min(today.Day(), last), 0, 0, 0, 0, time.UTC)
	}
	if out.Year() < 1 || out.Year() > 9999 {
		return "", fmt.Errorf("%q gives a date out of range", value)
	}
	return out.Format(time.DateOnly), nil
}
