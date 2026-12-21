package symbols

import "testing"

var sample = []Ticker{
	{Ticker: "AAPL", Name: "Apple Inc.", Market: "stocks", Exchange: "XNAS", Type: "CS", DollarVolume: 9e9},
	{Ticker: "APP", Name: "AppLovin Corporation Class A Common Stock", Market: "stocks", Exchange: "XNAS", Type: "CS", DollarVolume: 2e9},
	{Ticker: "APLE", Name: "Apple Hospitality REIT, Inc.", Market: "stocks", Exchange: "XNYS", Type: "CS", DollarVolume: 1e7},
	{Ticker: "AAPX", Name: "T-Rex 2X Long Apple Daily Target ETF", Market: "stocks", Exchange: "BATS", Type: "ETF", DollarVolume: 1e6},
	{Ticker: "NVDA", Name: "Nvidia Corp", Market: "stocks", Exchange: "XNAS", Type: "CS", DollarVolume: 3e10},
	{Ticker: "NVDL", Name: "GraniteShares 2x Long NVDA Daily ETF", Market: "stocks", Exchange: "XNAS", Type: "ETF", DollarVolume: 5e8},
	{Ticker: "MSFT", Name: "Microsoft Corp", Market: "stocks", Exchange: "XNAS", Type: "CS", DollarVolume: 8e9},
	{Ticker: "BRK.A", Name: "Berkshire Hathaway Inc.", Market: "stocks", Exchange: "XNYS", Type: "CS", DollarVolume: 1e8},
	{Ticker: "BRK.B", Name: "Berkshire Hathaway Inc.", Market: "stocks", Exchange: "XNYS", Type: "CS", DollarVolume: 1e9},
	{Ticker: "APLD", Name: "Applied Digital Corporation", Market: "stocks", Exchange: "XNAS", Type: "CS", DollarVolume: 3e9},
	{Ticker: "EEFT", Name: "Euronet Worldwide Inc", Market: "stocks", Exchange: "XNAS", Type: "CS", DollarVolume: 5e7},
	{Ticker: "BTM", Name: "Bitcoin Depot Inc", Market: "stocks", Exchange: "XNAS", Type: "CS", DollarVolume: 1e6},
	{Ticker: "X:BTCUSD", Name: "Bitcoin - United States dollar", Market: "crypto", DollarVolume: 5e8},
	{Ticker: "X:BTCEUR", Name: "Bitcoin - Euro", Market: "crypto", DollarVolume: 9e8},
	{Ticker: "X:BCHUSD", Name: "Bitcoin Cash - United States dollar", Market: "crypto", DollarVolume: 1e7},
	{Ticker: "C:EURUSD", Name: "Euro - United States dollar", Market: "fx", DollarVolume: 1e5},
	{Ticker: "C:EURGBP", Name: "Euro - British Pound", Market: "fx", DollarVolume: 2e5},
	{Ticker: "I:SPX", Name: "Standard & Poor's 500", Market: "indices"},
	{Ticker: "I:NDX", Name: "NASDAQ-100", Market: "indices"},
}

func TestMatchFindsNamesTickersAndMisspellings(t *testing.T) {
	cases := map[string]string{
		"apple": "AAPL", "APPL": "AAPL", "appel": "AAPL", "aapl": "AAPL",
		"nvidea": "NVDA", "nvidia": "NVDA", "microsft": "MSFT", "berkshire": "BRK.B",
		"berkshire hathaway": "BRK.B", "bitcoin": "X:BTCUSD", "btcusd": "X:BTCUSD", "X:BTCUSD": "X:BTCUSD",
		"euro": "C:EURUSD", "s&p 500": "I:SPX", "nasdaq 100": "I:NDX", "ndx": "I:NDX",
	}
	for query, want := range cases {
		got := Match(sample, query, 3)
		if len(got) == 0 || got[0].Ticker != want {
			t.Errorf("Match(%q) = %v, want %s first", query, got, want)
		}
	}
	if got := Match(sample, "zzqx", 3); len(got) != 0 {
		t.Errorf("Match(zzqx) = %v, want nothing", got)
	}
}

func TestEditDistanceCountsASwapAsOneEdit(t *testing.T) {
	if d := editDistance("appel", "apple"); d != 1 {
		t.Errorf("editDistance(appel, apple) = %d, want 1", d)
	}
}
