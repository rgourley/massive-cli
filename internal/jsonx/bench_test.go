package jsonx

import (
	"encoding/json"
	"os"
	"testing"
)

func spec(b *testing.B) []byte {
	data, err := os.ReadFile("../assets/openapi.json")
	if err != nil {
		b.Fatal(err)
	}
	return data
}

func BenchmarkDecodeOrdered(b *testing.B) {
	data := spec(b)
	b.SetBytes(int64(len(data)))
	for range b.N {
		DecodeBytes(data)
	}
}

func BenchmarkDecodeStdlibMap(b *testing.B) {
	data := spec(b)
	b.SetBytes(int64(len(data)))
	for range b.N {
		var v any
		json.Unmarshal(data, &v)
	}
}

func BenchmarkMarshalIndent(b *testing.B) {
	v, _ := DecodeBytes(spec(b))
	for range b.N {
		Marshal(v, 2)
	}
}
