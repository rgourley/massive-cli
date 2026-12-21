package live

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

// `massive quote` prints one short line per symbol. `massive alert` waits for a
// price condition. Both read the universal snapshot through the watch rows, so a
// price comes from the same source and shows the same age.

const staleSeconds = 15 * 60 // a price older than this shows its age

var (
	conditionNames = []string{"above", "below", "change-above", "change-below"}
	durationForm   = regexp.MustCompile(`^(\d+(?:\.\d+)?)([smhd]?)$`)
	durationUnit   = map[string]float64{"": 1, "s": 1, "m": 60, "h": 3600, "d": 86400}
)

// conditionMet reports whether the condition is true for the row.
func conditionMet(condition string, row *jsonx.Object, value float64) bool {
	switch condition {
	case "above", "below":
		last, ok := jsonx.Float(row.Value("last"))
		return ok && ((condition == "above" && last >= value) || (condition == "below" && last <= value))
	case "change-above", "change-below":
		pct, ok := jsonx.Float(row.Value("change_percent"))
		return ok && ((condition == "change-above" && pct >= value) || (condition == "change-below" && pct <= value))
	}
	return false
}

// shortLine returns one line such as `AAPL 346.83 -1.17%`, with the age when the price is stale.
func shortLine(row *jsonx.Object, now time.Time, p pen) string {
	symbol := pyRepr(row.Value("symbol"))
	if jsonx.Truthy(row.Value("error")) {
		return symbol + " " + p.paint(jsonx.String(row.Value("message")), dim)
	}
	text := p.paint(symbol, bold) + " " + fmtPrice(row.Value("last"), jsonx.String(row.Value("type")))
	if pct, ok := jsonx.Float(row.Value("change_percent")); ok {
		text += " " + p.paint(signed(pct, 2)+"%", fg(upDown(pct >= 0)))
	}
	if ms, ok := jsonx.Int(row.Value("as_of")); ok && ms != 0 {
		if float64(now.UnixMilli()-ms)/1000 > staleSeconds {
			text += " " + p.paint("("+ageText(ms, now.UnixMilli())+" old)", dim)
		}
	}
	return text
}

// parseDuration returns seconds for a form such as 90, 90s, 30m, 2h, or 1d.
func parseDuration(flag, text string) float64 {
	m := durationForm.FindStringSubmatch(strings.ToLower(strings.TrimSpace(text)))
	if m == nil {
		core.Dief(core.ExitUsage, "error: --%s must be a number of seconds or a form such as 30m, 2h, 1d. Got %q.",
			flag, text)
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		core.Dief(core.ExitUsage, "error: --%s: %v", flag, err)
	}
	return n * durationUnit[m[2]]
}

// notify shows a macOS notification. It does nothing on other systems.
func notify(title, message string) {
	if runtime.GOOS != "darwin" {
		return
	}
	script := "display notification " + jsonx.MustMarshal(message, 0) + " with title " + jsonx.MustMarshal(title, 0)
	if out, err := exec.Command("osascript", "-e", script).CombinedOutput(); err != nil {
		core.Warn("the notification failed: %v %s", err, strings.TrimSpace(string(out)))
	}
}

// forwardHit posts the trigger as JSON to target. A failure prints a warning.
func forwardHit(target string, body string) {
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Post(target, "application/json", bytes.NewBufferString(body))
	if err != nil {
		core.Warn("POST %s failed: %v", target, err)
		return
	}
	resp.Body.Close()
}

