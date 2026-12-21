// Package golden runs the massive binary and compares its output with saved golden files.
//
// Each case runs the CLI against a local fake API. The fake answers from the
// recorded responses in testdata/fixtures. The test compares stdout, stderr, and
// the exit code with testdata/golden/<case>.txt. No request leaves the machine.
//
// To record the fixtures again from the real API, and then write the golden files:
//
//	MASSIVE_API_KEY=... go test ./internal/golden -record
//
// On macOS you can read the key from the keychain in the same command:
//
//	MASSIVE_API_KEY="$(security find-generic-password -s massive-cli -a default:api_key -w)" go test ./internal/golden -record
//
// To write the golden files again from the saved fixtures, with no network:
//
//	go test ./internal/golden -update
//
// Use -run 'TestGolden/<case>' to record or update one case. Record mode sends
// the real key from the proxy only. The CLI always gets the key "test-key", and
// no fixture holds the real key.
package golden

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	record = flag.Bool("record", false, "record fixtures from the real API (needs MASSIVE_API_KEY), then write the golden files")
	update = flag.Bool("update", false, "write the golden files from the saved fixtures")
)

const (
	realBase    = "https://api.massive.com"
	testKey     = "test-key"
	baseMarker  = "{base}"
	baseInGold  = "BASE_URL"
	fixtureDir  = "testdata/fixtures"
	goldenDir   = "testdata/golden"
	scrubbedID  = "scrubbed"
	caseTimeout = 2 * time.Minute
	// gzipOver is the fixture size in bytes above which the file is stored gzipped.
	gzipOver = 64 << 10
	// deadProxy is an address that refuses connections. Replay sets it as the HTTP
	// proxy, so a request to any host other than the loopback fake fails.
	deadProxy = "http://127.0.0.1:9"
)

// goldenCase is one CLI run. The text {base} in args becomes the URL of the fake API.
type goldenCase struct {
	name string
	args []string
	env  []string
}

// api returns args with --base-url {base} at the end.
func api(args ...string) []string {
	return append(args, "--base-url", baseMarker)
}

const aggs = "2026-11-02"

func aggArgs(extra ...string) []string {
	return api(append([]string{"stocks", "aggregates", "AAPL", "1", "day", aggs, "2026-11-06"}, extra...)...)
}

var cases = []goldenCase{
	// Generated REST commands.
	{name: "prev_aggs", args: api("stocks", "previous-aggregates", "AAPL")},
	{name: "aggs_json", args: aggArgs()},
	{name: "aggs_table", args: aggArgs("-o", "table")},
	{name: "aggs_csv", args: aggArgs("-o", "csv")},
	{name: "aggs_ndjson", args: aggArgs("-o", "ndjson")},
	{name: "aggs_fields", args: aggArgs("--fields", "t,c")},
	{name: "aggs_enum_sort", args: aggArgs("--sort", "desc")},
	{name: "aggs_bad_enum", args: aggArgs("--sort", "sideways")},
	{name: "aggs_dry_run", args: []string{"stocks", "aggregates", "AAPL", "1", "day", aggs, "2026-11-06", "--dry-run"}},
	{name: "aggs_as_python", args: []string{"stocks", "aggregates", "AAPL", "1", "day", aggs, "2026-11-06", "--as", "python"}},
	{name: "tickers_search", args: api("reference", "tickers", "--search", "apple", "--limit", "3")},
	{name: "tickers_filter", args: api("reference", "tickers", "--filter", "ticker.gte=AAPL", "--limit", "3", "--fields", "ticker,name")},
	{name: "get_paged", args: api("get", "/v3/reference/tickers", "-p", "limit=2", "--all", "--max", "5", "--fields", "ticker")},

	// massive get.
	{name: "get_param", args: api("get", "/v2/aggs/ticker/AAPL/prev", "-p", "adjusted=true")},
	{name: "get_query_in_path", args: api("get", "/v2/aggs/ticker/AAPL/range/1/day/2026-11-02/2026-11-06?adjusted=true&sort=desc")},
	{name: "get_unknown_option", args: api("get", "/v2/aggs/ticker/AAPL/prev", "--adjusted=false")},

	// HTTP errors.
	{name: "err_401_text", args: api("get", "/v2/aggs/ticker/AAPL/prev"), env: []string{"MASSIVE_API_KEY=bad-key"}},
	{name: "err_401_json", args: api("get", "/v2/aggs/ticker/AAPL/prev"),
		env: []string{"MASSIVE_API_KEY=bad-key", "MASSIVE_ERROR_FORMAT=json"}},
	{name: "err_404_text", args: api("get", "/v3/reference/tickers/NOSUCHTICKERZZ")},
	{name: "err_404_json", args: api("get", "/v3/reference/tickers/NOSUCHTICKERZZ"), env: []string{"MASSIVE_ERROR_FORMAT=json"}},

	// Hand-written commands in a pipe.
	{name: "quote_json", args: api("quote", "AAPL", "-o", "json")},
	{name: "quote_unknown_text", args: api("quote", "NVIDEA")},
	{name: "quote_unknown_json", args: api("quote", "NVIDEA"), env: []string{"MASSIVE_ERROR_FORMAT=json"}},
	{name: "chart_one", args: api("chart", "AAPL", "2026-10-01", "--to", "2026-11-02")},
	{name: "chart_compare", args: api("chart", "AAPL", "MSFT", "2026-06-01", "--to", "2026-11-02")},
	{name: "news", args: api("news", "AAPL", "--limit", "3")},
	{name: "find_nvidea", args: api("find", "nvidea")},
	{name: "find_appel", args: api("find", "appel")},

	// Offline commands.
	{name: "api_search", args: []string{"api", "search", "short", "interest"}},
	{name: "api_describe", args: []string{"api", "describe", "stocks", "trades"}},
	{name: "agent_guide", args: []string{"agent", "guide"}},
	{name: "help_root", args: []string{"--help"}},
	{name: "help_stocks_prev", args: []string{"stocks", "prev", "--help"}},
}

