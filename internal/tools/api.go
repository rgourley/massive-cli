package tools

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/assets"
	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

// searchField is one field of a search entry and its weight in the score.
type searchField struct {
	name   string
	weight int
}

// A REST command's old name weighs more than a command name, and its docs title
// counts as its summary, so `aggregates` finds `stocks bars` first.
var searchWeights = []searchField{{"command", 3}, {"old", 4}, {"summary", 2}, {"path", 1}, {"text", 1}}

// exactWeight is added when a word is the whole last word of a command or of its old name, so `quote` finds `quote` first.
const exactWeight = 5

func exactName(e searchEntry, w string) bool {
	for _, name := range []string{e.Command, e.OldName} {
		if words := strings.Fields(name); len(words) > 0 && words[len(words)-1] == w {
			return true
		}
	}
	return false
}

// searchEntry is one REST command, WebSocket channel, or flat-file dataset that search can find.
type searchEntry struct {
	Kind    string
	Command string
	Summary string
	Path    string
	OldName string // the old name of a REST command
	Title   string // the docs title of a REST command
	Text    string
}

func (e searchEntry) field(name string) string {
	switch name {
	case "command":
		return e.Command
	case "old":
		return e.OldName
	case "summary":
		return e.Summary + " " + e.Title
	case "path":
		return e.Path
	}
	return e.Text
}

// public returns the fields of an entry that the output shows.
func (e searchEntry) public() *jsonx.Object {
	return object("kind", e.Kind, "command", e.Command, "summary", e.Summary, "path", e.Path)
}

// firstTruthy returns the first value that is true the way Python's `or` tests it, as a string.
func firstTruthy(values ...any) string {
	for _, v := range values {
		if jsonx.Truthy(v) {
			return jsonx.String(v)
		}
	}
	return ""
}

// restEntry returns the search entry of one REST command.
func restEntry(e core.Entry) searchEntry {
	// The docs title and the old name find a command under its new name, e.g. aggregates finds bars.
	words := []string{jsonx.String(e.Op.Value("description"))}
	for _, p := range e.Params {
		words = append(words, jsonx.String(p.Value("name")))
	}
	return searchEntry{
		Kind:    "rest",
		Command: e.FullCommand(),
		Summary: summaryOf(e),
		Path:    e.Path,
		OldName: strings.Join(e.Legacy, " "),
		Title:   jsonx.String(e.Op.Value("summary")),
		Text:    strings.Join(words, " "),
	}
}

// summaryOf returns the one-line description of a REST command.
func summaryOf(e core.Entry) string {
	if e.Short != "" {
		return e.Short
	}
	return core.FirstLine(firstTruthy(e.Op.Value("summary"), e.Op.Value("description"), e.Path), 90)
}

// catalogEntries returns the search entries of the WebSocket channels and flat-file datasets.
func catalogEntries(catalog core.Catalog) []searchEntry {
	var out []searchEntry
	for _, s := range catalog.Streams {
		out = append(out, searchEntry{Kind: "websocket", Command: "ws " + s.Market + " " + s.Name,
			Summary: s.Title, Path: s.Prefix, Text: s.Description})
	}
	for _, d := range catalog.Datasets {
		out = append(out, searchEntry{Kind: "flat-file", Command: "files download " + d.Market + " " + d.Name,
			Summary: d.Title, Path: d.S3Prefix, Text: d.Description})
	}
	return out
}

// search returns the entries that match one or more of the lowercase words.
//
// An entry that matches more words ranks first. Then a higher field weight
// ranks first, then the stocks group, then the command name.
func search(entries []searchEntry, words []string) []searchEntry {
	type scored struct {
		matched, score, group int
		entry                 searchEntry
	}
	var found []scored
	for _, e := range entries {
		matched, score := 0, 0
		for _, w := range words {
			hit := 0
			for _, f := range searchWeights {
				if strings.Contains(strings.ToLower(e.field(f.name)), w) {
					hit += f.weight
				}
			}
			if exactName(e, w) {
				hit += exactWeight
			}
			if hit > 0 {
				matched, score = matched+1, score+hit
			}
		}
		if matched > 0 {
			group := 1
			if strings.HasPrefix(e.Command, "stocks ") {
				group = 0
			}
			found = append(found, scored{matched, score, group, e})
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if a.matched != b.matched {
			return a.matched > b.matched
		}
		if a.score != b.score {
			return a.score > b.score
		}
		if a.group != b.group {
			return a.group < b.group
		}
		return a.entry.Command < b.entry.Command
	})
	out := make([]searchEntry, len(found))
	for i, s := range found {
		out[i] = s.entry
	}
	return out
}

// responseFields returns the fields of one record of the 200 response of op.
//
// The record is the results item when the response has results. Otherwise it
// is the response object.
func responseFields(spec, op *jsonx.Object) []any {
	props := core.Properties(spec, core.ResponseSchema(op))
	if props.Has("results") {
		results := core.Resolve(spec, props.Value("results"))
		var items any = results
		if results.Has("items") {
			items = results.Value("items")
		}
		if inner := core.Properties(spec, items); inner.Len() > 0 {
			props = inner
		}
	}
	fields := []any{}
	for _, name := range props.Keys() {
		sub := core.Resolve(spec, props.Value(name))
		fields = append(fields, object("name", name, "type", sub.Value("type"),
			"description", core.FirstLine(jsonx.String(sub.Value("description")), 160)))
	}
	return fields
}

