// Package data holds the commands ws, files, backfill, and plan: WebSocket
// streams, S3 flat files, bar history, and the report of what a key can reach.
package data

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/assets"
	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

// Commands returns the commands of this package.
func Commands(app *core.App) []*cobra.Command {
	return []*cobra.Command{wsGroup(), filesGroup(), backfillCommand(), planCommand(app.Registry)}
}

var (
	catalogOnce sync.Once
	catalogData core.Catalog
	rawOnce     sync.Once
	rawCatalog  *jsonx.Object
)

// loadCatalog returns the bundled catalog of WebSocket channels and flat-file datasets.
func loadCatalog() core.Catalog {
	catalogOnce.Do(func() { catalogData = core.LoadCatalog(assets.Catalog) })
	return catalogData
}

// catalogEntries returns the entries of a catalog section ("streams" or
// "datasets") with their keys in file order, for output.
func catalogEntries(section string) []*jsonx.Object {
	rawOnce.Do(func() {
		v, err := jsonx.DecodeBytes(assets.Catalog)
		obj, ok := v.(*jsonx.Object)
		if err != nil || !ok {
			panic("the bundled catalog is not a JSON object")
		}
		rawCatalog = obj
	})
	return jsonx.Objects(rawCatalog.Value(section))
}

// dumps returns v as JSON in the layout of Python's json.dumps with its
// default ensure_ascii: each character outside printable ASCII is a \u escape.
func dumps(v any, indent int) string {
	return asciiOnly(jsonx.MustMarshal(v, indent))
}

// asciiOnly escapes each rune outside printable ASCII as \uXXXX. JSON text
// holds such runes only inside strings, so the result is the same JSON value.
func asciiOnly(text string) string {
	if !strings.ContainsFunc(text, func(r rune) bool { return r > 0x7e }) {
		return text
	}
	var b strings.Builder
	for _, r := range text {
		switch {
		case r <= 0x7e:
			b.WriteRune(r)
		case r == utf8.RuneError:
			b.WriteString(`�`)
		case r > 0xffff:
			r -= 0x10000
			fmt.Fprintf(&b, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
	}
	return b.String()
}

// object returns a JSON object with the given key and value pairs in order.
func object(pairs ...any) *jsonx.Object {
	out := jsonx.NewObject()
	for i := 0; i+1 < len(pairs); i += 2 {
		out.Set(pairs[i].(string), pairs[i+1])
	}
	return out
}

// checkChoice exits with a usage error when value is not one of choices.
func checkChoice(name, value string, choices []string) {
	if !slices.Contains(choices, value) {
		core.Dief(core.ExitUsage, "error: %s %q is not one of %s.", name, value, strings.Join(choices, ", "))
	}
}

// pyRepr returns s quoted the way Python's repr() quotes a string.
func pyRepr(s string) string {
	quote := "'"
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		quote = `"`
	}
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, quote, `\`+quote)
	return quote + escaped + quote
}

// failure is an error that ends a command with an exit code. The command
// prints it after it closes its files.
type failure struct {
	msg    string
	code   int
	status int
}

func (f *failure) Error() string { return f.msg }

// printFailure prints f on stderr in the format of core.Die, but does not exit.
func printFailure(f *failure) {
	core.PrintError(f.msg, f.code, core.Detail{Key: "status", Value: f.status})
}