var binary string

func TestMain(m *testing.M) {
	flag.Parse()
	dir, err := os.MkdirTemp("", "massive-golden-bin")
	if err != nil {
		fmt.Fprintln(os.Stderr, "golden: make temp dir:", err)
		os.Exit(1)
	}
	binary = filepath.Join(dir, "massive")
	if runtime.GOOS == "windows" {
		binary += ".exe" // Windows runs a program only with an .exe name
	}
	build := exec.Command("go", "build", "-o", binary, "./cmd/massive")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "golden: go build failed: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func TestGolden(t *testing.T) {
	realKey := os.Getenv("MASSIVE_API_KEY")
	if *record && realKey == "" {
		t.Fatal("-record needs MASSIVE_API_KEY in the environment")
	}
	store, err := loadFixtures(fixtureDir)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range cases {
		if seen[c.name] {
			t.Fatalf("two cases have the name %q", c.name)
		}
		seen[c.name] = true
		t.Run(c.name, func(t *testing.T) {
			if *record {
				recordCase(t, c, store, realKey)
			} else {
				t.Parallel()
			}
			got := replayCase(t, c, store)
			checkGolden(t, c, got)
		})
	}
}

// fixture is one recorded response. Body holds a JSON body, Text holds any other body.
type fixture struct {
	Request string          `json:"request"`
	Status  int             `json:"status"`
	Body    json.RawMessage `json:"body,omitempty"`
	Text    string          `json:"text,omitempty"`
}

// fixtureStore holds the fixtures by request key.
type fixtureStore struct {
	mu   sync.Mutex
	byID map[string]fixture
}

func loadFixtures(dir string) (*fixtureStore, error) {
	s := &fixtureStore{byID: map[string]fixture{}}
	plain, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	zipped, err := filepath.Glob(filepath.Join(dir, "*.json.gz"))
	if err != nil {
		return nil, err
	}
	for _, name := range append(plain, zipped...) {
		data, err := readFixtureFile(name)
		if err != nil {
			return nil, fmt.Errorf("fixture %s: %w", name, err)
		}
		var f fixture
		if err := json.Unmarshal(data, &f); err != nil {
			return nil, fmt.Errorf("fixture %s: %w", name, err)
		}
		s.byID[f.Request] = f
	}
	return s, nil
}

