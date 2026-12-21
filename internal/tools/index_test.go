package tools

import (
	"strings"
	"testing"

	"github.com/rgourley/massive-cli/internal/core"
)

func TestIndexFind(t *testing.T) {
	spec := core.LoadSpec()
	app := &core.App{Spec: spec, Registry: core.BuildRegistry(spec)}
	first := []Match{{"find", "Find a ticker from a name"}, {"quote", "One price line per symbol"}}
	ix := NewIndex(app, first)
	if got := ix.Find("  "); len(got) != 2 || got[0].Command != "find" {
		t.Errorf("an empty query = %v, want the first commands", got)
	}
	top := func(q string) string {
		found := ix.Find(q)
		if len(found) == 0 {
			return ""
		}
		return found[0].Command
	}
	for q, want := range map[string]string{
		"treasury yields": "economy yields",
		"short interest":  "stocks short-interest",
		"quote":           "quote",
	} {
		if got := top(q); got != want {
			t.Errorf("Find(%q) starts with %q, want %q", q, got, want)
		}
	}
	// An old name finds a new command: aggregates is now bars in each market.
	if got := top("aggregates"); !strings.HasSuffix(got, " bars") {
		t.Errorf("Find(aggregates) starts with %q, want a bars command", got)
	}
}
