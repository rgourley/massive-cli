package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/rgourley/massive-cli/internal/assets"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

// knownDeadPaths are paths that the spec declares but the backend serves to
// nobody: each one returned 404 for every key. Each has a working sibling that
// already makes a command. Remove an entry when the spec is corrected upstream.
var knownDeadPaths = []string{
	"/stocks/v1/exchanges", "/options/v1/exchanges", "/forex/v1/exchanges", "/crypto/v1/exchanges",
	"/options/v3/quotes/{ticker}", "/options/v3/trades/{ticker}", "/v1/reference/ipos",
	"/stocks/filings/10-K/vX_0/sections",
}

var (
	versionToken = regexp.MustCompile(`^v[0-9xX]+$`)
	multiDash    = regexp.MustCompile(`-{2,}`)
	opSuffixes   = []string{".any_of", ".all_of", ".gte", ".lte", ".gt", ".lt"}
	groupAliases = map[string]string{
		"fx": "forex", "etfglobal": "etf-global", "fable": "consumer-spending",
		"us_futures": "futures", "us_options": "options",
		"us_stocks_all": "stocks", "us_stocks_reference": "stocks",
		"us_stocks": "stocks", "us_indices": "indices",
		"global_crypto": "crypto", "global_forex": "forex", "global_fx": "forex",
	}
	renames = map[[2]string][2]string{
		{"core", "snapshots"}:                      {"snapshot", "universal"},
		{"reference", "list-ip-os"}:                {"reference", "list-ipos"},
		{"forex", "last-quote-currencies"}:         {"forex", "last-quote"},
		{"forex", "real-time-currency-conversion"}: {"forex", "convert"},
		{"futures", "quotes-ticker"}:               {"futures", "quotes"},
		{"futures", "trades-ticker"}:               {"futures", "trades"},
		{"stocks", "indices-open-close"}:           {"indices", "open-close"},
	}
	assetSynonyms = map[string]string{
		"stock": "stocks", "stocks": "stocks", "index": "indices", "indices": "indices",
		"option": "options", "options": "options", "fx": "forex", "forex": "forex",
		"crypto": "crypto", "future": "futures", "futures": "futures",
	}
	dateParams = map[string]bool{"from": true, "to": true, "date": true, "timestamp": true}
	// DocsAliases are names from Massive's docs and common Polygon client libraries.
	DocsAliases = map[string]string{
		"custom-bars": "aggregates", "bars": "aggregates", "grouped-daily": "grouped-aggregates",
		"daily-market-summary": "grouped-aggregates", "previous-day-bar": "previous-aggregates",
		"prev": "previous-aggregates",
	}
)

// Entry is one REST command made from the spec.
//
// Words is the command after `massive`, e.g. [stocks filings 10-k]. Group is
// the first word and Command is the other words. Legacy is the name from the
// spec, which stays as a hidden alias, or nil when it is the same as Words.
type Entry struct {
	Group   string
	Command string
	Words   []string
	Legacy  []string
	Short   string
	Section string
	Hidden  bool
	Path    string
	Op      *jsonx.Object
	Params  []*jsonx.Object
	ListKey string
}

// Name returns the last word of the command.
func (e Entry) Name() string { return e.Words[len(e.Words)-1] }

// Parent returns the words before the name.
func (e Entry) Parent() string { return strings.Join(e.Words[:len(e.Words)-1], " ") }

// FullCommand returns the command after `massive`, e.g. "stocks filings 10-k".
func (e Entry) FullCommand() string { return strings.Join(e.Words, " ") }

// newEntry returns the entry of words, with Group and Command set from them.
func newEntry(words []string) Entry {
	return Entry{Words: words, Group: words[0], Command: strings.Join(words[1:], " ")}
}

// SpecCache returns the path of the refreshed spec.
func SpecCache() string { return filepath.Join(ConfigDir(), "openapi.json") }

// SpecSource returns where the active spec comes from: "refreshed" or "bundled", and its path.
func SpecSource() (origin, path string) {
	if _, err := os.Stat(SpecCache()); err == nil {
		return "refreshed", SpecCache()
	}
	return "bundled", "(built in)"
}

// RawSpec returns the bytes of the active spec.
func RawSpec() []byte {
	if data, err := os.ReadFile(SpecCache()); err == nil {
		return data
	} else if !errors.Is(err, os.ErrNotExist) {
		Warn("could not read %s: %v; using the built-in spec", SpecCache(), err)
	}
	return assets.OpenAPI
}

// LoadSpec returns the active spec without the known dead paths.
func LoadSpec() *jsonx.Object {
	v, err := jsonx.DecodeBytes(RawSpec())
	spec, ok := v.(*jsonx.Object)
	if err != nil || !ok {
		Dief(ExitError, "error: the OpenAPI spec is not valid JSON. Run `massive spec reset`.")
	}
	if paths, ok := spec.Value("paths").(*jsonx.Object); ok {
		for _, dead := range knownDeadPaths {
			paths.Delete(dead)
		}
	}
	return spec
}

