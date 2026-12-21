package live

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

// `massive watch` polls the universal snapshot. One request covers stocks,
// options, crypto, forex, and indices. Each row shows where its price comes
// from and when that price was set. A symbol that the API cannot price shows
// the reason, not a number.

const (
	snapshotPath = "/v3/snapshot"
	maxSymbols   = 250 // the page size limit of the universal snapshot
)

var errorText = map[string]string{"NOT_ENTITLED": "not on your plan", "NOT_FOUND": "unknown symbol"}

// watchColumn is one column of the board. Level is the drop order on a narrow terminal: high first.
type watchColumn struct {
	key, title string
	right      bool
	level      int
}

var watchColumns = []watchColumn{
	{"symbol", "SYMBOL", false, 0}, {"last", "LAST", true, 0}, {"change", "CHG", true, 0},
	{"change_percent", "CHG%", true, 0}, {"feed", "FEED", false, 1}, {"as_of", "AS OF", false, 2},
	{"volume", "VOLUME", true, 3}, {"high", "HIGH", true, 4}, {"low", "LOW", true, 4},
	{"name", "NAME", false, 5},
}

// snapshotClient returns a client for the universal snapshot. It does not retry, so a live board stays current.
func snapshotClient(key, base string) *core.Client {
	c := core.NewClient(key, base)
	c.Retries = 0
	return c
}

// fetchSnapshot returns the snapshot records of symbols, in the order of symbols.
// A symbol without a record gets an error record.
func fetchSnapshot(c *core.Client, symbols []string) ([]*jsonx.Object, error) {
	params := url.Values{"ticker.any_of": {strings.Join(symbols, ",")}, "limit": {fmt.Sprint(maxSymbols)}}
	body, err := c.GetObject(snapshotPath, params)
	if err != nil {
		return nil, err
	}
	bySymbol := map[string]*jsonx.Object{}
	for _, r := range jsonx.Objects(body.Value("results")) {
		bySymbol[jsonx.String(r.Value("ticker"))] = r
	}
	out := make([]*jsonx.Object, len(symbols))
	for i, s := range symbols {
		if r, ok := bySymbol[s]; ok {
			out[i] = r
			continue
		}
		absent := jsonx.NewObject()
		absent.Set("ticker", s)
		absent.Set("error", "NOT_FOUND")
		absent.Set("message", "no data")
		out[i] = absent
	}
	return out, nil
}

// snapshotProblem returns the text of a failed snapshot request and its exit code.
// HTTP 401 and 403 exit 4. Other failures exit 5.
func snapshotProblem(err error) (string, int) {
	var api *core.APIError
	if errors.As(err, &api) {
		switch {
		case api.Status == 401 || api.Status == 403:
			return api.Error(), core.ExitAuth
		case api.Status == 0:
			return api.Message, core.ExitNetwork
		}
	}
	return "request failed: " + err.Error(), core.ExitNetwork
}

// snapshotRows returns the board rows of symbols. It exits on a failed request.
func snapshotRows(c *core.Client, symbols []string) []*jsonx.Object {
	records, err := fetchSnapshot(c, symbols)
	if err != nil {
		text, code := snapshotProblem(err)
		core.Die("error: "+text, code)
	}
	return rowsOf(records)
}

func rowsOf(records []*jsonx.Object) []*jsonx.Object {
	out := make([]*jsonx.Object, len(records))
	for i, r := range records {
		out[i] = watchRow(r)
	}
	return out
}

// nanos returns an epoch timestamp in nanoseconds. It accepts seconds, milliseconds, or nanoseconds.
func nanos(v any) (int64, bool) {
	f, ok := jsonx.Float(v)
	if !ok || f <= 0 {
		return 0, false
	}
	switch {
	case f < 1e11:
		return int64(f * 1e9), true
	case f < 1e14:
		return int64(f * 1e6), true
	}
	if i, ok := jsonx.Int(v); ok {
		return i, true
	}
	return int64(f), true
}

