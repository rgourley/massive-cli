// Package symbols finds tickers from a ticker, a name, or a misspelling of either,
// for stocks, crypto, forex, and indices.
//
// The package keeps the list of active tickers of each market in the user
// cache folder for one day. The match runs on those lists, so it finds a
// misspelled name such as "nvidea", which the API search does not find.
package symbols

import (
	"bytes"
	"encoding/gob"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

// Ticker is one active ticker.
type Ticker struct {
	Ticker   string `json:"ticker"`
	Name     string `json:"name"`
	Market   string `json:"market"`
	Exchange string `json:"primary_exchange"`
	Type     string `json:"type"`
	// DollarVolume is close times volume on the last trading day. It ranks equal matches.
	DollarVolume float64 `json:"dollar_volume,omitempty"`
	// Words are the lowercase words of Name. The cache stores them, so a match
	// does not split 28,000 names again on each search.
	Words []string `json:"-"`
}

// words returns the lowercase words of the name, from Words when the list has them.
func (t Ticker) words() []string {
	if t.Words != nil {
		return t.Words
	}
	return nameWords(t.Name)
}

// market is one market of the reference tickers endpoint.
type market struct {
	name    string // the market parameter of the tickers endpoint
	prefix  string // the ticker prefix, e.g. X: for crypto
	grouped string // the grouped daily bars path, for the trading volume; "" when there is none
}

// markets are the markets that find searches.
var markets = []market{
	{"stocks", "", "/v2/aggs/grouped/locale/us/market/stocks/"},
	{"crypto", "X:", "/v2/aggs/grouped/locale/global/market/crypto/"},
	{"fx", "C:", "/v2/aggs/grouped/locale/global/market/fx/"},
	{"indices", "I:", ""},
}

// MarketNames are the values of `find --market`.
var MarketNames = []string{"all", "stocks", "crypto", "forex", "indices"}

// aliases map common index names that do not match the API names. For example,
// the API name of the S&P 500 is "Standard & Poor's 500".
var aliases = map[string]string{
	"s&p 500": "I:SPX", "s&p500": "I:SPX", "sp500": "I:SPX", "s&p": "I:SPX",
	"nasdaq 100": "I:NDX", "nasdaq-100": "I:NDX", "nasdaq100": "I:NDX",
	"dow": "I:DJI", "dow jones": "I:DJI", "djia": "I:DJI", "russell 2000": "I:RUT",
}

const (
	cacheAge   = 24 * time.Hour
	listLimit  = 40000
	pageLimit  = "1000"
	maxResults = 10
)

type cacheFile struct {
	Fetched time.Time `json:"fetched"`
	Tickers []Ticker  `json:"tickers"`
}

// marketOf returns the market of a name: stocks, crypto, forex or fx, or indices.
func marketOf(name string) (market, bool) {
	if name == "forex" {
		name = "fx"
	}
	for _, m := range markets {
		if m.name == name {
			return m, true
		}
	}
	return market{}, false
}

// MarketOfSymbol returns the market of a symbol from its prefix. It returns
// false for an options contract (O:) or an unknown prefix.
func MarketOfSymbol(symbol string) (string, bool) {
	prefix, _, found := strings.Cut(symbol, ":")
	if !found {
		return "stocks", true
	}
	for _, m := range markets {
		if m.prefix == prefix+":" {
			return m.name, true
		}
	}
	return "", false
}

// CachePath returns the path of the cached ticker list of a market.
func CachePath(marketName string) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = core.ConfigDir()
	}
	return filepath.Join(dir, "massive", marketName+"-tickers.gob")
}

// Cached returns the cached list of a market when it is less than a day old, else nil.
// It sends no request.
func Cached(marketName string) []Ticker {
	data, err := os.ReadFile(CachePath(marketName))
	if err != nil {
		return nil
	}
	var c cacheFile
	if gob.NewDecoder(bytes.NewReader(data)).Decode(&c) != nil || time.Since(c.Fetched) > cacheAge {
		return nil
	}
	if len(c.Tickers) > 0 && c.Tickers[0].Market == "" {
		return nil // a list from before the market field: load it again
	}
	return c.Tickers
}

