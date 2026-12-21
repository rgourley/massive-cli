package live

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

// `massive chart` with one symbol draws candles from the aggregates endpoint.
// The bar size follows the range. When there are more bars than columns, the
// command merges neighbor bars into one candle. Volume shows under the candles.
// In a pipe the command prints the merged bars as JSON, so a script gets the
// same numbers that the chart shows.

const (
	defaultChartRange = "3m"
	maxPages          = 20
	axisWidth         = 12 // " ┤ " and a price label
	volumeRows        = 3
	levels            = " ▁▂▃▄▅▆▇█"
)

// candle is one bar or a group of merged bars, with the values as floats for drawing.
type candle struct {
	t, endT       int64
	o, h, l, c, v float64
	bars          int
}

// fetchBars returns the bars and the status of the first page. It follows next_url on the API host.
func fetchBars(c *core.Client, symbol string, multiplier int, timespan string, first, last time.Time) ([]*jsonx.Object, any, error) {
	path := fmt.Sprintf("/v2/aggs/ticker/%s/range/%d/%s/%s/%s", url.PathEscape(symbol), multiplier, timespan,
		first.Format(time.DateOnly), last.Format(time.DateOnly))
	params := url.Values{"adjusted": {"true"}, "sort": {"asc"}, "limit": {"50000"}}
	var bars []*jsonx.Object
	var status any
	for range maxPages {
		body, err := c.GetObject(path, params)
		if err != nil {
			return nil, nil, err
		}
		status = orElse(status, body.Value("status"))
		bars = append(bars, jsonx.Objects(body.Value("results"))...)
		path, params = jsonx.String(body.Value("next_url")), nil
		if path == "" || !c.SameHost(path) {
			break
		}
	}
	return bars, status, nil
}

// mergeBars merges neighbor bars so that there are at most columns candles.
// It returns the bars unchanged when they fit.
func mergeBars(bars []*jsonx.Object, columns int) []*jsonx.Object {
	size := mergeSize(len(bars), columns)
	if size == 1 {
		return bars
	}
	var out []*jsonx.Object
	for i := 0; i < len(bars); i += size {
		g := bars[i:min(i+size, len(bars))]
		m := jsonx.NewObject()
		m.Set("t", g[0].Value("t"))
		m.Set("end_t", g[len(g)-1].Value("t"))
		m.Set("o", g[0].Value("o"))
		m.Set("h", extreme(g, "h", func(a, b float64) bool { return a > b }))
		m.Set("l", extreme(g, "l", func(a, b float64) bool { return a < b }))
		m.Set("c", g[len(g)-1].Value("c"))
		m.Set("v", sumVolume(g))
		m.Set("bars", len(g))
		out = append(out, m)
	}
	return out
}

// mergeSize returns the number of bars in one candle when n bars fit in columns.
func mergeSize(n, columns int) int {
	if n <= columns {
		return 1
	}
	return (n + columns - 1) / columns
}

// extreme returns the first value of key that no other bar beats, like Python's max() and min().
func extreme(group []*jsonx.Object, key string, beats func(a, b float64) bool) any {
	best := group[0].Value(key)
	bf, _ := jsonx.Float(best)
	for _, b := range group[1:] {
		if f, ok := jsonx.Float(b.Value(key)); ok && beats(f, bf) {
			best, bf = b.Value(key), f
		}
	}
	return best
}

// sumVolume adds the volumes like Python's sum(), so the JSON matches byte for byte.
// Integers stay integers until a float comes. Then the sum is a float, and each
// later float adds with the compensated (Neumaier) method that Python 3.12 and later use.
func sumVolume(group []*jsonx.Object) any {
	var whole int64
	var total, comp float64
	isFloat := false
	for _, b := range group {
		v := b.Value("v")
		if !jsonx.Truthy(v) {
			continue
		}
		i, isInt := jsonx.Int(v)
		switch {
		case isInt && !isFloat:
			whole += i
		case isInt:
			total += float64(i)
		case !isFloat:
			f, _ := jsonx.Float(v)
			total, isFloat = float64(whole)+f, true
		default:
			x, _ := jsonx.Float(v)
			t := total + x
			if math.Abs(total) >= math.Abs(x) {
				comp += (total - t) + x
			} else {
				comp += (x - t) + total
			}
			total = t
		}
	}
	if !isFloat {
		return json.Number(fmt.Sprint(whole))
	}
	if comp != 0 && !math.IsInf(comp, 0) && !math.IsNaN(comp) {
		total += comp
	}
	return float64(total)
}

