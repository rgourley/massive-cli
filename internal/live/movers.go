package live

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
	"github.com/rgourley/massive-cli/internal/symbols"
)

// `massive movers` shows the top gainers and losers. For stocks it drops
// warrants, units, and rights by default. The reference tickers endpoint gives
// the type of each symbol.

const typeWorkers = 8

var (
	excludedTypes = map[string]bool{"WARRANT": true, "UNIT": true, "RIGHT": true}
	marketPaths   = map[string]string{
		"stocks": "/v2/snapshot/locale/us/markets/stocks/%s",
		"crypto": "/v2/snapshot/locale/global/markets/crypto/%s",
	}
	marketNames = []string{"crypto", "stocks"}
)

// moverRow returns the board row of one snapshot ticker.
func moverRow(ticker *jsonx.Object) *jsonx.Object {
	out := jsonx.NewObject()
	out.Set("ticker", ticker.Value("ticker"))
	out.Set("last", orElse(jsonx.Path(ticker, "lastTrade.p"), jsonx.Path(ticker, "day.c"), nil))
	out.Set("change_percent", ticker.Value("todaysChangePerc"))
	out.Set("change", ticker.Value("todaysChange"))
	out.Set("volume", orElse(jsonx.Path(ticker, "day.v"), nil))
	return out
}

// typeCache maps a ticker to its reference type, e.g. CS, ETF, or WARRANT. The value is nil when the type is unknown.
type typeCache map[string]any

// typesMaxAge is how long the saved ticker types stay in use. A ticker seldom changes its type.
const typesMaxAge = 30 * 24 * time.Hour

// typesPath returns the file that keeps the ticker types that movers looked up.
func typesPath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "massive", "ticker-types.json")
}

// knownTypes returns a type cache with the saved ticker types, when they are
// younger than typesMaxAge, and the types from the cached ticker list of
// market. fillTypes looks up the other tickers.
func knownTypes(market string) typeCache {
	cache := typeCache{}
	if path := typesPath(); path != "" {
		if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) < typesMaxAge {
			var saved map[string]string
			if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &saved) == nil {
				for t, kind := range saved {
					cache[t] = kind
				}
			}
		}
	}
	for _, t := range symbols.Cached(market) {
		if t.Type != "" {
			cache[t.Ticker] = t.Type
		}
	}
	return cache
}

// saveTypes writes the known types of cache to typesPath. A failed write only costs speed, so it is not an error.
func saveTypes(cache typeCache) {
	path := typesPath()
	if path == "" {
		return
	}
	known := map[string]string{}
	for t, kind := range cache {
		if s, ok := kind.(string); ok && s != "" {
			known[t] = s
		}
	}
	data, err := json.Marshal(known)
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0o700) == nil {
		_ = core.WriteFileAtomic(path, data, 0o600)
	}
}

// fillTypes looks up the type of each ticker that the cache does not hold, and
// reports whether it found a new type. A failed lookup gives an unknown type,
// so the ticker stays on the board.
func fillTypes(c *core.Client, tickers []string, cache typeCache) bool {
	var missingTickers []string
	for _, t := range tickers {
		if _, ok := cache[t]; !ok {
			missingTickers = append(missingTickers, t)
		}
	}
	found := make([]any, len(missingTickers))
	var wg sync.WaitGroup
	slots := make(chan struct{}, typeWorkers)
	for i, t := range missingTickers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			body, err := c.GetObject("/v3/reference/tickers", url.Values{"ticker": {t}, "limit": {"1"}})
			if err != nil {
				return // an unknown type keeps the ticker
			}
			if rows := jsonx.Objects(body.Value("results")); len(rows) > 0 {
				found[i] = rows[0].Value("type")
			}
		}()
	}
	wg.Wait()
	added := false
	for i, t := range missingTickers {
		cache[t] = found[i]
		added = added || found[i] != nil
	}
	return added
}

// moversBoard is the data of the board.
type moversBoard struct {
	gainers, losers []*jsonx.Object
	excluded        int
}

// moversJSON returns the board as the JSON object that a pipe gets.
func moversJSON(b moversBoard) *jsonx.Object {
	out := jsonx.NewObject()
	out.Set("gainers", objectsToAny(b.gainers))
	out.Set("losers", objectsToAny(b.losers))
	out.Set("excluded", b.excluded)
	return out
}

// loadMovers returns the gainers and losers of the market.
func loadMovers(c *core.Client, market string, allTypes bool, cache typeCache) (moversBoard, error) {
	var out moversBoard
	for _, direction := range []string{"gainers", "losers"} {
		body, err := c.GetObject(fmt.Sprintf(marketPaths[market], direction), nil)
		if err != nil {
			return moversBoard{}, err
		}
		var rows []*jsonx.Object
		for _, t := range jsonx.Objects(body.Value("tickers")) {
			rows = append(rows, moverRow(t))
		}
		if market == "stocks" && !allTypes {
			tickers := make([]string, len(rows))
			for i, r := range rows {
				tickers[i] = jsonx.String(r.Value("ticker"))
			}
			if fillTypes(c, tickers, cache) {
				saveTypes(cache)
			}
			var kept []*jsonx.Object
			for _, r := range rows {
				if !excludedTypes[jsonx.String(cache[jsonx.String(r.Value("ticker"))])] {
					kept = append(kept, r)
				}
			}
			out.excluded += len(rows) - len(kept)
			rows = kept
		}
		for _, r := range rows {
			r.Set("type", cache[jsonx.String(r.Value("ticker"))])
		}
		if direction == "gainers" {
			out.gainers = rows
		} else {
			out.losers = rows
		}
	}
	return out, nil
}

