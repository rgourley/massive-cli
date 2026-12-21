package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/core"
)

// completionMarker marks the line that `massive completion install` adds to a shell startup file.
const completionMarker = "# massive: shell completion"

// completionLines are the startup-file lines for each shell that reads a startup file.
// The zsh line loads compinit first when the user's setup has not loaded it.
var completionLines = map[string]string{
	"zsh":  `(( $+functions[compdef] )) || { autoload -U compinit && compinit; }; source <(massive completion zsh)`,
	"bash": `source <(massive completion bash)`,
}

// addCompletionInstall adds `massive completion install` to the default completion command of root.
func addCompletionInstall(root *cobra.Command) {
	root.InitDefaultCompletionCmd()
	var completion *cobra.Command
	for _, c := range root.Commands() {
		if c.Name() == "completion" {
			completion = c
		}
	}
	if completion == nil {
		return
	}
	var shell string
	install := &cobra.Command{
		Use:   "install",
		Short: "Set up Tab completion for your shell: zsh, bash, or fish.",
		Long: "Set up Tab completion for your shell: zsh, bash, or fish.\n\n" +
			"zsh and bash: adds one line to ~/.zshrc or ~/.bashrc. fish: writes " +
			"~/.config/fish/completions/massive.fish. Running it again changes nothing. " +
			"Open a new shell after it.",
		Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			if shell == "" {
				shell = filepath.Base(os.Getenv("SHELL"))
			}
			home, err := os.UserHomeDir()
			if err != nil {
				core.Dief(core.ExitError, "error: no home folder: %v", err)
			}
			switch shell {
			case "zsh":
				reportInstall(appendOnce(filepath.Join(home, ".zshrc"), completionLines["zsh"]))
			case "bash":
				reportInstall(appendOnce(filepath.Join(home, ".bashrc"), completionLines["bash"]))
			case "fish":
				reportInstall(writeFishCompletion(root, filepath.Join(home, ".config", "fish", "completions", "massive.fish")))
			default:
				core.Dief(core.ExitUsage, "error: no automatic setup for the shell %q. Pass --shell zsh, bash, or fish, "+
					"or run `massive completion --help` for the scripts.", shell)
			}
		},
	}
	install.Flags().StringVar(&shell, "shell", "", "zsh, bash, or fish. Default: the shell in $SHELL.")
	completion.AddCommand(install)
}

// installResult tells what install did: the file, and whether it changed.
type installResult struct {
	path    string
	changed bool
}

func reportInstall(r installResult) {
	if !r.changed {
		fmt.Printf("already set up in %s\n", core.TildePath(r.path))
		return
	}
	fmt.Printf("set up Tab completion in %s. Open a new shell to use it.\n", core.TildePath(r.path))
}

// appendOnce adds line, with the marker comment, to the end of the file at path.
// It changes nothing when the file holds the marker already.
func appendOnce(path, line string) installResult {
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		core.Dief(core.ExitError, "error: could not read %s: %v", path, err)
	}
	if bytes.Contains(old, []byte(completionMarker)) {
		return installResult{path, false}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		core.Dief(core.ExitError, "error: could not write %s: %v", path, err)
	}
	defer f.Close()
	sep := ""
	if len(old) > 0 && !strings.HasSuffix(string(old), "\n") {
		sep = "\n"
	}
	if _, err := fmt.Fprintf(f, "%s\n%s\n%s\n", sep, completionMarker, line); err != nil {
		core.Dief(core.ExitError, "error: could not write %s: %v", path, err)
	}
	return installResult{path, true}
}

// writeFishCompletion writes the fish completion script to path, which fish loads by itself.
func writeFishCompletion(root *cobra.Command, path string) installResult {
	var script bytes.Buffer
	if err := root.GenFishCompletion(&script, true); err != nil {
		core.Dief(core.ExitError, "error: could not make the fish script: %v", err)
	}
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, script.Bytes()) {
		return installResult{path, false}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		core.Dief(core.ExitError, "error: could not make %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, script.Bytes(), 0o644); err != nil {
		core.Dief(core.ExitError, "error: could not write %s: %v", path, err)
	}
	return installResult{path, true}
}
