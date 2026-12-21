// Package tools holds the commands doctor, api, agent, news, and mcp.
package tools

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/jsonx"
)

// Commands returns the commands of this package.
func Commands(app *core.App) []*cobra.Command {
	return []*cobra.Command{doctorCommand(), apiGroup(app), agentGroup(), newsCommand(), mcpCommand(app)}
}

// usageError prints a usage error for cmd and exits with the usage code.
func usageError(cmd *cobra.Command, msg string) {
	core.Dief(core.ExitUsage, "error: %s\nRun `%s --help` for the options.", msg, cmd.CommandPath())
}

// requireArgs returns a cobra.PositionalArgs that names the first missing argument the way Click does.
// A last name that ends in "..." takes one or more arguments.
func requireArgs(names ...string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) < len(names) {
			usageError(cmd, fmt.Sprintf("Missing argument '%s'.", names[len(args)]))
		}
		if len(args) > len(names) && !strings.HasSuffix(names[len(names)-1], "...") {
			usageError(cmd, fmt.Sprintf("Got unexpected extra argument (%s)", args[len(names)]))
		}
		return nil
	}
}

// asciiJSON escapes each non-ASCII character of JSON text as \uXXXX, the way
// Python's json.dumps does with ensure_ascii. Non-ASCII characters occur only
// inside strings, so the text stays valid JSON.
func asciiJSON(text string) string {
	var b strings.Builder
	for _, r := range text {
		switch {
		case r < utf8.RuneSelf:
			b.WriteRune(r)
		case r > 0xFFFF:
			r -= 0x10000
			fmt.Fprintf(&b, `\u%04x\u%04x`, 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
	}
	return b.String()
}

// pythonStr returns the text that Python's str() gives for a decoded JSON value.
func pythonStr(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case bool:
		if t {
			return "True"
		}
		return "False"
	case string:
		return t
	case []any:
		parts := make([]string, len(t))
		for i, item := range t {
			parts[i] = pythonRepr(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *jsonx.Object:
		parts := make([]string, 0, t.Len())
		for _, k := range t.Keys() {
			parts = append(parts, pythonRepr(k)+": "+pythonRepr(t.Value(k)))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return jsonx.MustMarshal(v, 0)
}

// pythonRepr returns the text that Python's repr() gives for a decoded JSON value.
func pythonRepr(v any) string {
	if s, ok := v.(string); ok {
		if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
			return `"` + s + `"`
		}
		return "'" + strings.ReplaceAll(s, "'", `\'`) + "'"
	}
	return pythonStr(v)
}

// object returns a JSON object with the keys and values of pairs, in order.
func object(pairs ...any) *jsonx.Object {
	obj := jsonx.NewObject()
	for i := 0; i+1 < len(pairs); i += 2 {
		obj.Set(pairs[i].(string), pairs[i+1])
	}
	return obj
}

// pyHead returns the first n items of rows with the semantics of Python's rows[:n].
func pyHead[T any](rows []T, n int) []T {
	if n < 0 {
		n = max(len(rows)+n, 0)
	}
	return rows[:min(n, len(rows))]
}

// pyDumps returns v as JSON the way Python's json.dumps prints it with the default ensure_ascii.
func pyDumps(v any, indent int) string {
	return asciiJSON(jsonx.MustMarshal(v, indent))
}
