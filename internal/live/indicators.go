package live

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

// The chart computes its indicators from the same bars that it draws, so a line
// and its candle always come from one close. Each series has one value per bar.
// NaN marks a bar that has too little history before it. The chart does not
// draw a NaN, and the JSON gives null.

const (
	panelRows  = 5
	rsiWindow  = 14
	macdFast   = 12
	macdSlow   = 26
	macdSignal = 9
	maxWindow  = 1000
)

// overlayColors are the colors of the SMA and EMA lines, in flag order.
var overlayColors = []string{"yellow", "cyan", "magenta", "blue", "bright_cyan", "bright_magenta"}

// indicatorSpec holds the indicator flags of `massive chart`.
type indicatorSpec struct {
	sma, ema  []int
	rsi, macd bool
}

func (s indicatorSpec) any() bool { return len(s.sma)+len(s.ema) > 0 || s.rsi || s.macd }

// check exits with a usage error for a window out of range or too many lines.
func (s indicatorSpec) check() {
	for _, w := range append(append([]int(nil), s.sma...), s.ema...) {
		if w < 2 || w > maxWindow {
			core.Dief(core.ExitUsage, "error: an --sma or --ema window must be from 2 to %d. Got %d.", maxWindow, w)
		}
	}
	if n := len(s.sma) + len(s.ema); n > len(overlayColors) {
		core.Dief(core.ExitUsage, "error: a chart takes at most %d --sma and --ema lines. Got %d.", len(overlayColors), n)
	}
}

// warmup returns the number of bars before the range that the indicators need.
// An EMA and the RSI keep a trace of their seed that gets smaller with each bar.
// With the history below, the trace is too small to change the printed values.
func (s indicatorSpec) warmup() int {
	n := 0
	for _, w := range s.sma {
		n = max(n, w)
	}
	for _, w := range s.ema {
		n = max(n, 8*w)
	}
	if s.rsi {
		n = max(n, 20*rsiWindow)
	}
	if s.macd {
		n = max(n, 8*macdSlow+macdSignal)
	}
	return n
}

// lookbackStart returns the first day to fetch so that about bars bars come before first.
// It counts trading days for stocks, so crypto gets more history than it needs.
func lookbackStart(first time.Time, bars, multiplier int, timespan string) time.Time {
	units := bars * multiplier
	days := 0
	switch timespan {
	case "minute":
		days = (units+389)/390*7/5 + 4 // 390 minutes in a regular session
	case "hour":
		days = (units+6)/7*7/5 + 4
	case "day":
		days = units*7/5 + 10
	case "week":
		days = units*7 + 7
	default:
		days = units*31 + 31
	}
	return first.AddDate(0, 0, -days)
}

// series is one indicator line with one value per bar.
type series struct {
	key, label, color string
	values            []float64
}

// overlays returns the SMA and EMA series of closes.
func (s indicatorSpec) overlays(closes []float64) []series {
	var out []series
	for _, w := range s.sma {
		out = append(out, series{fmt.Sprintf("sma_%d", w), fmt.Sprintf("SMA %d", w), overlayColors[len(out)], sma(closes, w)})
	}
	for _, w := range s.ema {
		out = append(out, series{fmt.Sprintf("ema_%d", w), fmt.Sprintf("EMA %d", w), overlayColors[len(out)], ema(closes, w)})
	}
	return out
}

func nanSeries(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	return out
}

// sma returns the simple moving average of window values.
func sma(values []float64, window int) []float64 {
	out := nanSeries(len(values))
	sum := 0.0
	for i, v := range values {
		sum += v
		if i >= window {
			sum -= values[i-window]
		}
		if i >= window-1 {
			out[i] = sum / float64(window)
		}
	}
	return out
}

// ema returns the exponential moving average. The first value is the simple
// average of the first window values. It skips leading NaN values.
func ema(values []float64, window int) []float64 {
	out := nanSeries(len(values))
	start := 0
	for start < len(values) && math.IsNaN(values[start]) {
		start++
	}
	if len(values)-start < window {
		return out
	}
	alpha := 2 / float64(window+1)
	seed := 0.0
	for _, v := range values[start : start+window] {
		seed += v
	}
	prev := seed / float64(window)
	out[start+window-1] = prev
	for i := start + window; i < len(values); i++ {
		prev = alpha*values[i] + (1-alpha)*prev
		out[i] = prev
	}
	return out
}

