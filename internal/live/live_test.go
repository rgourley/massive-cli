package live

import (
	"testing"

	"github.com/rgourley/massive-cli/internal/jsonx"
)

func object(t *testing.T, text string) *jsonx.Object {
	t.Helper()
	v, err := jsonx.DecodeBytes([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return v.(*jsonx.Object)
}

// The expected values come from the Python CLI: compare.plot with the same input.
func TestPlotMatchesPython(t *testing.T) {
	lines := []line{
		{"cyan", []point{{0, 0}, {10, 5}, {20, -2.5}}},
		{"red", []point{{5, 1}}},
	}
	chars, owner, low, high := plot(lines, 6, 3)
	wantChars := []string{" ⢀⠔⢣  ", "⡠⢪ ⡀⢣ ", "     ⢣"}
	wantOwner := [][]string{{"", "cyan", "cyan", "cyan", "", ""}, {"cyan", "red", "", "", "cyan", ""},
		{"", "", "", "", "", "cyan"}}
	for y := range chars {
		if string(chars[y]) != wantChars[y] {
			t.Errorf("row %d = %q, want %q", y, string(chars[y]), wantChars[y])
		}
		for x := range owner[y] {
			if owner[y][x] != wantOwner[y][x] {
				t.Errorf("owner[%d][%d] = %q, want %q", y, x, owner[y][x], wantOwner[y][x])
			}
		}
	}
	if low != -2.5 || high != 5 {
		t.Errorf("scale = %v..%v, want -2.5..5", low, high)
	}
}

func TestMergeBars(t *testing.T) {
	var bars []*jsonx.Object
	for _, b := range []string{
		`{"t": 1, "o": 10, "h": 12, "l": 9, "c": 11, "v": 0.1}`,
		`{"t": 2, "o": 11, "h": 13.0, "l": 8, "c": 12, "v": 0.2}`,
		`{"t": 3, "o": 12, "h": 13, "l": 8.0, "c": 10, "v": 0.3}`,
		`{"t": 4, "o": 10, "h": 11, "l": 9, "c": 10, "v": 5}`,
	} {
		bars = append(bars, object(t, b))
	}
	if got := mergeBars(bars, 4); len(got) != 4 || got[0] != bars[0] {
		t.Fatalf("bars that fit must come back unchanged")
	}
	got := jsonx.MustMarshal(objectsToAny(mergeBars(bars, 2)), 0)
	// Python: max() keeps the first maximum (13.0), sum() is compensated (0.6, not 0.6000000000000001).
	want := `[{"t": 1, "end_t": 2, "o": 10, "h": 13.0, "l": 8, "c": 12, "v": 0.30000000000000004, "bars": 2}, ` +
		`{"t": 3, "end_t": 4, "o": 12, "h": 13, "l": 8.0, "c": 10, "v": 5.3, "bars": 2}]`
	if got != want {
		t.Errorf("merge =\n%s\nwant\n%s", got, want)
	}
	three := []*jsonx.Object{object(t, `{"v": 0.1}`), object(t, `{"v": 0.2}`), object(t, `{"v": 0.3}`)}
	if s := jsonx.MustMarshal(sumVolume(three), 0); s != "0.6" {
		t.Errorf("sum = %s, want 0.6", s)
	}
	ints := []*jsonx.Object{object(t, `{"v": 1}`), object(t, `{"v": 2}`)}
	if s := jsonx.MustMarshal(sumVolume(ints), 0); s != "3" {
		t.Errorf("sum = %s, want 3", s)
	}
}

func TestOptionPrice(t *testing.T) {
	cases := []struct{ contract, price, source string }{
		{`{"last_quote": {"bid": 1, "ask": 3}, "last_trade": {"price": 9}}`, "2.0", `"quote mid"`},
		{`{"last_quote": {"bid": 0, "ask": 3}, "last_trade": {"price": 9}}`, "9", `"last trade"`},
		{`{"fmv": 4.5, "day": {"close": 4}}`, "4.5", `"fmv"`},
		{`{"day": {"close": 4}}`, "4", `"day close"`},
		{`{}`, "null", "null"},
	}
	for _, c := range cases {
		price, source := optionPrice(object(t, c.contract))
		if p, s := jsonx.MustMarshal(price, 0), jsonx.MustMarshal(source, 0); p != c.price || s != c.source {
			t.Errorf("%s: got %s %s, want %s %s", c.contract, p, s, c.price, c.source)
		}
	}
}

func TestWatchRowTime(t *testing.T) {
	// A millisecond time goes through float64 the same way as in Python.
	row := watchRow(object(t, `{"ticker": "AAPL", "last_trade": {"price": 1, "sip_timestamp": 1796345989927}}`))
	if got := jsonx.MustMarshal(row.Value("as_of"), 0); got != "1796345989927" {
		t.Errorf("as_of = %s", got)
	}
	absent := watchRow(object(t, `{"ticker": "ZZ", "error": "NOT_FOUND", "message": "no data"}`))
	if got := jsonx.MustMarshal(absent, 0); got != `{"symbol": "ZZ", "error": "NOT_FOUND", "message": "unknown symbol"}` {
		t.Errorf("error row = %s", got)
	}
}
