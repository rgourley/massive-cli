package main

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/rgourley/massive-cli/internal/core"
)

var wordmark = []string{
	"███╗   ███╗ █████╗ ███████╗███████╗██╗██╗   ██╗███████╗",
	"████╗ ████║██╔══██╗██╔════╝██╔════╝██║██║   ██║██╔════╝",
	"██╔████╔██║███████║███████╗███████╗██║██║   ██║█████╗",
	"██║╚██╔╝██║██╔══██║╚════██║╚════██║██║╚██╗ ██╔╝██╔══╝",
	"██║ ╚═╝ ██║██║  ██║███████║███████║██║ ╚████╔╝ ███████╗",
	"╚═╝     ╚═╝╚═╝  ╚═╝╚══════╝╚══════╝╚═╝  ╚═══╝  ╚══════╝",
}

// smallWordmark is used when the terminal is narrower than wideWordmarkColumns.
var smallWordmark = []string{"█▀▄▀█ ▄▀█ █▀ █▀ █ █ █ █▀▀", "█ ▀ █ █▀█ ▄█ ▄█ █ ▀▄▀ ██▄"}

const (
	wideWordmarkColumns = 60
	docsURL             = "https://massive.com/docs"
	keysURL             = "https://massive.com/dashboard/keys"
	welcomeColumn       = 40
	wrapWidth           = 60
)

var markets = []string{"stocks", "options", "indices", "crypto", "forex", "futures"}

type section struct {
	title    string
	commands []string
}

// handSections are the hand-written commands by section, for `massive --help` and the welcome screen.
// The first section comes before the REST groups. The others come after them.
var handSections = []section{
	{"Start here", []string{"find", "quote", "chart", "get"}},
	{"Live", []string{"watch", "chain", "movers", "news", "alert", "ws"}},
	{"Data jobs", []string{"files", "backfill"}},
	{"Setup and help", []string{"config", "plan", "doctor", "api", "agent", "mcp", "spec", "completion"}},
}

// summaries are the one-line summaries of the hand-written commands in `massive --help`.
var summaries = map[string]string{
	"watch":      "Live quote board across stocks, options, crypto, and forex",
	"chain":      "Live options chain with IV, delta, open interest, and volume",
	"movers":     "Live board of today's top gainers and losers",
	"chart":      "Candles, with --sma, --ema, --rsi, and --macd; or compare symbols",
	"quote":      "One short price line per symbol",
	"news":       "Recent headlines for a ticker, or for all",
	"ws":         "Stream WebSocket channels; record and replay them",
	"files":      "Browse, download, and query S3 flat files with SQL",
	"backfill":   "Pull bar history for many symbols into one file",
	"alert":      "Wait until a price condition is true",
	"find":       "Find a ticker from a name, even misspelled: find nvidea, find bitcoin",
	"api":        "Search the commands and describe one",
	"get":        "Any REST path you already know, e.g. /v2/aggs/ticker/AAPL/prev",
	"plan":       "Show what this key can reach",
	"doctor":     "Check the install, key, connection, and clock",
	"config":     "Store credentials in the keychain; manage profiles",
	"spec":       "Update the OpenAPI spec the commands come from",
	"mcp":        "MCP server for agents that have no shell",
	"agent":      "Install the guide for Claude Code, Codex, and Cursor",
	"completion": "Tab completion: massive completion install",
}

// agentGuidance is at the top of the help in a pipe. Agents read the help with
// `| head -30`, so the lines that save the most turns come first.
const agentGuidance = `For agents: output is JSON in a pipe, and commands never prompt.
  massive get <REST path>       GET any path of the Massive REST API (formerly Polygon.io),
                                e.g. massive get /v2/aggs/ticker/MSFT/prev -p adjusted=true
                                It adds the key, retries, and paging (--all). Use it when you know the path.
  massive api search <words>    find a command across REST, WebSocket, and flat files
  massive api describe CMD...   a command's arguments and response fields
  massive find <name>           a ticker from a name: stocks, crypto, forex, indices
  massive plan                  what the API key can reach (REST, WebSocket, flat files)
  massive agent guide           the full guide: exit codes, dates, filters, flat-file SQL
  MASSIVE_ERROR_FORMAT=json     errors as one JSON object on stderr`

// sections returns the commands of names by section, in display order: the first
// hand-written section, the market groups, the other REST groups, then the
// other hand-written sections.
func sections(names []string) []section {
	present := map[string]bool{}
	for _, n := range names {
		present[n] = true
	}
	named := map[string]bool{}
	for _, s := range handSections {
		for _, n := range s.commands {
			named[n] = true
		}
	}
	var marketList, reference []string
	for _, m := range markets {
		if present[m] {
			marketList = append(marketList, m)
		}
	}
	for _, n := range names {
		if !named[n] && !slices.Contains(markets, n) {
			reference = append(reference, n)
		}
	}
	sort.Strings(reference)
	var out []section
	for i, s := range handSections {
		if i == 1 {
			out = append(out, section{"Markets", marketList}, section{"Other data", reference})
		}
		var keep []string
		for _, n := range s.commands {
			if present[n] {
				keep = append(keep, n)
			}
		}
		out = append(out, section{s.title, keep})
	}
	return slices.DeleteFunc(out, func(s section) bool { return len(s.commands) == 0 })
}

