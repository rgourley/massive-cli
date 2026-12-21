package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rgourley/massive-cli/internal/jsonx"
)

// DefaultBase is the REST API base URL.
const DefaultBase = "https://api.massive.com"

// DefaultRetries is the number of retries on a rate limit, a server error, or a network error.
const DefaultRetries = 3

const (
	timeout    = 30 * time.Second
	maxBackoff = 30 * time.Second
)

var retryStatuses = map[int]bool{429: true, 500: true, 502: true, 503: true, 504: true}

// APIError is a failed request. Status is the HTTP status, or 0 for a network failure.
type APIError struct {
	Status    int
	Message   string
	RequestID string
}

func (e *APIError) Error() string {
	if e.Status == 0 {
		return e.Message
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Message)
}

// ExitCode returns the exit code that matches the error.
func (e *APIError) ExitCode() int {
	switch e.Status {
	case 0:
		return ExitNetwork
	case 401, 403:
		return ExitAuth
	case 429:
		return ExitRateLimit
	}
	return ExitError
}

// Fail exits with the code that matches err.
func Fail(err error) {
	var api *APIError
	if errors.As(err, &api) {
		msg := "error: " + api.Error()
		if api.RequestID != "" {
			msg += " (request_id " + api.RequestID + ")"
		}
		Die(msg, api.ExitCode(), Detail{"status", api.Status}, Detail{"request_id", api.RequestID})
	}
	Die("error: "+err.Error(), ExitError)
}

// RequireKey exits when key is empty.
func RequireKey(key string) string {
	if key == "" {
		Die("error: no API key. Run `massive config set`, set MASSIVE_API_KEY, or pass --api-key.", ExitAuth)
	}
	return key
}

// Client sends authenticated GET requests to the REST API.
type Client struct {
	Key     string
	Base    string
	Retries int
	// OnRetry is called before each retry with the reason and the wait. It may be nil.
	OnRetry func(reason string, wait time.Duration)
	HTTP    *http.Client
	// Ctx cancels the requests and the retry waits. Nil means context.Background().
	// A command that handles Ctrl-C itself, such as a live screen, sets it.
	Ctx context.Context
}

func (c *Client) ctx() context.Context {
	if c.Ctx == nil {
		return context.Background()
	}
	return c.Ctx
}

// NewClient returns a client for base with the key and the default retries.
func NewClient(key, base string) *Client {
	return &Client{Key: key, Base: strings.TrimRight(base, "/"), Retries: DefaultRetries,
		HTTP: &http.Client{Timeout: timeout}}
}

// WarnOnRetry is an OnRetry function that prints a warning on stderr.
func WarnOnRetry(retries int) func(string, time.Duration) {
	attempt := 0
	return func(reason string, wait time.Duration) {
		attempt++
		Warn("%s; retry %d/%d in %gs", reason, attempt, retries, wait.Seconds())
	}
}

// Host returns the host of the base URL.
func (c *Client) Host() string {
	u, err := url.Parse(c.Base)
	if err != nil {
		return ""
	}
	return u.Host
}

// URL returns the full URL of path with params. A path that is already a URL on
// the API host is kept. Any other path is joined to the base URL.
func (c *Client) URL(path string, params url.Values) string {
	full := c.Base + path
	if c.SameHost(path) {
		full = path
	}
	if len(params) > 0 {
		sep := "?"
		if strings.Contains(full, "?") {
			sep = "&"
		}
		full += sep + params.Encode()
	}
	return full
}

// Backoff returns the wait before retry number attempt (0-based).
// A numeric Retry-After header wins. The default is 1, 2, 4 seconds, and so on.
func Backoff(attempt int, retryAfter string) time.Duration {
	wait := maxBackoff
	if attempt < 5 { // 1<<attempt seconds overflows a time.Duration for a large attempt
		wait = time.Duration(1<<attempt) * time.Second
	}
	if s, err := strconv.ParseFloat(retryAfter, 64); err == nil {
		wait = time.Duration(s * float64(time.Second))
	}
	return min(max(wait, 0), maxBackoff)
}

