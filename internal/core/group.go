package core

import (
	"strings"

	"github.com/spf13/cobra"
)

// Group returns a command group. A group with no subcommand prints its help.
// An unknown subcommand exits with a usage error that names the closest
// commands, before any flag of the unknown command is parsed.
func Group(use, short string) *cobra.Command {
	return &cobra.Command{
		Use:                use,
		Short:              short,
		DisableFlagParsing: true,
		Run: func(cmd *cobra.Command, args []string) {
			if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
				cmd.Help()
				return
			}
			UnknownCommand(cmd, args[0])
		},
	}
}

// UnknownCommand exits with a usage error that names the subcommands of cmd that are close to word.
func UnknownCommand(cmd *cobra.Command, word string) {
	msg := "error: no command '" + word + "' in `" + cmd.CommandPath() + "`."
	if near := Suggest(cmd, word); len(near) > 0 {
		msg += " Did you mean " + strings.Join(near, ", ") + "?"
	}
	Die(msg+" Run `"+cmd.CommandPath()+" --help` for the commands.", ExitUsage)
}

// Suggest returns the subcommands of cmd that are close to word. Cobra finds
// near spellings and prefixes. Suggest also finds two swapped adjacent letters
// (sotcks for stocks), which cobra counts as two edits.
func Suggest(cmd *cobra.Command, word string) []string {
	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = 2 // cobra sets this default only on its own error path
	}
	if near := cmd.SuggestionsFor(word); len(near) > 0 {
		return near
	}
	var out []string
	for _, c := range cmd.Commands() {
		if c.IsAvailableCommand() && swapped(strings.ToLower(word), c.Name()) {
			out = append(out, c.Name())
		}
	}
	return out
}

// swapped reports whether a and b differ only by one swap of two adjacent letters.
func swapped(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	return i+1 < len(a) && a[i] == b[i+1] && a[i+1] == b[i] && a[i+2:] == b[i+2:]
}
