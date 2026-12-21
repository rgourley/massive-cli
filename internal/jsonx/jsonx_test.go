package jsonx

import "testing"

func TestFloatsPrintAsPythonDoes(t *testing.T) {
	cases := map[float64]string{1: "1.0", 0: "0.0", 0.1: "0.1", 33543945: "33543945.0", 1e20: "1e+20", 1.5e-5: "1.5e-05"}
	for f, want := range cases {
		if got := MustMarshal(f, 0); got != want {
			t.Errorf("Marshal(%v) = %s, want %s", f, got, want)
		}
	}
}