// Get sends GET path with params and returns the decoded JSON body.
// It retries on HTTP 429, a 5xx status, or a network error.
func (c *Client) Get(path string, params url.Values) (any, error) {
	if !strings.HasPrefix(path, "/") && !c.SameHost(path) {
		return nil, &APIError{Message: "the CLI sends the API key to " + c.Base + " only, not to " + Sanitize(path)}
	}
	target := c.URL(path, params)
	for attempt := 0; ; attempt++ {
		last := attempt >= c.Retries
		req, err := http.NewRequestWithContext(c.ctx(), http.MethodGet, target, nil)
		if err != nil {
			return nil, &APIError{Message: "bad URL: " + err.Error()}
		}
		req.Header.Set("Authorization", "Bearer "+c.Key)
		req.Header.Set("User-Agent", UserAgent())
		resp, err := c.HTTP.Do(req)
		if err != nil && c.ctx().Err() != nil {
			return nil, &APIError{Message: "request cancelled"}
		}
		if err != nil {
			if last {
				return nil, &APIError{Message: "request failed: " + err.Error()}
			}
			c.wait(attempt, "", "request failed: "+err.Error())
			continue
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			if last {
				return nil, &APIError{Message: "request failed: " + err.Error()}
			}
			c.wait(attempt, "", "request failed: "+err.Error())
			continue
		}
		if retryStatuses[resp.StatusCode] && !last {
			c.wait(attempt, resp.Header.Get("Retry-After"), fmt.Sprintf("HTTP %d", resp.StatusCode))
			continue
		}
		if resp.StatusCode >= 400 {
			return nil, apiError(resp.StatusCode, body)
		}
		v, err := jsonx.DecodeBytes(body)
		if err != nil {
			return nil, &APIError{Status: resp.StatusCode, Message: "the response is not JSON"}
		}
		return v, nil
	}
}

func (c *Client) wait(attempt int, retryAfter, reason string) {
	d := Backoff(attempt, retryAfter)
	if c.OnRetry != nil {
		c.OnRetry(reason, d)
	}
	select {
	case <-time.After(d):
	case <-c.ctx().Done(): // the next request returns the cancel error
	}
}

// apiError returns the error of a failed response. Control characters in the
// server text are escaped, so the text cannot send terminal escape sequences.
func apiError(status int, body []byte) *APIError {
	out := &APIError{Status: status, Message: Sanitize(strings.TrimSpace(string(body)))}
	v, err := jsonx.DecodeBytes(body)
	obj, ok := v.(*jsonx.Object)
	if err != nil || !ok {
		return out
	}
	for _, key := range []string{"error", "message"} {
		if s := jsonx.String(obj.Value(key)); s != "" {
			out.Message = Sanitize(s)
			break
		}
	}
	out.RequestID = Sanitize(jsonx.String(obj.Value("request_id")))
	return out
}

// GetObject is Get for a response that must be a JSON object.
func (c *Client) GetObject(path string, params url.Values) (*jsonx.Object, error) {
	v, err := c.Get(path, params)
	if err != nil {
		return nil, err
	}
	obj, ok := v.(*jsonx.Object)
	if !ok {
		return nil, &APIError{Message: "the response is not a JSON object"}
	}
	return obj, nil
}

// GetAll returns the results of each page, following next_url on the same host, up to limit records.
func (c *Client) GetAll(path string, params url.Values, limit int) ([]*jsonx.Object, error) {
	var rows []*jsonx.Object
	next := path
	for next != "" && len(rows) < limit {
		page, err := c.GetObject(next, params)
		if err != nil {
			return nil, err
		}
		rows = append(rows, jsonx.Objects(page.Value("results"))...)
		next, params = jsonx.String(page.Value("next_url")), nil
		if next != "" && !c.SameHost(next) {
			break
		}
	}
	if len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, nil
}

// SameHost reports whether raw is a URL with the scheme and host (with port) of the API base,
// and with no user info. Only such a URL gets the API key.
func (c *Client) SameHost(raw string) bool {
	u, err := url.Parse(raw)
	base, berr := url.Parse(c.Base)
	return err == nil && berr == nil && u.User == nil &&
		u.Scheme == base.Scheme && strings.EqualFold(u.Host, base.Host)
}
