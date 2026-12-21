package live

import (
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

// `massive chain` shows a live options chain. Calls are on the left, puts on
// the right, and strikes down the middle. A line marks the underlying price.
// In-the-money cells are bright and out-of-the-money cells are dim.
//
// Each option price comes from the first source that the plan gives: the quote
// midpoint, the last trade, Massive's fair market value (fmv), then the day close.

const (
	maxContracts   = 2000
	defaultStrikes = 14
)

// sideColumn is one column of the calls side or the puts side.
type sideColumn struct {
	key, label string
	width      int
}

var sideColumns = []sideColumn{{"oi", "OI", 7}, {"volume", "VOL", 7}, {"iv", "IV", 6}, {"delta", "Δ", 6},
	{"price", "PRICE", 9}}

// chainData is one expiration of the chain.
type chainData struct {
	underlying string
	spot       any
	timeframe  any
	expiration string
	rows       []*jsonx.Object // each row is {strike, call, put}
}

// chainJSON returns the chain as the JSON object that a pipe gets.
func chainJSON(c chainData) *jsonx.Object {
	out := jsonx.NewObject()
	out.Set("underlying", c.underlying)
	out.Set("spot", c.spot)
	out.Set("timeframe", c.timeframe)
	out.Set("expiration", c.expiration)
	out.Set("rows", objectsToAny(c.rows))
	return out
}

// optionPrice returns the price of one contract and its source. Both are nil when no source has a price.
func optionPrice(contract *jsonx.Object) (any, any) {
	quote, _ := contract.Value("last_quote").(*jsonx.Object)
	if jsonx.Truthy(quote.Value("bid")) && jsonx.Truthy(quote.Value("ask")) {
		bid, _ := jsonx.Float(quote.Value("bid"))
		ask, _ := jsonx.Float(quote.Value("ask"))
		return float64((bid + ask) / 2), "quote mid"
	}
	if price := jsonx.Path(contract, "last_trade.price"); jsonx.Truthy(price) {
		return price, "last trade"
	}
	if fmv := contract.Value("fmv"); jsonx.Truthy(fmv) {
		return fmv, "fmv"
	}
	if closePrice := jsonx.Path(contract, "day.close"); jsonx.Truthy(closePrice) {
		return closePrice, "day close"
	}
	return nil, nil
}

// optionCell returns the chain cell of one contract.
func optionCell(contract *jsonx.Object) *jsonx.Object {
	price, source := optionPrice(contract)
	out := jsonx.NewObject()
	out.Set("ticker", jsonx.Path(contract, "details.ticker"))
	out.Set("price", price)
	out.Set("source", source)
	out.Set("iv", contract.Value("implied_volatility"))
	out.Set("delta", jsonx.Path(contract, "greeks.delta"))
	out.Set("oi", contract.Value("open_interest"))
	out.Set("volume", jsonx.Path(contract, "day.volume"))
	return out
}

func optionsPath(underlying string) string {
	return "/v3/snapshot/options/" + url.PathEscape(underlying)
}

// nearestExpiration returns the first expiration after `after`, or on or after
// today when after is "". It returns "" when there is none.
func nearestExpiration(c *core.Client, underlying, after string) (string, error) {
	params := url.Values{"limit": {"1"}, "sort": {"expiration_date"}, "order": {"asc"}}
	if after != "" {
		params.Set("expiration_date.gt", after)
	} else {
		params.Set("expiration_date.gte", core.Today().Format(time.DateOnly))
	}
	return firstExpiration(c, underlying, params)
}

// previousExpiration returns the last expiration before `before`, or "" when there is none.
func previousExpiration(c *core.Client, underlying, before string) (string, error) {
	params := url.Values{"limit": {"1"}, "sort": {"expiration_date"}, "order": {"desc"},
		"expiration_date.lt": {before}}
	return firstExpiration(c, underlying, params)
}

func firstExpiration(c *core.Client, underlying string, params url.Values) (string, error) {
	body, err := c.GetObject(optionsPath(underlying), params)
	if err != nil {
		return "", err
	}
	rows := jsonx.Objects(body.Value("results"))
	if len(rows) == 0 {
		return "", nil
	}
	return jsonx.String(jsonx.Path(rows[0], "details.expiration_date")), nil
}

// loadChain returns the contracts of one expiration as rows of strikes, in strike order.
func loadChain(c *core.Client, underlying, expiration string) (chainData, error) {
	contracts, err := c.GetAll(optionsPath(underlying),
		url.Values{"expiration_date": {expiration}, "limit": {"250"}}, maxContracts)
	if err != nil {
		return chainData{}, err
	}
	out := chainData{underlying: underlying, expiration: expiration}
	byStrike := map[float64]*jsonx.Object{}
	var strikes []float64
	for _, k := range contracts {
		strike := jsonx.Path(k, "details.strike_price")
		if s, ok := jsonx.Float(strike); ok {
			row, seen := byStrike[s]
			if !seen {
				row = jsonx.NewObject()
				row.Set("strike", strike)
				row.Set("call", nil)
				row.Set("put", nil)
				byStrike[s] = row
				strikes = append(strikes, s)
			}
			row.Set(pyRepr(jsonx.Path(k, "details.contract_type")), optionCell(k))
		}
		asset, _ := k.Value("underlying_asset").(*jsonx.Object)
		out.spot = orElse(out.spot, asset.Value("price"), asset.Value("value"))
		out.timeframe = orElse(out.timeframe, asset.Value("timeframe"))
	}
	sort.Float64s(strikes)
	for _, s := range strikes {
		out.rows = append(out.rows, byStrike[s])
	}
	return out, nil
}

// aroundSpot returns count rows centered on spot. Without a spot, it returns the middle rows.
func aroundSpot(rows []*jsonx.Object, spot any, count int) []*jsonx.Object {
	if len(rows) <= count {
		return rows
	}
	center := len(rows) / 2
	if s, ok := jsonx.Float(spot); ok {
		best := math.Inf(1)
		for i, r := range rows {
			k, _ := jsonx.Float(r.Value("strike"))
			if d := math.Abs(k - s); d < best {
				best, center = d, i
			}
		}
	}
	start := max(0, min(len(rows)-count, center-count/2))
	return rows[start : start+count]
}

// fmtOption returns the text of one chain value.
func fmtOption(key string, v any) string {
	f, ok := jsonx.Float(v)
	if !ok {
		return missing
	}
	switch key {
	case "iv":
		return fixed(f*100, 1) + "%"
	case "delta":
		return signed(f, 2)
	case "oi", "volume":
		if f >= 10000 {
			return fixed(f/1000, 1) + "K"
		}
		return group(fixed(f, 0))
	}
	return group(fixed(f, 2))
}

// drawChain returns the chain as lines with count strikes.
func drawChain(ch chainData, count int, p pen) []string {
	spot, hasSpot := jsonx.Float(ch.spot)
	rows := aroundSpot(ch.rows, ch.spot, count)
	seen := map[string]bool{}
	var sources []string
	for _, r := range rows {
		for _, side := range []string{"call", "put"} {
			if cell, ok := r.Value(side).(*jsonx.Object); ok {
				if s := jsonx.String(cell.Value("source")); s != "" && !seen[s] {
					seen[s] = true
					sources = append(sources, s)
				}
			}
		}
	}
	sort.Strings(sources)
	if len(sources) == 0 {
		sources = []string{"none"}
	}
	expires, _ := time.Parse(time.DateOnly, ch.expiration)
	days := int(expires.Sub(core.Today()).Hours() / 24)
	feed := ""
	if tf := jsonx.String(ch.timeframe); tf != "" {
		feed = " (" + strings.ToLower(tf) + ")"
	}
	spotText := missing
	if jsonx.Truthy(ch.spot) {
		spotText = p.paint(group(fixed(spot, 2)), bold)
	}
	head := p.paint(ch.underlying, bold) + "  " + spotText + p.paint(feed, dim) + "   " +
		p.paint(fmt.Sprintf("expires %s · %d days", ch.expiration, days), bold) + "   " +
		p.paint("prices: "+strings.Join(sources, ", "), dim)
	side := 0
	var calls, puts strings.Builder
	for i := range sideColumns {
		c, r := sideColumns[i], sideColumns[len(sideColumns)-1-i]
		side += c.width + 1
		calls.WriteString(padLeft(c.label, c.width) + " ")
		puts.WriteString(padLeft(r.label, r.width) + " ")
	}
	lines := []string{head, "",
		p.paint(center("CALLS", side, " "), bold.Foreground(colorOf["green"])) + strings.Repeat(" ", 10) +
			p.paint(center("PUTS", side, " "), bold.Foreground(colorOf["red"])),
		p.paint(calls.String()+" STRIKE  "+" "+puts.String(), bold)}
	marker := func() string {
		text := strings.Repeat("─", side-1) + " " + ch.underlying + " " + group(fixed(spot, 2)) + " "
		return p.paint(text+strings.Repeat("─", max(0, side*2+10-runeLen(text))), fg("cyan"))
	}
	marked := !hasSpot
	for _, row := range rows {
		strike, _ := jsonx.Float(row.Value("strike"))
		if !marked && strike >= spot {
			lines = append(lines, marker())
			marked = true
		}
		lines = append(lines, sideText(row.Value("call"), hasSpot && strike < spot, false, p)+" "+
			p.paint(padLeft(group(fixed(strike, 2)), 8), bold)+"  "+
			sideText(row.Value("put"), hasSpot && strike > spot, true, p))
	}
	if !marked {
		lines = append(lines, marker())
	}
	return lines
}

// sideText returns the cells of one contract. In-the-money cells are bold, the others are dim.
// The puts side lists the columns in reverse order.
func sideText(contract any, itm, puts bool, p pen) string {
	cell, _ := contract.(*jsonx.Object)
	var b strings.Builder
	for i := range sideColumns {
		c := sideColumns[i]
		if puts {
			c = sideColumns[len(sideColumns)-1-i]
		}
		b.WriteString(padLeft(fmtOption(c.key, cell.Value(c.key)), c.width) + " ")
	}
	if itm {
		return p.paint(b.String(), bold)
	}
	return p.paint(b.String(), dim)
}

// chainState is the data of the live chain screen.
type chainState struct {
	chain   chainData
	problem string
}

// runChain shows the live chain until q or Ctrl-C.
func runChain(c *core.Client, st *chainState, strikes int, interval float64) {
	loadJob := func() job {
		underlying, expiration := st.chain.underlying, st.chain.expiration
		return func() apply {
			ch, err := loadChain(c, underlying, expiration)
			return func() {
				if err != nil {
					st.problem = err.Error()
					return
				}
				st.chain, st.problem = ch, ""
			}
		}
	}
	step := func(find func(*core.Client, string, string) (string, error)) func() move {
		return func() move {
			current, underlying := st.chain.expiration, st.chain.underlying
			return func() func() bool {
				found, err := find(c, underlying, current)
				return func() bool {
					if err != nil {
						st.problem = err.Error()
						return false
					}
					if found != "" {
						st.chain.expiration = found
					}
					return found != ""
				}
			}
		}
	}
	later, earlier := step(nearestExpiration), step(previousExpiration)
	runScreen(&liveScreen{
		draw: func(width, height int) []string {
			rows := strikes
			if rows == 0 {
				rows = max(4, min(defaultStrikes*2, height-7))
			}
			p := screenColor()
			lines := drawChain(st.chain, rows, p)
			if st.problem != "" {
				lines = append(lines, p.paint(st.problem+"; showing the last data", fg("yellow")))
			}
			return lines
		},
		load:     loadJob,
		keys:     map[string]func() move{"right": later, "l": later, "left": earlier, "h": earlier},
		interval: time.Duration(interval * float64(time.Second)),
		footer:   "← → expiration · r refresh · q quit",
	})
}

func chainCommand() *cobra.Command {
	var once bool
	var expiration, apiKey, baseURL string
	var strikes int
	var interval float64
	cmd := &cobra.Command{
		Use:   "chain UNDERLYING",
		Short: "Show a live options chain: calls, strikes, and puts, with IV, delta, OI, and volume.",
		Long: "Show a live options chain: calls, strikes, and puts, with IV, delta, OI, and volume.\n\n" +
			"← and → change the expiration. r refreshes, q quits. In a pipe the rows print once as JSON.",
		Args:              core.ArgsOrAsk(cobra.ExactArgs(1)),
		ValidArgsFunction: completeFirstTicker,
		Run: func(cmd *cobra.Command, args []string) {
			if len(args) == 0 {
				args = core.Ask("UNDERLYING", "e.g. SPY")
			}
			if cmd.Flags().Changed("strikes") && strikes < 2 {
				core.Dief(core.ExitUsage, "error: --strikes must be 2 or more. Got %d.", strikes)
			}
			checkMin(cmd, "interval", interval, 2)
			c := core.NewClient(core.RequireKey(core.ResolveKey(apiKey)), baseURL)
			underlying := resolveSymbols(c.Key, baseURL, []string{strings.ToUpper(args[0])})[0]
			after := ""
			if expiration != "" {
				resolved, err := core.ResolveDate(expiration, core.Today())
				wanted, perr := time.Parse(time.DateOnly, resolved)
				if err != nil || perr != nil {
					core.Dief(core.ExitUsage, "error: --expiration must be YYYY-MM-DD or a form such as +30d. Got %s.",
						pyQuote(expiration))
				}
				after = wanted.AddDate(0, 0, -1).Format(time.DateOnly)
			}
			found, err := nearestExpiration(c, underlying, after)
			if err != nil {
				core.Fail(err)
			}
			if found == "" {
				core.Dief(core.ExitError, "error: %s has no listed option expirations from that date.", underlying)
			}
			ch, err := loadChain(c, underlying, found)
			if err != nil {
				core.Fail(err)
			}
			if len(ch.rows) == 0 {
				core.Dief(core.ExitError, "error: no %s contracts expire on %s.", underlying, found)
			}
			count := strikes
			if count == 0 {
				count = defaultStrikes * 2
			}
			switch {
			case !core.StdoutIsTerminal():
				fmt.Println(jsonx.MustMarshal(chainJSON(ch), 2))
			case once || !interactive():
				fmt.Println(strings.Join(drawChain(ch, count, screenColor()), "\n"))
			default:
				runChain(c, &chainState{chain: ch}, strikes, interval)
			}
		},
	}
	f := cmd.Flags()
	f.StringVar(&expiration, "expiration", "", "Expiration date: YYYY-MM-DD or a form such as +30d. Default: the nearest one.")
	f.IntVar(&strikes, "strikes", 0, fmt.Sprintf("Strikes to show around the underlying price, at least 2. "+
		"Default: fits the screen, at most %d.", defaultStrikes*2))
	f.Float64Var(&interval, "interval", 5, "Seconds between refreshes. At least 2.")
	f.BoolVar(&once, "once", false, "Print the board one time and exit.")
	keyFlags(cmd, &apiKey, &baseURL)
	return cmd
}

// pyQuote returns s in quotes the way Python's repr() prints a string.
func pyQuote(s string) string {
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		return `"` + s + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `\'`) + "'"
}