// candlesOf returns the bars as candles for drawing.
func candlesOf(bars []*jsonx.Object) []candle {
	out := make([]candle, len(bars))
	for i, b := range bars {
		t, _ := jsonx.Int(b.Value("t"))
		endT := t
		if e, ok := jsonx.Int(b.Value("end_t")); ok {
			endT = e
		}
		n := 1
		if k, ok := jsonx.Int(b.Value("bars")); ok {
			n = int(k)
		}
		f := func(key string) float64 { v, _ := jsonx.Float(b.Value(key)); return v }
		out[i] = candle{t: t, endT: endT, o: f("o"), h: f("h"), l: f("l"), c: f("c"), v: f("v"), bars: n}
	}
	return out
}

// fmtChartPrice returns a price label.
func fmtChartPrice(v float64) string {
	switch {
	case math.Abs(v) >= 1000:
		return group(fixed(v, 0))
	case math.Abs(v) >= 1:
		return group(fixed(v, 2))
	}
	return strings.TrimRight(strings.TrimRight(fixed(v, 5), "0"), ".")
}

// fmtTime returns the local time of millis in the form that suits the timespan.
func fmtTime(millis int64, timespan string) string {
	moment := time.UnixMilli(millis)
	switch timespan {
	case "minute", "hour":
		return moment.Format("Jan 02 15:04")
	case "month":
		return moment.Format("2006-01")
	}
	return moment.Format(time.DateOnly)
}

// candleRows returns the candle area as height lines. Each candle uses 2 columns.
// Each overlay draws a line through the gaps between the candles. The price
// scale includes the overlays, so a line never leaves the chart.
func candleRows(candles []candle, overlays []series, height int, p pen) []string {
	high, low := candles[0].h, candles[0].l
	for _, c := range candles {
		high, low = max(high, c.h), min(low, c.l)
	}
	for _, o := range overlays {
		for _, v := range o.values {
			if !math.IsNaN(v) {
				high, low = max(high, v), min(low, v)
			}
		}
	}
	span := high - low
	if span == 0 {
		span = 1
	}
	row := func(price float64) int { return roundHalfEven((high - price) / span * float64(height-1)) }
	grid := make([][]string, height)
	for y := range grid {
		grid[y] = make([]string, len(candles)*2)
		for x := range grid[y] {
			grid[y][x] = " "
		}
	}
	for x, c := range candles {
		style := fg(upDown(c.c >= c.o))
		top, bottom := row(max(c.o, c.c)), row(min(c.o, c.c))
		for y := row(c.h); y <= row(c.l); y++ {
			mark := "│"
			if top <= y && y <= bottom {
				mark = "█"
			}
			grid[y][x*2] = p.paint(mark, style)
		}
	}
	for _, o := range overlays {
		for x, v := range o.values {
			if !math.IsNaN(v) {
				grid[row(v)][x*2+1] = p.paint("•", fg(o.color))
			}
		}
	}
	labels := map[int]float64{}
	for i := range 5 {
		labels[roundHalfEven(float64(i*(height-1))/4)] = high - span*float64(i)/4
	}
	lines := make([]string, height)
	for y, cells := range grid {
		axis := " │"
		if v, ok := labels[y]; ok {
			axis = " ┤ " + fmtChartPrice(v)
		}
		lines[y] = strings.Join(cells, "") + p.paint(axis, dim)
	}
	return lines
}

// volumeLines returns volumeRows lines of volume bars under the candles.
func volumeLines(candles []candle, p pen) []string {
	top := 0.0
	for _, c := range candles {
		top = max(top, c.v)
	}
	if top == 0 {
		top = 1
	}
	marks := []rune(levels)
	step := len(marks) - 1
	lines := make([]string, 0, volumeRows)
	for r := volumeRows - 1; r >= 0; r-- {
		var b strings.Builder
		for _, c := range candles {
			level := roundHalfEven(c.v/top*float64(volumeRows*step)) - r*step
			b.WriteString(p.paint(string(marks[max(0, min(step, level))]), fg(upDown(c.c >= c.o)).Faint(true)) + " ")
		}
		lines = append(lines, b.String())
	}
	return lines
}

