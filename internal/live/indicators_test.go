package live

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestSMA(t *testing.T) {
	got := sma([]float64{1, 2, 3, 4, 5}, 3)
	if !math.IsNaN(got[0]) || !math.IsNaN(got[1]) {
		t.Errorf("the first two values = %v, want NaN", got[:2])
	}
	for i, want := range []float64{2, 3, 4} {
		if !near(got[i+2], want) {
			t.Errorf("sma[%d] = %v, want %v", i+2, got[i+2], want)
		}
	}
}

func TestEMA(t *testing.T) {
	// The seed is the mean of the first 3 values (2). alpha is 2/(3+1) = 0.5.
	got := ema([]float64{1, 2, 3, 4, 5}, 3)
	for i, want := range []float64{math.NaN(), math.NaN(), 2, 3, 4} {
		if math.IsNaN(want) != math.IsNaN(got[i]) || (!math.IsNaN(want) && !near(got[i], want)) {
			t.Errorf("ema[%d] = %v, want %v", i, got[i], want)
		}
	}
	// Leading NaN values move the seed.
	if got := ema([]float64{math.NaN(), 2, 4, 6}, 2); !near(got[2], 3) || !near(got[3], 5) {
		t.Errorf("ema after NaN = %v, want [NaN NaN 3 5]", got)
	}
}

func TestRSI(t *testing.T) {
	up := rsi([]float64{1, 2, 3, 4}, 2)
	if !near(up[2], 100) || !near(up[3], 100) {
		t.Errorf("rsi of a rising series = %v, want 100", up)
	}
	flat := rsi([]float64{5, 5, 5}, 2)
	if !near(flat[2], 50) {
		t.Errorf("rsi of a flat series = %v, want 50", flat[2])
	}
	// Gains 1 and 0, losses 0 and 1: the averages are equal, so the RSI is 50.
	if got := rsi([]float64{1, 2, 1}, 2); !near(got[2], 50) {
		t.Errorf("rsi = %v, want 50", got[2])
	}
}

func TestMACDStartsWithSlowEMA(t *testing.T) {
	closes := make([]float64, 60)
	for i := range closes {
		closes[i] = float64(i)
	}
	line, signal, hist := macdSeries(closes)
	if !math.IsNaN(line[macdSlow-2]) || math.IsNaN(line[macdSlow-1]) {
		t.Errorf("the MACD line must start at bar %d", macdSlow-1)
	}
	first := macdSlow - 1 + macdSignal - 1
	if !math.IsNaN(signal[first-1]) || math.IsNaN(signal[first]) || math.IsNaN(hist[first]) {
		t.Errorf("the signal line must start at bar %d", first)
	}
}

func TestAtCandles(t *testing.T) {
	got := atCandles([]float64{1, 2, 3, 4, 5}, 2)
	if len(got) != 3 || got[0] != 2 || got[1] != 4 || got[2] != 5 {
		t.Errorf("atCandles = %v, want [2 4 5]", got)
	}
	if mergeSize(5, 2) != 3 || mergeSize(5, 10) != 1 {
		t.Error("mergeSize does not match mergeBars")
	}
}
