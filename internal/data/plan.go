package data

// `massive plan`: report what the API key and the S3 credentials can reach.
//
// The API has no endpoint that lists a key's entitlements. This command sends one
// small request per REST group, one WebSocket connection per market and feed,
// and one flat-file listing. Each REST result names the request it used.

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

// marketProbes holds one request per market whose commands all need a ticker.
var marketProbes = map[string]string{
	"stocks":  "/v2/aggs/ticker/AAPL/prev",
	"options": "/v3/snapshot/options/AAPL",
	"indices": "/v2/aggs/ticker/I:SPX/prev",
	"forex":   "/v2/aggs/ticker/C:EURUSD/prev",
	"crypto":  "/v2/aggs/ticker/X:BTCUSD/prev",
}

// streamSymbols holds one symbol per market for the WebSocket subscription. Some feeds refuse `*`.
var streamSymbols = map[string]string{"stocks": "AAPL", "options": "O:SPY271217C00700000", "indices": "I:SPX",
	"forex": "EUR-USD", "crypto": "BTC-USD", "futures": "ESH7"}

var accessByStatus = map[int]string{401: "refused", 403: "refused", 429: "rate_limited"}

var marketOrder = []string{"stocks", "options", "indices", "crypto", "forex", "futures"}

var planParts = []string{"rest", "websocket", "files"}

const probeWorkers = 8 // probes that run at the same time

// mark is the symbol and the color of an access value.
type mark struct {
	symbol string
	color  string // an ANSI color code, or "" for none
}

var marks = map[string]mark{"ok": {"✓", "32"}, "refused": {"✗", "31"}, "rate_limited": {"~", "33"},
	"unavailable": {"\u2014", ""}, "error": {"?", "33"}, "no_credentials": {"-", ""}}

// restProbes returns the request path of each REST group. A group with no entry
// in marketProbes uses its first command that needs no path argument.
func restProbes(registry []core.Entry) map[string]string {
	probes := map[string]string{}
	for k, v := range marketProbes {
		probes[k] = v
	}
	for _, e := range registry {
		if _, ok := probes[e.Group]; !ok && !strings.Contains(e.Path, "{") {
			probes[e.Group] = e.Path
		}
	}
	return probes
}

// probeRest sends one request. It returns {request, status, access, message} and never exits.
func probeRest(client *http.Client, key, base, p string) *jsonx.Object {
	result := object("request", "GET "+p)
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(base, "/")+p+"?limit=1", nil)
	if err != nil {
		result.Set("access", "error")
		result.Set("message", err.Error())
		return result
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("User-Agent", core.UserAgent())
	resp, err := client.Do(req)
	var body []byte
	if err == nil {
		body, err = io.ReadAll(resp.Body)
		resp.Body.Close()
	}
	if err != nil {
		result.Set("access", "error")
		result.Set("message", err.Error())
		return result
	}
	result.Set("status", resp.StatusCode)
	v, jerr := jsonx.DecodeBytes(body)
	obj, isObject := v.(*jsonx.Object)
	if resp.StatusCode < 400 {
		var dataStatus any // `DELAYED` marks delayed data
		if jerr == nil && isObject {
			dataStatus = obj.Value("status")
		}
		result.Set("access", "ok")
		result.Set("message", dataStatus)
		return result
	}
	var message any = strings.TrimSpace(string(body))
	if jerr == nil && isObject {
		message = obj.Value("error")
		if !jsonx.Truthy(message) {
			message = obj.Value("message")
		}
	}
	access, ok := accessByStatus[resp.StatusCode]
	if !ok {
		access = "error"
	}
	result.Set("access", access)
	result.Set("message", message)
	return result
}

// runParallel calls fn for each index below n, with probeWorkers calls at the same time.
func runParallel(n int, fn func(i int)) {
	sem := make(chan struct{}, probeWorkers)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			fn(i)
		}()
	}
	wg.Wait()
}

// probeRestGroups probes each REST group and returns {group: result} in group order.
func probeRestGroups(registry []core.Entry, key, base string, progress func(string)) *jsonx.Object {
	probes := restProbes(registry)
	groups := make([]string, 0, len(probes))
	for g := range probes {
		groups = append(groups, g)
	}
	sort.Strings(groups)
	client := &http.Client{Timeout: 30 * time.Second}
	results := make([]*jsonx.Object, len(groups))
	runParallel(len(groups), func(i int) {
		results[i] = probeRest(client, key, base, probes[groups[i]])
		progress("REST " + groups[i])
	})
	out := jsonx.NewObject()
	for i, g := range groups {
		out.Set(g, results[i])
	}
	return out
}

