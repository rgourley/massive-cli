package live

import "testing"

// Saved ticker types load again, and an unknown type is not saved.
func TestSavedTypes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	saveTypes(typeCache{"AAPL": "CS", "ABCDW": "WARRANT", "ZZZZ": nil})
	got := knownTypes("stocks")
	if got["AAPL"] != "CS" || got["ABCDW"] != "WARRANT" {
		t.Errorf("knownTypes = %v, want AAPL CS and ABCDW WARRANT", got)
	}
	if _, ok := got["ZZZZ"]; ok {
		t.Error("an unknown type must not be saved, so the next run looks it up again")
	}
}
