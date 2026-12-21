package core

import (
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/jsonx"
)

// DefaultFollowCap is the record cap of --all without --max, so --all cannot flood a context window.
const DefaultFollowCap = 1000

// SnippetLanguages are the values of --as.
var SnippetLanguages = []string{"curl", "python", "javascript"}

// RestOptions are the options that every REST command and `massive get` share.
type RestOptions struct {
	Output   string
	Fields   string
	Filters  []string
	All      bool
	Max      int
	Retries  int
	DryRun   bool
	Every    float64
	As       string
	APIKey   string
	BaseURL  string
	maxGiven bool
}

// AddRestFlags adds the shared options to cmd.
func AddRestFlags(cmd *cobra.Command, o *RestOptions) {
	f := cmd.Flags()
	f.StringVarP(&o.Output, "output", "o", DefaultOutput(),
		"Output format: json, table, ndjson, or csv. ndjson prints one record per line.")
	f.StringVar(&o.Fields, "fields", "", "Comma-separated fields to keep (shrinks output for agents).")
	f.BoolVar(&o.All, "all", false, fmt.Sprintf("Follow pagination (capped at %d unless --max).", DefaultFollowCap))
	f.IntVar(&o.Max, "max", 0, "Cap total results (0 = unbounded). Works with or without --all.")
	retries := DefaultRetries
	if v, err := strconv.Atoi(os.Getenv("MASSIVE_RETRIES")); err == nil && v >= 0 {
		retries = v
	}
	f.IntVar(&o.Retries, "retries", retries, "Retries on HTTP 429, a 5xx status, or a network error. Env: MASSIVE_RETRIES.")
	f.BoolVar(&o.DryRun, "dry-run", false, "Print the request and a curl command. Send nothing.")
	f.Float64Var(&o.Every, "every", 0, "Run again every SECONDS until Ctrl-C. On a terminal the screen redraws.")
	f.StringVar(&o.As, "as", "", "Print the request as code: curl, python, or javascript. Send nothing.")
	f.StringVar(&o.APIKey, "api-key", "", "Override the API key.")
	f.StringVar(&o.BaseURL, "base-url", DefaultBase, "Override the API base URL.")
}

// AddFilterFlag adds --filter to cmd.
func AddFilterFlag(cmd *cobra.Command, o *RestOptions) {
	cmd.Flags().StringArrayVar(&o.Filters, "filter", nil,
		"Comparison filter, repeatable, e.g. --filter 'date.gte=2024-01-01'. Operators: gt, gte, lt, lte, any_of.")
}

// Check validates the options after parsing. It exits with a usage error on a bad value.
func (o *RestOptions) Check(cmd *cobra.Command) {
	o.Output = CheckOutput(o.Output)
	o.maxGiven = cmd.Flags().Changed("max")
	if o.Max < 0 {
		Die("error: --max must be 0 or more.", ExitUsage)
	}
	if o.Retries < 0 {
		Die("error: --retries must be 0 or more.", ExitUsage)
	}
	if cmd.Flags().Changed("every") && o.Every < 1 {
		Die("error: --every must be 1 second or more.", ExitUsage)
	}
	if o.As != "" && !slices.Contains(SnippetLanguages, o.As) {
		Dief(ExitUsage, "error: --as %q is not one of %s.", o.As, strings.Join(SnippetLanguages, ", "))
	}
}

// Run prints a snippet, a dry run, or the response, once or every --every seconds.
func (o *RestOptions) Run(path string, query url.Values, listKey string) {
	base := strings.TrimRight(o.BaseURL, "/")
	switch {
	case o.As != "":
		fmt.Println(Snippet(o.As, base, path, query))
	case o.DryRun:
		DryRun(base, path, query)
	case o.Every > 0:
		Repeat(func() { o.show(path, query, listKey) }, o.Every, o.Output == "table" && StdoutIsTerminal())
	default:
		o.show(path, query, listKey)
	}
}

// limit returns the record cap: an explicit --max wins, --all without --max gets
// DefaultFollowCap, and --max 0 means no cap. It returns -1 for no cap.
func (o *RestOptions) limit() int {
	if !o.maxGiven {
		if o.All {
			return DefaultFollowCap
		}
		return -1
	}
	if o.Max == 0 {
		return -1
	}
	return o.Max
}

func (o *RestOptions) client() *Client {
	c := NewClient(RequireKey(ResolveKey(o.APIKey)), o.BaseURL)
	c.Retries = o.Retries
	c.OnRetry = WarnOnRetry(o.Retries)
	return c
}

func (o *RestOptions) show(path string, query url.Values, listKey string) {
	c := o.client()
	if o.Output == "ndjson" {
		limit := max(o.limit(), 0)
		n := &NDJSON{Limit: limit, Keep: ParseFields(o.Fields), ListKey: listKey, FirstPageWhole: !o.maxGiven}
		Pages(c, path, query, o.All, n.Page)
		return
	}
	Emit(Request(c, path, query, o.All, o.limit(), !o.maxGiven, listKey), o.Output, o.Fields, listKey)
}

// Pages calls yield with each response payload. It follows next_url when follow is true
// and stops when yield returns false. A failed request exits.
func Pages(c *Client, path string, query url.Values, follow bool, yield func(any) bool) {
	next, params := path, query
	for next != "" {
		payload, err := c.Get(next, params)
		if err != nil {
			Fail(err)
		}
		if !yield(payload) || !follow {
			return
		}
		obj, _ := payload.(*jsonx.Object)
		next, params = jsonx.String(obj.Value("next_url")), nil
		if next != "" && !c.SameHost(next) {
			u, _ := url.Parse(next)
			Dief(ExitError, "error: next_url points to another host (%s). The CLI does not send the API key there.", u.Host)
		}
	}
}

