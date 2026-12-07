package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/calebtonn/coal/internal/paths"
	"github.com/calebtonn/coal/internal/store"
)

func initCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Create the data directory if it does not exist",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, err := dataHome()
			if err != nil {
				return err
			}
			if err := initHome(dir); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintln(out, dir)
			bin, err := os.Executable()
			if err != nil {
				return nil // the data directory exists; only the hints need the path
			}
			if r, err := filepath.EvalSymlinks(bin); err == nil {
				bin = r
			}
			custom := homeFlag != "" || os.Getenv(paths.EnvHome) != ""
			fmt.Fprint(out, initNextSteps(bin, dir, custom))
			return nil
		},
	}
}

// initHome creates the data directory layout and history through the
// store. It never overwrites an existing config.json, so running it
// twice is safe.
func initHome(dir string) error {
	_, err := store.Open(dir)
	return err
}

// initNextSteps is the text coal init prints after the data directory:
// the two setup steps for Claude Code and the first command to run. bin
// is the absolute path of the running binary; dir is the data directory,
// named in the output only when the user chose it (custom), because the
// default needs no setting. The MCP block is the one the clients read as
// mcpServers: command, args and an optional env.
func initNextSteps(bin, dir string, custom bool) string {
	server := map[string]any{"command": bin, "args": []string{"mcp"}}
	prefix := ""
	if custom {
		server["env"] = map[string]string{paths.EnvHome: dir}
		prefix = paths.EnvHome + "=" + shellQuote(dir) + " "
	}
	block, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"coal": server}}, "  ", "  ")
	var b strings.Builder
	b.WriteString("\nNext steps\n\n")
	b.WriteString("1. Record what Claude Code builds. Add the COAL hooks to its settings file:\n\n")
	fmt.Fprintf(&b, "     %s%s adapter install claude-code --settings ~/.claude/settings.json\n\n", prefix, shellQuote(bin))
	b.WriteString("   The original file is kept as settings.json.bak.\n\n")
	b.WriteString("2. Let AI tools search the record. Add this server to the MCP config of Claude Desktop\n")
	b.WriteString("   or Cursor:\n\n")
	fmt.Fprintf(&b, "  %s\n\n", block)
	b.WriteString("3. Record something now. Run this inside a project directory, not your home directory:\n\n")
	fmt.Fprintf(&b, "     %s%s new --intent \"what I am working on\"\n", prefix, shellQuote(bin))
	fmt.Fprintf(&b, "     %s%s find\n", prefix, shellQuote(bin))
	return b.String()
}