// readFixtureFile returns the bytes of a fixture file. It unzips a .gz file.
func readFixtureFile(name string) ([]byte, error) {
	data, err := os.ReadFile(name)
	if err != nil || !strings.HasSuffix(name, ".gz") {
		return data, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

func (s *fixtureStore) get(key string) (fixture, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.byID[key]
	return f, ok
}

func (s *fixtureStore) put(f fixture) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byID[f.Request] = f
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(fixtureDir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(fixtureDir, fixtureFile(f.Request))
	// Remove the other form of the file, so only one file holds the key.
	os.Remove(path)
	os.Remove(path + ".gz")
	if len(data) <= gzipOver {
		return os.WriteFile(path, data, 0o644)
	}
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	if _, err := zw.Write(data); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return os.WriteFile(path+".gz", zipped.Bytes(), 0o644)
}

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9]+`)

// fixtureFile returns a file name for a request key: a readable slug and a short hash.
func fixtureFile(key string) string {
	slug := strings.Trim(unsafeChars.ReplaceAllString(key, "_"), "_")
	if len(slug) > 80 {
		slug = slug[:80]
	}
	sum := sha256.Sum256([]byte(key))
	return slug + "_" + hex.EncodeToString(sum[:4]) + ".json"
}

var groupedDate = regexp.MustCompile(`^(GET /v2/aggs/grouped/locale/[a-z]+/market/[a-z]+/)\d{4}-\d{2}-\d{2}`)

// requestKey returns the fixture key of r: the method, the path, and the sorted
// query without apiKey. A grouped-daily path gets {date} in place of the date,
// because `find` picks that date from today. A key other than test-key adds an
// auth suffix, so a bad-key response does not replace a good one.
func requestKey(r *http.Request) string {
	q := r.URL.Query()
	q.Del("apiKey")
	key := r.Method + " " + r.URL.EscapedPath()
	if enc := q.Encode(); enc != "" {
		key += "?" + enc
	}
	key = groupedDate.ReplaceAllString(key, "${1}{date}")
	if auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "); auth != testKey {
		key += " [auth " + auth + "]"
	}
	return key
}

// hits records the requests that one fake server gets, and the ones with no fixture.
type hits struct {
	mu      sync.Mutex
	count   int
	missing []string
}

func (h *hits) add(key string, found bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.count++
	if !found {
		h.missing = append(h.missing, key)
	}
}

// fakeAPI returns a server that answers from store. It writes the server URL in
// place of the real API origin, so the CLI follows next_url to the fake.
func fakeAPI(store *fixtureStore, h *hits) *httptest.Server {
	// The server starts only after srv is set, so the handler never reads srv before the write.
	var srv *httptest.Server
	srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := requestKey(r)
		f, ok := store.get(key)
		h.add(key, ok)
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprintf(w, `{"status":"ERROR","error":"golden: no fixture for %s"}`, key)
			return
		}
		body := []byte(f.Text)
		if len(f.Body) > 0 {
			w.Header().Set("Content-Type", "application/json")
			body = f.Body
		}
		w.WriteHeader(f.Status)
		w.Write(bytes.ReplaceAll(body, []byte(realBase), []byte(srv.URL)))
	}))
	srv.Start()
	return srv
}

// result is the output of one CLI run.
type result struct {
	stdout, stderr string
	exit           int
}

// runCLI runs the binary with args and a clean environment. base replaces {base} in args.
func runCLI(t *testing.T, c goldenCase, base string, extraEnv []string) result {
	t.Helper()
	home := t.TempDir()
	env := []string{
		"MASSIVE_API_KEY=" + testKey,
		"MASSIVE_NO_KEYCHAIN=1",
		"MASSIVE_NO_BANNER=1",
		"MASSIVE_CONFIG_DIR=" + filepath.Join(home, "config"),
		"MASSIVE_CACHE_DIR=" + filepath.Join(home, "cache"),
		"HOME=" + home,
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"NO_COLOR=1",
		"TZ=UTC",
	}
	env = append(append(env, extraEnv...), c.env...)
	args := make([]string, len(c.args))
	for i, a := range c.args {
		args[i] = strings.ReplaceAll(a, baseMarker, base)
	}
	ctx, cancel := context.WithTimeout(context.Background(), caseTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = env
	cmd.Dir = home
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	exit := 0
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		exit = exitErr.ExitCode()
	case err != nil:
		t.Fatalf("run %s: %v", strings.Join(args, " "), err)
	}
	clean := func(s string) string { return strings.ReplaceAll(s, base, baseInGold) }
	return result{stdout: clean(stdout.String()), stderr: clean(stderr.String()), exit: exit}
}

// replayCase runs c against the fake API. It fails when a request has no fixture,
// or when an offline case sends a request.
func replayCase(t *testing.T, c goldenCase, store *fixtureStore) result {
	t.Helper()
	h := &hits{}
	srv := fakeAPI(store, h)
	defer srv.Close()
	// The fake is on the loopback address, which Go never sends through a proxy.
	// Any other host goes to the dead proxy and fails.
	got := runCLI(t, c, srv.URL, []string{"HTTPS_PROXY=" + deadProxy, "HTTP_PROXY=" + deadProxy, "NO_PROXY="})
	if len(h.missing) > 0 {
		t.Errorf("no fixture for these requests (run with -record to add them):\n  %s", strings.Join(h.missing, "\n  "))
	}
	if !usesAPI(c) && h.count > 0 {
		t.Errorf("an offline case sent %d requests to the fake API", h.count)
	}
	return got
}

func usesAPI(c goldenCase) bool {
	for _, a := range c.args {
		if a == baseMarker {
			return true
		}
	}
	return false
}

var requestID = regexp.MustCompile(`("request_id"\s*:\s*)"[^"]*"`)