func quoteCommand() *cobra.Command {
	var output, apiKey, baseURL string
	cmd := &cobra.Command{
		Use:   "quote SYMBOL...",
		Short: "Print one short line per symbol, e.g. `AAPL 346.83 -1.17%`.",
		Long: "Print one short line per symbol, e.g. `AAPL 346.83 -1.17%`.\n\n" +
			"A price older than 15 minutes shows its age, e.g. `(2h old)`. Use it in a shell prompt, " +
			"a tmux status line, or a menu-bar tool.",
		Args:              core.ArgsOrAsk(cobra.MinimumNArgs(1)),
		ValidArgsFunction: completeAnyTicker,
		Run: func(cmd *cobra.Command, args []string) {
			if len(args) == 0 {
				args = core.Ask("SYMBOL", "e.g. AAPL NVDA X:BTCUSD")
			}
			checkChoice("--output", output, []string{"line", "json"})
			key := core.RequireKey(core.ResolveKey(apiKey))
			c := snapshotClient(key, baseURL)
			rows := snapshotRows(c, resolveSymbols(key, baseURL, unique(args)))
			if output == "json" {
				fmt.Println(jsonx.MustMarshal(objectsToAny(rows), 2))
				return
			}
			p := outputColor()
			for _, row := range rows {
				fmt.Println(shortLine(row, time.Now(), p))
			}
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "line", "One short line per symbol (line), or the full rows as JSON (json).")
	keyFlags(cmd, &apiKey, &baseURL)
	return cmd
}

func alertCommand() *cobra.Command {
	var every, timeout, forward, apiKey, baseURL string
	var notifyFlag bool
	cmd := &cobra.Command{
		Use:   "alert SYMBOL {above|below|change-above|change-below} VALUE",
		Short: "Wait until a price condition is true, then print it as JSON and exit 0.",
		Long: "Wait until a price condition is true, then print it as JSON and exit 0.\n\n" +
			"Conditions: above and below compare the last price to VALUE. change-above and change-below " +
			"compare today's percent change. Exits 1 at --timeout. Ctrl-C exits 130.",
		Args:              cobra.ExactArgs(3),
		ValidArgsFunction: completeFirstTicker,
		Run: func(cmd *cobra.Command, args []string) {
			condition := args[1]
			checkChoice("CONDITION", condition, conditionNames)
			value, err := strconv.ParseFloat(args[2], 64)
			if err != nil {
				core.Dief(core.ExitUsage, "error: VALUE %q is not a number.", args[2])
			}
			core.CheckForward("--forward", forward)
			step := parseDuration("every", every)
			if step < 2 {
				core.Die("error: --every must be 2 seconds or more.", core.ExitUsage)
			}
			var deadline time.Time
			if timeout != "" {
				deadline = time.Now().Add(time.Duration(parseDuration("timeout", timeout) * float64(time.Second)))
			}
			key := core.RequireKey(core.ResolveKey(apiKey))
			c := snapshotClient(key, baseURL)
			symbol := resolveSymbols(key, baseURL, []string{strings.ToUpper(args[0])})[0]
			stop := make(chan os.Signal, 1)
			signal.Notify(stop, os.Interrupt)
			go func() {
				<-stop
				os.Exit(core.ExitInterrupt)
			}()
			waitFor(c, symbol, condition, value, step, deadline, notifyFlag, forward)
		},
	}
	f := cmd.Flags()
	f.StringVar(&every, "every", "5s", "Time between checks, e.g. 5s or 1m. At least 2 seconds.")
	f.StringVar(&timeout, "timeout", "", "Give up after this long, e.g. 30m or 2h. Exits 1.")
	f.BoolVar(&notifyFlag, "notify", false, "Also show a macOS notification.")
	f.StringVar(&forward, "forward", "", "Also POST the trigger as JSON to this URL.")
	keyFlags(cmd, &apiKey, &baseURL)
	return cmd
}

// waitFor checks the condition every step seconds. It prints the trigger and
// returns when the condition is true. It exits 1 at the deadline or on a symbol error.
func waitFor(c *core.Client, symbol, condition string, value, step float64, deadline time.Time,
	notifyFlag bool, forward string) {
	warned := false
	pause := time.Duration(step * float64(time.Second))
	for {
		row := snapshotRows(c, []string{symbol})[0]
		if jsonx.Truthy(row.Value("error")) {
			core.Dief(core.ExitError, "error: %s: %s", symbol, jsonx.String(row.Value("message")))
		}
		if jsonx.String(row.Value("timeframe")) == "DELAYED" && !warned {
			core.Warn("%s prices on this plan are delayed", symbol)
			warned = true
		}
		if conditionMet(condition, row, value) {
			hit := jsonx.NewObject()
			hit.Set("symbol", symbol)
			hit.Set("condition", condition)
			hit.Set("value", float64(value))
			for _, k := range []string{"last", "change_percent", "as_of", "timeframe"} {
				hit.Set(k, row.Value(k))
			}
			line := jsonx.MustMarshal(hit, 0)
			fmt.Println(line)
			if notifyFlag {
				notify("massive alert", fmt.Sprintf("%s %s %s: now %s", symbol, condition, shortG(value),
					pyRepr(row.Value("last"))))
			}
			if forward != "" {
				forwardHit(forward, line)
			}
			return
		}
		if !deadline.IsZero() && time.Now().Add(pause).After(deadline) {
			core.Dief(core.ExitError, "error: %s %s %s was not true before the timeout. Last price %s.",
				symbol, condition, shortG(value), pyRepr(row.Value("last")))
		}
		time.Sleep(pause)
	}
}
