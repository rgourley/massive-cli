package symbols

import "testing"

// FuzzEditDistance checks the properties of the distance: zero only for equal
// strings, the same in both directions, and never more than the longer length.
func FuzzEditDistance(f *testing.F) {
	f.Add("appel", "apple")
	f.Add("", "x")
	f.Add("nvidea", "nvidia")
	f.Fuzz(func(t *testing.T, a, b string) {
		d := editDistance(a, b)
		// The distance compares runes, and an invalid byte reads as U+FFFD, so
		// equal means equal after the conversion to runes.
		same := string([]rune(a)) == string([]rune(b))
		if (d == 0) != same {
			t.Fatalf("editDistance(%q, %q) = %d, but the strings are equal: %v", a, b, d, same)
		}
		if d != editDistance(b, a) {
			t.Fatalf("editDistance(%q, %q) is not symmetric", a, b)
		}
		if d > max(len([]rune(a)), len([]rune(b))) {
			t.Fatalf("editDistance(%q, %q) = %d is above the longer length", a, b, d)
		}
	})
}

// FuzzMatch checks that any query returns at most the limit and never panics.
func FuzzMatch(f *testing.F) {
	for _, seed := range []string{"apple", "X:BTCUSD", "s&p 500", "", ":", "x:", "  ", "é"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, q string) {
		if got := Match(sample, q, 3); len(got) > 3 {
			t.Fatalf("Match(%q) returned %d results", q, len(got))
		}
	})
}

// FuzzWithin checks that the fast bounded check agrees with editDistance.
func FuzzWithin(f *testing.F) {
	f.Add("appel", "apple", 1)
	f.Add("microsft", "microsoft", 2)
	f.Add("abc", "", 3)
	f.Fuzz(func(t *testing.T, a, b string, k int) {
		k = abs(k) % 4
		if got, want := within(a, b, k), editDistance(a, b) <= k; got != want {
			t.Fatalf("within(%q, %q, %d) = %v, editDistance = %d", a, b, k, got, editDistance(a, b))
		}
	})
}
