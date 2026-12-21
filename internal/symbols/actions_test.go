package symbols

import (
	"strings"
	"testing"
)

func TestTickerActions(t *testing.T) {
	commands := func(market, ticker string) []string {
		var out []string
		for _, a := range tickerActions(market) {
			if a.args == nil {
				out = append(out, "print")
				continue
			}
			out = append(out, strings.Join(a.args(ticker), " "))
		}
		return out
	}
	stocks := strings.Join(commands("stocks", "AAPL"), "|")
	for _, want := range []string{"chart AAPL", "quote AAPL", "watch AAPL", "stocks details AAPL", "stocks news --ticker AAPL", "print"} {
		if !strings.Contains(stocks, want) {
			t.Errorf("stocks actions %q have no %q", stocks, want)
		}
	}
	if fx := strings.Join(commands("fx", "C:EURUSD"), "|"); !strings.Contains(fx, "forex details C:EURUSD") || strings.Contains(fx, "news") {
		t.Errorf("forex actions = %q, want forex details and no news", fx)
	}
	if idx := strings.Join(commands("indices", "I:SPX"), "|"); !strings.Contains(idx, "indices details I:SPX") {
		t.Errorf("indices actions = %q, want indices details", idx)
	}
}