// List returns the active tickers of a market: from the cache when it is fresh, else from the API.
func List(c *core.Client, marketName string) ([]Ticker, error) {
	m, ok := marketOf(marketName)
	if !ok {
		return nil, errors.New("no market " + marketName)
	}
	if cached := Cached(m.name); cached != nil {
		return cached, nil
	}
	volumes := make(chan map[string]float64, 1)
	go func() { volumes <- dollarVolumes(c, m) }() // loads at the same time as the ticker pages
	rows, err := c.GetAll("/v3/reference/tickers",
		url.Values{"market": {m.name}, "active": {"true"}, "limit": {pageLimit}}, listLimit)
	if err != nil {
		return nil, err
	}
	volume := <-volumes
	out := make([]Ticker, 0, len(rows))
	for _, r := range rows {
		t := jsonx.String(r.Value("ticker"))
		out = append(out, Ticker{Ticker: t, Name: jsonx.String(r.Value("name")), Market: m.name,
			Exchange: jsonx.String(r.Value("primary_exchange")), Type: jsonx.String(r.Value("type")),
			DollarVolume: volume[t], Words: nameWords(jsonx.String(r.Value("name")))})
	}
	if err := save(m.name, out); err != nil {
		core.Warn("could not save the ticker list to %s: %v", CachePath(m.name), err)
	}
	return out, nil
}

// ListAll returns the tickers of the markets in names. The lists load at the same time.
func ListAll(c *core.Client, names []string) ([]Ticker, error) {
	lists := make([][]Ticker, len(names))
	errs := make([]error, len(names))
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lists[i], errs[i] = List(c, n)
		}()
	}
	wg.Wait()
	var out []Ticker
	for i := range names {
		if errs[i] != nil {
			return nil, errs[i]
		}
		out = append(out, lists[i]...)
	}
	return out, nil
}

// dollarVolumes returns close times volume per ticker on the last trading day in the past week.
// It returns an empty map when the market has no grouped bars or they are not available.
// The match then ranks without them.
func dollarVolumes(c *core.Client, m market) map[string]float64 {
	out := map[string]float64{}
	if m.grouped == "" {
		return out
	}
	for back := 1; back <= 7 && len(out) == 0; back++ {
		day := core.Today().AddDate(0, 0, -back).Format(time.DateOnly)
		page, err := c.GetObject(m.grouped+day, url.Values{"adjusted": {"true"}})
		var api *core.APIError
		if errors.As(err, &api) && (api.Status == 401 || api.Status == 403) {
			return out // the plan has no bars for this market; the match ranks without volumes
		}
		if err != nil {
			core.Warn("could not read the %s trading volumes for %s: %v", m.name, day, err)
			return out
		}
		for _, bar := range jsonx.Objects(page.Value("results")) {
			c, _ := jsonx.Float(bar.Value("c"))
			v, _ := jsonx.Float(bar.Value("v"))
			out[jsonx.String(bar.Value("T"))] = c * v
		}
	}
	return out
}

func save(marketName string, list []Ticker) error {
	path := CachePath(marketName)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var data bytes.Buffer
	if err := gob.NewEncoder(&data).Encode(cacheFile{Fetched: time.Now(), Tickers: list}); err != nil {
		return err
	}
	if err := core.WriteFileAtomic(path, data.Bytes(), 0o600); err != nil {
		return err
	}
	tickers := make([]string, len(list))
	for i, t := range list {
		tickers[i] = t.Ticker
	}
	sort.Strings(tickers)
	return core.WriteFileAtomic(IndexPath(marketName), []byte(strings.Join(tickers, "\n")), 0o600)
}

// IndexPath returns the path of the sorted ticker index of a market. The index
// holds the tickers only, one per line, so a check that a ticker exists reads
// about 80 KB instead of the 2 MB list.
func IndexPath(marketName string) string {
	return strings.TrimSuffix(CachePath(marketName), ".gob") + ".index"
}

// Known returns the sorted tickers of a market from the index when the index
// is less than a day old, else nil. It sends no request.
func Known(marketName string) []string {
	path := IndexPath(marketName)
	info, err := os.Stat(path)
	if err != nil || time.Since(info.ModTime()) > cacheAge {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return nil
	}
	return strings.Split(string(data), "\n")
}

// InIndex reports whether the sorted index holds ticker.
func InIndex(index []string, ticker string) bool {
	i := sort.SearchStrings(index, ticker)
	return i < len(index) && index[i] == ticker
}

