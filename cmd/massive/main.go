// Command massive is a command-line interface for the Massive market-data API.
//
// The REST commands come from Massive's OpenAPI spec, so they track the API:
// `massive spec refresh` pulls the latest spec and each endpoint in it becomes
// a command with no code change. A snapshot of the spec is built in.
//
// Exit codes: 0 ok, 1 API or other error, 2 usage error, 3 rate limited,
// 4 auth or entitlement, 5 network error, 130 Ctrl-C.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
	"github.com/rgourley/massive-cli/internal/symbols"
)

const rootLong = "Unofficial CLI for Massive market data: REST, WebSocket streams, and flat files.\n\n" +
	"  Search as you type:   massive   (on a terminal, with a key)\n" +
	"  Know the REST path?   massive get /v2/aggs/ticker/AAPL/prev\n" +
	"  Find a command:       massive api search <words>\n" +
	"  What can my key do?   massive plan"

func main() {
	execute(os.Args[1:])
}

// execute runs the command line args. The command palette calls it again with the command it picked.
func execute(args []string) {
	root := newRoot(args)
	root.SetArgs(args)
	if cmd, err := root.ExecuteC(); err != nil {
		core.SetUsage(cmd.UseLine())
		msg := "error: " + argError(err.Error()) + "."
		if ex := strings.TrimSpace(cmd.Example); ex != "" && !strings.Contains(ex, "\n") {
			msg += " Example: " + ex
		}
		core.Die(msg, core.ExitUsage)
	}
}

var (
	tooFew  = regexp.MustCompile(`^requires at least (\d+) arg\(s\), only received (\d+)$`)
	exactly = regexp.MustCompile(`^accepts (\d+) arg\(s\), received (\d+)$`)
)

func atoi(s string) int {
	n, _ := strconv.Atoi(s) // the regexp matched digits only
	return n
}

// argError rewords the argument-count errors of cobra, e.g. "missing an argument (got 0 of 1)".
func argError(text string) string {
	if m := tooFew.FindStringSubmatch(text); m != nil {
		return fmt.Sprintf("missing an argument (got %s, needs %s or more)", m[2], m[1])
	}
	if m := exactly.FindStringSubmatch(text); m != nil {
		if got, want := atoi(m[2]), atoi(m[1]); got < want {
			return fmt.Sprintf("missing an argument (got %s of %s)", m[2], m[1])
		}
		return fmt.Sprintf("too many arguments (got %s, takes %s)", m[2], m[1])
	}
	return text
}

func newRoot(args []string) *cobra.Command {
	var errorFormat, profile string
	app := &core.App{}
	if needsSpec(args) {
		app.Spec = core.LoadSpec()
		app.Registry = core.BuildRegistry(app.Spec)
	}
	root := &cobra.Command{
		Use:           "massive",
		Long:          rootLong,
		Version:       core.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return nil
			}
			core.UnknownCommand(cmd, args[0])
			return nil
		},
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			core.SetUsage(cmd.UseLine())
			if errorFormat != "" {
				if errorFormat != "text" && errorFormat != "json" {
					core.Die("error: --error-format must be text or json.", core.ExitUsage)
				}
				os.Setenv("MASSIVE_ERROR_FORMAT", errorFormat)
			}
			if profile != "" {
				os.Setenv("MASSIVE_PROFILE", profile)
			}
			// `config` makes profiles, so only the other commands need the profile to exist.
			if !strings.HasPrefix(cmd.CommandPath(), "massive config") {
				core.RequireProfile()
			}
		},
		Run: func(cmd *cobra.Command, args []string) {
			if !core.StdoutIsTerminal() {
				rootHelp(cmd)
				return
			}
			hasKey := core.ResolveKey("") != ""
			// With a key, a person gets the palette. Without one, the welcome screen shows the setup first.
			if hasKey && core.Promptable() && os.Getenv("MASSIVE_NO_PALETTE") == "" {
				if line := runPalette(cmd, app); line != nil {
					execute(line)
					return
				}
			}
			fmt.Println(strings.Join(welcomeScreen(commandNames(cmd), hasKey), "\n"))
		},
	}
	root.SetVersionTemplate("massive, version {{.Version}} (unofficial, not supported by Massive)\n")
	root.Flags().BoolP("version", "V", false, "Show the version and exit.")
	root.PersistentFlags().StringVar(&errorFormat, "error-format", "",
		"Error format on stderr: text or json. Default: MASSIVE_ERROR_FORMAT, else text.")
	root.PersistentFlags().StringVar(&profile, "profile", "",
		"Stored credentials to use. Default: MASSIVE_PROFILE, else the default profile.")
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		core.SetUsage(cmd.UseLine())
		core.Dief(core.ExitUsage, "error: %v.\nUsage: %s\nRun `%s --help` for the options.", err, cmd.UseLine(), cmd.CommandPath())
		return nil
	})
	defaultHelp := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if cmd == root {
			rootHelp(root)
			return
		}
		defaultHelp(cmd, args)
	})

	for _, g := range restGroups(app.Registry) { // none when the spec is not loaded
		root.AddCommand(g)
	}
	root.AddCommand(getCommand(), configCommand(), specCommand())
	for _, c := range handCommands(app) {
		root.AddCommand(c)
	}
	root.CompletionOptions.HiddenDefaultCmd = false
	addCompletionInstall(root)
	return root
}

