package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSameHostKeepsTheKeyOnTheAPIHost(t *testing.T) {
	c := NewClient("k", "https://api.massive.com")
	cases := map[string]bool{
		"https://api.massive.com/v3/trades?cursor=x": true,
		"https://API.massive.com/v3/trades":          true,
		"http://api.massive.com/v3/trades":           false, // scheme downgrade
		"https://user@api.massive.com/v3/trades":     false, // user info
		"https://api.massive.com:8443/v3/trades":     false, // other port
		"https://evil.example/v3/trades":             false,
		"/v3/trades":                                 false,
	}
	for raw, want := range cases {
		if got := c.SameHost(raw); got != want {
			t.Errorf("SameHost(%q) = %v, want %v", raw, got, want)
		}
	}
	if got := c.URL("https://evil.example/x", nil); got != "https://api.massive.com"+"https://evil.example/x" {
		t.Errorf("URL kept another host: %s", got)
	}
}

func TestSanitizeEscapesTerminalControls(t *testing.T) {
	if got := Sanitize("a\x1b]0;pwned\x07b\tc\u009b"); got != `a\x1b]0;pwned\x07b`+"\t"+`c\x9b` {
		t.Errorf("Sanitize = %q", got)
	}
}

func TestSanitizeEscapesBytesThatAreNotUTF8(t *testing.T) {
	if got := Sanitize("a\x9b31mb\xffc"); got != `a\x9b31mb\xffc` {
		t.Errorf("Sanitize = %q", got)
	}
}

func TestCancelledContextStopsRetries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	c := NewClient("k", srv.URL)
	c.Ctx = ctx
	c.OnRetry = func(string, time.Duration) { cancel() } // Ctrl-C during the first 30 s wait
	started := time.Now()
	_, err := c.Get("/x", nil)
	if err == nil || time.Since(started) > 5*time.Second {
		t.Fatalf("Get returned %v after %s; want a fast cancel error", err, time.Since(started))
	}
}