// Has reports whether list holds ticker.
func Has(list []Ticker, ticker string) bool {
	for _, t := range list {
		if t.Ticker == ticker {
			return true
		}
	}
	return false
}

// body returns a ticker without its market prefix, e.g. X:BTCUSD -> BTCUSD.
func body(ticker string) string {
	if _, rest, found := strings.Cut(ticker, ":"); found {
		return rest
	}
	return ticker
}

// Exists asks the API whether ticker is a ticker in any market, active or not.
// It returns an error when the API cannot tell, for example on a network failure.
func Exists(c *core.Client, ticker string) (bool, error) {
	_, err := c.Get("/v3/reference/tickers/"+core.PathEscape(ticker), nil)
	var api *core.APIError
	if errors.As(err, &api) && api.Status == 404 {
		return false, nil
	}
	return err == nil, err
}

// match is one ranked result. A lower rank is a better match.
type match struct {
	t    Ticker
	rank int
}

// Match returns up to limit tickers for query, best first. A known index name
// such as "s&p 500" goes first.
//
// The order: the exact ticker, a name that starts with the query, a name that
// has each query word, a ticker one edit away, a ticker that starts with the
// query, a name word that starts with the query, then a name word with one or
// two edits. In each step, common stock, ADRs, and pairs in US dollars come
// first, then the higher dollar volume.
func Match(list []Ticker, query string, limit int) []Ticker {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}
	alias := aliases[strings.ToLower(q)]
	upper, words := strings.ToUpper(body(q)), nameWords(body(q))
	var found []match
	for _, t := range list {
		if t.Ticker == alias {
			found = append(found, match{t, -1})
			continue
		}
		if r, ok := rank(t, upper, words); ok {
			found = append(found, match{t, r})
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		if ta, tb := typeOrder(a.t), typeOrder(b.t); ta != tb {
			return ta < tb
		}
		if a.t.DollarVolume != b.t.DollarVolume {
			return a.t.DollarVolume > b.t.DollarVolume
		}
		if len(a.t.Ticker) != len(b.t.Ticker) {
			return len(a.t.Ticker) < len(b.t.Ticker)
		}
		return a.t.Ticker < b.t.Ticker
	})
	out := make([]Ticker, 0, min(limit, len(found)))
	for _, m := range found[:min(limit, len(found))] {
		out = append(out, m.t)
	}
	return out
}

// rank returns the match rank of t for the query, or false when t does not match.
// The ticker compares without its market prefix, so BTCUSD finds X:BTCUSD.
func rank(t Ticker, upper string, words []string) (int, bool) {
	tick := body(t.Ticker)
	if tick == upper {
		return 0, true
	}
	name := t.words()
	if len(name) > 0 && len(words) > 0 && hasPrefixWords(name, words) {
		if name[len(words)-1] == words[len(words)-1] {
			return 1, true // the name starts with the query as whole words: apple -> Apple Inc.
		}
		return 2, true // the last query word starts a name word: appl -> Applied
	}
	if len(name) > 0 && len(words) > 0 && containsWords(name, words, func(w, q string) bool { return w == q }) {
		return 3, true // each query word is a whole word of the name: yen -> Japanese yen
	}
	if len(upper) >= 3 && len(words) == 1 && editDistance(tick, upper) == 1 {
		return 4, true
	}
	if len(words) == 1 && strings.HasPrefix(tick, upper) {
		return 5, true
	}
	if len(name) == 0 || len(words) == 0 {
		return 0, false
	}
	if containsWords(name, words, func(w, q string) bool { return strings.HasPrefix(w, q) }) {
		return 6, true
	}
	if containsWords(name, words, closeWord) {
		return 7, true
	}
	return 0, false
}

// closeWord reports whether the name word w is a misspelling of the query word q:
// at most one edit for a short word, two for a word of eight letters or more.
// The query may also be a misspelled start of the word, e.g. "nvid" for "nvidia".
func closeWord(w, q string) bool {
	if len(q) < 4 || len(w) < len(q)-2 {
		return false
	}
	allowed := 1
	if len(q) >= 8 {
		allowed = 2
	}
	// Words whose lengths differ by more than the allowed edits cannot be that
	// close, so the distance runs only when it can succeed. The byte length is
	// a fast first test; editDistance itself compares runes.
	if len(w) <= len(q)+allowed && len(w) >= len(q)-allowed && within(w, q, allowed) {
		return true
	}
	return len(w) > len(q) && within(w[:len(q)], q, allowed)
}