// priceOf returns the price, its time in nanoseconds, its source, and its timeframe.
//
// The order is the last trade, the index value, the quote midpoint, the
// session price, then the session close. The price is nil when the record has none of them.
func priceOf(record *jsonx.Object) (price any, ns any, source any, timeframe any) {
	trade, _ := record.Value("last_trade").(*jsonx.Object)
	quote, _ := record.Value("last_quote").(*jsonx.Object)
	session, _ := record.Value("session").(*jsonx.Object)
	stamp := func(v any) any {
		if n, ok := nanos(v); ok {
			return n
		}
		return nil
	}
	if jsonx.Truthy(trade.Value("price")) {
		return trade.Value("price"), stamp(orElse(trade.Value("sip_timestamp"),
			trade.Value("participant_timestamp"), trade.Value("last_updated"))), "trade", trade.Value("timeframe")
	}
	if jsonx.Truthy(record.Value("value")) {
		return record.Value("value"), stamp(record.Value("last_updated")), "value", record.Value("timeframe")
	}
	if jsonx.Truthy(quote.Value("bid")) && jsonx.Truthy(quote.Value("ask")) {
		bid, _ := jsonx.Float(quote.Value("bid"))
		ask, _ := jsonx.Float(quote.Value("ask"))
		return float64((bid + ask) / 2), stamp(quote.Value("last_updated")), "quote mid", quote.Value("timeframe")
	}
	if jsonx.Truthy(session.Value("price")) {
		return session.Value("price"), stamp(session.Value("last_updated")), "session", nil
	}
	if jsonx.Truthy(session.Value("close")) {
		return session.Value("close"), stamp(session.Value("last_updated")), "close", nil
	}
	return nil, nil, nil, nil
}

// watchRow returns the board row of one snapshot record. A missing value is nil, never 0.
func watchRow(record *jsonx.Object) *jsonx.Object {
	row := jsonx.NewObject()
	row.Set("symbol", record.Value("ticker"))
	if e := record.Value("error"); jsonx.Truthy(e) {
		row.Set("error", e)
		message, ok := errorText[jsonx.String(e)]
		if !ok {
			message = pyRepr(orElse(record.Value("message"), e))
		}
		row.Set("message", message)
		return row
	}
	session, _ := record.Value("session").(*jsonx.Object)
	price, ns, source, timeframe := priceOf(record)
	var asOf any
	if n, ok := ns.(int64); ok && n != 0 {
		asOf = n / 1_000_000
	}
	row.Set("name", record.Value("name"))
	row.Set("type", record.Value("type"))
	row.Set("last", price)
	row.Set("change", session.Value("change"))
	row.Set("change_percent", session.Value("change_percent"))
	row.Set("high", session.Value("high"))
	row.Set("low", session.Value("low"))
	row.Set("volume", session.Value("volume"))
	row.Set("as_of", asOf)
	row.Set("source", source)
	row.Set("timeframe", timeframe)
	row.Set("market_status", record.Value("market_status"))
	return row
}

// fmtPrice returns a price. A forex price gets 5 decimals.
func fmtPrice(v any, kind string) string {
	f, ok := jsonx.Float(v)
	if !ok {
		return missing
	}
	if kind == "fx" {
		return group(fixed(f, 5))
	}
	if math.Abs(f) >= 1 {
		return group(fixed(f, 2))
	}
	s := strings.TrimRight(strings.TrimRight(fixed(f, 6), "0"), ".")
	if s == "" {
		return "0"
	}
	return s
}

// fmtChange returns a signed change.
func fmtChange(v any, kind string) string {
	f, ok := jsonx.Float(v)
	if !ok {
		return missing
	}
	if kind != "fx" && math.Abs(f) >= 0.01 {
		return group(signed(f, 2))
	}
	sign := ""
	if f > 0 {
		sign = "+"
	}
	return sign + fmtPrice(v, kind)
}

// fmtPercent returns a signed percent change.
func fmtPercent(v any) string {
	f, ok := jsonx.Float(v)
	if !ok {
		return missing
	}
	return signed(f, 2) + "%"
}

// fmtVolume returns a volume, e.g. 33.5M.
func fmtVolume(v any) string {
	f, ok := jsonx.Float(v)
	if !ok {
		return missing
	}
	for _, s := range []struct {
		limit  float64
		suffix string
	}{{1e9, "B"}, {1e6, "M"}, {1e3, "K"}} {
		if math.Abs(f) >= s.limit {
			return fixed(f/s.limit, 1) + s.suffix
		}
	}
	if f == math.Trunc(f) {
		return group(fixed(f, 0))
	}
	return group(fixed(f, 2))
}

// fmtAge returns the local time of millis and its age, e.g. `16:00:00 5h ago`.
func fmtAge(millis any, nowMs int64) string {
	ms, ok := jsonx.Int(millis)
	if !ok || ms == 0 {
		return missing
	}
	return time.UnixMilli(ms).Format("15:04:05") + " " + ageText(ms, nowMs) + " ago"
}

// ageText returns the age of millis at nowMs, e.g. 45s, 12m, 5h, or 3d.
func ageText(ms, nowMs int64) string {
	age := max(0, float64(nowMs-ms)/1000)
	switch {
	case age < 60:
		return fixed(age, 0) + "s"
	case age < 3600:
		return fixed(age/60, 0) + "m"
	case age < 86400:
		return fixed(age/3600, 0) + "h"
	}
	return fixed(age/86400, 0) + "d"
}

