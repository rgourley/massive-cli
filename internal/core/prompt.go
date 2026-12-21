package core

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// Promptable reports whether the CLI can ask a person for a missing argument:
// stdin, stdout, and stderr are terminals. A script or an agent never gets a prompt.
func Promptable() bool {
	for _, f := range []*os.File{os.Stdin, os.Stdout, os.Stderr} {
		if !term.IsTerminal(int(f.Fd())) {
			return false
		}
	}
	return true
}

// ArgsOrAsk returns check, except that no arguments pass on a terminal, so
// that the command can ask for them with Ask.
func ArgsOrAsk(check cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 && Promptable() {
			return nil
		}
		return check(cmd, args)
	}
}

// Ask asks for the arguments of a command on stderr and returns the words of
// the answer. An empty answer or the end of input exits with a usage error.
func Ask(name, hint string) []string {
	fmt.Fprintf(os.Stderr, "%s (%s): ", name, hint)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	words := strings.Fields(line)
	if len(words) == 0 {
		fmt.Fprintln(os.Stderr)
		Dief(ExitUsage, "error: %s is required.", name)
	}
	return words
}