func commandNames(root *cobra.Command) []string {
	var names []string
	for _, c := range root.Commands() {
		if !c.Hidden && c.Name() != "help" {
			names = append(names, c.Name())
		}
	}
	return names
}

func styled(text string, codes string) string {
	if core.NoColor() {
		return text
	}
	return "\x1b[" + codes + "m" + text + "\x1b[0m"
}

// brandCode returns the ANSI code of the brand blue: exact RGB on a truecolor
// terminal, else the nearest 256-color index.
func brandCode() string {
	ct := strings.ToLower(os.Getenv("COLORTERM"))
	if ct == "truecolor" || ct == "24bit" {
		return "1;38;2;21;93;252"
	}
	return "1;38;5;27"
}

func rows(pairs [][2]string) []string {
	var out []string
	for _, p := range pairs {
		out = append(out, "  "+styled(fmt.Sprintf("%-*s", welcomeColumn, p[0]), "1")+styled(p[1], "2"))
	}
	return out
}

func wrap(words []string, width int) []string {
	var lines []string
	line := ""
	for _, w := range words {
		if line != "" && len(line)+1+len(w) > width {
			lines = append(lines, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += w
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

// welcomeScreen returns the screen that `massive` prints with no command on a terminal.
func welcomeScreen(names []string, hasKey bool) []string {
	var lines []string
	if os.Getenv("MASSIVE_NO_BANNER") == "" {
		mark := smallWordmark
		if w, _, err := term.GetSize(int(os.Stdout.Fd())); err != nil || w >= wideWordmarkColumns {
			mark = wordmark
		}
		// Only the wordmark is brand blue. Small text in this blue is hard to read on a dark theme.
		for _, row := range mark {
			lines = append(lines, styled(row, brandCode()))
		}
	}
	lines = append(lines, styled("Unofficial CLI for the Massive API. v"+core.Version, "2"),
		styled("Build something Massive.", "1"), "")
	if !hasKey {
		lines = append(lines, styled("Get started", "1"))
		lines = append(lines, rows([][2]string{{"massive config set", "store your API key"},
			{"export MASSIVE_API_KEY=...", "or use the environment"}})...)
		lines = append(lines, "  "+styled("Get a key at "+keysURL, "2"), "")
	}
	lines = append(lines, styled("Try", "1"))
	if hasKey {
		lines = append(lines, rows([][2]string{{"massive", "search every command as you type"}})...)
	}
	lines = append(lines, rows([][2]string{
		{"massive find apple", "a ticker from a name"},
		{"massive quote AAPL NVDA X:BTCUSD", "one price line per symbol"},
		{"massive chart AAPL 1y --sma 50", "candles with a moving average"},
		{"massive stocks prev AAPL", "any endpoint: market, then command"},
		{"massive api search short interest", "find the command for some data"},
	})...)
	lines = append(lines, "", styled("Live", "1"))
	lines = append(lines, rows([][2]string{
		{"massive watch AAPL NVDA X:BTCUSD", "quote board"},
		{"massive movers", "today's gainers and losers"},
		{"massive chain SPY", "options chain"},
	})...)
	lines = append(lines, "", styled("Commands", "1"))
	for _, s := range sections(names) {
		for i, chunk := range wrap(s.commands, wrapWidth) {
			head := strings.Repeat(" ", 16)
			if i == 0 {
				head = styled(fmt.Sprintf("%-16s", s.title), "1")
			}
			lines = append(lines, "  "+head+chunk)
		}
	}
	lines = append(lines, "", "Run "+styled("massive <command> --help", "1")+" for details. Docs: "+docsURL)
	return lines
}

// rootHelp prints the root help with the commands by section.
func rootHelp(root *cobra.Command) {
	if core.StdoutIsTerminal() {
		fmt.Println(root.Long)
	} else {
		fmt.Println(strings.SplitN(root.Long, "\n", 2)[0])
		fmt.Println()
		fmt.Println(agentGuidance)
	}
	fmt.Println()
	fmt.Println("Usage:\n  massive [flags] <command> [args]")
	w := 0
	for _, n := range commandNames(root) {
		w = max(w, len(n))
	}
	for _, s := range sections(commandNames(root)) {
		fmt.Printf("\n%s:\n", s.title)
		for _, n := range s.commands {
			fmt.Printf("  %-*s  %s\n", w, n, commandSummary(root, n))
		}
	}
	fmt.Printf("\nFlags:\n%s", root.LocalFlags().FlagUsages())
	fmt.Println("\nRun `massive <command> --help` for details. Docs: " + docsURL)
}

func commandSummary(root *cobra.Command, name string) string {
	if s, ok := summaries[name]; ok {
		return s
	}
	for _, c := range root.Commands() {
		if c.Name() == name {
			return c.Short
		}
	}
	return ""
}
