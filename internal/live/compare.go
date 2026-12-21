package live

import (
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

// `massive chart` with several symbols draws one line per symbol. Each line is
// the close as a percent change from the first close of the symbol in the
// range, so symbols at different prices share one scale. The lines use Braille
// dots: each character cell holds 2 x 4 dots. In a pipe the series print as JSON.

const (
	defaultCompareRange = "1y"
	labelWidth          = 9
)

var (
	lineColors = []string{"cyan", "magenta", "yellow", "green", "blue", "red", "bright_cyan", "bright_magenta"}
	// brailleDot is the Braille bit of the dot at (row, column) in a cell.
	brailleDot = [4][2]rune{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}
)

// point is one close of a series: its time in milliseconds and its percent change from the first close.
type point struct {
	t   float64
	pct float64
}

// line is one series to plot, with the name of its color.
type line struct {
	color  string
	points []point
}

// seriesOf returns [{t, c, pct}] for the bars. pct is the percent change from the first close.
func seriesOf(bars []*jsonx.Object) []any {
	out := make([]any, 0, len(bars))
	if len(bars) == 0 {
		return out
	}
	base, _ := jsonx.Float(bars[0].Value("c"))
	for _, b := range bars {
		c, _ := jsonx.Float(b.Value("c"))
		p := jsonx.NewObject()
		p.Set("t", b.Value("t"))
		p.Set("c", b.Value("c"))
		p.Set("pct", float64((c/base-1)*100))
		out = append(out, p)
	}
	return out
}

// pointsOf returns the points of a series for the plot.
func pointsOf(series []any) []point {
	out := make([]point, len(series))
	for i, item := range series {
		obj := item.(*jsonx.Object)
		t, _ := jsonx.Float(obj.Value("t"))
		pct, _ := jsonx.Float(obj.Value("pct"))
		out[i] = point{t, pct}
	}
	return out
}

// plot returns the Braille characters, the color name of each cell ("" for none),
// and the low and high values of the scale. The scale always holds 0.
func plot(lines []line, width, height int) ([][]rune, [][]string, float64, float64) {
	var all []point
	for _, l := range lines {
		all = append(all, l.points...)
	}
	t0, t1, low, high := all[0].t, all[0].t, 0.0, 0.0
	for _, p := range all {
		t0, t1 = min(t0, p.t), max(t1, p.t)
		low, high = min(low, p.pct), max(high, p.pct)
	}
	spanT, spanV := t1-t0, high-low
	if spanT == 0 {
		spanT = 1
	}
	if spanV == 0 {
		spanV = 1
	}
	dotsW, dotsH := width*2, height*4
	bits := make([][]rune, height)
	owner := make([][]string, height)
	for y := range bits {
		bits[y] = make([]rune, width)
		owner[y] = make([]string, width)
	}
	dot := func(x, y int, color string) {
		if x >= 0 && x < dotsW && y >= 0 && y < dotsH {
			bits[y/4][x/2] |= brailleDot[y%4][x%2]
			owner[y/4][x/2] = color
		}
	}
	zero := roundHalfEven(high / spanV * float64(dotsH-1))
	for x := 0; x < dotsW; x += 3 { // a dotted zero line
		dot(x, zero, "")
	}
	for _, l := range lines {
		coords := make([][2]int, len(l.points))
		for i, p := range l.points {
			coords[i] = [2]int{roundHalfEven((p.t - t0) / spanT * float64(dotsW-1)),
				roundHalfEven((high - p.pct) / spanV * float64(dotsH-1))}
		}
		ends := coords[1:]
		if len(ends) == 0 {
			ends = coords
		}
		for i, b := range ends {
			a := coords[i]
			steps := max(abs(b[0]-a[0]), abs(b[1]-a[1]), 1)
			for s := 0; s <= steps; s++ {
				x := float64(a[0]) + float64((b[0]-a[0])*s)/float64(steps)
				y := float64(a[1]) + float64((b[1]-a[1])*s)/float64(steps)
				dot(roundHalfEven(x), roundHalfEven(y), l.color)
			}
		}
	}
	chars := make([][]rune, height)
	for y, row := range bits {
		chars[y] = make([]rune, width)
		for x, b := range row {
			chars[y][x] = ' '
			if b != 0 {
				chars[y][x] = 0x2800 + b
			}
		}
	}
	return chars, owner, low, high
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// drawCompare returns the comparison chart as lines.
func drawCompare(symbols []string, data *jsonx.Object, first, last string, width, height int, p pen) []string {
	var lines []line
	var legend []string
	for i, sym := range symbols {
		pts := pointsOf(data.Value(sym).([]any))
		color := lineColors[i%len(lineColors)]
		text := p.paint("no data", fg("red"))
		if len(pts) > 0 {
			lines = append(lines, line{color, pts})
			pct := pts[len(pts)-1].pct
			text = p.paint(signed(pct, 1)+"%", fg(upDown(pct >= 0)))
		}
		legend = append(legend, p.paint("■ ", fg(color))+p.paint(sym, bold)+" "+text)
	}
	out := []string{strings.Join(legend, "   "), p.paint(first+" to "+last+" · change from the first close", dim), ""}
	chars, owner, low, high := plot(lines, width-labelWidth, height)
	labels := map[int]float64{}
	for i := range 5 {
		labels[roundHalfEven(float64(i*(height-1))/4)] = high - (high-low)*float64(i)/4
	}
	for y := range height {
		var b strings.Builder
		for x, c := range chars[y] {
			if owner[y][x] != "" {
				b.WriteString(p.paint(string(c), fg(owner[y][x])))
			} else {
				b.WriteString(p.paint(string(c), dim))
			}
		}
		label := " │"
		if v, ok := labels[y]; ok {
			label = " ┤ " + signed(v, 0) + "%"
		}
		out = append(out, b.String()+p.paint(label, dim))
	}
	return out
}

// runCompare prints the comparison chart of symbols, or the series as JSON in a pipe.
func runCompare(symbols []string, rng, end string, height int, key, baseURL string) {
	if len(symbols) > len(lineColors) {
		core.Dief(core.ExitUsage, "error: chart compares at most %d symbols.", len(lineColors))
	}
	today := core.Today()
	first, last := core.StartDate(rng, today), core.StartDate(end, today)
	if last.Before(first) {
		core.Die("error: the range ends before it starts.", core.ExitUsage)
	}
	multiplier, timespan := core.BarSize(max(int(last.Sub(first).Hours()/24), 1))
	if timespan == "minute" {
		multiplier, timespan = 1, "hour" // minute bars do not line up across markets
	}
	c := core.NewClient(core.RequireKey(key), baseURL)
	from, to := first.Format(time.DateOnly), last.Format(time.DateOnly)
	found := make([][]*jsonx.Object, len(symbols))
	errs := make([]error, len(symbols))
	var wg sync.WaitGroup
	for i, s := range symbols {
		wg.Add(1)
		go func() {
			defer wg.Done()
			path := fmt.Sprintf("/v2/aggs/ticker/%s/range/%d/%s/%s/%s", s, multiplier, timespan, from, to)
			found[i], errs[i] = c.GetAll(path, url.Values{"adjusted": {"true"}, "sort": {"asc"},
				"limit": {"50000"}}, 100000)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			core.Fail(err)
		}
	}
	data := jsonx.NewObject()
	for i, s := range symbols {
		data.Set(s, seriesOf(found[i]))
	}
	var missingSymbols []string
	for _, s := range data.Keys() {
		if len(data.Value(s).([]any)) == 0 {
			missingSymbols = append(missingSymbols, s)
		}
	}
	if len(missingSymbols) == data.Len() {
		core.Dief(core.ExitError, "error: no bars for %s from %s to %s.", strings.Join(symbols, ", "), from, to)
	}
	if len(missingSymbols) > 0 {
		core.Warn("no bars for %s", strings.Join(missingSymbols, ", "))
	}
	if !core.StdoutIsTerminal() {
		out := jsonx.NewObject()
		out.Set("from", from)
		out.Set("to", to)
		out.Set("timespan", timespan)
		out.Set("series", data)
		fmt.Println(jsonx.MustMarshal(out, 2))
		return
	}
	cols, rowsAvail := termSize(100, 30)
	rows := height
	if rows == 0 {
		rows = max(6, min(20, rowsAvail-7))
	}
	fmt.Println(strings.Join(drawCompare(data.Keys(), data, from, to, cols, rows, screenColor()), "\n"))
}
