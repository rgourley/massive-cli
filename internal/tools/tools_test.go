package tools

import (
	"reflect"
	"strings"
	"testing"

	"github.com/rgourley/massive-cli/internal/jsonx"
)

func TestSearchRanksByWordsThenWeightThenStocks(t *testing.T) {
	entries := []searchEntry{
		{Command: "crypto trades", Summary: "trades"},
		{Command: "stocks trades", Summary: "trades"},
		{Command: "options quotes", Text: "trades and quotes"},
		{Command: "forex last", Summary: "nothing"},
	}
	var got []string
	for _, e := range search(entries, []string{"trades", "quotes"}) {
		got = append(got, e.Command)
	}
	want := []string{"options quotes", "stocks trades", "crypto trades"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func runArgs(t *testing.T, raw string) ([]string, error) {
	t.Helper()
	v, err := jsonx.DecodeBytes([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return toolArgv("run_command", v.(*jsonx.Object), map[string]bool{"stocks": true})
}

func TestRunCommandRefusals(t *testing.T) {
	cases := map[string]string{
		`{}`:                                          "'args'",
		`{"args": "stocks"}`:                          "args must be an array of strings",
		`{"args": []}`:                                "args must start with a command group",
		`{"args": ["config", "list"]}`:                "run_command does not run `config`",
		`{"args": ["files", "download"]}`:             "run_command runs only `files datasets|describe|ls`",
		`{"args": ["ws", "replay", "f"]}`:             "it reads local files",
		`{"args": ["stocks", "--base-url=http://x"]}`: "does not accept --base-url",
		`{"args": ["ws", "crypto", "--count", "0"]}`:  "--count must be above 0 and at most 1000",
		`{"args": ["ws", "crypto", "--duration=x"]}`:  "--duration needs a number",
	}
	for raw, want := range cases {
		if _, err := runArgs(t, raw); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error with %q", raw, err, want)
		}
	}
}

func TestRunCommandAddsStreamLimits(t *testing.T) {
	got, err := runArgs(t, `{"args": ["ws", "crypto", "trades"]}`)
	want := []string{"ws", "crypto", "trades", "--count", "20", "--duration", "15"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v %v, want %v", got, err, want)
	}
	got, _ = runArgs(t, `{"args": ["ws", "list"]}`)
	if !reflect.DeepEqual(got, []string{"ws", "list"}) {
		t.Fatalf("ws list got %v", got)
	}
}

func TestAsciiJSON(t *testing.T) {
	if got := asciiJSON(`"é…😀"`); got != `"`+`\u00e9\u2026\ud83d\ude00"` {
		t.Fatalf("got %s", got)
	}
}