// specFree are the commands that do not read the OpenAPI spec. For them the CLI
// skips the spec, which is most of the start-up time (about 7 ms and 9 MB).
var specFree = map[string]bool{
	"get": true, "quote": true, "watch": true, "chart": true, "chain": true, "movers": true,
	"alert": true, "news": true, "find": true, "ws": true, "files": true, "backfill": true,
	"config": true, "agent": true, "login": true, "spec": true,
}

// needsSpec reports whether the command in args needs the OpenAPI spec: the
// REST groups, api, plan, mcp, doctor, help, completion, and the welcome screen.
// It skips the root options and their values to find the command.
func needsSpec(args []string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--profile" || a == "--error-format":
			i++ // the option value
		case strings.HasPrefix(a, "-"):
			// a root option such as --profile=x, or -V and --help, which print the full help
			if a == "-h" || a == "--help" {
				return true
			}
		default:
			return !specFree[a]
		}
	}
	return true // no command: the welcome screen or the help lists the REST groups
}

// restGroups returns the top-level REST commands: one group per first word, with
// subgroups, or a single command. Each entry is a command at its Words. An old
// name runs the same command: as an alias when it has the same parent, else as
// a hidden command, in a hidden group when the old group is gone.
func restGroups(registry []core.Entry) []*cobra.Command {
	nodes := map[string]*cobra.Command{}
	var top []*cobra.Command
	// node returns the command at words, and makes the groups that are missing.
	var node func(words []string, hidden bool) *cobra.Command
	node = func(words []string, hidden bool) *cobra.Command {
		key := strings.Join(words, " ")
		if c, ok := nodes[key]; ok {
			return c
		}
		short := core.GroupShorts[key]
		if short == "" {
			short = words[len(words)-1] + " endpoints"
		}
		if to, moved := core.MovedGroups[key]; moved {
			short = "Moved to `massive " + to + "`. The old names still run."
		}
		g := core.Group(words[len(words)-1], short)
		g.Annotations = map[string]string{"rest-group": "true"}
		g.Hidden = hidden
		nodes[key] = g
		if len(words) == 1 {
			top = append(top, g)
		} else {
			parent := node(words[:len(words)-1], hidden)
			if parent.Annotations["sections"] != "" {
				g.GroupID = "topics"
			}
			parent.AddCommand(g)
		}
		return g
	}
	add := func(words []string, cmd *cobra.Command, hidden bool) {
		nodes[strings.Join(words, " ")] = cmd
		if len(words) == 1 {
			top = append(top, cmd)
			return
		}
		node(words[:len(words)-1], hidden).AddCommand(cmd)
	}

	byParent := map[string][]core.Entry{}
	for _, e := range registry {
		byParent[e.Parent()] = append(byParent[e.Parent()], e)
	}
	// A parent with sections gets its help sections before its commands are added.
	for _, e := range registry {
		if e.Section == "" || len(e.Words) < 2 {
			continue
		}
		parent := node(e.Words[:len(e.Words)-1], false)
		if parent.Annotations["sections"] == "" {
			parent.Annotations["sections"] = "true"
			for _, id := range []string{"prices", "company", "topics"} {
				parent.AddGroup(&cobra.Group{ID: id, Title: core.SectionTitles[id]})
			}
		}
	}
	aliases := map[string]map[string]string{}
	for parent, siblings := range byParent {
		aliases[parent] = core.CommandAliases(siblings)
	}
	for _, e := range registry {
		if e.Hidden {
			continue // added below with the old names
		}
		cmd := restCommand(e)
		cmd.GroupID = e.Section
		for alias, target := range aliases[e.Parent()] {
			if target == e.Name() {
				cmd.Aliases = append(cmd.Aliases, alias)
			}
		}
		sort.Strings(cmd.Aliases)
		add(e.Words, cmd, false)
	}
	for _, e := range registry {
		old := e.Legacy
		if e.Hidden {
			old = e.Words
		}
		if old == nil || strings.Join(old[:len(old)-1], " ") == e.Parent() && !e.Hidden {
			continue // no old name, or an alias of the command
		}
		if _, taken := nodes[strings.Join(old, " ")]; taken {
			continue
		}
		cmd := restCommand(e)
		cmd.Hidden = true
		cmd.Use = strings.Replace(cmd.Use, e.Name(), old[len(old)-1], 1)
		add(old, cmd, true)
	}
	sort.Slice(top, func(i, j int) bool { return top[i].Name() < top[j].Name() })
	return top
}

