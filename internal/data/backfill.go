package data

// `massive backfill`: pull bar history for many symbols into one file.
//
//	massive backfill AAPL MSFT NVDA 5y --out bars.parquet
//	massive backfill SPY QQQ 30d --timespan minute --out bars.csv
//
// Each symbol goes to its own part file in OUT.parts/ first. A symbol whose part
// file exists is not fetched again, so a run that fails or stops can run again
// and continue. When each symbol is done, the parts become OUT (.csv, .ndjson,
// .jsonl, or .parquet) and the parts folder is deleted. Parquet needs the duckdb command.

import (
	"bufio"
	"encoding/csv"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

var backfillFormats = []string{".csv", ".ndjson", ".jsonl", ".parquet"}

var backfillColumns = []string{"ticker", "t", "time", "open", "high", "low", "close", "volume", "vwap", "transactions"}

const maxBars = 5_000_000

// barRow returns one output row of a bar. The time is a date for day, week, and
// month bars, and a UTC time for smaller bars.
func barRow(ticker string, bar *jsonx.Object, timespan string) *jsonx.Object {
	t := bar.Value("t")
	ms, _ := jsonx.Float(t)
	moment := time.UnixMilli(int64(ms)).UTC()
	var when string
	switch timespan {
	case "day", "week", "month":
		when = moment.Format(time.DateOnly)
	default:
		when = moment.Format("2006-01-02T15:04:05")
		if frac := moment.Nanosecond() / 1000; frac != 0 {
			when += fmt.Sprintf(".%06d", frac)
		}
		when += "Z"
	}
	return object("ticker", ticker, "t", t, "time", when, "open", bar.Value("o"), "high", bar.Value("h"),
		"low", bar.Value("l"), "close", bar.Value("c"), "volume", bar.Value("v"), "vwap", bar.Value("vw"),
		"transactions", bar.Value("n"))
}

// partPath returns the part file of ticker in the parts folder.
func partPath(parts, ticker string) string {
	name := strings.NewReplacer(":", "_", "/", "_").Replace(ticker)
	return filepath.Join(parts, name+".ndjson")
}

// fetchSymbol writes the bars of one symbol to its part file and returns the number of bars.
// A part file exists only when it is complete.
func fetchSymbol(c *core.Client, ticker string, multiplier int, timespan, first, last, parts string) (int, error) {
	p := fmt.Sprintf("/v2/aggs/ticker/%s/range/%d/%s/%s/%s", ticker, multiplier, timespan, first, last)
	bars, err := c.GetAll(p, url.Values{"adjusted": {"true"}, "sort": {"asc"}, "limit": {"50000"}}, maxBars)
	if err != nil {
		return 0, err
	}
	var b strings.Builder
	for _, bar := range bars {
		b.WriteString(dumps(barRow(ticker, bar, timespan), 0) + "\n")
	}
	tmp := partPath(parts, ticker) + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		return 0, err
	}
	if err := os.Rename(tmp, partPath(parts, ticker)); err != nil {
		return 0, err
	}
	return len(bars), nil
}

// combineText writes the part files of tickers, in order, to out as CSV or as
// JSON lines. It returns the number of rows.
func combineText(parts string, tickers []string, out string) (int, error) {
	f, err := os.Create(out)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	isCSV := strings.EqualFold(filepath.Ext(out), ".csv")
	var cw *csv.Writer
	if isCSV {
		cw = csv.NewWriter(w)
		if err := cw.Write(backfillColumns); err != nil {
			return 0, err
		}
	}
	count := 0
	for _, t := range tickers {
		data, err := os.ReadFile(partPath(parts, t))
		if err != nil {
			return 0, err
		}
		for _, line := range strings.SplitAfter(string(data), "\n") {
			if line == "" {
				continue
			}
			count++
			if !isCSV {
				w.WriteString(line)
				continue
			}
			v, err := jsonx.DecodeBytes([]byte(line))
			obj, ok := v.(*jsonx.Object)
			if err != nil || !ok {
				return 0, fmt.Errorf("%s holds a line that is not a JSON object", partPath(parts, t))
			}
			record := make([]string, len(backfillColumns))
			for i, c := range backfillColumns {
				record[i] = csvCell(obj.Value(c))
			}
			if err := cw.Write(record); err != nil {
				return 0, err
			}
		}
	}
	if cw != nil {
		cw.Flush()
		if err := cw.Error(); err != nil {
			return 0, err
		}
	}
	if err := w.Flush(); err != nil {
		return 0, err
	}
	return count, f.Close()
}