// describe returns the arguments, options, filters, and response fields of a REST command.
func describe(spec *jsonx.Object, e core.Entry) *jsonx.Object {
	arguments, options, filters := []any{}, []any{}, []any{}
	for _, p := range e.Params {
		schema, _ := p.Value("schema").(*jsonx.Object)
		name := jsonx.String(p.Value("name"))
		item := object("name", name, "type", schema.Value("type"),
			"description", core.FirstLine(jsonx.String(p.Value("description")), 160))
		if jsonx.Truthy(schema.Value("enum")) {
			item.Set("enum", schema.Value("enum"))
		}
		in := jsonx.String(p.Value("in"))
		switch {
		case in == "path":
			arguments = append(arguments, item)
		case strings.Contains(name, "."): // an operator form, sent with --filter
			filters = append(filters, name)
		case in == "query":
			item.Set("flag", "--"+strings.ReplaceAll(name, "_", "-"))
			item.Set("required", jsonx.Truthy(p.Value("required")))
			options = append(options, item)
		}
	}
	return object(
		"command", "massive "+e.FullCommand(),
		"method", "GET",
		"path", e.Path,
		"summary", core.FirstLine(firstTruthy(e.Op.Value("summary"), e.Op.Value("description")), 160),
		"description", strings.Join(strings.Fields(jsonx.String(e.Op.Value("description"))), " "),
		"arguments", arguments,
		"options", options,
		"filters", filters,
		"response_fields", responseFields(spec, e.Op),
	)
}

func publicRows(entries []searchEntry) []any {
	rows := make([]any, len(entries))
	for i, e := range entries {
		rows[i] = e.public()
	}
	return rows
}

func apiGroup(app *core.App) *cobra.Command {
	grp := core.Group("api", "Find and describe commands.")
	var visible []core.Entry // a hidden endpoint has a replacement, so search and list leave it out
	for _, e := range app.Registry {
		if !e.Hidden {
			visible = append(visible, e)
		}
	}
	rest := make([]searchEntry, len(visible))
	for i, e := range visible {
		rest[i] = restEntry(e)
	}
	grp.AddCommand(apiSearchCommand(rest), apiListCommand(visible, rest), apiDescribeCommand(app))
	return grp
}

func apiSearchCommand(rest []searchEntry) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "search WORDS...",
		Short: "Search REST endpoints, WebSocket channels, and flat-file datasets.",
		Args:  requireArgs("WORDS..."),
		Run: func(cmd *cobra.Command, args []string) {
			words := make([]string, len(args))
			for i, w := range args {
				words[i] = strings.ToLower(w)
			}
			entries := append(append([]searchEntry(nil), rest...), catalogEntries(core.LoadCatalog(assets.Catalog))...)
			found := search(entries, words)
			if len(found) > limit {
				fmt.Fprintf(os.Stderr, "note: showing %d of %d matches; use --limit\n", limit, len(found))
			}
			shown := pyHead(found, limit)
			if core.StdoutIsTerminal() {
				rows := make([]*jsonx.Object, len(shown))
				for i, e := range shown {
					rows[i] = e.public()
				}
				core.PrintTable(rows, []string{"command", "kind", "summary"})
				return
			}
			fmt.Println(jsonx.MustMarshal(publicRows(shown), 2))
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 10, "Number of matches to show.")
	return cmd
}

func apiListCommand(entries []core.Entry, rest []searchEntry) *cobra.Command {
	var group string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List every REST command with its path.",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			all := !cmd.Flags().Changed("group")
			var rows []searchEntry
			for i, e := range entries {
				if all || e.Group == group {
					rows = append(rows, rest[i])
				}
			}
			fmt.Println(jsonx.MustMarshal(publicRows(rows), 2))
		},
	}
	cmd.Flags().StringVar(&group, "group", "", "Show one REST group, e.g. stocks.")
	return cmd
}

func apiDescribeCommand(app *core.App) *cobra.Command {
	return &cobra.Command{
		Use:   "describe COMMAND...",
		Short: "Show a REST command's arguments, options, filters, and response fields.",
		Long: "Show a REST command's arguments, options, filters, and response fields.\n\n" +
			"COMMAND is the command after `massive`, e.g. `massive api describe stocks filings 10-k`. An old name also works.",
		Args: requireArgs("COMMAND..."),
		Run: func(cmd *cobra.Command, args []string) {
			want := strings.Join(args, " ")
			for _, e := range app.Registry {
				if e.FullCommand() == want || strings.Join(e.Legacy, " ") == want {
					fmt.Println(jsonx.MustMarshal(describe(app.Spec, e), 2))
					return
				}
			}
			core.Dief(core.ExitUsage, "error: no command %s. Run `massive api search <words>`.", want)
		},
	}
}