// recordCase runs c through a proxy to the real API and saves each response as a fixture.
func recordCase(t *testing.T, c goldenCase, store *fixtureStore, realKey string) {
	t.Helper()
	if !usesAPI(c) {
		return
	}
	client := &http.Client{Timeout: time.Minute}
	// The server starts only after srv is set, so the handler never reads srv before the write.
	var srv *httptest.Server
	srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := requestKey(r)
		auth := r.Header.Get("Authorization")
		if auth == "Bearer "+testKey {
			auth = "Bearer " + realKey
		}
		req, err := http.NewRequest(r.Method, realBase+r.URL.RequestURI(), nil)
		if err != nil {
			t.Errorf("record %s: %v", key, err)
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		req.Header.Set("Authorization", auth)
		req.Header.Set("User-Agent", r.Header.Get("User-Agent"))
		resp, err := client.Do(req)
		if err != nil {
			t.Errorf("record %s: %v", key, err)
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Errorf("record %s: read body: %v", key, err)
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		f := scrub(key, resp.StatusCode, raw, realKey)
		if keep(f) {
			if err := store.put(f); err != nil {
				t.Errorf("record %s: save: %v", key, err)
			}
		}
		w.WriteHeader(resp.StatusCode)
		out := []byte(f.Text)
		if len(f.Body) > 0 {
			out = f.Body
		}
		w.Write(bytes.ReplaceAll(out, []byte(realBase), []byte(srv.URL)))
	}))
	defer srv.Close()
	got := runCLI(t, c, srv.URL, nil)
	t.Logf("recorded %s: exit %d", c.name, got.exit)
}

// scrub returns the fixture of a response with the request IDs set to a fixed
// value and the real key removed.
func scrub(key string, status int, raw []byte, realKey string) fixture {
	raw = requestID.ReplaceAll(raw, []byte(`${1}"`+scrubbedID+`"`))
	raw = bytes.ReplaceAll(raw, []byte(realKey), []byte("REDACTED"))
	f := fixture{Request: key, Status: status}
	var compact bytes.Buffer
	if json.Valid(raw) && json.Compact(&compact, raw) == nil {
		f.Body = compact.Bytes()
	} else {
		f.Text = string(raw)
	}
	return f
}

// keep reports whether to save f. A grouped-daily response with no bars is not
// saved, because replay answers every date with one fixture.
func keep(f fixture) bool {
	if !strings.Contains(f.Request, "/v2/aggs/grouped/") {
		return true
	}
	var body struct {
		Results []json.RawMessage `json:"results"`
	}
	return json.Unmarshal(f.Body, &body) == nil && len(body.Results) > 0
}

// format returns the golden file text of one run.
func format(c goldenCase, r result) string {
	var b strings.Builder
	args := make([]string, len(c.args))
	for i, a := range c.args {
		args[i] = strings.ReplaceAll(a, baseMarker, baseInGold)
	}
	fmt.Fprintf(&b, "args: %s\n", strings.Join(args, " "))
	if len(c.env) > 0 {
		envs := append([]string(nil), c.env...)
		sort.Strings(envs)
		fmt.Fprintf(&b, "env: %s\n", strings.Join(envs, " "))
	}
	fmt.Fprintf(&b, "exit: %d\n-- stdout --\n%s-- stderr --\n%s", r.exit, r.stdout, r.stderr)
	return b.String()
}

// checkGolden compares the run with the golden file. With -update or -record it writes the file.
func checkGolden(t *testing.T, c goldenCase, r result) {
	t.Helper()
	got := format(c, r)
	path := filepath.Join(goldenDir, c.name+".txt")
	if *update || *record {
		if err := os.MkdirAll(goldenDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden file: %v (run with -update to write it)", err)
	}
	if string(want) != got {
		t.Errorf("output does not match %s (run with -update to accept it):\n%s", path, diff(string(want), got))
	}
}

// diff returns a line diff of want and got. A line with "-" is in want only, a line with "+" is in got only.
func diff(want, got string) string {
	a, b := strings.Split(want, "\n"), strings.Split(got, "\n")
	const maxCells = 4_000_000
	if len(a)*len(b) > maxCells {
		for i := 0; i < min(len(a), len(b)); i++ {
			if a[i] != b[i] {
				return fmt.Sprintf("first difference at line %d:\n- %s\n+ %s", i+1, a[i], b[i])
			}
		}
		return fmt.Sprintf("the line counts differ: want %d, got %d", len(a), len(b))
	}
	// lcs[i][j] is the longest common subsequence of a[i:] and b[j:].
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []string
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			i, j = i+1, j+1
		case j < len(b) && (i == len(a) || lcs[i][j+1] >= lcs[i+1][j]):
			out = append(out, fmt.Sprintf("+%4d %s", j+1, b[j]))
			j++
		default:
			out = append(out, fmt.Sprintf("-%4d %s", i+1, a[i]))
			i++
		}
	}
	const maxLines = 60
	if len(out) > maxLines {
		out = append(out[:maxLines], fmt.Sprintf("... and %d more changed lines", len(out)-maxLines))
	}
	return strings.Join(out, "\n")
}
