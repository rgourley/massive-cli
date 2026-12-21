package jsonx

import (
	"encoding/json"
	"testing"
)

// FuzzDecodeRoundTrip checks that any input either fails to decode, or decodes,
// prints, and decodes again to the same printed text. The printer must never
// write JSON that its own decoder rejects.
func FuzzDecodeRoundTrip(f *testing.F) {
	for _, seed := range []string{`{"a":1,"b":[true,null,"x"]}`, `[1.5e300,-0.0,1E5]`, `" <&>"`,
		`{"t":1793595600000,"c":338.32}`, `{}`, `[]`, `{"a":{"a":{"a":[]}}}`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		v, err := DecodeBytes(data)
		if err != nil {
			return
		}
		out, err := Marshal(v, 2)
		if err != nil {
			t.Fatalf("Marshal failed on a decoded value: %v", err)
		}
		if !json.Valid([]byte(out)) {
			t.Fatalf("Marshal wrote invalid JSON: %q", out)
		}
		again, err := DecodeBytes([]byte(out))
		if err != nil {
			t.Fatalf("decode of printed JSON failed: %v", err)
		}
		if out2 := MustMarshal(again, 2); out2 != out {
			t.Fatalf("round trip changed the text:\n%s\n%s", out, out2)
		}
	})
}