// timeAxis returns the time labels under the chart: the first, middle, and last candle.
func timeAxis(candles []candle, timespan string) string {
	width := len(candles) * 2
	first := fmtTime(candles[0].t, timespan)
	last := fmtTime(candles[len(candles)-1].endT, timespan)
	middle := fmtTime(candles[len(candles)/2].t, timespan)
	if width < len(first)+len(last)+2 { // too narrow for two labels
		return string([]rune(first)[:min(width, runeLen(first))])
	}
	type label struct {
		pos  int
		text string
	}
	labels := []label{{0, first}}
	mid := width/2 - len(middle)/2
	if mid > len(first)+1 && mid+len(middle) < width-len(last)-1 {
		labels = append(labels, label{mid, middle})
	}
	labels = append(labels, label{width - len(last), last})
	line := []rune(strings.Repeat(" ", width))
	for _, l := range labels {
		copy(line[l.pos:], []rune(l.text))
	}
	return string(line)
}

// drawChart returns the candle chart as lines.
func drawChart(symbol string, candles []candle, ind indicators, timespan string, multiplier int, status any, height int, p pen) []string {
	first, final := candles[0], candles[len(candles)-1]
	change := final.c - first.o
	percent := 0.0
	if first.o != 0 {
		percent = change / first.o * 100
	}
	merged := 1
	for _, c := range candles {
		merged = max(merged, c.bars)
	}
	feed := ""
	if status == "DELAYED" {
		feed = " · delayed"
	}
	head := p.paint(symbol, bold) + "  " + p.paint(fmtChartPrice(final.c), bold) + "  " +
		p.paint(group(signed(change, 2))+" ("+signed(percent, 2)+"%)", fg(upDown(change >= 0))) + "  " +
		p.paint(fmt.Sprintf("%s to %s · %d-%s candles · adjusted%s", fmtTime(first.t, timespan),
			fmtTime(final.endT, timespan), multiplier*merged, timespan, feed), dim)
	lines := append([]string{head, legend(ind.overlays, p)}, candleRows(candles, ind.overlays, height, p)...)
	lines = append(lines, volumeLines(candles, p)...)
	if ind.rsi != nil {
		lines = append(lines, rsiPanel(ind.rsi, p)...)
	}
	if ind.macd != nil {
		lines = append(lines, macdPanel(ind.macd, ind.signal, ind.histogram, p)...)
	}
	return append(lines, p.paint(timeAxis(candles, timespan), dim))
}

