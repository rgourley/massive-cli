package core

// Placement is where a REST endpoint shows in the command tree.
type Placement struct {
	Words   []string // the command after `massive`, e.g. stocks filings 10-k
	Short   string   // the one-line description in the help
	Section string   // the help section in the parent command, or ""
}

// commandTree gives the place of each REST endpoint, by API path. The groups
// follow what a user asks about (a market, a company, the economy), not the
// data vendor. Each market uses the same names: bars, prev, trades, quotes,
// snapshot, movers, sma. A nil value hides an endpoint that another endpoint
// replaces. The old name of each endpoint stays as a hidden alias.
//
// An endpoint that is not in the table keeps the group and the name from the
// spec. TestEveryEndpointIsPlaced fails for such an endpoint in the built-in spec.
var commandTree = map[string][]Placement{
	"/benzinga/v1/analyst-insights":                                             {{Words: []string{"stocks", "analysts", "insights"}, Short: "Analyst notes and reasoning"}},
	"/benzinga/v1/analysts":                                                     {{Words: []string{"stocks", "analysts", "list"}, Short: "Analysts and their track records"}},
	"/benzinga/v1/bulls-bears-say":                                              {{Words: []string{"stocks", "analysts", "bull-bear"}, Short: "Bull and bear cases per ticker"}},
	"/benzinga/v1/consensus-ratings/{ticker}":                                   {{Words: []string{"stocks", "analysts", "consensus"}, Short: "Consensus rating and price target"}},
	"/benzinga/v1/earnings":                                                     {{Words: []string{"stocks", "earnings"}, Short: "Reported and expected earnings", Section: "company"}},
	"/benzinga/v1/firms":                                                        {{Words: []string{"stocks", "analysts", "firms"}, Short: "Research firms"}},
	"/benzinga/v1/guidance":                                                     {{Words: []string{"stocks", "guidance"}, Short: "Company guidance", Section: "company"}},
	"/benzinga/v1/ratings":                                                      {{Words: []string{"stocks", "analysts", "ratings"}, Short: "Rating changes and price targets"}},
	"/benzinga/v2/news":                                                         {{Words: []string{"stocks", "news-benzinga"}, Short: "Benzinga news articles", Section: "company"}},
	"/consumer-spending/eu/v1/merchant-aggregates":                              {{Words: []string{"consumer-spending", "eu-merchants"}, Short: "EU card spending by merchant"}},
	"/consumer-spending/eu/v1/merchant-hierarchy":                               {{Words: []string{"consumer-spending", "eu-merchant-map"}, Short: "EU merchants mapped to parent companies"}},
	"/etf-global/v1/analytics":                                                  {{Words: []string{"etf", "analytics"}, Short: "Risk and reward scores"}},
	"/etf-global/v1/constituents":                                               {{Words: []string{"etf", "holdings"}, Short: "Holdings with weights"}},
	"/etf-global/v1/fund-flows":                                                 {{Words: []string{"etf", "flows"}, Short: "Daily fund flows"}},
	"/etf-global/v1/profiles":                                                   {{Words: []string{"etf", "profiles"}, Short: "Fund profiles: issuer, fees, assets"}},
	"/etf-global/v1/taxonomies":                                                 {{Words: []string{"etf", "categories"}, Short: "Fund classification"}},
	"/fed/v1/funding-conditions":                                                {{Words: []string{"economy", "funding"}, Short: "Money-market funding rates"}},
	"/fed/v1/inflation":                                                         {{Words: []string{"economy", "inflation"}, Short: "CPI and PCE price indices"}},
	"/fed/v1/inflation-expectations":                                            {{Words: []string{"economy", "inflation-expectations"}, Short: "Market and survey inflation expectations"}},
	"/fed/v1/labor-market":                                                      {{Words: []string{"economy", "jobs"}, Short: "Unemployment, payrolls, and wages"}},
	"/fed/v1/treasury-yields":                                                   {{Words: []string{"economy", "yields"}, Short: "US Treasury yields by maturity"}},
	"/futures/v1/aggs/{ticker}":                                                 {{Words: []string{"futures", "bars"}, Short: "Bars (OHLCV) for a contract"}},
	"/futures/v1/contracts":                                                     {{Words: []string{"futures", "contracts"}, Short: "Futures contracts"}},
	"/futures/v1/exchanges":                                                     {{Words: []string{"futures", "exchanges"}, Short: "Futures exchanges"}},
	"/futures/v1/market-status":                                                 {{Words: []string{"futures", "status"}, Short: "Open or closed now, per product"}},
	"/futures/v1/products":                                                      {{Words: []string{"futures", "products"}, Short: "Futures products"}},
	"/futures/v1/quotes/{ticker}":                                               {{Words: []string{"futures", "quotes"}, Short: "Quotes for a contract"}},
	"/futures/v1/schedules":                                                     {{Words: []string{"futures", "schedules"}, Short: "Trading sessions per product"}},
	"/futures/v1/snapshot":                                                      {{Words: []string{"futures", "snapshot"}, Short: "Live state of many contracts"}},
	"/futures/v1/trades/{ticker}":                                               {{Words: []string{"futures", "trades"}, Short: "Tick-level trades for a contract"}},
	"/options/v1/admin-messages":                                                {{Words: []string{"options", "opra-messages"}, Short: "OPRA administrative messages"}},
	"/options/v1/analytics":                                                     {{Words: []string{"options", "analytics", "contract"}, Short: "End-of-day greeks and IV per contract"}},
	"/options/v1/analytics/expiration":                                          {{Words: []string{"options", "analytics", "expiration"}, Short: "Analytics per underlying and expiration"}},
	"/options/v1/analytics/strike":                                              {{Words: []string{"options", "analytics", "strike"}, Short: "Analytics per underlying and strike"}},
	"/options/v1/analytics/underlying":                                          {{Words: []string{"options", "analytics", "underlying"}, Short: "Analytics per underlying"}},
	"/options/v1/open-interest":                                                 {{Words: []string{"options", "open-interest"}, Short: "Daily open interest per contract"}},
	"/options/v1/open-interest/underlying":                                      {{Words: []string{"options", "open-interest-by-underlying"}, Short: "Daily open interest per underlying"}},
	"/options/v1/unusual-trades":                                                {{Words: []string{"options", "unusual-trades"}, Short: "Large or unusual trades"}},
	"/stocks/filings/10-K/vX/sections":                                          {{Words: []string{"stocks", "filings", "10-k"}, Short: "10-K text by section"}},
	"/stocks/filings/8-K/vX/disclosures":                                        {{Words: []string{"stocks", "filings", "8-k-items"}, Short: "8-K filings by disclosure category"}},
	"/stocks/filings/8-K/vX/text":                                               {{Words: []string{"stocks", "filings", "8-k"}, Short: "8-K text"}},
	"/stocks/filings/vX/13-F":                                                   {{Words: []string{"stocks", "filings", "13-f"}, Short: "Fund holdings from 13F filings"}},
	"/stocks/filings/vX/form-3":                                                 {{Words: []string{"stocks", "filings", "form-3"}, Short: "Initial insider ownership (Form 3)"}},
	"/stocks/filings/vX/form-4":                                                 {{Words: []string{"stocks", "filings", "form-4"}, Short: "Insider ownership changes (Form 4)"}},
	"/stocks/filings/vX/form-5":                                                 {{Words: []string{"stocks", "filings", "form-5"}, Short: "Annual insider ownership (Form 5)"}},
	"/stocks/filings/vX/index":                                                  {{Words: []string{"stocks", "filings", "index"}, Short: "Every SEC filing, by form and date"}},
	"/stocks/filings/vX/risk-factors":                                           {{Words: []string{"stocks", "filings", "risk-factors"}, Short: "Risk factors from 10-K filings"}},
	"/stocks/financials/v1/balance-sheets":                                      {{Words: []string{"stocks", "financials", "balance-sheet"}, Short: "Balance sheets"}},
	"/stocks/financials/v1/cash-flow-statements":                                {{Words: []string{"stocks", "financials", "cash-flow"}, Short: "Cash flow statements"}},
	"/stocks/financials/v1/income-statements":                                   {{Words: []string{"stocks", "financials", "income"}, Short: "Income statements"}},
	"/stocks/financials/v1/ratios":                                              {{Words: []string{"stocks", "financials", "ratios"}, Short: "Valuation and profitability ratios"}},
	"/stocks/insiders/vX/activity":                                              {{Words: []string{"stocks", "insiders", "activity"}, Short: "Insider buys and sells by day"}},
	"/stocks/insiders/vX/holdings":                                              {{Words: []string{"stocks", "insiders", "holdings"}, Short: "Each insider's position"}},
	"/stocks/taxonomies/vX/disclosures":                                         {{Words: []string{"stocks", "filings", "8-k-categories"}, Short: "The categories that 8-k-items uses"}},
	"/stocks/taxonomies/vX/risk-factors":                                        {{Words: []string{"stocks", "filings", "risk-factor-categories"}, Short: "The categories that risk-factors uses"}},
	"/stocks/v1/dividends":                                                      {{Words: []string{"stocks", "dividends"}, Short: "Dividend history, split-adjusted", Section: "company"}},
	"/stocks/v1/short-interest":                                                 {{Words: []string{"stocks", "short-interest"}, Short: "FINRA short interest", Section: "company"}},
	"/stocks/v1/short-volume":                                                   {{Words: []string{"stocks", "short-volume"}, Short: "Daily short sale volume", Section: "company"}},
	"/stocks/v1/splits":                                                         {{Words: []string{"stocks", "splits"}, Short: "Split and reverse-split history", Section: "company"}},
	"/stocks/vX/float":                                                          {{Words: []string{"stocks", "float"}, Short: "Free float shares", Section: "company"}},
	"/tmx/v1/corporate-events":                                                  {{Words: []string{"stocks", "corporate-events"}, Short: "Earnings dates, meetings, and other events", Section: "company"}},
	"/v1/conversion/{from}/{to}":                                                {{Words: []string{"forex", "convert"}, Short: "Convert an amount between two currencies"}},
	"/v1/indicators/ema/{cryptoTicker}":                                         {{Words: []string{"crypto", "ema"}, Short: "Exponential moving average, from the API"}},
	"/v1/indicators/ema/{fxTicker}":                                             {{Words: []string{"forex", "ema"}, Short: "Exponential moving average, from the API"}},
	"/v1/indicators/ema/{indicesTicker}":                                        {{Words: []string{"indices", "ema"}, Short: "Exponential moving average, from the API"}},
	"/v1/indicators/ema/{optionsTicker}":                                        {{Words: []string{"options", "ema"}, Short: "Exponential moving average, from the API"}},
	"/v1/indicators/ema/{stockTicker}":                                          {{Words: []string{"stocks", "ema"}, Short: "Exponential moving average, from the API", Section: "prices"}},
	"/v1/indicators/macd/{cryptoTicker}":                                        {{Words: []string{"crypto", "macd"}, Short: "MACD with signal and histogram, from the API"}},
	"/v1/indicators/macd/{fxTicker}":                                            {{Words: []string{"forex", "macd"}, Short: "MACD with signal and histogram, from the API"}},
	"/v1/indicators/macd/{indicesTicker}":                                       {{Words: []string{"indices", "macd"}, Short: "MACD with signal and histogram, from the API"}},
	"/v1/indicators/macd/{optionsTicker}":                                       {{Words: []string{"options", "macd"}, Short: "MACD with signal and histogram, from the API"}},
	"/v1/indicators/macd/{stockTicker}":                                         {{Words: []string{"stocks", "macd"}, Short: "MACD with signal and histogram, from the API", Section: "prices"}},
	"/v1/indicators/rsi/{cryptoTicker}":                                         {{Words: []string{"crypto", "rsi"}, Short: "Relative strength index, from the API"}},
	"/v1/indicators/rsi/{fxTicker}":                                             {{Words: []string{"forex", "rsi"}, Short: "Relative strength index, from the API"}},
	"/v1/indicators/rsi/{indicesTicker}":                                        {{Words: []string{"indices", "rsi"}, Short: "Relative strength index, from the API"}},
	"/v1/indicators/rsi/{optionsTicker}":                                        {{Words: []string{"options", "rsi"}, Short: "Relative strength index, from the API"}},
	"/v1/indicators/rsi/{stockTicker}":                                          {{Words: []string{"stocks", "rsi"}, Short: "Relative strength index, from the API", Section: "prices"}},
	"/v1/indicators/sma/{cryptoTicker}":                                         {{Words: []string{"crypto", "sma"}, Short: "Simple moving average, from the API"}},
	"/v1/indicators/sma/{fxTicker}":                                             {{Words: []string{"forex", "sma"}, Short: "Simple moving average, from the API"}},
	"/v1/indicators/sma/{indicesTicker}":                                        {{Words: []string{"indices", "sma"}, Short: "Simple moving average, from the API"}},
	"/v1/indicators/sma/{optionsTicker}":                                        {{Words: []string{"options", "sma"}, Short: "Simple moving average, from the API"}},
	"/v1/indicators/sma/{stockTicker}":                                          {{Words: []string{"stocks", "sma"}, Short: "Simple moving average, from the API", Section: "prices"}},
	"/v1/last/crypto/{from}/{to}":                                               {{Words: []string{"crypto", "last-trade"}, Short: "Most recent trade"}},
	"/v1/last_quote/currencies/{from}/{to}":                                     {{Words: []string{"forex", "last-quote"}, Short: "Most recent quote"}},
	"/v1/marketstatus/now":                                                      {{Words: []string{"reference", "status"}, Short: "Markets open or closed now"}},
	"/v1/marketstatus/upcoming":                                                 {{Words: []string{"reference", "holidays"}, Short: "Upcoming market holidays and early closes"}},
	"/v1/open-close/crypto/{from}/{to}/{date}":                                  {{Words: []string{"crypto", "open-close"}, Short: "Open, close, and after-hours for one day"}},
	"/v1/open-close/{indicesTicker}/{date}":                                     {{Words: []string{"indices", "open-close"}, Short: "Open, close, and after-hours for one day"}},
	"/v1/open-close/{optionsTicker}/{date}":                                     {{Words: []string{"options", "open-close"}, Short: "Open, close, and after-hours for one day"}},
	"/v1/open-close/{stocksTicker}/{date}":                                      {{Words: []string{"stocks", "open-close"}, Short: "Open, close, and after-hours for one day", Section: "prices"}},
	"/v1/reference/sec/filings":                                                 nil, // hidden: stocks filings has the SEC filings
	"/v1/reference/sec/filings/{filing_id}":                                     nil, // hidden: stocks filings has the SEC filings
	"/v1/reference/sec/filings/{filing_id}/files":                               nil, // hidden: stocks filings has the SEC filings
	"/v1/reference/sec/filings/{filing_id}/files/{file_id}":                     nil, // hidden: stocks filings has the SEC filings
	"/v1/related-companies/{ticker}":                                            {{Words: []string{"stocks", "related"}, Short: "Related companies", Section: "company"}},
	"/v2/aggs/grouped/locale/global/market/crypto/{date}":                       {{Words: []string{"crypto", "all-bars"}, Short: "Every ticker's daily bar for one date"}},
	"/v2/aggs/grouped/locale/global/market/fx/{date}":                           {{Words: []string{"forex", "all-bars"}, Short: "Every ticker's daily bar for one date"}},
	"/v2/aggs/grouped/locale/us/market/stocks/{date}":                           {{Words: []string{"stocks", "all-bars"}, Short: "Every ticker's daily bar for one date", Section: "prices"}},
	"/v2/aggs/ticker/{cryptoTicker}/prev":                                       {{Words: []string{"crypto", "prev"}, Short: "Previous day's bar"}},
	"/v2/aggs/ticker/{cryptoTicker}/range/{multiplier}/{timespan}/{from}/{to}":  {{Words: []string{"crypto", "bars"}, Short: "Bars (OHLCV) over a date range"}},
	"/v2/aggs/ticker/{forexTicker}/prev":                                        {{Words: []string{"forex", "prev"}, Short: "Previous day's bar"}},
	"/v2/aggs/ticker/{forexTicker}/range/{multiplier}/{timespan}/{from}/{to}":   {{Words: []string{"forex", "bars"}, Short: "Bars (OHLCV) over a date range"}},
	"/v2/aggs/ticker/{indicesTicker}/prev":                                      {{Words: []string{"indices", "prev"}, Short: "Previous day's bar"}},
	"/v2/aggs/ticker/{indicesTicker}/range/{multiplier}/{timespan}/{from}/{to}": {{Words: []string{"indices", "bars"}, Short: "Bars (OHLCV) over a date range"}},
	"/v2/aggs/ticker/{optionsTicker}/prev":                                      {{Words: []string{"options", "prev"}, Short: "Previous day's bar"}},
	"/v2/aggs/ticker/{optionsTicker}/range/{multiplier}/{timespan}/{from}/{to}": {{Words: []string{"options", "bars"}, Short: "Bars (OHLCV) over a date range"}},
	"/v2/aggs/ticker/{stocksTicker}/prev":                                       {{Words: []string{"stocks", "prev"}, Short: "Previous day's bar", Section: "prices"}},
	"/v2/aggs/ticker/{stocksTicker}/range/{multiplier}/{timespan}/{from}/{to}":  {{Words: []string{"stocks", "bars"}, Short: "Bars (OHLCV) over a date range", Section: "prices"}},
	"/v2/last/nbbo/{stocksTicker}":                                              {{Words: []string{"stocks", "last-quote"}, Short: "Most recent NBBO quote", Section: "prices"}},
	"/v2/last/trade/{optionsTicker}":                                            {{Words: []string{"options", "last-trade"}, Short: "Most recent trade"}},
	"/v2/last/trade/{stocksTicker}":                                             {{Words: []string{"stocks", "last-trade"}, Short: "Most recent trade", Section: "prices"}},
	"/v2/reference/news":                                                        {{Words: []string{"stocks", "news"}, Short: "News articles by ticker", Section: "company"}},
	"/v2/snapshot/locale/global/markets/crypto/tickers":                         {{Words: []string{"crypto", "snapshots"}, Short: "Snapshots of many or all tickers"}},
	"/v2/snapshot/locale/global/markets/crypto/tickers/{ticker}":                {{Words: []string{"crypto", "snapshot"}, Short: "Live price, day bar, and previous day"}},
	"/v2/snapshot/locale/global/markets/crypto/{direction}":                     {{Words: []string{"crypto", "movers"}, Short: "Top 20 gainers or losers today"}},
	"/v2/snapshot/locale/global/markets/forex/tickers":                          {{Words: []string{"forex", "snapshots"}, Short: "Snapshots of many or all tickers"}},
	"/v2/snapshot/locale/global/markets/forex/tickers/{ticker}":                 {{Words: []string{"forex", "snapshot"}, Short: "Live price, day bar, and previous day"}},
	"/v2/snapshot/locale/global/markets/forex/{direction}":                      {{Words: []string{"forex", "movers"}, Short: "Top 20 gainers or losers today"}},
	"/v2/snapshot/locale/us/markets/stocks/tickers":                             {{Words: []string{"stocks", "snapshots"}, Short: "Snapshots of many or all tickers", Section: "prices"}},
	"/v2/snapshot/locale/us/markets/stocks/tickers/{stocksTicker}":              {{Words: []string{"stocks", "snapshot"}, Short: "Live price, day bar, and previous day", Section: "prices"}},
	"/v2/snapshot/locale/us/markets/stocks/{direction}":                         {{Words: []string{"stocks", "movers"}, Short: "Top 20 gainers or losers today", Section: "prices"}},
	"/v3/quotes/{fxTicker}":                                                     {{Words: []string{"forex", "quotes"}, Short: "Quotes over time"}},
	"/v3/quotes/{optionsTicker}":                                                {{Words: []string{"options", "quotes"}, Short: "Quotes over time"}},
	"/v3/quotes/{stockTicker}":                                                  {{Words: []string{"stocks", "quotes"}, Short: "NBBO quotes over time", Section: "prices"}},
	"/v3/reference/conditions":                                                  {{Words: []string{"reference", "conditions"}, Short: "Trade and quote condition codes"}},
	"/v3/reference/dividends":                                                   nil, // hidden: /stocks/v1/dividends has the same data
	"/v3/reference/exchanges":                                                   {{Words: []string{"reference", "exchanges"}, Short: "Exchanges and their codes"}},
	"/v3/reference/options/contracts":                                           {{Words: []string{"options", "contracts"}, Short: "Contracts by underlying, expiration, and strike"}},
	"/v3/reference/options/contracts/{options_ticker}":                          {{Words: []string{"options", "details"}, Short: "One contract's terms"}},
	"/v3/reference/splits":                                                      nil, // hidden: /stocks/v1/splits has the same data
	"/v3/reference/tickers":                                                     {{Words: []string{"reference", "tickers"}, Short: "Search all tickers in every market"}},
	"/v3/reference/tickers/types":                                               {{Words: []string{"reference", "ticker-types"}, Short: "Ticker type codes"}},
	"/v3/reference/tickers/{ticker}":                                            {{Words: []string{"stocks", "details"}, Short: "Name, market cap, sector, and more", Section: "company"}, {Words: []string{"crypto", "details"}, Short: "Name and details of a ticker"}, {Words: []string{"forex", "details"}, Short: "Name and details of a ticker"}, {Words: []string{"indices", "details"}, Short: "Name and details of an index"}},
	"/v3/snapshot":                                                              {{Words: []string{"snapshot"}, Short: "Snapshot of any tickers across markets"}},
	"/v3/snapshot/indices":                                                      {{Words: []string{"indices", "snapshot"}, Short: "Values of many or all indices"}},
	"/v3/snapshot/options/{underlyingAsset}":                                    {{Words: []string{"options", "chain"}, Short: "Every contract of an underlying, with greeks and IV"}},
	"/v3/snapshot/options/{underlyingAsset}/{optionContract}":                   {{Words: []string{"options", "snapshot"}, Short: "One contract's live price, greeks, and IV"}},
	"/v3/trades/{cryptoTicker}":                                                 {{Words: []string{"crypto", "trades"}, Short: "Tick-level trades"}},
	"/v3/trades/{optionsTicker}":                                                {{Words: []string{"options", "trades"}, Short: "Tick-level trades"}},
	"/v3/trades/{stockTicker}":                                                  {{Words: []string{"stocks", "trades"}, Short: "Tick-level trades", Section: "prices"}},
	"/vX/reference/ipos":                                                        {{Words: []string{"stocks", "ipos"}, Short: "IPO calendar", Section: "company"}},
	"/vX/reference/tickers/{id}/events":                                         {{Words: []string{"stocks", "events"}, Short: "Ticker changes, such as renames", Section: "company"}},
}