// exampleLine returns a sample command from the examples in the spec, or "" when
// a path argument has no example.
func exampleLine(e core.Entry) string {
	words := []string{"massive", e.Group, e.Command}
	if args, ok := core.ExampleArgs[e.FullCommand()]; ok {
		words = append(words, args...)
		return strings.Join(addLimit(e, words), " ")
	}
	if tickerFilter(e) != "" {
		if ex := marketTicker[e.Group]; ex != "" {
			words = append(words, ex)
		}
		return strings.Join(addLimit(e, words), " ")
	}
	for _, p := range e.Params {
		if jsonx.String(p.Value("in")) != "path" {
			continue
		}
		ex, ok := p.Get("example")
		if !ok {
			ex = jsonx.Path(p, "schema.example")
		}
		if ex == nil {
			return ""
		}
		words = append(words, shellQuote(fmt.Sprint(cellText(ex))))
	}
	return strings.Join(addLimit(e, words), " ")
}

// marketTicker is the example ticker of each market, for a command that takes a ticker as a plain word.
var marketTicker = map[string]string{"stocks": "AAPL", "crypto": "X:BTCUSD", "forex": "C:EURUSD", "indices": "I:SPX"}

// addLimit returns words with --limit 5 when the endpoint takes a limit, so the example prints a short answer.
func addLimit(e core.Entry, words []string) []string {
	for _, p := range e.Params {
		if jsonx.String(p.Value("in")) == "query" && jsonx.String(p.Value("name")) == "limit" {
			return append(words, "--limit", "5")
		}
	}
	return words
}

func cellText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return jsonx.MustMarshal(v, 0)
}

func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r == '-' || r == '_' || r == '.' || r == ':' || r == '/' || r == '+' || r == '=' || r == '@' || r == '%' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'))
	}) == -1 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

type queryFlag struct {
	name string // the API parameter name
	flag string // the flag name
}

