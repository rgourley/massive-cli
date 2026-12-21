package main

import (
	"reflect"
	"testing"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/tools"
)

func TestSplitArgs(t *testing.T) {
	cases := map[string][]string{
		"":                               nil,
		"AAPL --limit 2":                 {"AAPL", "--limit", "2"},
		"  AAPL   1y  ":                  {"AAPL", "1y"},
		`--filter 'date.gte=2024-01-01'`: {"--filter", "date.gte=2024-01-01"},
		`--search "apple inc"`:           {"--search", "apple inc"},
		`a\ b c`:                         {"a b", "c"},
		`''`:                             {""},
	}
	for in, want := range cases {
		got, err := splitArgs(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("splitArgs(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := splitArgs(`"open`); err == nil {
		t.Error(`splitArgs("open) must report the open quote`)
	}
}

func TestPaletteExamplesOnlyWhenEmpty(t *testing.T) {
	spec := core.LoadSpec()
	app := &core.App{Spec: spec, Registry: core.BuildRegistry(spec)}
	m := &paletteModel{ix: tools.NewIndex(app, []tools.Match{{Command: "quote", Summary: "prices"}})}

	m.setQuery("")
	if m.examples != len(paletteExamples) || m.results[0].Command != paletteExamples[0].Command {
		t.Fatalf("an empty palette starts with %d examples, then %q; want %d examples", m.examples, m.results[0].Command, len(paletteExamples))
	}
	if m.results[m.examples].Command != "quote" {
		t.Errorf("after the examples comes %q, want the first command", m.results[m.examples].Command)
	}

	m.setQuery("short interest")
	if m.examples != 0 || m.results[0].Command != "stocks short-interest" {
		t.Errorf("a search shows %d examples and starts with %q; want 0 and stocks short-interest", m.examples, m.results[0].Command)
	}
}
