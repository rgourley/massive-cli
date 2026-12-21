package data

import (
	"slices"
	"testing"
	"time"

	"github.com/rgourley/massive-cli/internal/jsonx"
)

// TestSign checks sign against the GET examples of the AWS S3 Signature Version 4 documentation.
func TestSign(t *testing.T) {
	now := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	const access, secret = "AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	cases := []struct {
		path    string
		query   map[string]string
		headers map[string]string
		want    string
	}{
		{"/test.txt", map[string]string{}, map[string]string{"range": "bytes=0-9"},
			"AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, " +
				"SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, " +
				"Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"},
		{"/", map[string]string{"max-keys": "2", "prefix": "J"}, nil,
			"AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, " +
				"SignedHeaders=host;x-amz-content-sha256;x-amz-date, " +
				"Signature=34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7"},
	}
	for _, c := range cases {
		got := sign("GET", "examplebucket.s3.amazonaws.com", c.path, c.query, c.headers, access, secret, "us-east-1", now)
		if got["Authorization"] != c.want {
			t.Errorf("sign %s:\n got %s\nwant %s", c.path, got["Authorization"], c.want)
		}
	}
}

func decodeObject(t *testing.T, text string) *jsonx.Object {
	t.Helper()
	v, err := jsonx.DecodeBytes([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return v.(*jsonx.Object)
}

// TestWaits checks the replay waits: the time unit of each field, --speed, and --max-gap.
func TestWaits(t *testing.T) {
	lines := []string{
		`{"t": 1700000000000}`,               // milliseconds
		`{"x": 1}`,                           // no time: no wait
		`{"t": 1700000002000000000}`,         // nanoseconds, 2 s later
		`{"e": 1700000003}`,                  // seconds, 1 s later
		`{"t": 1700000000000, "s": 5}`,       // earlier: no wait
		`{"t": 1700000060000}`,               // 60 s later: capped
		`{"t": true, "e": "x", "s": 1.7e12}`, // only s is a time
	}
	events := func(yield func(*jsonx.Object) bool) {
		for _, l := range lines {
			if !yield(decodeObject(t, l)) {
				return
			}
		}
	}
	var got []float64
	for _, gap := range waits(events, 2, 5) {
		got = append(got, gap)
	}
	want := []float64{0, 0, 1, 0.5, 0, 5, 0}
	if !slices.Equal(got, want) {
		t.Errorf("waits = %v, want %v", got, want)
	}
	got = nil
	for _, gap := range waits(events, 0, 5) {
		got = append(got, gap)
	}
	if !slices.Equal(got, make([]float64, len(lines))) {
		t.Errorf("waits at speed 0 = %v, want no waits", got)
	}
}

// TestReferenced checks that only a table name outside strings, comments, and aliases counts.
func TestReferenced(t *testing.T) {
	cases := map[string][]string{
		"select * from stocks_day_aggregates limit 5":                     {"stocks_day_aggregates"},
		"SELECT * FROM Stocks_Day_Aggregates s, crypto_trades":            {"crypto_trades", "stocks_day_aggregates"},
		"select * from read_csv('stocks_day_aggregates.csv')":             nil,
		"select 1 -- stocks_day_aggregates\n":                             nil,
		"select 1 /* stocks_day_aggregates */":                            nil,
		"select 1 as stocks_day_aggregates":                               nil,
		`select * from "stocks_day_aggregates"`:                           {"stocks_day_aggregates"},
		"select a.ticker from x a join main.stocks_day_aggregates b on 1": {"stocks_day_aggregates"},
	}
	for sql, want := range cases {
		var got []string
		for _, d := range referenced(sql) {
			got = append(got, tableName(d))
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("referenced(%q) = %v, want %v", sql, got, want)
		}
	}
}

func TestAsciiOnly(t *testing.T) {
	if got := asciiOnly("{\"a\": \"\u00e9\u2014\U0001F600\"}"); got != `{"a": "\u00e9\u2014\ud83d\ude00"}` {
		t.Errorf("asciiOnly = %s", got)
	}
}