// restCommand returns the command of one REST endpoint.
func restCommand(e core.Entry) *cobra.Command {
	var pathParams []*jsonx.Object
	var bare []queryFlag
	known := map[string]bool{}
	seen := map[string]bool{}
	opts := &core.RestOptions{}
	cmd := &cobra.Command{}
	for _, p := range e.Params {
		name := jsonx.String(p.Value("name"))
		switch jsonx.String(p.Value("in")) {
		case "path":
			pathParams = append(pathParams, p)
		case "query":
			known[name] = true
			// A flag only for a field with a bare form, so the CLI never sends a wrong
			// parameter name. Operator forms go through --filter.
			if core.BaseParam(name) != name || seen[name] {
				continue
			}
			seen[name] = true
			bare = append(bare, queryFlag{name, strings.ReplaceAll(name, "_", "-")})
		}
	}
	use := []string{e.Name()}
	for _, p := range pathParams {
		use = append(use, core.Metavar(jsonx.String(p.Value("name"))))
	}
	tickerFlag := ""
	if tf := tickerFilter(e); tf != "" {
		tickerFlag = strings.ReplaceAll(tf, "_", "-")
		use = append(use, "[TICKER]")
	}
	op := e.Op
	summary := jsonx.String(op.Value("summary"))
	if summary == "" {
		summary = jsonx.String(op.Value("description"))
	}
	if summary == "" {
		summary = e.Path
	}
	cmd.Use = strings.Join(use, " ")
	cmd.Short = core.FirstLine(summary, 90)
	if e.Short != "" {
		cmd.Short = e.Short
		cmd.Long = e.Short + ".\n\n" + core.FirstLine(jsonx.String(op.Value("description")), 400)
	}
	if ex := exampleLine(e); ex != "" {
		cmd.Example = "  " + ex
	}
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if tickerFlag != "" {
			return cobra.MaximumNArgs(1)(cmd, args)
		}
		if len(args) < len(pathParams) && core.Promptable() {
			return nil // Run asks for the missing arguments
		}
		return cobra.ExactArgs(len(pathParams))(cmd, args)
	}
	for _, q := range bare {
		var p *jsonx.Object
		for _, cand := range e.Params {
			if jsonx.String(cand.Value("name")) == q.name {
				p = cand
				break
			}
		}
		help := core.FirstLine(jsonx.String(p.Value("description")), 400)
		if tickerFlag != "" && q.flag == tickerFlag {
			// The spec text of a ticker filter is often vague. It is the same as the TICKER word.
			help = "The ticker to filter by, the same as the TICKER word."
			if q.name == "tickers" {
				help += " Several: AAPL,MSFT."
			}
		}
		schema, _ := p.Value("schema").(*jsonx.Object)
		if ex, ok := schema.Get("example"); ok && ex != nil && !strings.Contains(help, "e.g.") {
			help = strings.TrimSpace(help + " [e.g. " + cellText(ex) + "]")
		}
		if enum, ok := schema.Value("enum").([]any); ok && len(enum) > 0 {
			var vals []string
			for _, v := range enum {
				vals = append(vals, cellText(v))
			}
			help = strings.TrimSpace(help + " One of: " + strings.Join(vals, ", ") + ".")
		}
		if cmd.Flags().Lookup(q.flag) != nil {
			continue
		}
		switch jsonx.String(schema.Value("type")) {
		case "boolean":
			cmd.Flags().Bool(q.flag, false, help)
			cmd.Flags().Bool("no-"+q.flag, false, "")
			cmd.Flags().MarkHidden("no-" + q.flag)
		case "integer":
			cmd.Flags().Int(q.flag, 0, help)
		case "number":
			cmd.Flags().Float64(q.flag, 0, help)
		default:
			cmd.Flags().String(q.flag, "", help)
		}
		if vals := enumValues(p); vals != nil {
			cmd.RegisterFlagCompletionFunc(q.flag, fixedCompletion(vals))
		}
	}
	core.AddRestFlags(cmd, opts)
	core.AddFilterFlag(cmd, opts)
	cmd.RegisterFlagCompletionFunc("output", fixedCompletion(core.OutputFormats))
	cmd.RegisterFlagCompletionFunc("as", fixedCompletion(core.SnippetLanguages))
	cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) < len(pathParams) {
			if vals := enumValues(pathParams[len(args)]); vals != nil {
				return vals, cobra.ShellCompDirectiveNoFileComp
			}
		}
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	cmd.Run = func(cmd *cobra.Command, args []string) {
		opts.Check(cmd)
		if tickerFlag != "" && len(args) == 1 {
			setTickerFilter(cmd, tickerFlag, args[0], opts)
			args = nil
		}
		args = promptMissing(pathParams, args)
		realPath := e.Path
		for i, p := range pathParams {
			name := jsonx.String(p.Value("name"))
			raw := args[i]
			if core.IsDateParam(name) {
				resolved, err := core.ResolveDate(raw, core.Today())
				if err != nil {
					core.Dief(core.ExitUsage, "error: %s: %v", name, err)
				}
				raw = resolved
			}
			if strings.TrimSpace(raw) == "" {
				core.Dief(core.ExitUsage, "error: %s must not be empty.", core.Metavar(name))
			}
			if tickerParams[name] {
				raw = strings.ToUpper(raw)
			}
			args[i] = raw
		}
		if opts.As == "" && !opts.DryRun {
			args = resolveTickers(pathParams, args, opts)
		}
		for i, p := range pathParams {
			realPath = strings.ReplaceAll(realPath, "{"+jsonx.String(p.Value("name"))+"}", core.PathEscape(args[i]))
		}
		query := url.Values{}
		for _, q := range bare {
			f := cmd.Flags().Lookup(q.flag)
			if neg := cmd.Flags().Lookup("no-" + q.flag); neg != nil && neg.Changed {
				query.Set(q.name, "false")
				continue
			}
			if f == nil || !f.Changed {
				continue
			}
			if enumOK := checkEnum(e, q.name, f.Value.String()); !enumOK {
				core.Dief(core.ExitUsage, "error: --%s %q is not an allowed value. Run `massive %s %s --help`.",
					q.flag, f.Value.String(), e.Group, e.Command)
			}
			core.SetQuery(query, q.name, f.Value.String())
		}
		for _, f := range opts.Filters {
			k, v, ok := strings.Cut(f, "=")
			if !ok {
				core.Dief(core.ExitUsage, "error: --filter %q has no '='. Use NAME.OP=VALUE, e.g. date.gte=2024-01-01.", f)
			}
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if !known[k] {
				var ops []string
				for n := range known {
					if strings.Contains(n, ".") {
						ops = append(ops, n)
					}
				}
				sort.Strings(ops)
				list := strings.Join(ops, ", ")
				if list == "" {
					list = "none"
				}
				core.Dief(core.ExitUsage, "error: --filter %s is not a parameter of this endpoint. Filters: %s.", k, list)
			}
			core.SetQuery(query, k, v)
		}
		if hint := liveHint(e, args, query); hint != "" && opts.Output == "table" && core.StdoutIsTerminal() {
			core.Note("%s", hint)
		}
		opts.Run(realPath, query, e.ListKey)
	}
	return cmd
}