func moverPrice(v any) string {
	f, ok := jsonx.Float(v)
	if !ok {
		return missing
	}
	if math.Abs(f) >= 1 {
		return group(fixed(f, 2))
	}
	return fixed(f, 4)
}

func moverVolume(v any) string {
	f, ok := jsonx.Float(v)
	if !ok {
		return missing
	}
	for _, s := range []struct {
		limit  float64
		suffix string
	}{{1e9, "B"}, {1e6, "M"}, {1e3, "K"}} {
		if f >= s.limit {
			return fixed(f/s.limit, 1) + s.suffix
		}
	}
	return group(fixed(f, 0))
}

// moversTable returns one panel as lines of a fixed width.
func moversTable(rows []*jsonx.Object, title, color string, count int, p pen) []string {
	lines := []string{p.paint(padRight(title, 38), bold.Foreground(colorOf[color])),
		p.paint(padRight("TICKER", 10)+padLeft("LAST", 10)+padLeft("CHG%", 9)+padLeft("VOLUME", 9), bold)}
	for i, r := range rows {
		if i >= count {
			break
		}
		pct := missing
		if f, ok := jsonx.Float(r.Value("change_percent")); ok {
			pct = signed(f, 1) + "%"
		}
		lines = append(lines, padRight(jsonx.String(r.Value("ticker")), 10)+padLeft(moverPrice(r.Value("last")), 10)+
			p.paint(padLeft(pct, 9), fg(color))+padLeft(moverVolume(r.Value("volume")), 9))
	}
	for len(lines) < count+2 {
		lines = append(lines, strings.Repeat(" ", 38))
	}
	return lines
}

// drawMovers returns the board as lines. The panels sit side by side on a terminal of 80 columns or more.
func drawMovers(b moversBoard, market string, width, height int, p pen, problem string) []string {
	count := (height - 9) / 2
	if width >= 80 {
		count = height - 6
	}
	count = max(3, min(20, count))
	left := moversTable(b.gainers, "▲ GAINERS", "green", count, p)
	right := moversTable(b.losers, "▼ LOSERS", "red", count, p)
	note := market
	if b.excluded > 0 {
		note = fmt.Sprintf("%s · %d warrants, units, and rights hidden (--all-types)", market, b.excluded)
	}
	lines := []string{p.paint("MASSIVE MOVERS", bold) + "  " + p.paint(note, dim), ""}
	if width >= 80 {
		for i := range min(len(left), len(right)) {
			lines = append(lines, left[i]+"    "+right[i])
		}
	} else {
		lines = append(append(append(lines, left...), ""), right...)
	}
	if problem != "" {
		lines = append(lines, p.paint(problem+"; showing the last data", fg("yellow")))
	}
	return lines
}

func moversCommand() *cobra.Command {
	var once bool
	var market, apiKey, baseURL string
	var allTypes bool
	var interval float64
	cmd := &cobra.Command{
		Use:   "movers",
		Short: "Show a live board of today's top gainers and losers.",
		Long: "Show a live board of today's top gainers and losers.\n\n" +
			"For stocks, warrants, units, and rights are hidden unless --all-types is set. " +
			"In a pipe the board prints once as JSON.",
		Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			checkChoice("--market", market, marketNames)
			checkMin(cmd, "interval", interval, 2)
			c := core.NewClient(core.RequireKey(core.ResolveKey(apiKey)), baseURL)
			cache := knownTypes(market)
			board, err := loadMovers(c, market, allTypes, cache)
			if err != nil {
				core.Fail(err)
			}
			switch {
			case !core.StdoutIsTerminal():
				fmt.Println(jsonx.MustMarshal(moversJSON(board), 2))
			case once || !interactive():
				fmt.Println(strings.Join(drawMovers(board, market, 200, 30, screenColor(), ""), "\n"))
			default:
				runMovers(c, market, allTypes, cache, board, interval)
			}
		},
	}
	f := cmd.Flags()
	f.StringVar(&market, "market", "stocks", "Market: crypto or stocks.")
	f.BoolVar(&allTypes, "all-types", false, "Keep warrants, units, and rights.")
	f.Float64Var(&interval, "interval", 5, "Seconds between refreshes. At least 2.")
	f.BoolVar(&once, "once", false, "Print the board one time and exit.")
	keyFlags(cmd, &apiKey, &baseURL)
	return cmd
}

// runMovers shows the live board until q or Ctrl-C. Only the load job uses the cache, and loads do not overlap.
func runMovers(c *core.Client, market string, allTypes bool, cache typeCache, first moversBoard, interval float64) {
	board, problem := first, ""
	runScreen(&liveScreen{
		draw: func(width, height int) []string {
			return drawMovers(board, market, width, height, screenColor(), problem)
		},
		load: func() job {
			return func() apply {
				next, err := loadMovers(c, market, allTypes, cache)
				return func() {
					if err != nil {
						problem = err.Error()
						return
					}
					board, problem = next, ""
				}
			}
		},
		interval: time.Duration(interval * float64(time.Second)),
		footer:   "q quit · r refresh",
	})
}