// rsi returns the relative strength index with the smoothing of Wilder.
func rsi(closes []float64, window int) []float64 {
	out := nanSeries(len(closes))
	if len(closes) <= window {
		return out
	}
	gain, loss := 0.0, 0.0
	for i := 1; i <= window; i++ {
		d := closes[i] - closes[i-1]
		gain += max(d, 0)
		loss += max(-d, 0)
	}
	gain, loss = gain/float64(window), loss/float64(window)
	out[window] = rsiValue(gain, loss)
	for i := window + 1; i < len(closes); i++ {
		d := closes[i] - closes[i-1]
		gain = (gain*float64(window-1) + max(d, 0)) / float64(window)
		loss = (loss*float64(window-1) + max(-d, 0)) / float64(window)
		out[i] = rsiValue(gain, loss)
	}
	return out
}

func rsiValue(gain, loss float64) float64 {
	if loss == 0 {
		if gain == 0 {
			return 50
		}
		return 100
	}
	return 100 - 100/(1+gain/loss)
}

// macdSeries returns the MACD line, the signal line, and the histogram.
func macdSeries(closes []float64) (line, signal, hist []float64) {
	fast, slow := ema(closes, macdFast), ema(closes, macdSlow)
	line = nanSeries(len(closes))
	for i := range closes {
		line[i] = fast[i] - slow[i] // NaN until the slow EMA starts
	}
	signal = ema(line, macdSignal)
	hist = nanSeries(len(closes))
	for i := range closes {
		hist[i] = line[i] - signal[i]
	}
	return line, signal, hist
}

// indicators holds every series of a chart, one value per visible bar.
type indicators struct {
	overlays                []series
	rsi                     []float64
	macd, signal, histogram []float64
}

// computeIndicators computes the series over warm and visible bars, and keeps the visible part.
func computeIndicators(s indicatorSpec, warm, visible []*jsonx.Object) indicators {
	closes := make([]float64, 0, len(warm)+len(visible))
	for _, b := range append(append([]*jsonx.Object(nil), warm...), visible...) {
		c, _ := jsonx.Float(b.Value("c"))
		closes = append(closes, c)
	}
	cut := func(v []float64) []float64 { return v[len(warm):] }
	var out indicators
	for _, o := range s.overlays(closes) {
		o.values = cut(o.values)
		out.overlays = append(out.overlays, o)
	}
	if s.rsi {
		out.rsi = cut(rsi(closes, rsiWindow))
	}
	if s.macd {
		line, signal, hist := macdSeries(closes)
		out.macd, out.signal, out.histogram = cut(line), cut(signal), cut(hist)
	}
	return out
}

// atCandles returns the value of v at the last bar of each candle. size bars make one candle.
func atCandles(v []float64, size int) []float64 {
	if v == nil {
		return nil
	}
	var out []float64
	for i := 0; i < len(v); i += size {
		out = append(out, v[min(i+size, len(v))-1])
	}
	return out
}

// perCandle returns the indicators with one value per candle.
func (ind indicators) perCandle(size int) indicators {
	out := indicators{rsi: atCandles(ind.rsi, size), macd: atCandles(ind.macd, size),
		signal: atCandles(ind.signal, size), histogram: atCandles(ind.histogram, size)}
	for _, o := range ind.overlays {
		o.values = atCandles(o.values, size)
		out.overlays = append(out.overlays, o)
	}
	return out
}

// addTo sets the indicator values on each bar, with null for a NaN.
func (ind indicators) addTo(bars []*jsonx.Object) {
	value := func(v float64) any {
		if math.IsNaN(v) {
			return nil
		}
		return v
	}
	for i, b := range bars {
		for _, o := range ind.overlays {
			b.Set(o.key, value(o.values[i]))
		}
		if ind.rsi != nil {
			b.Set(fmt.Sprintf("rsi_%d", rsiWindow), value(ind.rsi[i]))
		}
		if ind.macd != nil {
			b.Set("macd", value(ind.macd[i]))
			b.Set("macd_signal", value(ind.signal[i]))
			b.Set("macd_hist", value(ind.histogram[i]))
		}
	}
}

// lastValue returns the last value of v that is not NaN.
func lastValue(v []float64) (float64, bool) {
	for i := len(v) - 1; i >= 0; i-- {
		if !math.IsNaN(v[i]) {
			return v[i], true
		}
	}
	return 0, false
}

// legend returns the line under the chart title: each overlay with its color and last value.
func legend(overlays []series, p pen) string {
	var parts []string
	for _, o := range overlays {
		text := o.label
		if v, ok := lastValue(o.values); ok {
			text += " " + fmtChartPrice(v)
		}
		parts = append(parts, p.paint("── "+text, fg(o.color)))
	}
	return strings.Join(parts, "   ")
}

// panel is a Braille plot under the candles with a fixed value scale.
// Each candle is 2 cells wide, so it has 4 dot columns.
type panel struct {
	low, high float64
	bits      [][]rune
	owner     [][]string
}