// promptMissing asks for each path argument after args, one line each, on
// stderr. An empty answer or the end of input exits with a usage error.
func promptMissing(pathParams []*jsonx.Object, args []string) []string {
	if len(args) >= len(pathParams) {
		return args
	}
	in := bufio.NewReader(os.Stdin)
	out := append([]string(nil), args...)
	for _, p := range pathParams[len(args):] {
		name := jsonx.String(p.Value("name"))
		label := core.Metavar(name)
		if hint := paramHint(p); hint != "" {
			label += " (" + hint + ")"
		}
		fmt.Fprint(os.Stderr, label+": ")
		line, err := in.ReadString('\n')
		answer := strings.TrimSpace(line)
		if answer == "" {
			if err != nil {
				fmt.Fprintln(os.Stderr)
			}
			core.Dief(core.ExitUsage, "error: %s is required.", core.Metavar(name))
		}
		out = append(out, answer)
	}
	return out
}

// paramHint returns what a path argument takes: its allowed values, the date
// forms, or an example from the spec.
func paramHint(p *jsonx.Object) string {
	name := jsonx.String(p.Value("name"))
	switch {
	case enumValues(p) != nil:
		return strings.Join(enumValues(p), ", ")
	case core.IsDateParam(name):
		return "YYYY-MM-DD, today, or a form such as 30d"
	case name == "stockTicker" || name == "stocksTicker":
		// resolveTickers turns a company name into a ticker
		if ex := paramExample(p); ex != "" {
			return "e.g. " + ex + ", or a company name"
		}
		return "a ticker or a company name"
	}
	if ex := paramExample(p); ex != "" {
		return "e.g. " + ex
	}
	return ""
}

// paramExample returns the example value of a parameter in the spec, or "".
func paramExample(p *jsonx.Object) string {
	ex, ok := p.Get("example")
	if !ok {
		ex = jsonx.Path(p, "schema.example")
	}
	if ex == nil {
		return ""
	}
	return cellText(ex)
}

// liveHint returns a note that names the live screen for the same data, or "".
// The REST command prints the raw records. The live screen is easier to read.
func liveHint(e core.Entry, args []string, query url.Values) string {
	if e.Path == "/v3/snapshot/options/{underlyingAsset}" && len(args) > 0 {
		return "for the live chain screen with calls, puts, IV, and delta, run `massive chain " + args[0] + "`"
	}
	if e.Path == "/v2/reference/news" {
		ticker := query.Get("ticker")
		if ticker == "" {
			ticker = "AAPL"
		}
		return "for readable headlines, run `massive news " + ticker + "`"
	}
	return ""
}

