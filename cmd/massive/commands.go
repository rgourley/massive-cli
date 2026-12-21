package main

import (
	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
	"github.com/rgourley/massive-cli/internal/data"
	"github.com/rgourley/massive-cli/internal/live"
	"github.com/rgourley/massive-cli/internal/login"
	"github.com/rgourley/massive-cli/internal/symbols"
	"github.com/rgourley/massive-cli/internal/tools"
)

// handCommands returns the hand-written commands.
func handCommands(app *core.App) []*cobra.Command {
	var out []*cobra.Command
	out = append(out, live.Commands(app)...)
	out = append(out, data.Commands(app)...)
	out = append(out, tools.Commands(app)...)
	out = append(out, symbols.FindCommand())
	// login stays out of the help until the dashboard has the /dashboard/cli-auth page.
	loginCmd := login.Command()
	loginCmd.Hidden = true
	out = append(out, loginCmd)
	return out
}