// maxFast is the longest word that within checks with arrays on the stack.
const maxFast = 31

// within reports whether editDistance(a, b) <= k. For ASCII words of up to
// maxFast letters it allocates nothing and stops as soon as a row of the table
// is above k. Other words go to editDistance.
func within(a, b string, k int) bool {
	if len(a) > maxFast || len(b) > maxFast || !ascii(a) || !ascii(b) {
		return editDistance(a, b) <= k
	}
	if abs(len(a)-len(b)) > k {
		return false
	}
	// Row r of the distance table is in rows[(r+1)%3], so three rows rotate.
	var rows [3][maxFast + 1]int
	for j := 0; j <= len(b); j++ {
		rows[1][j] = j
	}
	for i := 1; i <= len(a); i++ {
		prev2, prev, cur := &rows[(i+2)%3], &rows[i%3], &rows[(i+1)%3]
		cur[0] = i
		low := cur[0]
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
			low = min(low, cur[j])
		}
		if low > k {
			return false // no later row can come back below k
		}
	}
	return rows[(len(a)+1)%3][len(b)] <= k
}

func ascii(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// hasPrefixWords reports whether the name starts with the query words.
func hasPrefixWords(name, words []string) bool {
	if len(words) > len(name) {
		return false
	}
	for i, q := range words {
		last := i == len(words)-1
		if (last && !strings.HasPrefix(name[i], q)) || (!last && name[i] != q) {
			return false
		}
	}
	return true
}

// containsWords reports whether each query word matches some name word.
func containsWords(name, words []string, same func(w, q string) bool) bool {
	for _, q := range words {
		ok := false
		for _, w := range name {
			if same(w, q) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// nameWords returns the lower-case words of text without punctuation, e.g. "Apple Inc." -> apple, inc.
func nameWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// typeOrder ranks equal matches: common stock and ADRs first, then ETFs, then
// others. A crypto or forex pair quoted in US dollars comes before other pairs.
func typeOrder(t Ticker) int {
	if t.Market == "crypto" || t.Market == "fx" {
		if strings.HasSuffix(t.Ticker, "USD") {
			return 0
		}
		return 1
	}
	switch t.Type {
	case "CS", "ADRC":
		return 0
	case "ETF", "ETN", "ETS", "ETV":
		return 1
	}
	return 2
}

// editDistance returns the optimal string alignment distance of a and b:
// insertions, deletions, substitutions, and swaps of two neighbor letters.
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev2 := make([]int, len(rb)+1)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(rb)]
}

var exchanges = map[string]string{
	"XNAS": "Nasdaq", "XNYS": "NYSE", "ARCX": "NYSE Arca", "XASE": "NYSE American", "BATS": "Cboe BZX",
}

var types = map[string]string{
	"CS": "common stock", "ADRC": "ADR", "ETF": "ETF", "ETN": "ETN", "PFD": "preferred",
	"WARRANT": "warrant", "RIGHT": "right", "UNIT": "unit", "FUND": "fund", "SP": "structured product",
}

// MarketLabel returns the display name of a market, e.g. fx -> forex.
func MarketLabel(name string) string {
	if name == "fx" {
		return "forex"
	}
	return name
}

// ExchangeName returns the name of an exchange code, e.g. XNAS -> Nasdaq.
func ExchangeName(code string) string {
	if n, ok := exchanges[code]; ok {
		return n
	}
	return code
}

// TypeName returns the name of a ticker type code, e.g. CS -> common stock.
func TypeName(code string) string {
	if n, ok := types[code]; ok {
		return n
	}
	return code
}

// AsJSON returns tickers as JSON objects with the API field names.
func AsJSON(list []Ticker) []any {
	out := make([]any, len(list))
	for i, t := range list {
		o := jsonx.NewObject()
		o.Set("ticker", t.Ticker)
		o.Set("name", t.Name)
		o.Set("market", t.Market)
		o.Set("primary_exchange", t.Exchange)
		o.Set("type", t.Type)
		out[i] = o
	}
	return out
}