// BaseParam returns a parameter name without its operator suffix, e.g. date.gte -> date.
func BaseParam(name string) string {
	for _, s := range opSuffixes {
		if strings.HasSuffix(name, s) {
			return strings.TrimSuffix(name, s)
		}
	}
	return name
}

// IsDateParam reports whether a parameter takes a date, so it accepts a relative date.
func IsDateParam(name string) bool {
	base := strings.ToLower(BaseParam(name))
	return dateParams[base] || strings.Contains(base, "date")
}

func isUpper(c byte) bool    { return c >= 'A' && c <= 'Z' }
func isLower(c byte) bool    { return c >= 'a' && c <= 'z' }
func isLowerNum(c byte) bool { return isLower(c) || (c >= '0' && c <= '9') }

// CamelWords splits an identifier into words: "getHTTPServerV2" -> get, HTTP, Server, V2.
// It matches the Python pattern [A-Z]+(?=[A-Z][a-z])|[A-Z]?[a-z0-9]+|[A-Z]+.
func CamelWords(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		c := s[i]
		if isUpper(c) {
			j := i
			for j < len(s) && isUpper(s[j]) {
				j++
			}
			if j-i >= 2 && j < len(s) && isLower(s[j]) {
				out = append(out, s[i:j-1])
				i = j - 1
				continue
			}
			if i+1 < len(s) && isLowerNum(s[i+1]) {
				k := i + 1
				for k < len(s) && isLowerNum(s[k]) {
					k++
				}
				out = append(out, s[i:k])
				i = k
				continue
			}
			out = append(out, s[i:j])
			i = j
			continue
		}
		if isLowerNum(c) {
			k := i
			for k < len(s) && isLowerNum(s[k]) {
				k++
			}
			out = append(out, s[i:k])
			i = k
			continue
		}
		i++
	}
	return out
}

// Metavar returns the placeholder of a path argument, e.g. stocksTicker -> STOCKS_TICKER.
func Metavar(name string) string {
	parts := CamelWords(name)
	if len(parts) == 0 {
		return strings.ToUpper(name)
	}
	return strings.ToUpper(strings.Join(parts, "_"))
}

func groupFor(op *jsonx.Object, path string) string {
	raw := strings.Split(strings.Trim(path, "/"), "/")[0]
	if tags, ok := op.Value("tags").([]any); ok && len(tags) > 0 {
		raw = strings.Split(jsonx.String(tags[0]), ":")[0]
	}
	if a, ok := groupAliases[raw]; ok {
		raw = a
	}
	if strings.HasPrefix(raw, "global_") {
		if a, ok := groupAliases[raw]; ok {
			raw = a
		} else {
			raw = raw[7:]
		}
	}
	raw = strings.TrimPrefix(raw, "us_")
	if versionToken.MatchString(raw) || raw == "" {
		return "core"
	}
	return raw
}

func commandFor(op *jsonx.Object, path, group string) string {
	var raw []string
	for _, chunk := range strings.Split(jsonx.String(op.Value("operationId")), "_") {
		raw = append(raw, CamelWords(chunk)...)
	}
	var tokens []string
	prev := ""
	for _, t := range raw {
		tl := strings.ToLower(t)
		switch {
		case tl == "get" || tl == "us" || versionToken.MatchString(tl):
			continue
		case tl == "v" || (tl == "x" && prev == "v"):
			prev = tl
			continue
		case tl == group || assetSynonyms[tl] == group:
			prev = tl
			continue
		}
		tokens = append(tokens, tl)
		prev = tl
	}
	name := strings.Join(tokens, "-")
	if name == "" {
		r := strings.NewReplacer("/", "-", "{", "", "}", "")
		name = r.Replace(strings.Trim(path, "/"))
	}
	name = strings.Trim(multiDash.ReplaceAllString(name, "-"), "-")
	if name == "" {
		return "get"
	}
	return name
}

func placement(group, name string) (string, string) {
	if to, ok := renames[[2]string{group, name}]; ok {
		return to[0], to[1]
	}
	name = strings.TrimPrefix(name, group+"-")
	if strings.HasPrefix(name, "stocks-") {
		name = strings.TrimPrefix(name, "stocks-")
		if group == "reference" {
			group = "stocks"
		}
	}
	return group, name
}

func skipOp(op *jsonx.Object) bool {
	oid := strings.ToLower(jsonx.String(op.Value("operationId")))
	return jsonx.Truthy(op.Value("x-polygon-draft")) || jsonx.Truthy(op.Value("deprecated")) ||
		strings.Contains(oid, "deprecated") || strings.HasPrefix(oid, "dev") || strings.Contains(oid, "_dev_")
}