// tickerFilter returns the name of the ticker query parameter ("ticker" or
// "tickers") of an endpoint that has no path parameters, or "". Such a command
// takes the ticker as a plain word too: massive stocks news TSLA.
func tickerFilter(e core.Entry) string {
	found := ""
	for _, p := range e.Params {
		switch jsonx.String(p.Value("in")) {
		case "path":
			return ""
		case "query":
			if name := jsonx.String(p.Value("name")); (name == "ticker" || name == "tickers") && found == "" {
				found = name
			}
		}
	}
	return found
}

// setTickerFilter sets the ticker flag from the plain word. The word is upper
// case and goes through the ticker check, one ticker for each comma.
func setTickerFilter(cmd *cobra.Command, flag, word string, opts *core.RestOptions) {
	if cmd.Flags().Changed(flag) {
		core.Dief(core.ExitUsage, "error: give the ticker once: as a word or with --%s.", flag)
	}
	parts := strings.Split(strings.ToUpper(word), ",")
	for i, p := range parts {
		parts[i] = strings.TrimSpace(p)
	}
	if key := core.ResolveKey(opts.APIKey); key != "" && opts.As == "" && !opts.DryRun {
		parts = symbols.Resolve(core.NewClient(key, opts.BaseURL), parts)
	}
	if err := cmd.Flags().Set(flag, strings.Join(parts, ",")); err != nil {
		core.Dief(core.ExitUsage, "error: %v", err)
	}
}

// tickerParams are the path parameters that hold the ticker of one market.
// The CLI makes them upper case and checks that the ticker exists.
var tickerParams = map[string]bool{
	"stockTicker": true, "stocksTicker": true, "cryptoTicker": true,
	"fxTicker": true, "forexTicker": true, "indicesTicker": true,
}

// resolveTickers returns args with each unknown ticker replaced by the pick of
// the user, or exits 2 with close matches. Without an API key it changes nothing.
func resolveTickers(pathParams []*jsonx.Object, args []string, opts *core.RestOptions) []string {
	key := core.ResolveKey(opts.APIKey)
	if key == "" {
		return args
	}
	var idx []int
	var list []string
	for i, p := range pathParams {
		if tickerParams[jsonx.String(p.Value("name"))] {
			idx = append(idx, i)
			list = append(list, args[i])
		}
	}
	if len(list) == 0 {
		return args
	}
	resolved := symbols.Resolve(core.NewClient(key, opts.BaseURL), list)
	out := append([]string(nil), args...)
	for j, i := range idx {
		out[i] = resolved[j]
	}
	return out
}

// enumValues returns the allowed values of a spec parameter, or nil when any value is allowed.
func enumValues(p *jsonx.Object) []string {
	enum, ok := jsonx.Path(p, "schema.enum").([]any)
	if !ok || len(enum) == 0 {
		return nil
	}
	out := make([]string, len(enum))
	for i, v := range enum {
		out[i] = cellText(v)
	}
	return out
}

// fixedCompletion returns a shell completion function that offers vals.
func fixedCompletion(vals []string) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return vals, cobra.ShellCompDirectiveNoFileComp
	}
}

func checkEnum(e core.Entry, name, value string) bool {
	for _, p := range e.Params {
		if jsonx.String(p.Value("name")) != name {
			continue
		}
		enum, ok := jsonx.Path(p, "schema.enum").([]any)
		if !ok || len(enum) == 0 {
			return true
		}
		for _, v := range enum {
			if cellText(v) == value {
				return true
			}
		}
		return false
	}
	return true
}

