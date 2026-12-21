package symbols

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

const suggestions = 5

// Resolve returns symbols with each unknown ticker replaced.
//
// Stocks, crypto (X:), forex (C:), and indices (I:) are checked. An options
// contract (O:) is not checked. A symbol that is not in the ticker list of its
// market, and that the API does not know, is unknown. On a terminal the user picks a close match from a list. In a pipe,
// or for an agent, the command exits 2 with the close matches in the error.
// When the API cannot tell whether a ticker exists, the symbol stays as it is.
func Resolve(c *core.Client, symbols []string) []string {
	out := append([]string(nil), symbols...)
	indexes := map[string][]string{}
	var check []int // the symbols that are not in a cached index
	for i, s := range out {
		marketName, ok := MarketOfSymbol(s)
		if !ok {
			continue
		}
		if _, loaded := indexes[marketName]; !loaded {
			indexes[marketName] = Known(marketName)
		}
		if !InIndex(indexes[marketName], s) {
			check = append(check, i)
		}
	}
	lists := map[string][]Ticker{} // the full lists, loaded only for suggestions
	// No cached list, or a ticker that is not in it (OTC, delisted, or new): one
	// small request tells whether it exists. The requests run at the same time.
	missing := missingTickers(c, out, check)
	for _, i := range check {
		if !missing[i] {
			continue // a real ticker, or the API cannot tell and the command reports the error
		}
		s := out[i]
		marketName, _ := MarketOfSymbol(s)
		list, loaded := lists[marketName]
		if !loaded {
			list = Cached(marketName)
		}
		// The full list loads only for a symbol that does not exist, because only then
		// does it need suggestions.
		if list == nil {
			var err error
			if list, err = List(c, marketName); err != nil {
				unknown(s, nil)
			}
			lists[marketName] = list
		}
		out[i] = replace(s, Match(list, s, suggestions))
	}
	return out
}

// existsWorkers is the number of existence requests that run at the same time.
const existsWorkers = 8

// missingTickers returns the indexes in check of the symbols that the API says do not exist.
func missingTickers(c *core.Client, symbols []string, check []int) map[int]bool {
	missing := map[int]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, existsWorkers)
	for _, i := range check {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			if ok, err := Exists(c, symbols[i]); !ok && err == nil {
				mu.Lock()
				missing[i] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return missing
}

// replace returns the ticker that the user picks for the unknown symbol. It exits when no pick is possible.
func replace(symbol string, near []Ticker) string {
	if len(near) > 0 && interactive() {
		if picked, ok := pick(symbol, near); ok {
			return picked
		}
		core.Dief(core.ExitUsage, "error: %s is not a ticker. No ticker picked.", symbol)
	}
	unknown(symbol, near)
	return ""
}

// unknown exits 2 with the close matches. A JSON error lists them in "suggestions".
func unknown(symbol string, near []Ticker) {
	msg := fmt.Sprintf("error: %s is not a ticker, and no name is close. Run `massive find <name>`.", symbol)
	if len(near) > 0 {
		msg = fmt.Sprintf("error: %s is not a ticker. Did you mean %s (%s)?", symbol, near[0].Ticker, near[0].Name)
		if len(near) > 1 {
			var more []string
			for _, t := range near[1:] {
				more = append(more, t.Ticker)
			}
			msg += " Other matches: " + strings.Join(more, ", ") + "."
		}
		msg += fmt.Sprintf(" Run `massive find %s` for more.", strings.ToLower(symbol))
	}
	core.Die(msg, core.ExitUsage, core.Detail{Key: "suggestions", Value: suggestionsJSON(near)})
}

func suggestionsJSON(near []Ticker) any {
	if len(near) == 0 {
		return nil
	}
	out := make([]any, len(near))
	for i, t := range near {
		o := jsonx.NewObject()
		o.Set("ticker", t.Ticker)
		o.Set("name", t.Name)
		out[i] = o
	}
	return out
}

// interactive reports whether a person can answer a picker: stdin and stdout are terminals.
func interactive() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// chooseModel is a list that the user moves through with the arrow keys and picks from with Enter.
type chooseModel struct {
	header, footer string
	items          []string
	cursor         int
	chosen         int
	done           bool
	interrupted    bool
}

func (m *chooseModel) Init() tea.Cmd { return nil }

func (m *chooseModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "up", "k", "shift+tab":
		m.cursor = (m.cursor + len(m.items) - 1) % len(m.items)
	case "down", "j", "tab":
		m.cursor = (m.cursor + 1) % len(m.items)
	case "enter":
		m.chosen, m.done = m.cursor, true
		return m, tea.Quit
	case "esc", "q":
		m.done = true
		return m, tea.Quit
	case "ctrl+c":
		m.done, m.interrupted = true, true
		return m, tea.Quit
	}
	return m, nil
}

