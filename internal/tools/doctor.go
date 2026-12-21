package tools

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/data"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

const (
	statusPath        = "/v1/marketstatus/now"
	maxClockSkew      = 300.0 // S3 signatures fail when the clock is 15 minutes off
	specStaleDays     = 30.0
	restCheckTimeout  = 15 * time.Second
	websocketProbeURL = "wss://socket.massive.com/crypto"
)

// checkResult is the result of one doctor check.
type checkResult struct {
	Check  string
	Status string // ok, warn, fail, or skip
	Detail string
}

// newCheck returns one check result. A path in the home folder shows as ~.
func newCheck(name, status, detail string) checkResult {
	if home, err := os.UserHomeDir(); err == nil && home != "/" && home != "" {
		detail = strings.ReplaceAll(detail, home, "~")
	}
	return checkResult{name, status, detail}
}

// keySource returns the API key and the name of where it came from.
func keySource(explicit string) (string, string) {
	if explicit != "" {
		return explicit, "--api-key"
	}
	if v := os.Getenv("MASSIVE_API_KEY"); v != "" {
		return v, "the MASSIVE_API_KEY environment variable"
	}
	profile := core.ProfileName()
	if v := core.KeychainSecret("api_key"); v != "" {
		return v, fmt.Sprintf("%s (profile %s)", core.KeychainName(), profile)
	}
	if v := jsonx.String(core.ProfileConfig().Value("api_key")); v != "" {
		return v, fmt.Sprintf("%s (profile %s)", core.ConfigFile(), profile)
	}
	return "", ""
}

func checkInstall() checkResult {
	exe, err := os.Executable()
	if err != nil {
		exe = "unknown path"
	}
	return newCheck("install", "ok", fmt.Sprintf("massive %s, Go %s, %s",
		core.Version, strings.TrimPrefix(runtime.Version(), "go"), exe))
}

func checkConfig() checkResult {
	file := core.ConfigFile()
	info, err := os.Stat(file)
	if err != nil {
		return newCheck("config file", "skip", file+" does not exist")
	}
	mode := info.Mode().Perm()
	if mode&0o077 != 0 {
		return newCheck("config file", "warn", fmt.Sprintf("%s has mode %o. Other users can read it. "+
			"Run `chmod 600 %s`.", file, uint32(mode), file))
	}
	var plain []string
	values := core.ProfileConfig()
	for _, f := range []string{"api_key", "s3_secret_access_key"} {
		if jsonx.Truthy(values.Value(f)) {
			plain = append(plain, f)
		}
	}
	if len(plain) > 0 && core.KeychainEnabled() {
		return newCheck("config file", "warn", fmt.Sprintf("%s holds %s in plain text. Run `massive config set` "+
			"to move it to %s.", file, strings.Join(plain, ", "), core.KeychainName()))
	}
	return newCheck("config file", "ok", fmt.Sprintf("%s, mode %o", file, uint32(mode)))
}

// requestErrorName returns a short name for a failed request, like the Python exception class name.
func requestErrorName(err error) string {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "Timeout"
	}
	return "ConnectionError"
}