// getCommand returns `massive get PATH`: a GET of any REST path with the CLI's key, paging, and output.
func getCommand() *cobra.Command {
	opts := &core.RestOptions{}
	var params []string
	cmd := &cobra.Command{
		Use:   "get PATH",
		Short: "GET any REST path, e.g. `massive get /v2/aggs/ticker/AAPL/prev`.",
		Long: "GET any REST path, e.g. `massive get /v2/aggs/ticker/AAPL/prev`.\n\n" +
			"Use it when you know the API path. PATH may include a query string. The CLI adds the key, " +
			"retries, paging (--all), and the output formats. A full URL must be on the API host.\n" +
			"An unknown --name=value option is sent as a query parameter, like -p name=value.",
		Args: cobra.ExactArgs(1),
		// Unknown --name=value options become query parameters, so an agent that
		// writes --adjusted=true gets what it meant.
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		Run: func(cmd *cobra.Command, args []string) {
			opts.Check(cmd)
			raw := args[0]
			parts, err := url.Parse(raw)
			if err != nil {
				core.Dief(core.ExitUsage, "error: PATH is not a valid path: %v", err)
			}
			if parts.Scheme != "" || parts.Host != "" {
				base, _ := url.Parse(opts.BaseURL)
				if parts.Host != base.Host {
					core.Dief(core.ExitUsage, "error: %s is not the API host %s. The CLI sends the API key to that host only.",
						parts.Host, base.Host)
				}
			}
			if !strings.HasPrefix(parts.Path, "/") {
				core.Die("error: PATH must start with /, e.g. /v2/aggs/ticker/AAPL/prev", core.ExitUsage)
			}
			query := parts.Query()
			for _, item := range append(params, unknownFlags(os.Args)...) {
				name, value, ok := strings.Cut(item, "=")
				if !ok {
					core.Dief(core.ExitUsage, "error: -p %q has no '='. Use NAME=VALUE.", item)
				}
				core.SetQuery(query, strings.TrimSpace(name), strings.TrimSpace(value))
			}
			opts.Run(parts.Path, query, "")
		},
	}
	cmd.Flags().StringArrayVarP(&params, "param", "p", nil,
		"A query parameter, repeatable, e.g. -p limit=10 -p timestamp.gte=5d.")
	core.AddRestFlags(cmd, opts)
	return cmd
}

// unknownFlags returns the --name=value words of argv that are not options of `massive get`.
// A bare unknown --name, with no "=value", exits with a usage error: the
// parser would drop it and the word after it, and the request would go out
// without the parameter that the caller meant to send.
func unknownFlags(argv []string) []string {
	known := map[string]bool{}
	getCommand().Flags().VisitAll(func(f *pflag.Flag) { known[f.Name] = true })
	known["profile"], known["error-format"], known["help"] = true, true, true
	var out []string
	for _, a := range argv {
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "--") {
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if known[name] {
			continue
		}
		if !hasValue {
			core.Dief(core.ExitUsage, "error: --%s is not an option of `massive get`. To send it as a query "+
				"parameter, write --%s=VALUE or -p %s=VALUE.", name, name, name)
		}
		out = append(out, name+"="+value)
	}
	return out
}

func configCommand() *cobra.Command {
	grp := core.Group("config", "Manage credentials. `massive --profile NAME config set` stores them under a profile.")
	var useFile bool
	var apiKey string
	fileHelp := "Store in " + core.TildePath(core.ConfigFile()) + " (mode 0600), not the system keychain."
	set := &cobra.Command{
		Use:   "set",
		Short: "Store an API key in the system keychain, without putting it in shell history.",
		Long: "Store an API key in the system keychain, without putting it in shell history.\n\n" +
			"Without a keychain (or with --file), the key goes to the config file, mode 0600.",
		Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			key := apiKey
			if key == "" {
				key = os.Getenv("MASSIVE_API_KEY")
			}
			if key == "" {
				key = prompt("API key", true)
			}
			where, err := core.SaveSecrets([]core.Field{{Name: "api_key", Value: key}}, useFile)
			if err != nil {
				core.Dief(core.ExitError, "error: could not save the key: %v", err)
			}
			fmt.Printf("saved key to %s (profile %s)\n", where, core.ProfileName())
		},
	}
	set.Flags().StringVar(&apiKey, "api-key", "", "Key value; omit to read from MASSIVE_API_KEY or a hidden prompt.")
	set.Flags().BoolVar(&useFile, "file", false, fileHelp)
	var s3File bool
	setS3 := &cobra.Command{
		Use:   "set-s3",
		Short: "Store the S3 flat-file credentials in the system keychain. Reads the environment or hidden prompts.",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			access := os.Getenv("MASSIVE_S3_ACCESS_KEY_ID")
			if access == "" {
				access = prompt("S3 access key ID", false)
			}
			secret := os.Getenv("MASSIVE_S3_SECRET_ACCESS_KEY")
			if secret == "" {
				secret = prompt("S3 secret access key", true)
			}
			where, err := core.SaveSecrets([]core.Field{{Name: "s3_access_key_id", Value: access},
				{Name: "s3_secret_access_key", Value: secret}}, s3File)
			if err != nil {
				core.Dief(core.ExitError, "error: could not save the S3 credentials: %v", err)
			}
			fmt.Printf("saved S3 credentials to %s (profile %s)\n", where, core.ProfileName())
		},
	}
	setS3.Flags().BoolVar(&s3File, "file", false, fileHelp)
	list := &cobra.Command{Use: "list", Short: "List the profiles and the credentials each one holds. Print no secret.",
		Args: cobra.NoArgs, Run: func(cmd *cobra.Command, args []string) {
			fmt.Println(jsonx.MustMarshal(core.ProfileSummary(), 2))
		}}
	path := &cobra.Command{Use: "path", Short: "Print the config and spec-cache locations.",
		Args: cobra.NoArgs, Run: func(cmd *cobra.Command, args []string) {
			out := jsonx.NewObject()
			out.Set("config", core.ConfigFile())
			out.Set("spec_cache", core.SpecCache())
			fmt.Println(jsonx.MustMarshal(out, 2))
		}}
	grp.AddCommand(set, setS3, list, path)
	return grp
}

