// Package live holds the commands watch, chain, movers, chart, quote, and alert:
// the live screens, the charts, and the one-line quotes.
package live

import (
	"encoding/json"
	"image/color"
	"math"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
	"github.com/rgourley/massive-cli/internal/symbols"
)

// missing is the text of an absent value in a table cell.
const missing = "\u2014"

// Commands returns the commands of this package.
func Commands(app *core.App) []*cobra.Command {
	return []*cobra.Command{watchCommand(), chainCommand(), moversCommand(), chartCommand(),
		quoteCommand(), alertCommand()}
}

// pen paints text with a Lip Gloss style when its value is true.
type pen bool

func (p pen) paint(text string, s lipgloss.Style) string {
	if !p {
		return text
	}
	return s.Render(text)
}

// screenColor returns the pen of a screen on a terminal. It paints when NO_COLOR is not set.
func screenColor() pen { return pen(os.Getenv("NO_COLOR") == "") }

// outputColor returns the pen of stdout. It paints when stdout is a terminal and NO_COLOR is not set.
func outputColor() pen { return pen(!core.NoColor()) }

var (
	bold    = lipgloss.NewStyle().Bold(true)
	dim     = lipgloss.NewStyle().Faint(true)
	colorOf = map[string]color.Color{
		"red": lipgloss.Red, "green": lipgloss.Green, "yellow": lipgloss.Yellow, "blue": lipgloss.Blue,
		"magenta": lipgloss.Magenta, "cyan": lipgloss.Cyan, "bright_magenta": lipgloss.BrightMagenta,
		"bright_cyan": lipgloss.BrightCyan,
	}
)

// fg returns a style with the named terminal color as the foreground.
func fg(name string) lipgloss.Style { return lipgloss.NewStyle().Foreground(colorOf[name]) }

// brand returns the brand blue #155dfc. A truecolor terminal gets the exact
// value. Other terminals get the nearest 256-color index.
func brand() color.Color {
	switch strings.ToLower(os.Getenv("COLORTERM")) {
	case "truecolor", "24bit":
		return lipgloss.Color("#155dfc")
	}
	return lipgloss.Color("27")
}

// interactive reports whether stdin and stdout are terminals, so a live screen can run.
func interactive() bool {
	return core.StdoutIsTerminal() && term.IsTerminal(int(os.Stdin.Fd()))
}

// termSize returns the terminal columns and lines. COLUMNS and LINES win, then
// the size of stdout, then the fallback values.
func termSize(fallbackW, fallbackH int) (int, int) {
	w, _ := strconv.Atoi(os.Getenv("COLUMNS"))
	h, _ := strconv.Atoi(os.Getenv("LINES"))
	if w <= 0 || h <= 0 {
		if tw, th, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
			if w <= 0 {
				w = tw
			}
			if h <= 0 {
				h = th
			}
		}
	}
	if w <= 0 {
		w = fallbackW
	}
	if h <= 0 {
		h = fallbackH
	}
	return w, h
}

// pyRepr returns a value the way Python's str() prints it: None for nil.
func pyRepr(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case json.Number:
		return jsonx.PythonNumber(t)
	case string:
		return t
	}
	return jsonx.MustMarshal(v, 0)
}

// orElse returns the first truthy value, else the last value, like Python's `a or b or c`.
func orElse(values ...any) any {
	for _, v := range values {
		if jsonx.Truthy(v) {
			return v
		}
	}
	return values[len(values)-1]
}

// fixed returns v with prec decimals, like Python's f"{v:.{prec}f}".
func fixed(v float64, prec int) string { return strconv.FormatFloat(v, 'f', prec, 64) }

// signed returns v with prec decimals and a sign, like Python's f"{v:+.{prec}f}".
func signed(v float64, prec int) string {
	s := fixed(v, prec)
	if !strings.HasPrefix(s, "-") {
		s = "+" + s
	}
	return s
}