// checkREST returns the REST check and the clock check. Both come from one request.
func checkREST(base, key string) (checkResult, checkResult) {
	noClock := newCheck("clock", "skip", "needs a REST response")
	if key == "" {
		return newCheck("rest api", "fail", "no API key. Run `massive config set`."), noClock
	}
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(base, "/")+statusPath, nil)
	if err != nil {
		return newCheck("rest api", "fail", fmt.Sprintf("could not reach %s: InvalidURL", base)), noClock
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", core.UserAgent())
	started := time.Now()
	resp, err := (&http.Client{Timeout: restCheckTimeout}).Do(req)
	if err != nil {
		return newCheck("rest api", "fail", fmt.Sprintf("could not reach %s: %s", base, requestErrorName(err))), noClock
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	millis := float64(time.Since(started)) / float64(time.Millisecond)
	var rest checkResult
	switch {
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		rest = newCheck("rest api", "fail", fmt.Sprintf("HTTP %d: the API refused the key", resp.StatusCode))
	case resp.StatusCode >= 400:
		rest = newCheck("rest api", "fail", fmt.Sprintf("HTTP %d from %s", resp.StatusCode, statusPath))
	default:
		rest = newCheck("rest api", "ok", fmt.Sprintf("key accepted, %.0f ms", millis))
	}
	return rest, clockCheck(resp.Header.Get("Date"))
}

// clockCheck compares the local clock with the Date header of an API response.
func clockCheck(date string) checkResult {
	if date == "" {
		return newCheck("clock", "skip", "the response has no Date header")
	}
	server, err := http.ParseTime(date)
	if err != nil {
		return newCheck("clock", "skip", "the response has no Date header")
	}
	skew := float64(time.Since(server)) / float64(time.Second)
	if skew > maxClockSkew || skew < -maxClockSkew {
		return newCheck("clock", "fail", fmt.Sprintf("the clock is %+.0f s off. Flat-file signatures fail. "+
			"Set the clock to update automatically.", skew))
	}
	return newCheck("clock", "ok", fmt.Sprintf("%+.1f s from the API", skew))
}

func checkWebsocket(key string) checkResult {
	if key == "" {
		return newCheck("websocket", "skip", "needs an API key")
	}
	access, message := data.ProbeStream(websocketProbeURL, key, []string{"XT.BTC-USD"})
	switch access {
	case "ok":
		return newCheck("websocket", "ok", "authenticated and subscribed to crypto trades (real-time)")
	case "refused":
		return newCheck("websocket", "warn", fmt.Sprintf("connected, but the plan refused crypto trades: %s. "+
			"Run `massive plan` for each feed.", message))
	}
	return newCheck("websocket", "fail", "could not stream: "+message)
}

func checkFiles() checkResult {
	access, message := data.ProbeFiles()
	switch access {
	case "ok":
		return newCheck("flat files", "ok", message)
	case "no_credentials":
		return newCheck("flat files", "skip", "no S3 credentials. Run `massive config set-s3` to use flat files.")
	}
	return newCheck("flat files", "fail", message)
}

func checkSpec() checkResult {
	v, err := jsonx.DecodeBytes(core.RawSpec())
	spec, ok := v.(*jsonx.Object)
	if err != nil || !ok {
		return newCheck("spec", "fail", "the OpenAPI spec is not valid JSON. Run `massive spec reset`.")
	}
	paths, _ := spec.Value("paths").(*jsonx.Object)
	count := 0
	if paths != nil {
		count = paths.Len()
	}
	origin, _ := core.SpecSource()
	if origin == "bundled" {
		return newCheck("spec", "ok", fmt.Sprintf("bundled spec, %d paths. `massive spec refresh` gets the newest.", count))
	}
	info, err := os.Stat(core.SpecCache())
	if err != nil {
		return newCheck("spec", "fail", "could not read the refreshed spec: "+err.Error())
	}
	age := time.Since(info.ModTime()).Hours() / 24
	if age > specStaleDays {
		return newCheck("spec", "warn", fmt.Sprintf("refreshed spec, %d paths, %.0f days old. Run `massive spec refresh`.", count, age))
	}
	return newCheck("spec", "ok", fmt.Sprintf("refreshed spec, %d paths, %.0f days old", count, age))
}

// checkDuckDB looks for the duckdb CLI on PATH. `files query` runs it.
func checkDuckDB() checkResult {
	path, err := exec.LookPath("duckdb")
	if err != nil {
		return newCheck("duckdb", "skip", "not on PATH. `files query` needs the duckdb CLI: "+
			"https://duckdb.org/docs/installation")
	}
	out, err := exec.Command(path, "--version").Output()
	if err != nil {
		return newCheck("duckdb", "warn", fmt.Sprintf("%s does not run: %v", path, err))
	}
	version := strings.TrimSpace(string(out))
	if fields := strings.Fields(version); len(fields) > 0 {
		version = fields[0]
	}
	return newCheck("duckdb", "ok", version+", for `files query`")
}

var doctorMarks = map[string][2]string{
	"ok": {"✓", "32"}, "warn": {"!", "33"}, "fail": {"✗", "31"}, "skip": {"-", ""},
}

func printChecks(results []checkResult) {
	width := 0
	for _, r := range results {
		width = max(width, len([]rune(r.Check)))
	}
	color := os.Getenv("NO_COLOR") == ""
	for _, r := range results {
		mark := doctorMarks[r.Status]
		text := mark[0]
		if color && mark[1] != "" {
			text = "\x1b[" + mark[1] + "m\x1b[1m" + text + "\x1b[0m"
		}
		fmt.Printf("%s %-*s  %s\n", text, width, r.Check, r.Detail)
	}
}

func checksJSON(results []checkResult) string {
	checks := make([]any, len(results))
	for i, r := range results {
		checks[i] = object("check", r.Check, "status", r.Status, "detail", r.Detail)
	}
	at := time.Now().UTC().Format("2006-01-02T15:04:05+00:00")
	return pyDumps(object("checked_at", at, "checks", checks), 2)
}

func doctorCommand() *cobra.Command {
	var apiKey, baseURL string
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the install, the key, the REST API, the clock, streams, flat files, and the spec.",
		Long: "Check the install, the key, the REST API, the clock, streams, flat files, and the spec.\n\n" +
			"The command prints no secret. It exits 1 when a check fails. In a pipe\n" +
			"it prints JSON.",
		Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			key, source := keySource(apiKey)
			keyCheck := newCheck("api key", "fail", "none found. Run `massive config set`.")
			if key != "" {
				keyCheck = newCheck("api key", "ok", "from "+source)
			}
			results := []checkResult{checkInstall(), checkConfig(), keyCheck}
			rest, clock := checkREST(baseURL, key)
			results = append(results, rest, clock, checkWebsocket(key), checkFiles(), checkSpec(), checkDuckDB())
			if core.StdoutIsTerminal() {
				printChecks(results)
			} else {
				fmt.Println(checksJSON(results))
			}
			for _, r := range results {
				if r.Status == "fail" {
					os.Exit(core.ExitError)
				}
			}
		},
	}
	cmd.Flags().StringVar(&apiKey, "api-key", "", "Check this key, not the stored one.")
	cmd.Flags().StringVar(&baseURL, "base-url", core.DefaultBase, "Override the API base URL.")
	return cmd
}
