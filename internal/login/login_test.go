package login

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func post(t *testing.T, h http.Handler, origin string, form url.Values) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/callback", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func TestCallbackTakesTheKeyOnlyFromTheDashboardWithTheRightState(t *testing.T) {
	got := make(chan Credentials, 1)
	h := callbackHandler("s3cret-state", "https://massive.com", got)
	good := url.Values{"state": {"s3cret-state"}, "api_key": {"k"}, "key_id": {"id"}}
	cases := []struct {
		name   string
		origin string
		form   url.Values
		want   int
	}{
		{"another site", "https://evil.example", good, http.StatusForbidden},
		{"no origin", "", good, http.StatusForbidden},
		{"wrong state", "https://massive.com", url.Values{"state": {"guess"}, "api_key": {"k"}}, http.StatusForbidden},
		{"no key", "https://massive.com", url.Values{"state": {"s3cret-state"}}, http.StatusBadRequest},
	}
	for _, c := range cases {
		if code := post(t, h, c.origin, c.form); code != c.want {
			t.Errorf("%s: status %d, want %d", c.name, code, c.want)
		}
	}
	if len(got) != 0 {
		t.Fatal("a refused request delivered credentials")
	}
	if code := post(t, h, "https://massive.com", good); code != http.StatusOK {
		t.Fatalf("good request: status %d", code)
	}
	if c := <-got; c.APIKey != "k" || c.KeyID != "id" {
		t.Errorf("credentials = %+v", c)
	}
}

func TestAuthURLKeepsTheKeyOutOfTheURL(t *testing.T) {
	u := AuthURL("https://massive.com/dashboard", 51234, "st", "massive-cli on host")
	if !strings.HasPrefix(u, "https://massive.com/dashboard/cli-auth?") || !strings.Contains(u, "port=51234") {
		t.Errorf("AuthURL = %s", u)
	}
}