// probeWebSocket returns {market: {feed: {access, message, channels}}}.
//
// One connection per market and feed subscribes to every channel of the
// market. channels maps each channel name to ok or refused. The connections
// run at the same time. progress is called after each one.
func probeWebSocket(key string, progress func(string)) *jsonx.Object {
	byMarket := map[string][]core.Stream{}
	for _, e := range loadCatalog().Streams {
		byMarket[e.Market] = append(byMarket[e.Market], e)
	}
	markets := streamMarkets()
	type pair struct{ market, feed string }
	var pairs []pair
	for _, m := range markets {
		for _, f := range feedOrder {
			pairs = append(pairs, pair{m, f})
		}
	}
	results := make([]*jsonx.Object, len(pairs))
	runParallel(len(pairs), func(i int) {
		m, f := pairs[i].market, pairs[i].feed
		entries := byMarket[m]
		params := make([]string, len(entries))
		for j, e := range entries {
			params[j] = e.Prefix + "." + streamSymbols[m]
		}
		access, message, subscribed := probe("wss://"+feedHosts[f]+"/"+m, key, params)
		result := object("access", access, "message", message)
		if access == "ok" || access == "refused" {
			channels := jsonx.NewObject()
			for j, e := range entries {
				state := "refused"
				if slices.Contains(subscribed, params[j]) {
					state = "ok"
				}
				channels.Set(e.Name, state)
			}
			result.Set("channels", channels)
		}
		results[i] = result
		progress("websocket " + m + " " + f)
	})
	report := jsonx.NewObject()
	for i, p := range pairs {
		feeds, ok := report.Value(p.market).(*jsonx.Object)
		if !ok {
			feeds = jsonx.NewObject()
			report.Set(p.market, feeds)
		}
		feeds.Set(p.feed, results[i])
	}
	return report
}

// style returns text with the ANSI codes, or text when codes is empty.
func style(text string, codes ...string) string {
	var prefix string
	for _, c := range codes {
		if c != "" {
			prefix += "\x1b[" + c + "m"
		}
	}
	if prefix == "" {
		return text
	}
	return prefix + text + "\x1b[0m"
}

// markText returns the mark of an access value, in color when color is true.
func markText(access any, color bool) string {
	m, ok := marks[jsonx.String(access)]
	if !ok {
		m = mark{"?", "33"}
	}
	if color && m.color != "" {
		return style(m.symbol, m.color, "1")
	}
	return m.symbol
}