// BuildRegistry returns one entry per REST command of the spec.
func BuildRegistry(spec *jsonx.Object) []Entry {
	paths, _ := spec.Value("paths").(*jsonx.Object)
	keys := append([]string(nil), paths.Keys()...)
	sort.Strings(keys)
	used := map[string]map[string]bool{}
	var out []Entry
	for _, path := range keys {
		if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
			continue // a path must stay on the API host
		}
		item, _ := paths.Value(path).(*jsonx.Object)
		op, ok := item.Value("get").(*jsonx.Object)
		if !ok || skipOp(op) {
			continue
		}
		g := groupFor(op, path)
		g, name := placement(g, commandFor(op, path, g))
		if used[g] == nil {
			used[g] = map[string]bool{}
		}
		unique := name
		for n := 2; used[g][unique]; n++ {
			unique = fmt.Sprintf("%s-%d", name, n)
		}
		used[g][unique] = true
		params := append(jsonx.Objects(item.Value("parameters")), jsonx.Objects(op.Value("parameters"))...)
		legacy := []string{g, unique}
		placements, known := commandTree[path]
		if !known {
			placements = []Placement{{Words: legacy}}
		}
		if len(placements) == 0 { // replaced by another endpoint: only the old name runs it
			e := newEntry(legacy)
			e.Hidden = true
			out = append(out, fill(e, path, op, params, ListKey(spec, op)))
		}
		for i, p := range placements {
			e := newEntry(p.Words)
			e.Short, e.Section = p.Short, p.Section
			if i == 0 && strings.Join(legacy, " ") != e.FullCommand() {
				e.Legacy = legacy
			}
			out = append(out, fill(e, path, op, params, ListKey(spec, op)))
		}
	}
	return out
}

func fill(e Entry, path string, op *jsonx.Object, params []*jsonx.Object, listKey string) Entry {
	e.Path, e.Op, e.Params, e.ListKey = path, op, params, listKey
	return e
}

// Placed reports whether the command tree gives a place to the endpoint at path.
func Placed(path string) bool {
	_, ok := commandTree[path]
	return ok
}

var summaryParens = regexp.MustCompile(`\(.*?\)`)
var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// SummarySlug returns an operation summary as a command name, e.g. "Grouped Daily (Bars)" -> grouped-daily.
func SummarySlug(op *jsonx.Object) string {
	text := summaryParens.ReplaceAllString(strings.ToLower(jsonx.String(op.Value("summary"))), "")
	return strings.Trim(nonSlug.ReplaceAllString(text, "-"), "-")
}

// CommandAliases returns {alias: name} for the commands of one parent.
//
// An alias is the docs title of a command, its old name when the old name has
// the same parent, or a DocsAliases name of either. A name that is a command
// already, or that points at more than one command, is not an alias.
func CommandAliases(siblings []Entry) map[string]string {
	names := map[string]bool{}
	for _, e := range siblings {
		names[e.Name()] = true
	}
	found := map[string]map[string]bool{}
	add := func(alias, target string) {
		if alias == "" || names[alias] {
			return
		}
		if found[alias] == nil {
			found[alias] = map[string]bool{}
		}
		found[alias][target] = true
	}
	for _, e := range siblings {
		add(SummarySlug(e.Op), e.Name())
		old := e.Name()
		if e.Legacy != nil && strings.Join(e.Legacy[:len(e.Legacy)-1], " ") == e.Parent() {
			old = e.Legacy[len(e.Legacy)-1]
			add(old, e.Name())
		}
		for alias, target := range DocsAliases {
			if target == old || target == e.Name() {
				add(alias, e.Name())
			}
		}
	}
	out := map[string]string{}
	for alias, targets := range found {
		if len(targets) == 1 {
			for t := range targets {
				out[alias] = t
			}
		}
	}
	return out
}

const maxRefDepth = 10

// Resolve follows $ref links to the schema they name.
func Resolve(spec *jsonx.Object, schema any) *jsonx.Object {
	for range maxRefDepth {
		obj, ok := schema.(*jsonx.Object)
		if !ok || !obj.Has("$ref") {
			break
		}
		var node any = spec
		for _, part := range strings.Split(strings.TrimLeft(jsonx.String(obj.Value("$ref")), "#/"), "/") {
			o, _ := node.(*jsonx.Object)
			node = o.Value(part)
			if node == nil {
				node = jsonx.NewObject()
			}
		}
		schema = node
	}
	if obj, ok := schema.(*jsonx.Object); ok {
		return obj
	}
	return jsonx.NewObject()
}

// Properties returns the properties of a schema, with the properties of each allOf part.
func Properties(spec *jsonx.Object, schema any) *jsonx.Object {
	s := Resolve(spec, schema)
	props := jsonx.NewObject()
	if p, ok := s.Value("properties").(*jsonx.Object); ok {
		props = p.Copy()
	}
	for _, part := range jsonx.Objects(s.Value("allOf")) {
		sub := Properties(spec, part)
		for _, k := range sub.Keys() {
			props.Set(k, sub.Value(k))
		}
	}
	return props
}

// ResponseSchema returns the schema of the JSON 200 response of op.
func ResponseSchema(op *jsonx.Object) any {
	content, _ := jsonx.Path(op, "responses.200.content").(*jsonx.Object)
	appJSON, _ := content.Value("application/json").(*jsonx.Object)
	return appJSON.Value("schema")
}

// ListKey returns "results" when the 200 response of op has a results field, else "".
func ListKey(spec *jsonx.Object, op *jsonx.Object) string {
	if Properties(spec, ResponseSchema(op)).Has("results") {
		return "results"
	}
	return ""
}
