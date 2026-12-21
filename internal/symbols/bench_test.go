package symbols

import "testing"

func BenchmarkCachedStocks(b *testing.B) {
	for range b.N {
		if Cached("stocks") == nil {
			b.Skip("no stocks cache on this machine")
		}
	}
}

func BenchmarkMatchAllMarkets(b *testing.B) {
	var all []Ticker
	for _, m := range []string{"stocks", "crypto", "fx", "indices"} {
		all = append(all, Cached(m)...)
	}
	if len(all) == 0 {
		b.Skip("no cache")
	}
	b.ResetTimer()
	for range b.N {
		Match(all, "nvidea", 10)
	}
}

func BenchmarkKnownStocks(b *testing.B) {
	for range b.N {
		if !InIndex(Known("stocks"), "AAPL") {
			b.Skip("no stocks index on this machine")
		}
	}
}
