package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/tools"
)

// The palette is what bare `massive` opens on a terminal when an API key is
// set. The user types what they want ("moving average", "bitcoin", "short
// interest") and the list narrows to the matching commands. Enter picks one,
// and the CLI asks for the rest of the command line. Before the user types,
// the list starts with examples that run at once. Esc prints the full command list.

const paletteRows = 10

// paletteExamples are complete command lines. The empty palette shows them
// first, and Enter on one runs it with no more input.
var paletteExamples = []tools.Match{
	{Command: "quote AAPL NVDA X:BTCUSD", Summary: "prices for three markets at once"},
	{Command: "chart AAPL", Summary: "candles; the arrow keys change the range"},
	{Command: "find bitcoin", Summary: "a ticker from a name, then what to do with it"},
	{Command: "watch AAPL NVDA", Summary: "a live price board"},
	{Command: "news TSLA", Summary: "the latest headlines"},
}

type paletteModel struct {
	ix          *tools.Index
	query       string
	results     []tools.Match
	examples    int // the number of examples at the top of results
	cursor      int
	chosen      *tools.Match
	ready       bool // the chosen line is an example, so it runs as is
	showList    bool
	interrupted bool
	done        bool
}

func (m *paletteModel) Init() tea.Cmd { return nil }

func (m *paletteModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "ctrl+c":
		m.interrupted, m.done = true, true
		return m, tea.Quit
	case "esc":
		m.showList, m.done = true, true
		return m, tea.Quit
	case "enter":
		if len(m.results) > 0 {
			m.chosen, m.done = &m.results[m.cursor], true
			m.ready = m.cursor < m.examples
			return m, tea.Quit
		}
	case "up", "ctrl+p", "shift+tab":
		if n := min(len(m.results), paletteRows); n > 0 {
			m.cursor = (m.cursor + n - 1) % n
		}
	case "down", "ctrl+n", "tab":
		if n := min(len(m.results), paletteRows); n > 0 {
			m.cursor = (m.cursor + 1) % n
		}
	case "backspace":
		if m.query != "" {
			_, size := utf8.DecodeLastRuneInString(m.query)
			m.setQuery(m.query[:len(m.query)-size])
		}
	case "ctrl+u":
		m.setQuery("")
	default:
		if key.Text != "" && key.Mod&(tea.ModCtrl|tea.ModAlt) == 0 {
			m.setQuery(m.query + key.Text)
		}
	}
	return m, nil
}

func (m *paletteModel) setQuery(q string) {
	m.query, m.cursor, m.examples = q, 0, 0
	m.results = m.ix.Find(q)
	if strings.TrimSpace(q) == "" {
		m.examples = len(paletteExamples)
		m.results = append(append([]tools.Match(nil), paletteExamples...), m.results...)
	}
}

func (m *paletteModel) View() tea.View {
	if m.done {
		return tea.NewView("") // the palette goes away after a pick
	}
	return tea.NewView(strings.Join(paletteLines(m.query, m.results, m.examples, m.cursor), "\n"))
}

// paletteLines returns the palette text: the query line, up to paletteRows matches, and the keys.
// When examples is above 0, the first examples results show under "Try" and the rest under "Commands".
func paletteLines(query string, results []tools.Match, examples, cursor int) []string {
	lines := []string{
		core.Dim("What do you want? e.g. moving average, bitcoin, short interest, treasury yields"),
		core.Bold("massive › ") + query + "▏",
	}
	shown := results[:min(len(results), paletteRows)]
	w := 0
	for _, r := range shown {
		w = max(w, len(r.Command))
	}
	for i, r := range shown {
		switch {
		case examples > 0 && i == 0:
			lines = append(lines, core.Bold("Try"))
		case examples > 0 && i == examples:
			lines = append(lines, core.Bold("Commands"))
		}
		line := fmt.Sprintf("%-*s  %s", w, r.Command, core.Dim(core.FirstLine(r.Summary, 70)))
		if i == cursor {
			lines = append(lines, core.Bold("› "+fmt.Sprintf("%-*s", w, r.Command))+"  "+core.Dim(core.FirstLine(r.Summary, 70)))
			continue
		}
		lines = append(lines, "  "+line)
	}
	if len(shown) == 0 {
		lines = append(lines, core.Dim("  no matches. Try other words."))
	}
	if extra := len(results) - len(shown); extra > 0 {
		lines = append(lines, core.Dim(fmt.Sprintf("  and %d more; type more words", extra)))
	}
	return append(lines, core.Dim("↑↓ choose · enter pick · esc all commands · ctrl-c quit"))
}

// runPalette shows the palette. It returns the command line to run, or nil
// when the user pressed Esc. Ctrl-C exits 130.
func runPalette(root *cobra.Command, app *core.App) []string {
	var first []tools.Match
	for _, s := range handSections {
		for _, name := range s.commands {
			first = append(first, tools.Match{Command: name, Summary: summaries[name]})
		}
	}
	m := &paletteModel{ix: tools.NewIndex(app, first)}
	m.setQuery("")
	_, err := tea.NewProgram(m).Run()
	if errors.Is(err, tea.ErrInterrupted) || m.interrupted {
		os.Exit(core.ExitInterrupt)
	}
	if err != nil {
		core.Dief(core.ExitError, "error: the command palette failed: %v", err)
	}
	if m.chosen == nil {
		return nil
	}
	words := strings.Fields(m.chosen.Command)
	if m.ready {
		fmt.Fprintln(os.Stderr, core.Dim("massive "+m.chosen.Command))
		return words
	}
	// Ask for the rest of the line. A REST command asks for its own missing
	// arguments, so Enter alone is enough for it.
	if target, _, ferr := root.Find(words); ferr == nil && target != root {
		fmt.Fprintln(os.Stderr, core.Dim("usage: "+target.UseLine()))
	}
	fmt.Fprint(os.Stderr, core.Bold("massive "+m.chosen.Command+" "))
	line, rerr := bufio.NewReader(os.Stdin).ReadString('\n')
	if rerr != nil && line == "" {
		fmt.Fprintln(os.Stderr)
		os.Exit(core.ExitInterrupt) // Ctrl-D: nothing to run
	}
	rest, serr := splitArgs(line)
	if serr != nil {
		core.Dief(core.ExitUsage, "error: %v.", serr)
	}
	return append(words, rest...)
}

// splitArgs splits a command line into words, the way a shell does for
// spaces, single quotes, double quotes, and a backslash before a character.
func splitArgs(line string) ([]string, error) {
	var out []string
	var word strings.Builder
	inWord, quote, escaped := false, rune(0), false
	for _, r := range strings.TrimSpace(line) {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped, inWord = true, true
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			if inWord {
				out = append(out, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("a %c quote is not closed", quote)
	}
	if inWord {
		out = append(out, word.String())
	}
	return out, nil
}