func chartCommand() *cobra.Command {
	var end, timespan, apiKey, baseURL string
	var multiplier, height int
	var spec indicatorSpec
	var once bool
	cmd := &cobra.Command{
		Use:   "chart SYMBOL... [RANGE]",
		Short: "Draw candles for one symbol, or compare several, e.g. `massive chart AAPL MSFT 1y`.",
		Long: "Draw candles for one symbol, or compare several, e.g. `massive chart AAPL MSFT 1y`.\n\n" +
			"RANGE is the last word: ytd, a form such as 5d, 2w, 3m, or 1y, or a first day YYYY-MM-DD. " +
			"One symbol draws split-adjusted candles with volume (default range 3m). Several symbols draw " +
			"one line each, as the percent change from the first close (default range 1y). In a pipe the " +
			"bars or the series print as JSON.\n\n" +
			"On a terminal, a chart of one symbol stays open: ← and → change the range (1d to 5y), s, e, i, " +
			"and m turn the SMA, EMA, RSI, and MACD on and off, r reloads, and q quits. The data loads " +
			"again every minute. --once prints the chart one time.\n\n" +
			"Indicators, for one symbol: --sma and --ema draw a moving average over the candles; repeat " +
			"them for more lines. --rsi and --macd add a panel under the volume. The CLI computes them " +
			"from the chart's own bars and fetches extra history before the range, so the first candle " +
			"has a value. SMA and MACD agree with the indicator endpoints (`massive stocks sma`). EMA and " +
			"RSI use more history than the endpoints, so they can differ in the second decimal. In a pipe " +
			"each bar gets the values as fields, e.g. sma_50, rsi_14, macd. A merged candle gets the " +
			"values of its last bar.",
		Example: "  massive chart AAPL 1y --sma 50 --sma 200\n" +
			"  massive chart NVDA 6m --ema 20 --rsi --macd",
		Args:              core.ArgsOrAsk(cobra.MinimumNArgs(1)),
		ValidArgsFunction: completeAnyTicker,
		Run: func(cmd *cobra.Command, args []string) {
			if len(args) == 0 {
				args = core.Ask("SYMBOL", "e.g. AAPL, or AAPL MSFT 1y to compare")
			}
			if timespan != "" {
				checkChoice("--timespan", timespan, core.Timespans)
			}
			if cmd.Flags().Changed("multiplier") && multiplier < 1 {
				core.Dief(core.ExitUsage, "error: --multiplier must be 1 or more. Got %d.", multiplier)
			}
			if cmd.Flags().Changed("height") && (height < 5 || height > 60) {
				core.Dief(core.ExitUsage, "error: --height must be from 5 to 60. Got %d.", height)
			}
			symbols, rng := core.SplitRange(args, defaultCompareRange)
			symbols = resolveSymbols(core.ResolveKey(apiKey), baseURL, symbols)
			if len(symbols) > 1 {
				if timespan != "" || multiplier != 0 || spec.any() {
					core.Die("error: --timespan, --multiplier, and the indicators apply to a chart of one symbol.", core.ExitUsage)
				}
				runCompare(symbols, rng, end, height, core.ResolveKey(apiKey), baseURL)
				return
			}
			if len(args) == 1 {
				rng = defaultChartRange
			}
			key := requireKeyShort(core.ResolveKey(apiKey))
			if core.StdoutIsTerminal() && term.IsTerminal(int(os.Stdin.Fd())) && !once {
				runChartScreen(symbols[0], rng, end, timespan, multiplier, height, spec, key, baseURL)
				return
			}
			runChart(symbols[0], rng, end, timespan, multiplier, height, spec, key, baseURL)
		},
	}
	cmd.PreRun = func(*cobra.Command, []string) { spec.check() }
	f := cmd.Flags()
	f.BoolVar(&once, "once", false, "Print the chart one time and exit, with no keys.")
	f.IntSliceVar(&spec.sma, "sma", nil, "Draw a simple moving average of N bars. Repeat for more lines: --sma 50 --sma 200.")
	f.IntSliceVar(&spec.ema, "ema", nil, "Draw an exponential moving average of N bars. Repeat for more lines.")
	f.BoolVar(&spec.rsi, "rsi", false, fmt.Sprintf("Add an RSI panel (%d bars, Wilder smoothing).", rsiWindow))
	f.BoolVar(&spec.macd, "macd", false, fmt.Sprintf("Add a MACD panel (%d, %d, %d).", macdFast, macdSlow, macdSignal))
	f.StringVar(&end, "to", "today", "Last day: YYYY-MM-DD, today, yesterday, or a form such as 5d.")
	f.StringVar(&timespan, "timespan", "", "Bar size: minute, hour, day, week, or month. Default: chosen from the range.")
	f.IntVar(&multiplier, "multiplier", 0, "Bars of --timespan per candle, at least 1. Default: 5 for minute, else 1.")
	f.IntVar(&height, "height", 0, "Rows of candles, from 5 to 60. Default: fits the terminal, at most 20.")
	keyFlags(cmd, &apiKey, &baseURL)
	return cmd
}

// chartPlan is the bar request of a chart: the days and the bar size.
type chartPlan struct {
	first, last time.Time
	multiplier  int
	timespan    string
}

