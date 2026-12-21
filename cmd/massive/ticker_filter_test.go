package main

import (
	"testing"

	"github.com/rgourley/massive-cli/internal/core"
)

func TestTickerFilter(t *testing.T) {
	want := map[string]string{
		"stocks news":              "ticker",
		"stocks dividends":         "ticker",
		"stocks financials income": "tickers",
		"stocks snapshots":         "tickers",
		"stocks details":           "", // the ticker is in the path
		"stocks prev":              "", // the ticker is in the path
		"economy yields":           "", // no ticker filter
	}
	got := map[string]string{}
	for _, e := range core.BuildRegistry(core.LoadSpec()) {
		got[e.FullCommand()] = tickerFilter(e)
	}
	for cmd, w := range want {
		if g, ok := got[cmd]; !ok || g != w {
			t.Errorf("tickerFilter(%s) = %q, want %q", cmd, g, w)
		}
	}
}
