package core

import (
	"testing"

	"github.com/spf13/cobra"
)

// In a test, stdin and stdout are not terminals, so a missing argument is an error, not a prompt.
func TestArgsOrAskOutsideATerminal(t *testing.T) {
	check := ArgsOrAsk(cobra.MinimumNArgs(1))
	if err := check(&cobra.Command{}, nil); err == nil {
		t.Error("no arguments outside a terminal must fail, not wait for a prompt")
	}
	if err := check(&cobra.Command{}, []string{"AAPL"}); err != nil {
		t.Errorf("one argument must pass: %v", err)
	}
}
