package core

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// FuzzSanitize checks that the output is valid UTF-8 with no control character
// other than tab, so API text can never send a terminal escape sequence.
func FuzzSanitize(f *testing.F) {
	for _, seed := range []string{"plain", "a\x1b]0;title\x07b", "\x9b31m", "\xff\xfe", "tab\tok", "é中\u0085"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := Sanitize(s)
		if !utf8.ValidString(out) {
			t.Fatalf("Sanitize(%q) = %q is not valid UTF-8", s, out)
		}
		if strings.ContainsFunc(out, isControl) {
			t.Fatalf("Sanitize(%q) = %q has a control character", s, out)
		}
	})
}

// FuzzResolveDate checks that a relative date gives a real YYYY-MM-DD date, and
// that any other text comes back unchanged. It must never panic.
func FuzzResolveDate(f *testing.F) {
	for _, seed := range []string{"today", "5d", "+30d", "3m", "1y", "2026-11-02", "99999999y", "+0d", "x"} {
		f.Add(seed)
	}
	today := time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, s string) {
		out, err := ResolveDate(s, today)
		if err != nil || out == s {
			return
		}
		if _, perr := time.Parse(time.DateOnly, out); perr != nil {
			t.Fatalf("ResolveDate(%q) = %q is not a date", s, out)
		}
	})
}
