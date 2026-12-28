package core

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rgourley/massive-cli/internal/jsonx"
)

func TestTableCell(t *testing.T) {
	cases := map[string]string{
		"344.69801999999964": "344.698",  // 6 significant digits
		"345.87":             "345.87",   // no added zero
		"345.8":              "345.80",   // at least 2 decimals
		"60481.2234":         "60481.22", // a large price keeps cents
		"1.083456":           "1.08346",  // forex keeps 5 decimals
		"0.000123456789":     "0.000123457",
		"8.92e-06":           "0.00000892", // no scientific notation
		"34402411.0":         "34402411",   // a volume sent as a decimal
		"116421.93":          "116421.93",
		"-2.5":               "-2.50",
		"42":                 "42", // an integer stays as sent
	}
	for in, want := range cases {
		if got := tableCell(json.Number(in)); got != want {
			t.Errorf("tableCell(%s) = %q, want %q", in, got, want)
		}
	}
	if got := tableCell(344.69801999999964); got != "344.698" {
		t.Errorf("tableCell(float64) = %q, want 344.698", got)
	}
}

func TestIsMidnight(t *testing.T) {
	cases := []struct {
		at   string
		want bool
	}{
		{"2026-12-04T05:00:00Z", true},  // New York midnight in standard time
		{"2026-07-01T04:00:00Z", true},  // New York midnight in daylight time
		{"2026-07-01T05:00:00Z", false}, // 1:00 in New York in daylight time
		{"2026-12-04T04:00:00Z", false}, // 23:00 in New York in standard time
		{"2026-12-04T00:00:00Z", true},  // UTC midnight: a crypto day bar
		{"2026-12-04T14:30:00Z", false},
		{"2026-03-08T05:00:00Z", true}, // the day daylight time starts, at 2:00
		{"2026-11-01T04:00:00Z", true}, // the day daylight time ends, at 2:00
		{"2026-11-02T05:00:00Z", true},
	}
	for _, c := range cases {
		at, _ := time.Parse(time.RFC3339, c.at)
		if got := isMidnight(at); got != c.want {
			t.Errorf("isMidnight(%s) = %v, want %v", c.at, got, c.want)
		}
	}
}

func TestDisplayTime(t *testing.T) {
	if got := Display("t", json.Number("1796360400000")); got != "2026-12-04" {
		t.Errorf("a day bar = %q, want 2026-12-04", got)
	}
	if got := Display("t", json.Number("1796394600000")); got != "2026-12-04 14:30:00 UTC" {
		t.Errorf("an intraday bar = %q, want 2026-12-04 14:30:00 UTC", got)
	}
}

func TestTableColumnsFlattenNested(t *testing.T) {
	row := func(text string) *jsonx.Object {
		v, err := jsonx.DecodeBytes([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return v.(*jsonx.Object)
	}
	rows := flattenRows([]*jsonx.Object{
		row(`{"break_even_price": 724.8, "greeks": {}, "details": {"contract_type": "call", "strike_price": 550, "ticker": "O:SPY1"}, "underlying_asset": {"ticker": "SPY"}}`),
		row(`{"break_even_price": 724.7, "greeks": {}, "details": {"contract_type": "put", "strike_price": 555, "ticker": "O:SPY2"}, "underlying_asset": {"ticker": "SPY"}}`),
	})
	got := strings.Join(tableColumns(rows), ",")
	want := "details.ticker,details.contract_type,details.strike_price,break_even_price,underlying_asset.ticker"
	if got != want {
		t.Errorf("columns = %s\nwant      %s", got, want)
	}
	if v := rows[1].Value("details.strike_price"); v == nil {
		t.Error("a nested value is missing after flattening")
	}
}