func newPanel(candles int, low, high float64) *panel {
	pl := &panel{low: low, high: high, bits: make([][]rune, panelRows), owner: make([][]string, panelRows)}
	for y := range pl.bits {
		pl.bits[y] = make([]rune, candles*2)
		pl.owner[y] = make([]string, candles*2)
	}
	return pl
}

// y returns the dot row of v.
func (pl *panel) y(v float64) int {
	span := pl.high - pl.low
	if span == 0 {
		span = 1
	}
	return max(0, min(panelRows*4-1, roundHalfEven((pl.high-v)/span*float64(panelRows*4-1))))
}

func (pl *panel) dot(x, y int, color string) {
	if x < 0 || x >= len(pl.bits[0])*2 {
		return
	}
	pl.bits[y/4][x/2] |= brailleDot[y%4][x%2]
	pl.owner[y/4][x/2] = color
}

// guide draws a dotted line at v with no color.
func (pl *panel) guide(v float64) {
	for x := 0; x < len(pl.bits[0])*2; x += 3 {
		pl.dot(x, pl.y(v), "")
	}
}

// line draws values as a line. The point of candle i is at dot column 4i+1.
func (pl *panel) line(values []float64, color string) {
	prevX, prevY := -1, 0
	for i, v := range values {
		if math.IsNaN(v) {
			prevX = -1
			continue
		}
		x, y := 4*i+1, pl.y(v)
		if prevX < 0 {
			pl.dot(x, y, color)
		} else {
			steps := max(abs(x-prevX), abs(y-prevY))
			for s := 1; s <= steps; s++ {
				pl.dot(prevX+(x-prevX)*s/steps, prevY+(y-prevY)*s/steps, color)
			}
		}
		prevX, prevY = x, y
	}
}

// bars draws each value as a bar from zero, green when it is 0 or more and red when it is less.
func (pl *panel) bars(values []float64) {
	zero := pl.y(0)
	for i, v := range values {
		if math.IsNaN(v) {
			continue
		}
		for y := min(zero, pl.y(v)); y <= max(zero, pl.y(v)); y++ {
			pl.dot(4*i+2, y, upDown(v >= 0))
		}
	}
}

// render returns the panel rows with an axis label at the row of each value in labels.
func (pl *panel) render(labels map[float64]string, p pen) []string {
	at := map[int]string{}
	for v, text := range labels {
		at[pl.y(v)/4] = text
	}
	out := make([]string, panelRows)
	for y, row := range pl.bits {
		var b strings.Builder
		for x, bit := range row {
			switch {
			case bit == 0:
				b.WriteByte(' ')
			case pl.owner[y][x] == "":
				b.WriteString(p.paint(string(0x2800+bit), dim))
			default:
				b.WriteString(p.paint(string(0x2800+bit), fg(pl.owner[y][x])))
			}
		}
		axis := " │"
		if text, ok := at[y]; ok {
			axis = " ┤ " + text
		}
		out[y] = b.String() + p.paint(axis, dim)
	}
	return out
}

// rsiPanel returns a title line and the RSI from 0 to 100, with guides at 30 and 70.
func rsiPanel(values []float64, p pen) []string {
	pl := newPanel(len(values), 0, 100)
	pl.guide(70)
	pl.guide(30)
	pl.line(values, "magenta")
	title := fmt.Sprintf("RSI %d", rsiWindow)
	if v, ok := lastValue(values); ok {
		title += " " + fixed(v, 1)
	}
	return append([]string{p.paint(title, fg("magenta"))}, pl.render(map[float64]string{70: "70", 30: "30"}, p)...)
}

// macdPanel returns a title line and the histogram, the MACD line, and the signal line around zero.
func macdPanel(line, signal, hist []float64, p pen) []string {
	top := 0.0
	for i := range line {
		for _, v := range []float64{line[i], signal[i], hist[i]} {
			if !math.IsNaN(v) {
				top = max(top, math.Abs(v))
			}
		}
	}
	if top == 0 {
		top = 1
	}
	pl := newPanel(len(line), -top, top)
	pl.guide(0)
	pl.bars(hist)
	pl.line(signal, "yellow")
	pl.line(line, "cyan")
	title := p.paint(fmt.Sprintf("MACD %d %d %d", macdFast, macdSlow, macdSignal), bold)
	if v, ok := lastValue(line); ok {
		s, _ := lastValue(signal)
		title += "  " + p.paint("macd "+signed(v, 2), fg("cyan")) + "  " + p.paint("signal "+signed(s, 2), fg("yellow"))
	}
	labels := map[float64]string{top: fmtChartPrice(top), 0: "0", -top: fmtChartPrice(-top)}
	return append([]string{title}, pl.render(labels, p)...)
}