// Request returns one payload. With follow, it merges the records of every page into it.
//
// limit is the record cap, or -1 for none. With defaultCap, the cap limits the
// extra pages only, not the first page. A payload that is not cut and not
// merged is returned unchanged, so its next_url stays. A cut or merged payload
// gets count and a null next_url. When records were left out, it also gets
// "truncated": true and a note on stderr.
func Request(c *Client, path string, query url.Values, follow bool, limit int, defaultCap bool, listKey string) any {
	var first any
	var collected []any
	var rpath []string
	merged, more, started := false, false, false
	Pages(c, path, query, follow, func(page any) bool {
		if !started {
			started, first = true, page
			rpath = RecordsPath(page, listKey)
			rows, ok := GetRecords(page, rpath).([]any)
			if rpath == nil || !ok {
				return false // nothing to page or cap
			}
			if defaultCap && limit >= 0 {
				limit = max(limit, len(rows))
			}
			collected = append(collected, rows...)
			more = jsonx.Truthy(jsonx.Path(page, "next_url"))
			return follow && more && (limit < 0 || len(collected) < limit)
		}
		p := RecordsPath(page, listKey)
		if p == nil {
			p = []string{"results"}
		}
		extra, ok := GetRecords(page, p).([]any)
		if !ok {
			more = false
			return false
		}
		collected = append(collected, extra...)
		merged, more = true, jsonx.Truthy(jsonx.Path(page, "next_url"))
		return more && (limit < 0 || len(collected) < limit)
	})
	obj, ok := first.(*jsonx.Object)
	if rpath == nil || !ok {
		return first
	}
	if _, ok := GetRecords(first, rpath).([]any); !ok {
		return first
	}
	cut := limit >= 0 && len(collected) > limit
	if !merged && !cut {
		return first
	}
	if cut {
		collected = collected[:limit]
	}
	out := WithRecords(obj, rpath, collected)
	if out == obj {
		out = obj.Copy()
	}
	out.Set("count", len(collected))
	out.Set("next_url", nil)
	if cut || more {
		out.Set("truncated", true)
		Note("stopped at %d records; more exist. Pass --all, and --max 0 for no cap.", len(collected))
	}
	return out
}

// Repeat calls run every `every` seconds until Ctrl-C, which exits 130.
// With redraw, it clears the terminal before each run and prints the time on top.
func Repeat(run func(), every float64, redraw bool) {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	go func() {
		<-stop
		os.Exit(ExitInterrupt)
	}()
	interval := time.Duration(every * float64(time.Second))
	for {
		started := time.Now()
		if redraw {
			fmt.Print("\x1b[H\x1b[2J")
			fmt.Println(Dim(fmt.Sprintf("every %gs · %s · Ctrl-C to stop", every, time.Now().Format("15:04:05"))))
		}
		run()
		time.Sleep(max(0, interval-time.Since(started)))
	}
}

func curl(u string) string {
	return fmt.Sprintf(`curl -sS --max-time 30 -H "Authorization: Bearer $MASSIVE_API_KEY" '%s'`, u)
}

// DryRun prints the request as JSON. It sends nothing.
func DryRun(base, path string, query url.Values) {
	u := fullURL(base, path, query)
	out := jsonx.NewObject()
	out.Set("method", "GET")
	out.Set("url", u)
	out.Set("curl", curl(u))
	fmt.Println(jsonx.MustMarshal(out, 2))
}

func fullURL(base, path string, query url.Values) string {
	u := base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	return u
}

// Snippet returns the request as code in language. The code reads the key from MASSIVE_API_KEY.
func Snippet(language, base, path string, query url.Values) string {
	u := base + path
	if language == "curl" {
		return curl(fullURL(base, path, query))
	}
	params := jsonx.NewObject()
	keys := make([]string, 0, len(query))
	for k := range query {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		params.Set(k, query.Get(k))
	}
	quoted := jsonx.MustMarshal(u, 0)
	if language == "python" {
		args := ""
		if params.Len() > 0 {
			args = "    params=" + strings.ReplaceAll(jsonx.MustMarshal(params, 4), "\n", "\n    ") + ",\n"
		}
		return "import os\n\nimport requests\n\n" +
			"response = requests.get(\n" +
			"    " + quoted + ",\n" + args +
			"    headers={\"Authorization\": f\"Bearer {os.environ['MASSIVE_API_KEY']}\"},\n" +
			"    timeout=30,\n" +
			")\n" +
			"response.raise_for_status()\n" +
			"print(response.json())"
	}
	search := ""
	if params.Len() > 0 {
		search = "url.search = new URLSearchParams(" + jsonx.MustMarshal(params, 2) + ").toString();\n"
	}
	return "const url = new URL(" + quoted + ");\n" + search + "\n" +
		"const response = await fetch(url, {\n" +
		"  headers: { Authorization: `Bearer ${process.env.MASSIVE_API_KEY}` },\n" +
		"});\n" +
		"if (!response.ok) throw new Error(`HTTP ${response.status}: ${await response.text()}`);\n" +
		"console.log(await response.json());"
}

// SetQuery adds name=value to query. A date parameter accepts a relative date.
func SetQuery(query url.Values, name, value string) {
	if IsDateParam(name) {
		resolved, err := ResolveDate(value, Today())
		if err != nil {
			Dief(ExitUsage, "error: %s: %v", name, err)
		}
		value = resolved
	}
	query.Set(name, value)
}

// PathEscape escapes a path argument the way Python's urllib.parse.quote(value, safe="") does.
// Only letters, digits, and _.-~ stay as they are, so X:BTCUSD becomes X%3ABTCUSD.
func PathEscape(value string) string {
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '.' || c == '-' || c == '~' {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}
