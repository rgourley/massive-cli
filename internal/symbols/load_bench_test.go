package symbols

import "testing"

func BenchmarkLoadAllLists(b *testing.B) {
	for range b.N {
		for _, m := range []string{"stocks", "crypto", "fx", "indices"} {
			Cached(m)
		}
	}
}