func ljust(s string, w int) string {
	if n := len([]rune(s)); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

func marketRank(m string) int {
	if i := slices.Index(marketOrder, m); i >= 0 {
		return i
	}
	return 99
}

// render returns the report as text lines for a person: a mark for each group, feed, and channel count.
func render(report *jsonx.Object, color bool) []string {
	dim := func(text string) string {
		if color {
			return style(text, "2")
		}
		return text
	}
	title := "MASSIVE PLAN"
	if color {
		title = style(title, "1")
	}
	lines := []string{title + "  " + dim("what this key can reach"), ""}
	if rest, ok := report.Value("rest").(*jsonx.Object); ok && rest.Len() > 0 {
		var order []string
		for _, g := range marketOrder {
			if rest.Has(g) {
				order = append(order, g)
			}
		}
		var others []string
		for _, g := range rest.Keys() {
			if !slices.Contains(marketOrder, g) {
				others = append(others, g)
			}
		}
		sort.Strings(others)
		order = append(order, others...)
		type cell struct {
			text string
			size int
		}
		var cells []cell
		for _, g := range order {
			result, _ := rest.Value(g).(*jsonx.Object)
			note := ""
			if jsonx.String(result.Value("message")) == "DELAYED" {
				note = " (delayed)"
			}
			cells = append(cells, cell{markText(result.Value("access"), color) + " " + g + dim(note),
				len([]rune("x " + g + note))})
		}
		lead := func() string {
			if len(lines) == 2 {
				return ljust("REST", 13)
			}
			return strings.Repeat(" ", 13)
		}
		var row []string
		width := 0
		for _, c := range cells {
			if len(row) > 0 && width+c.size+2 > 92 {
				lines = append(lines, lead()+strings.Join(row, "  "))
				row, width = nil, 0
			}
			row = append(row, c.text)
			width += c.size + 2
		}
		lines = append(lines, lead()+strings.Join(row, "  "), "")
	}
	if ws, ok := report.Value("websocket").(*jsonx.Object); ok && ws.Len() > 0 {
		head := ljust("WebSocket", 13)
		for _, f := range feedOrder {
			head += dim(ljust(f, 16))
		}
		lines = append(lines, head)
		markets := slices.Clone(ws.Keys())
		sort.SliceStable(markets, func(i, j int) bool { return marketRank(markets[i]) < marketRank(markets[j]) })
		for _, m := range markets {
			feeds, _ := ws.Value(m).(*jsonx.Object)
			var b strings.Builder
			for _, f := range feedOrder {
				result, _ := feeds.Value(f).(*jsonx.Object)
				channels, _ := result.Value("channels").(*jsonx.Object)
				count := ""
				if jsonx.String(result.Value("access")) == "ok" && channels.Len() > 0 {
					okCount := 0
					for _, k := range channels.Keys() {
						if jsonx.String(channels.Value(k)) == "ok" {
							okCount++
						}
					}
					count = fmt.Sprintf(" %d/%d", okCount, channels.Len())
				}
				b.WriteString(markText(result.Value("access"), color) + dim(count) + strings.Repeat(" ", max(15-len(count), 0)))
			}
			lines = append(lines, "  "+ljust(m, 11)+strings.TrimRight(b.String(), " "))
		}
		lines = append(lines, dim(strings.Repeat(" ", 13)+"n/m: channels the plan includes. \u2014: the market has no such feed."), "")
	}
	if files, ok := report.Value("files").(*jsonx.Object); ok && files.Len() > 0 {
		message := ""
		if m := files.Value("message"); jsonx.Truthy(m) {
			message = pyStr(m)
		}
		lines = append(lines, ljust("Flat files", 13)+markText(files.Value("access"), color)+" "+dim(message))
	}
	return lines
}

func planCommand(registry []core.Entry) *cobra.Command {
	var apiKey, baseURL string
	var skip []string
	cmd := &cobra.Command{
		Use:   "plan",
		Short: "Report what the key can reach: REST groups, WebSocket feeds, and flat files.",
		Long: "Report what the key can reach: REST groups, WebSocket feeds, and flat files.\n\n" +
			"The command probes the API. It sends about 15 REST requests and opens\n" +
			"18 WebSocket connections, 8 at a time. On a terminal it prints a table;\n" +
			"in a pipe it prints JSON.",
		Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			for _, s := range skip {
				checkChoice("--skip", s, planParts)
			}
			key := core.ResolveKey(apiKey)
			if key == "" && !(slices.Contains(skip, "rest") && slices.Contains(skip, "websocket")) {
				core.Die("error: no API key. Set MASSIVE_API_KEY, run `massive config set`, or pass --api-key.",
					core.ExitAuth)
			}
			person := core.StdoutIsTerminal()
			progress := func(string) {}
			showProgress := person && term.IsTerminal(int(os.Stderr.Fd()))
			if showProgress {
				var mu sync.Mutex
				counter := 0
				progress = func(label string) {
					mu.Lock()
					defer mu.Unlock()
					counter++
					fmt.Fprintf(os.Stderr, "\r\x1b[2Kchecking %d: %s", counter, label)
				}
			}
			report := jsonx.NewObject()
			if !slices.Contains(skip, "rest") {
				report.Set("rest", probeRestGroups(registry, key, baseURL, progress))
			}
			if !slices.Contains(skip, "websocket") {
				report.Set("websocket", probeWebSocket(key, progress))
			}
			if !slices.Contains(skip, "files") {
				report.Set("files", probeFiles(defaultEndpoint))
			}
			if showProgress {
				fmt.Fprint(os.Stderr, "\r\x1b[2K")
			}
			if person {
				fmt.Println(strings.Join(render(report, os.Getenv("NO_COLOR") == ""), "\n"))
				return
			}
			fmt.Println(dumps(report, 2))
		},
	}
	f := cmd.Flags()
	f.StringVar(&apiKey, "api-key", "", "Override the API key.")
	f.StringVar(&baseURL, "base-url", core.DefaultBase, "Override the API base URL.")
	f.StringArrayVar(&skip, "skip", nil, "Leave out one part: rest, websocket, or files. Repeatable.")
	return cmd
}