// prompt reads one line from the terminal. A hidden prompt does not echo. It exits when stdin is not a terminal.
func prompt(label string, hidden bool) string {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		core.Dief(core.ExitUsage, "error: no %s given, and stdin is not a terminal to ask for it.", strings.ToLower(label))
	}
	fmt.Fprint(os.Stderr, label+": ")
	if hidden {
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			core.Dief(core.ExitError, "error: could not read %s: %v", strings.ToLower(label), err)
		}
		return strings.TrimSpace(string(b))
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		core.Dief(core.ExitError, "error: could not read %s: %v", strings.ToLower(label), err)
	}
	return strings.TrimSpace(line)
}

func specCommand() *cobra.Command {
	grp := core.Group("spec", "Manage the OpenAPI spec the commands are built from.")
	var base string
	refresh := &cobra.Command{Use: "refresh", Short: "Pull the latest spec so new endpoints become commands.",
		Args: cobra.NoArgs, Run: func(cmd *cobra.Command, args []string) {
			client := &http.Client{Timeout: 30 * time.Second}
			req, _ := http.NewRequest(http.MethodGet, strings.TrimRight(base, "/")+"/openapi", nil)
			req.Header.Set("User-Agent", core.UserAgent())
			resp, err := client.Do(req)
			if err != nil {
				core.Dief(core.ExitNetwork, "error: could not fetch spec: %v", err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode >= 400 {
				core.Dief(core.ExitNetwork, "error: could not fetch spec: HTTP %d", resp.StatusCode)
			}
			v, err := jsonx.DecodeBytes(body)
			obj, _ := v.(*jsonx.Object)
			paths, _ := obj.Value("paths").(*jsonx.Object)
			if err != nil || paths == nil || paths.Len() == 0 {
				core.Die("error: fetched document has no paths; not caching", core.ExitError)
			}
			if err := os.MkdirAll(core.ConfigDir(), 0o700); err != nil {
				core.Dief(core.ExitError, "error: %v", err)
			}
			if err := os.WriteFile(core.SpecCache(), body, 0o644); err != nil {
				core.Dief(core.ExitError, "error: %v", err)
			}
			fmt.Printf("refreshed: %d endpoints -> %s\n", paths.Len(), core.SpecCache())
		}}
	refresh.Flags().StringVar(&base, "base-url", core.DefaultBase, "Override the API base URL.")
	reset := &cobra.Command{Use: "reset", Short: "Drop the refreshed spec and go back to the built-in snapshot.",
		Args: cobra.NoArgs, Run: func(cmd *cobra.Command, args []string) {
			if err := os.Remove(core.SpecCache()); err == nil {
				fmt.Println("reset to bundled spec")
			} else {
				fmt.Println("already using the bundled spec")
			}
		}}
	info := &cobra.Command{Use: "info", Short: "Show which spec is active and how big it is.",
		Args: cobra.NoArgs, Run: func(cmd *cobra.Command, args []string) {
			origin, path := core.SpecSource()
			spec := core.LoadSpec()
			paths, _ := spec.Value("paths").(*jsonx.Object)
			out := jsonx.NewObject()
			out.Set("origin", origin)
			out.Set("path", path)
			out.Set("title", jsonx.Path(spec, "info.title"))
			out.Set("version", jsonx.Path(spec, "info.version"))
			out.Set("endpoints", paths.Len())
			fmt.Println(jsonx.MustMarshal(out, 2))
		}}
	grp.AddCommand(refresh, reset, info)
	return grp
}