var feedText = map[string]string{"REAL-TIME": "live", "DELAYED": "delayed"}

// fmtFeed returns the feed and the price source, e.g. `delayed trade` or `live mid`.
func fmtFeed(row *jsonx.Object) string {
	tf := jsonx.String(row.Value("timeframe"))
	feed, ok := feedText[tf]
	if !ok {
		feed = strings.ToLower(tf)
	}
	source := jsonx.String(row.Value("source"))
	if source == "quote mid" {
		source = "mid"
	}
	var parts []string
	for _, p := range []string{feed, source} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return missing
	}
	return strings.Join(parts, " ")
}

// watchCells returns the text of each column of one row.
func watchCells(row *jsonx.Object, nowMs int64) map[string]string {
	symbol := pyRepr(row.Value("symbol"))
	if jsonx.Truthy(row.Value("error")) {
		return map[string]string{"symbol": symbol} // renderWatch prints the message after the symbol
	}
	kind := jsonx.String(row.Value("type"))
	name := []rune(jsonx.String(row.Value("name")))
	if len(name) > 24 {
		name = name[:24]
	}
	return map[string]string{
		"symbol": symbol, "name": string(name), "last": fmtPrice(row.Value("last"), kind),
		"change": fmtChange(row.Value("change"), kind), "change_percent": fmtPercent(row.Value("change_percent")),
		"high": fmtPrice(row.Value("high"), kind), "low": fmtPrice(row.Value("low"), kind),
		"volume": fmtVolume(row.Value("volume")), "as_of": fmtAge(row.Value("as_of"), nowMs),
		"feed": fmtFeed(row),
	}
}

// columnWidth returns the width of a column: its title or its widest cell.
func columnWidth(c watchColumn, texts []map[string]string) int {
	w := runeLen(c.title)
	for _, t := range texts {
		w = max(w, runeLen(t[c.key]))
	}
	return w
}

// fitColumns returns the columns that fit in width. It drops the columns of the highest level first.
func fitColumns(texts []map[string]string, width int) []watchColumn {
	for level := 5; level >= 0; level-- {
		var cols []watchColumn
		need := 0
		for _, c := range watchColumns {
			if c.level <= level {
				cols = append(cols, c)
				need += columnWidth(c, texts) + 2
			}
		}
		if need <= width || level == 0 {
			return cols
		}
	}
	return watchColumns[:4]
}

// renderWatch returns the board as lines. previous maps a symbol to the price of the frame before.
func renderWatch(rows []*jsonx.Object, previous map[string]any, width int, nowMs int64, status string, p pen) []string {
	texts := make([]map[string]string, len(rows))
	for i, r := range rows {
		texts[i] = watchCells(r, nowMs)
	}
	cols := fitColumns(texts, width)
	widths := map[string]int{}
	var head []string
	for _, c := range cols {
		widths[c.key] = columnWidth(c, texts)
		head = append(head, align(c.title, widths[c.key], c.right))
	}
	lines := []string{p.paint("MASSIVE WATCH", bold.Foreground(brand())) + "  " + p.paint(status, dim), "",
		p.paint(strings.TrimRight(strings.Join(head, "  "), " "), bold)}
	for i, row := range rows {
		if jsonx.Truthy(row.Value("error")) {
			lines = append(lines, p.paint(padRight(texts[i]["symbol"], widths["symbol"]), bold)+"  "+
				p.paint(jsonx.String(row.Value("message")), dim))
			continue
		}
		var out []string
		for _, c := range cols {
			out = append(out, watchCell(row, c, align(texts[i][c.key], widths[c.key], c.right), previous, p))
		}
		lines = append(lines, strings.TrimRight(strings.Join(out, "  "), " "))
	}
	return lines
}

// watchCell paints one cell. A change is green or red. A price that moved since the frame before flashes.
func watchCell(row *jsonx.Object, c watchColumn, cell string, previous map[string]any, p pen) string {
	switch c.key {
	case "change", "change_percent":
		if v, ok := jsonx.Float(row.Value(c.key)); ok && v != 0 {
			return p.paint(cell, fg(upDown(v > 0)))
		}
	case "last":
		last, ok := jsonx.Float(row.Value("last"))
		before, had := jsonx.Float(previous[jsonx.String(row.Value("symbol"))])
		if ok && had && last != before {
			return p.paint(cell, fg(upDown(last > before)).Bold(true).Reverse(true))
		}
	case "symbol":
		return p.paint(cell, bold)
	}
	return cell
}