// planChart returns the days and the bar size of a range. An empty timespan or
// a zero multiplier follows the range. It exits with a usage error for a bad range.
func planChart(rng, end, timespan string, multiplier int) chartPlan {
	today := core.Today()
	first, last := core.StartDate(rng, today), core.StartDate(end, today)
	if last.Before(first) {
		core.Die("error: the range ends before it starts.", core.ExitUsage)
	}
	days := int(last.Sub(first).Hours() / 24)
	autoMultiplier, autoTimespan := core.BarSize(max(days, 1))
	if timespan == "" {
		timespan = autoTimespan
	}
	if multiplier == 0 {
		multiplier = 1
		if timespan == autoTimespan {
			multiplier = autoMultiplier
		}
	}
	return chartPlan{first, last, multiplier, timespan}
}

// chartData is the result of one chart load. err is a failed request. A
// load with no err and no bars means that the market was closed.
type chartData struct {
	plan       chartPlan
	bars, warm []*jsonx.Object
	status     any
	err        error
}

// loadChart fetches the bars of the plan, and warmup bars before them for the indicators.
func loadChart(c *core.Client, symbol string, plan chartPlan, warmup int) chartData {
	d := chartData{plan: plan}
	d.bars, d.status, d.err = fetchBars(c, symbol, plan.multiplier, plan.timespan, plan.first, plan.last)
	if d.err != nil || warmup == 0 || len(d.bars) == 0 {
		return d
	}
	d.warm, _, d.err = fetchBars(c, symbol, plan.multiplier, plan.timespan,
		lookbackStart(plan.first, warmup, plan.multiplier, plan.timespan), plan.first.AddDate(0, 0, -1))
	d.warm = d.warm[max(0, len(d.warm)-warmup):]
	return d
}

// noBars returns the message for a load with no bars.
func (d chartData) noBars(symbol string) string {
	return fmt.Sprintf("no %d %s bars for %s from %s to %s. The market was closed, or the symbol has no data.",
		d.plan.multiplier, d.plan.timespan, symbol, d.plan.first.Format(time.DateOnly), d.plan.last.Format(time.DateOnly))
}

// chartBars returns the candles of d that fit width columns, with the indicator values on each.
func chartBars(d chartData, spec indicatorSpec, width int) ([]*jsonx.Object, indicators) {
	columns := max(10, (width-axisWidth)/2)
	ind := computeIndicators(spec, d.warm, d.bars).perCandle(mergeSize(len(d.bars), columns))
	merged := mergeBars(d.bars, columns)
	if spec.any() && len(merged) > 0 && merged[0] == d.bars[0] {
		merged = copyBars(merged) // the indicator fields go on copies, so a toggle can remove them
	}
	ind.addTo(merged)
	return merged, ind
}

func copyBars(bars []*jsonx.Object) []*jsonx.Object {
	out := make([]*jsonx.Object, len(bars))
	for i, b := range bars {
		out[i] = b.Copy()
	}
	return out
}

// renderChart returns the chart lines for a screen of width x screenHeight cells.
// height is the number of candle rows, or 0 to fit the screen.
func renderChart(symbol string, d chartData, spec indicatorSpec, width, screenHeight, height int, p pen) []string {
	merged, ind := chartBars(d, spec, width)
	rows := height
	if rows == 0 {
		panels := 0
		if spec.rsi {
			panels += panelRows + 1
		}
		if spec.macd {
			panels += panelRows + 1
		}
		rows = max(5, min(20, screenHeight-volumeRows-4-panels))
	}
	return drawChart(symbol, candlesOf(merged), ind, d.plan.timespan, d.plan.multiplier, d.status, rows, p)
}

// runChart prints the candle chart of one symbol once, or its bars as JSON in a pipe.
func runChart(symbol, rng, end, timespan string, multiplier, height int, spec indicatorSpec, key, baseURL string) {
	warmup := 0
	if spec.any() {
		warmup = spec.warmup()
	}
	d := loadChart(core.NewClient(key, baseURL), symbol, planChart(rng, end, timespan, multiplier), warmup)
	if d.err != nil {
		core.Fail(d.err)
	}
	if len(d.bars) == 0 {
		core.Die("error: "+d.noBars(symbol), core.ExitError)
	}
	cols, lines := termSize(100, 30)
	if !core.StdoutIsTerminal() {
		merged, _ := chartBars(d, spec, cols)
		out := jsonx.NewObject()
		out.Set("symbol", symbol)
		out.Set("timespan", d.plan.timespan)
		out.Set("multiplier", d.plan.multiplier)
		out.Set("status", d.status)
		out.Set("bars", objectsToAny(merged))
		fmt.Println(jsonx.MustMarshal(out, 2))
		return
	}
	fmt.Println(strings.Join(renderChart(symbol, d, spec, cols, lines-2, height, screenColor()), "\n"))
}