// SectionTitles are the titles of the help sections of a group.
var SectionTitles = map[string]string{
	"prices":  "Prices:",
	"company": "Company:",
	"topics":  "Financials, filings, insiders, and analysts:",
}

// GroupShorts are the one-line descriptions of the REST groups, by their words.
var GroupShorts = map[string]string{
	"stocks":            "Prices, company data, filings, and analysts",
	"stocks analysts":   "Ratings, price targets, and analyst notes",
	"stocks filings":    "SEC filings: 10-K, 8-K, 13F, and insider forms",
	"stocks financials": "Income, balance sheet, cash flow, and ratios",
	"stocks insiders":   "Insider trades and positions",
	"options":           "Contracts, chains, greeks, and open interest",
	"options analytics": "End-of-day greeks and IV, by contract or rolled up",
	"crypto":            "Prices, snapshots, and movers",
	"forex":             "Rates, conversion, snapshots, and movers",
	"indices":           "Index values and snapshots",
	"futures":           "Contracts, prices, and trading schedules",
	"etf":               "Fund profiles, holdings, and flows",
	"economy":           "Treasury yields, inflation, and jobs",
	"consumer-spending": "EU card spending by merchant",
	"reference":         "Tickers, exchanges, holidays, and market status",
}

// MovedGroups are the old group names, with where their commands are now.
var MovedGroups = map[string]string{
	"benzinga":   "stocks analysts, stocks earnings, stocks guidance, and stocks news-benzinga",
	"fed":        "economy",
	"etf-global": "etf",
	"financials": "stocks financials",
	"tmx":        "stocks corporate-events",
}

// ExampleArgs are the path arguments of a help example, by command, where the
// spec example is missing, expired, or from another market. Each one is
// checked against the API. An option contract expires late, so it stays valid.
var ExampleArgs = map[string][]string{
	"crypto details":            {"X:BTCUSD"},
	"forex details":             {"C:EURUSD"},
	"indices details":           {"I:SPX"},
	"options details":           {"O:SPY281215C00600000"},
	"options snapshot":          {"SPY", "O:SPY281215C00600000"},
	"stocks analysts consensus": {"AAPL"},
	// GCJ5 is the example in the futures descriptions of the spec.
	"futures quotes": {"GCJ5"},
	"futures trades": {"GCJ5"},
}