// upDown returns green for up and red for down.
func upDown(up bool) string {
	if up {
		return "green"
	}
	return "red"
}

func align(s string, w int, right bool) string {
	if right {
		return padLeft(s, w)
	}
	return padRight(s, w)
}

// lastPrices maps each symbol to its last price.
func lastPrices(rows []*jsonx.Object) map[string]any {
	out := map[string]any{}
	for _, r := range rows {
		out[jsonx.String(r.Value("symbol"))] = r.Value("last")
	}
	return out
}

// watchBoard is the data of the live board.
type watchBoard struct {
	rows     []*jsonx.Object
	previous map[string]any
	problem  string
	fetched  time.Time
}

// runBoard shows the live board until q or Ctrl-C.
func runBoard(c *core.Client, symbols []string, interval float64, first []*jsonx.Object) {
	b := &watchBoard{rows: first, previous: map[string]any{}, fetched: time.Now()}
	runScreen(&liveScreen{
		draw: func(width, height int) []string {
			status := fmt.Sprintf("%s · every %ss · updated %s", countSymbols(len(symbols)), shortG(interval),
				b.fetched.Format("15:04:05"))
			if b.problem != "" {
				status += " · " + b.problem + "; showing the last data"
			}
			return renderWatch(b.rows, b.previous, width, time.Now().UnixMilli(), status, screenColor())
		},
		load: func() job {
			return func() apply {
				records, err := fetchSnapshot(c, symbols)
				return func() {
					b.previous = lastPrices(b.rows)
					if err != nil {
						b.problem, _ = snapshotProblem(err)
						return
					}
					b.rows, b.problem, b.fetched = rowsOf(records), "", time.Now()
				}
			}
		},
		interval: time.Duration(interval * float64(time.Second)),
		footer:   "q quit · r refresh",
	})
}

func watchCommand() *cobra.Command {
	var interval float64
	var once bool
	var apiKey, baseURL string
	cmd := &cobra.Command{
		Use:   "watch SYMBOL...",
		Short: "Show a live quote board for stocks, options, crypto, forex, and indices.",
		Long: "Show a live quote board for stocks, options, crypto, forex, and indices.\n\n" +
			"Use the REST symbol forms: AAPL, O:SPY271217C00700000, X:BTCUSD, C:EURUSD, I:SPX. " +
			"Each row shows its price source (trade, quote mid, value, session, or close), the feed " +
			"(real-time or delayed), and when the price was set. q quits and r refreshes.\n\n" +
			"In a pipe, or with --once, the command prints the rows once and exits.",
		Args:              core.ArgsOrAsk(cobra.MinimumNArgs(1)),
		ValidArgsFunction: completeAnyTicker,
		Run: func(cmd *cobra.Command, args []string) {
			if len(args) == 0 {
				args = core.Ask("SYMBOL", "e.g. AAPL NVDA X:BTCUSD")
			}
			checkMin(cmd, "interval", interval, 1)
			key := requireKeyShort(core.ResolveKey(apiKey))
			wanted := unique(args)
			if len(wanted) > maxSymbols {
				core.Dief(core.ExitUsage, "error: watch takes at most %d symbols.", maxSymbols)
			}
			wanted = resolveSymbols(key, baseURL, wanted)
			c := snapshotClient(key, baseURL)
			rows := snapshotRows(c, wanted)
			switch {
			case !core.StdoutIsTerminal():
				fmt.Println(jsonx.MustMarshal(objectsToAny(rows), 2))
			case once || !interactive():
				width, _ := termSize(100, 24)
				fmt.Println(strings.Join(renderWatch(rows, map[string]any{}, width, time.Now().UnixMilli(),
					countSymbols(len(wanted)), screenColor()), "\n"))
			default:
				runBoard(c, wanted, interval, rows)
			}
		},
	}
	cmd.Flags().Float64Var(&interval, "interval", 2, "Seconds between refreshes. At least 1.")
	cmd.Flags().BoolVar(&once, "once", false, "Print the rows one time and exit.")
	keyFlags(cmd, &apiKey, &baseURL)
	return cmd
}

// objectsToAny returns the objects as a JSON array.
func objectsToAny(rows []*jsonx.Object) []any {
	out := make([]any, len(rows))
	for i, r := range rows {
		out[i] = r
	}
	return out
}

// countSymbols returns "1 symbol" or "N symbols".
func countSymbols(n int) string {
	if n == 1 {
		return "1 symbol"
	}
	return fmt.Sprintf("%d symbols", n)
}
