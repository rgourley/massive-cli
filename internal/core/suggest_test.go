package core

import (
	"reflect"
	"testing"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/jsonx"
)

func TestSuggest(t *testing.T) {
	root := &cobra.Command{Use: "massive"}
	for _, name := range []string{"stocks", "options", "quote"} {
		root.AddCommand(&cobra.Command{Use: name, Run: func(*cobra.Command, []string) {}})
	}
	cases := map[string][]string{
		"sotcks": {"stocks"}, // two adjacent letters swapped
		"stcks":  {"stocks"}, // one letter missing
		"quot":   {"quote"},  // prefix
		"zzzz":   nil,
	}
	for word, want := range cases {
		if got := Suggest(root, word); !reflect.DeepEqual(got, want) {
			t.Errorf("Suggest(%q) = %v, want %v", word, got, want)
		}
	}
}

func TestRecordsPathEmptyIndicator(t *testing.T) {
	data, err := jsonx.DecodeBytes([]byte(`{"results":{"underlying":{"url":"u"}},"status":"OK"}`))
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := RecordsOf(data, "")
	if len(rows) != 0 {
		t.Errorf("an indicator response with no values gives %d records, want 0", len(rows))
	}
}