func (m *chooseModel) View() tea.View {
	if m.done {
		return tea.NewView("") // the list goes away after the pick
	}
	lines := []string{m.header}
	for i, item := range m.items {
		if i == m.cursor {
			lines = append(lines, core.Bold("> "+item))
		} else {
			lines = append(lines, "  "+item)
		}
	}
	return tea.NewView(strings.Join(append(lines, core.Dim(m.footer)), "\n"))
}

// choose shows items and returns the index of the item the user picks. It
// returns false when the user cancels with Esc or q. Ctrl-C exits 130.
func choose(header string, items []string, footer string) (int, bool) {
	m := &chooseModel{header: header, footer: footer, items: items, chosen: -1}
	_, err := tea.NewProgram(m).Run()
	if errors.Is(err, tea.ErrInterrupted) || m.interrupted {
		os.Exit(core.ExitInterrupt)
	}
	if err != nil {
		core.Dief(core.ExitError, "error: the picker failed: %v", err)
	}
	return m.chosen, m.chosen >= 0
}

// tickerRows returns one aligned line per ticker: the ticker, the name, the exchange, and the type.
func tickerRows(tickers []Ticker) []string {
	w := 0
	for _, t := range tickers {
		w = max(w, len(t.Ticker))
	}
	rows := make([]string, len(tickers))
	for i, t := range tickers {
		rows[i] = fmt.Sprintf("%-*s  %-34s  %-8s  %s", w, t.Ticker, core.FirstLine(t.Name, 34),
			ExchangeName(t.Exchange), TypeName(t.Type))
	}
	return rows
}

// pick shows the close matches of symbol and returns the chosen ticker. It returns false when the user cancels.
func pick(symbol string, near []Ticker) (string, bool) {
	i, ok := choose(core.Bold(symbol+" is not a ticker.")+" Pick one:", tickerRows(near), "↑↓ move · enter pick · esc cancel")
	if !ok {
		return "", false
	}
	fmt.Fprintf(os.Stderr, "%s -> %s\n", symbol, near[i].Ticker)
	return near[i].Ticker, true
}

// tickerAction is a command that find offers for a picked ticker.
type tickerAction struct {
	label string
	args  func(ticker string) []string
}

// tickerActions returns the commands that work for a ticker of market.
func tickerActions(market string) []tickerAction {
	out := []tickerAction{
		{"quote      the price and today's change", func(t string) []string { return []string{"quote", t} }},
		{"chart      candles you can explore with the arrow keys", func(t string) []string { return []string{"chart", t} }},
		{"watch      a live price board", func(t string) []string { return []string{"watch", t} }},
	}
	group := map[string]string{"stocks": "stocks", "crypto": "crypto", "fx": "forex", "indices": "indices"}[market]
	if group != "" {
		out = append(out, tickerAction{"details    name, market cap, and more", func(t string) []string { return []string{group, "details", t} }})
	}
	if market == "stocks" {
		out = append(out, tickerAction{"news       recent articles", func(t string) []string { return []string{"stocks", "news", "--ticker", t, "-o", "table"} }})
	}
	return append(out, tickerAction{"print      print the ticker and exit", nil})
}

// pickAndRun lets the user pick one of found, then a command for it, and runs that command.
func pickAndRun(found []Ticker) {
	i, ok := choose(core.Bold("Pick a ticker:"), tickerRows(found), "↑↓ move · enter pick · esc quit")
	if !ok {
		return
	}
	t := found[i]
	actions := tickerActions(t.Market)
	labels := make([]string, len(actions))
	for j, a := range actions {
		labels[j] = a.label
	}
	j, ok := choose(core.Bold(t.Ticker)+" "+core.Dim(t.Name)+" · what next?", labels, "↑↓ move · enter run · esc quit")
	if !ok {
		return
	}
	if actions[j].args == nil {
		fmt.Println(t.Ticker)
		return
	}
	args := actions[j].args(t.Ticker)
	fmt.Fprintln(os.Stderr, core.Dim("massive "+strings.Join(args, " ")))
	runSelf(args)
}

// runSelf runs this binary with args, connected to the terminal, and exits with its exit code.
func runSelf(args []string) {
	self, err := os.Executable()
	if err != nil {
		core.Dief(core.ExitError, "error: cannot find the massive binary: %v", err)
	}
	cmd := exec.Command(self, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.ExitCode())
		}
		core.Dief(core.ExitError, "error: massive %s failed: %v", strings.Join(args, " "), err)
	}
}