// csvCell returns a value the way Python's csv module writes it.
func csvCell(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	}
	return pyStr(v)
}

// combineParquet writes the part files of tickers to out as Parquet with the
// duckdb command. It returns the number of rows.
func combineParquet(bin, parts string, tickers []string, out string) (int, error) {
	paths := make([]string, len(tickers))
	rows := 0
	for i, t := range tickers {
		paths[i] = partPath(parts, t)
		data, err := os.ReadFile(paths[i])
		if err != nil {
			return 0, err
		}
		rows += strings.Count(string(data), "\n")
	}
	columns := make([]string, len(backfillColumns))
	for i, c := range backfillColumns {
		kind := "DOUBLE"
		if c == "ticker" || c == "time" {
			kind = "VARCHAR"
		}
		columns[i] = fmt.Sprintf("%s: '%s'", c, kind)
	}
	sql := fmt.Sprintf("copy (select * from read_json([%s], format='newline_delimited', columns={%s})) to %s (format parquet)",
		sqlList(paths), strings.Join(columns, ", "), sqlString(out))
	if _, err := runDuckDB(bin, sql); err != nil {
		return 0, err
	}
	return rows, nil
}

// dedupe returns items without repeats, in first-seen order.
func dedupe(items []string) []string {
	var out []string
	for _, s := range items {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func backfillCommand() *cobra.Command {
	var out, end, timespan, apiKey, baseURL string
	var multiplier, workers int
	cmd := &cobra.Command{
		Use:   "backfill SYMBOL... [RANGE]",
		Short: "Pull split-adjusted bars for many symbols into one file, and continue an interrupted run.",
		Long: "Pull split-adjusted bars for many symbols into one file, and continue an interrupted run.\n\n" +
			"RANGE is the last word: ytd, a form such as 30d or 5y, or a first day\n" +
			"YYYY-MM-DD. The default is 1y. Columns: ticker, t (epoch ms), time,\n" +
			"open, high, low, close, volume, vwap, transactions.",
		Args: cobra.MinimumNArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			checkChoice("--timespan", timespan, core.Timespans)
			if multiplier < 1 {
				core.Die("error: --multiplier must be 1 or more.", core.ExitUsage)
			}
			if workers < 1 || workers > 16 {
				core.Die("error: --workers must be from 1 to 16.", core.ExitUsage)
			}
			symbols, rangeText := core.SplitRange(args, "1y")
			symbols = dedupe(symbols)
			ext := strings.ToLower(filepath.Ext(out))
			if !slices.Contains(backfillFormats, ext) {
				core.Dief(core.ExitUsage, "error: --out must end in %s.", strings.Join(backfillFormats, ", "))
			}
			today := core.Today()
			first, last := core.StartDate(rangeText, today), core.StartDate(end, today)
			if last.Before(first) {
				core.Die("error: the range ends before it starts.", core.ExitUsage)
			}
			bin := ""
			if ext == ".parquet" {
				if bin = findDuckDB(); bin == "" {
					core.Die("error: a .parquet file needs the duckdb command. "+duckdbHint, core.ExitError)
				}
			}
			client := core.NewClient(core.RequireKey(core.ResolveKey(apiKey)), baseURL)
			parts := out + ".parts"
			if err := os.MkdirAll(parts, 0o755); err != nil {
				core.Dief(core.ExitError, "error: could not create %s: %v", parts, err)
			}
			var todo []string
			for _, s := range symbols {
				if _, ok := fileSize(partPath(parts, s)); !ok {
					todo = append(todo, s)
				}
			}
			if len(todo) < len(symbols) {
				fmt.Fprintf(os.Stderr, "continuing: %d of %d symbols are done\n", len(symbols)-len(todo), len(symbols))
			}
			firstDay, lastDay := first.Format(time.DateOnly), last.Format(time.DateOnly)
			failed, empty := fetchAll(client, todo, workers, multiplier, timespan, firstDay, lastDay, parts)
			if len(failed) > 0 {
				core.Dief(core.ExitError, "error: %d of %d symbols failed: %s. Run the same command again to "+
					"continue. The finished parts are in %s.", len(failed), len(symbols), strings.Join(failed, ", "), parts)
			}
			for _, s := range symbols {
				if size, _ := fileSize(partPath(parts, s)); !slices.Contains(todo, s) && size == 0 {
					empty = append(empty, s)
				}
			}
			empty = dedupe(empty)
			sort.Strings(empty)
			if len(empty) > 0 {
				core.Warn("no bars for %s. Check the symbols and the range.", strings.Join(empty, ", "))
			}
			var rows int
			var err error
			if ext == ".parquet" {
				rows, err = combineParquet(bin, parts, symbols, out)
			} else {
				rows, err = combineText(parts, symbols, out)
			}
			if err != nil {
				core.Dief(core.ExitError, "error: could not write %s: %v. The parts stay in %s.", out, err, parts)
			}
			if err := os.RemoveAll(parts); err != nil {
				core.Dief(core.ExitError, "error: could not delete %s: %v", parts, err)
			}
			emptyList := empty
			if emptyList == nil {
				emptyList = []string{}
			}
			fmt.Println(dumps(object("path", absPath(out), "symbols", len(symbols), "rows", rows,
				"from", firstDay, "to", lastDay, "timespan", fmt.Sprintf("%d %s", multiplier, timespan),
				"empty", emptyList), 0))
		},
	}
	f := cmd.Flags()
	f.StringVar(&out, "out", "", "Output `FILE`: .csv, .ndjson, .jsonl, or .parquet. (required)")
	f.StringVar(&end, "to", "today", "Last day of the range.")
	f.StringVar(&timespan, "timespan", "day", "Bar size: "+strings.Join(core.Timespans, ", ")+".")
	f.IntVar(&multiplier, "multiplier", 1, "Number of timespans in one bar (1 or more).")
	f.IntVar(&workers, "workers", 4, "Symbols to fetch at the same time (1 to 16).")
	f.StringVar(&apiKey, "api-key", "", "Override the API key.")
	f.StringVar(&baseURL, "base-url", core.DefaultBase, "Override the API base URL.")
	cmd.MarkFlagRequired("out")
	return cmd
}

// fetchAll fetches the symbols of todo with workers at the same time. It prints
// one line per symbol as each one ends. It returns the sorted failed symbols
// and the symbols with no bars.
func fetchAll(c *core.Client, todo []string, workers, multiplier int, timespan, first, last, parts string) ([]string, []string) {
	var mu sync.Mutex
	var failed, empty []string
	jobs := make(chan string)
	var wg sync.WaitGroup
	for range min(workers, max(len(todo), 1)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for symbol := range jobs {
				count, err := fetchSymbol(c, symbol, multiplier, timespan, first, last, parts)
				mu.Lock()
				if err != nil {
					failed = append(failed, symbol)
					fmt.Fprintf(os.Stderr, "%s: failed: %v\n", symbol, err)
				} else {
					fmt.Fprintf(os.Stderr, "%s: %d bars\n", symbol, count)
					if count == 0 {
						empty = append(empty, symbol)
					}
				}
				mu.Unlock()
			}
		}()
	}
	for _, s := range todo {
		jobs <- s
	}
	close(jobs)
	wg.Wait()
	sort.Strings(failed)
	return failed, empty
}
