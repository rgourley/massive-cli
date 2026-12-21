package tools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/rgourley/massive-cli/internal/assets"
	"github.com/rgourley/massive-cli/internal/core"
)

const skillHeader = `---
name: massive-cli
description: Use when a task needs Massive market data (stocks, options, crypto, forex, indices, futures) from REST endpoints, WebSocket streams, or S3 flat files, and a shell is available. The ` + "`massive`" + ` CLI finds the endpoint, reports what the API key can reach, and prints JSON.
---

`

const (
	blockStart = "<!-- massive-cli:start -->"
	blockEnd   = "<!-- massive-cli:end -->"
)

const block = blockStart + "\n" + "## Massive market data\n" +
	"\n" +
	"Use the `massive` CLI for market data. It prints JSON in a pipe and never prompts.\n" +
	"\n" +
	"- `massive get <REST path>` calls any path of the Massive (Polygon.io) REST API, e.g.\n" +
	"  `massive get /v2/aggs/ticker/MSFT/prev`. It adds the key,\n" +
	"  retries, and paging (`--all`). Use it when you know the path.\n" +
	"- `massive api search <words>` finds a command across REST, WebSocket, and flat files.\n" +
	"- `massive api describe <group> <command>` shows its arguments and response fields.\n" +
	"- `massive plan` reports what the API key can reach.\n" +
	"- `massive agent guide` prints the full guide: output contract, exit codes, dates, filters.\n" +
	blockEnd + "\n"

// agentTargets maps each install target to its default file.
var agentTargets = map[string]string{"claude": "~/.claude/skills/massive-cli/SKILL.md", "agents-md": "AGENTS.md"}

// withBlock returns text with the CLI block. It replaces the block when text already holds one.
func withBlock(text string) string {
	start, end := strings.Index(text, blockStart), strings.Index(text, blockEnd)
	if start != -1 && end != -1 {
		return text[:start] + strings.TrimRight(block, "\n") + text[end+len(blockEnd):]
	}
	if strings.TrimSpace(text) != "" {
		return strings.TrimRight(text, "\n") + "\n\n" + block
	}
	return block
}

// expandUser expands a leading ~ to the home folder, as Python's os.path.expanduser does.
func expandUser(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return home + strings.TrimPrefix(path, "~")
}

// installContent returns the text to write for target. For agents-md it reads the file at dest.
func installContent(target, dest string) (string, error) {
	if target == "claude" {
		return skillHeader + assets.AgentGuide, nil
	}
	existing, err := os.ReadFile(dest)
	if errors.Is(err, os.ErrNotExist) {
		return withBlock(""), nil
	}
	if err != nil {
		return "", err
	}
	return withBlock(string(existing)), nil
}

func agentGroup() *cobra.Command {
	grp := core.Group("agent", "Set up a coding agent to use this CLI.")
	grp.AddCommand(&cobra.Command{
		Use:   "guide",
		Short: "Print the guide for coding agents.",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Print(assets.AgentGuide)
		},
	}, agentInstallCommand())
	return grp
}

func agentInstallCommand() *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:   "install {agents-md|claude}",
		Short: "Write the guide where the agent reads it.",
		Long: "Write the guide where the agent reads it.\n\n" +
			"`claude` writes a Claude Code skill. `agents-md` adds a short block to\n" +
			"AGENTS.md, which Codex, Cursor, and other agents read. The block is\n" +
			"replaced when the file already holds one.",
		Args: requireArgs("{agents-md|claude}"),
		Run: func(cmd *cobra.Command, args []string) {
			target := args[0]
			dest, ok := agentTargets[target]
			if !ok {
				usageError(cmd, fmt.Sprintf("Invalid value for '{agents-md|claude}': '%s' is not one of "+
					"'agents-md', 'claude'.", target))
			}
			if path != "" {
				dest = path
			}
			abs, err := filepath.Abs(expandUser(dest))
			if err != nil {
				core.Fail(err)
			}
			if err := os.MkdirAll(filepath.Dir(abs), 0o777); err != nil {
				core.Fail(err)
			}
			content, err := installContent(target, abs)
			if err != nil {
				core.Fail(err)
			}
			if err := os.WriteFile(abs, []byte(content), 0o666); err != nil {
				core.Fail(err)
			}
			fmt.Println(pyDumps(object("target", target, "path", abs), 0))
		},
	}
	cmd.Flags().StringVar(&path, "path", "",
		"File to write. Default: ~/.claude/skills/massive-cli/SKILL.md for claude, ./AGENTS.md for agents-md.")
	return cmd
}