// Complete returns shell completions for a stock ticker that starts with toComplete.
// Each completion has the company name as its description. The ticker keeps the
// letter case the user typed, so the shell keeps it as a match.
func Complete(c *core.Client, toComplete string) ([]string, cobra.ShellCompDirective) {
	// KeepOrder keeps the ranked order: common stock and the most traded first, not A to Z.
	none := cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveKeepOrder
	marketName, ok := MarketOfSymbol(toComplete)
	if toComplete == "" || !ok {
		return nil, none
	}
	list := Cached(marketName)
	if list == nil && c != nil {
		list, _ = List(c, marketName) // a completion prints no error; no list gives no completions
	}
	prefix := strings.ToUpper(toComplete)
	lower := toComplete == strings.ToLower(toComplete)
	var found []Ticker
	for _, t := range list {
		if strings.HasPrefix(t.Ticker, prefix) {
			found = append(found, t)
		}
	}
	found = Match(found, body(prefix), 12)
	out := make([]string, len(found))
	for i, t := range found {
		name := t.Ticker
		if lower {
			name = strings.ToLower(name)
		}
		out[i] = name + "\t" + t.Name
	}
	return out, none
}

// FindCommand returns `massive find`: the tickers that match a name or a ticker.
func FindCommand() *cobra.Command {
	var limit int
	var marketFlag, apiKey, baseURL string
	cmd := &cobra.Command{
		Use:   "find NAME...",
		Short: "Find a ticker from a name or a ticker, misspelled or not.",
		Long: "Find a ticker from a name or a ticker, misspelled or not: stocks, crypto, forex, and indices.\n\n" +
			"  massive find nvidea          # NVDA, from a misspelled name\n" +
			"  massive find APPL            # AAPL, from a ticker typo\n" +
			"  massive find bitcoin         # X:BTCUSD\n" +
			"  massive find euro            # C:EURUSD\n" +
			"  massive find s&p 500         # I:SPX\n\n" +
			"The match runs on the lists of active tickers, which the CLI keeps for one day. " +
			"Common stock comes before ETFs, a pair in US dollars comes first, and the most traded comes first. " +
			"On a terminal you pick a ticker with the arrow keys, then a command for it: chart, quote, watch, details, or news. " +
			"In a pipe it prints JSON.",
		Args: core.ArgsOrAsk(cobra.MinimumNArgs(1)),
		Run: func(cmd *cobra.Command, args []string) {
			if len(args) == 0 {
				args = core.Ask("NAME", "a company or coin, e.g. apple or bitcoin")
			}
			if limit < 1 {
				core.Die("error: --limit must be 1 or more.", core.ExitUsage)
			}
			names := []string{"stocks", "crypto", "fx", "indices"}
			if marketFlag != "all" {
				m, ok := marketOf(marketFlag)
				if !ok {
					core.Dief(core.ExitUsage, "error: --market %q is not one of %s.", marketFlag, strings.Join(MarketNames, ", "))
				}
				names = []string{m.name}
			}
			c := core.NewClient(core.RequireKey(core.ResolveKey(apiKey)), baseURL)
			list, err := ListAll(c, names)
			if err != nil {
				core.Fail(err)
			}
			found := Match(list, strings.Join(args, " "), limit)
			if !core.StdoutIsTerminal() {
				fmt.Println(jsonx.MustMarshal(AsJSON(found), 2))
				return
			}
			if len(found) == 0 {
				fmt.Fprintln(os.Stderr, "no matches. Try fewer words, or `massive reference tickers --search <words>`.")
				os.Exit(core.ExitError)
			}
			if interactive() {
				pickAndRun(found)
				return
			}
			rows := make([]*jsonx.Object, len(found))
			for i, t := range found {
				o := jsonx.NewObject()
				o.Set("ticker", t.Ticker)
				o.Set("name", t.Name)
				o.Set("market", MarketLabel(t.Market))
				o.Set("exchange", ExchangeName(t.Exchange))
				o.Set("type", TypeName(t.Type))
				rows[i] = o
			}
			core.PrintTable(rows, []string{"ticker", "name", "market", "exchange", "type"})
		},
	}
	cmd.Flags().IntVar(&limit, "limit", maxResults, "The number of matches to show.")
	cmd.Flags().StringVar(&marketFlag, "market", "all", "all, stocks, crypto, forex, or indices.")
	cmd.RegisterFlagCompletionFunc("market", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return MarketNames, cobra.ShellCompDirectiveNoFileComp
	})
	cmd.Flags().StringVar(&apiKey, "api-key", "", "Override the API key.")
	cmd.Flags().StringVar(&baseURL, "base-url", core.DefaultBase, "Override the API base URL.")
	return cmd
}