// group puts thousands separators into the integer part of a formatted number.
func group(s string) string {
	sign := ""
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		sign, s = s[:1], s[1:]
	}
	whole, frac, hasFrac := strings.Cut(s, ".")
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if hasFrac {
		return sign + b.String() + "." + frac
	}
	return sign + b.String()
}

// shortG returns v like Python's f"{v:g}": at most 6 significant digits.
func shortG(v float64) string { return strconv.FormatFloat(v, 'g', 6, 64) }

// runeLen returns the number of code points in s. Python's len() gives the same number.
func runeLen(s string) int { return utf8.RuneCountInString(s) }

// padRight pads s with spaces on the right to w code points.
func padRight(s string, w int) string {
	if n := runeLen(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

// padLeft pads s with spaces on the left to w code points.
func padLeft(s string, w int) string {
	if n := runeLen(s); n < w {
		return strings.Repeat(" ", w-n) + s
	}
	return s
}

// center centers s in w code points with fill, like Python's str.center.
func center(s string, w int, fill string) string {
	marg := w - runeLen(s)
	if marg <= 0 {
		return s
	}
	left := marg/2 + (marg & w & 1)
	return strings.Repeat(fill, left) + s + strings.Repeat(fill, marg-left)
}

// roundHalfEven rounds like Python's round(): a tie goes to the even integer.
func roundHalfEven(v float64) int { return int(math.RoundToEven(v)) }

// checkMin exits with a usage error when the flag is set below low.
func checkMin(cmd *cobra.Command, flag string, value, low float64) {
	if cmd.Flags().Changed(flag) && value < low {
		core.Dief(core.ExitUsage, "error: --%s must be %s or more. Got %s.", flag, shortG(low), shortG(value))
	}
}

// checkChoice exits with a usage error when value is not one of choices.
func checkChoice(name, value string, choices []string) {
	for _, c := range choices {
		if value == c {
			return
		}
	}
	core.Dief(core.ExitUsage, "error: %s %q is not one of %s.", name, value, strings.Join(choices, ", "))
}

// keyFlags adds --api-key and --base-url to cmd.
func keyFlags(cmd *cobra.Command, apiKey, baseURL *string) {
	cmd.Flags().StringVar(apiKey, "api-key", "", "Override the API key.")
	cmd.Flags().StringVar(baseURL, "base-url", core.DefaultBase, "Override the API base URL.")
}

// requireKeyShort exits when key is empty. watch and chart print this message.
func requireKeyShort(key string) string {
	if key == "" {
		core.Die("error: no API key. Set MASSIVE_API_KEY, run `massive config set`, or pass --api-key.", core.ExitAuth)
	}
	return key
}

// resolveSymbols replaces each unknown stock ticker in list: on a terminal the user
// picks a close match, else the command exits 2 with the close matches.
// Without a key it changes nothing, so the command prints its own key error.
func resolveSymbols(key, base string, list []string) []string {
	if key == "" {
		return list
	}
	return symbols.Resolve(core.NewClient(key, base), list)
}

// completeTicker returns shell completions for a stock ticker argument.
func completeTicker(cmd *cobra.Command, toComplete string) ([]string, cobra.ShellCompDirective) {
	apiKey, _ := cmd.Flags().GetString("api-key")
	base, _ := cmd.Flags().GetString("base-url")
	var c *core.Client
	if key := core.ResolveKey(apiKey); key != "" {
		c = core.NewClient(key, base)
	}
	return symbols.Complete(c, toComplete)
}

// completeAnyTicker completes a ticker at each argument position.
func completeAnyTicker(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	return completeTicker(cmd, toComplete)
}

// completeFirstTicker completes a ticker as the first argument only.
func completeFirstTicker(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return completeTicker(cmd, toComplete)
}

// unique returns the upper-case symbols without repeats, in their first order.
func unique(symbols []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range symbols {
		u := strings.ToUpper(s)
		if !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out
}