// chartRanges are the ranges that ← and → step through on the interactive chart.
var chartRanges = []string{"1d", "5d", "1m", "3m", "6m", "ytd", "1y", "2y", "5y"}

// runChartScreen shows the chart until q. ← and → change the range, and s, e,
// i, and m turn the SMA, EMA, RSI, and MACD on and off. The data loads again
// every minute. --timespan and --multiplier, when set, stay for every range.
func runChartScreen(symbol, rng, end, timespan string, multiplier, height int, spec indicatorSpec, key, baseURL string) {
	planChart(rng, end, timespan, multiplier) // a bad range exits before the screen opens
	client := core.NewClient(key, baseURL)
	smaSet, emaSet := spec.sma, spec.ema
	if smaSet == nil {
		smaSet = []int{50, 200}
	}
	if emaSet == nil {
		emaSet = []int{20}
	}
	// One load gets the history for every indicator, so a toggle draws at once.
	warmup := indicatorSpec{sma: smaSet, ema: emaSet, rsi: true, macd: true}.warmup()
	on := map[string]bool{"s": len(spec.sma) > 0, "e": len(spec.ema) > 0, "i": spec.rsi, "m": spec.macd}
	current := func() indicatorSpec {
		var cur indicatorSpec
		if on["s"] {
			cur.sma = smaSet
		}
		if on["e"] {
			cur.ema = emaSet
		}
		cur.rsi, cur.macd = on["i"], on["m"]
		return cur
	}
	label := rng
	var data *chartData
	screen := &liveScreen{interval: time.Minute}
	setFooter := func() {
		mark := func(k, name string) string {
			if on[k] {
				return k + " " + strings.ToUpper(name)
			}
			return k + " " + name
		}
		screen.footer = "range " + label + " · ← → change · " + mark("s", "sma") + " · " + mark("e", "ema") + " · " +
			mark("i", "rsi") + " · " + mark("m", "macd") + " · r reload · q quit"
	}
	setFooter()
	screen.load = func() job {
		plan := planChart(label, end, timespan, multiplier)
		return func() apply {
			d := loadChart(client, symbol, plan, warmup)
			return func() { data = &d }
		}
	}
	screen.draw = func(width, height2 int) []string {
		p := screenColor()
		switch {
		case data == nil:
			return []string{p.paint("loading "+symbol+" "+label+"…", dim)}
		case data.err != nil:
			return []string{p.paint("error: "+core.Sanitize(data.err.Error()), fg("red"))}
		case len(data.bars) == 0:
			return []string{p.paint(data.noBars(symbol), fg("yellow"))}
		}
		return renderChart(symbol, *data, current(), width, height2, height, p)
	}
	step := func(delta int) func() move {
		return func() move {
			i := slices.Index(chartRanges, label)
			switch {
			case i < 0 && delta > 0:
				i = 0
			case i < 0:
				i = len(chartRanges) - 1
			default:
				i = max(0, min(len(chartRanges)-1, i+delta))
			}
			changed := chartRanges[i] != label
			label = chartRanges[i]
			setFooter()
			return func() func() bool { return func() bool { return changed } }
		}
	}
	toggle := func(k string) func() move {
		return func() move {
			on[k] = !on[k]
			setFooter()
			return func() func() bool { return func() bool { return false } }
		}
	}
	screen.keys = map[string]func() move{
		"right": step(1), "l": step(1), "left": step(-1), "h": step(-1),
		"s": toggle("s"), "e": toggle("e"), "i": toggle("i"), "m": toggle("m"),
	}
	// The screen loads again only after each interval, so the first load runs
	// here. A failed request exits before the screen opens.
	screen.load()()()
	if data.err != nil {
		core.Fail(data.err)
	}
	runScreen(screen)
}
