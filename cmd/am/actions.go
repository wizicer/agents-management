package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"agents_management/internal/actions"
)

const actionHelp = `Usage: am action <subcommand> [options]
       am actions [options]
       am as [options]

Interactive PM2-style button dashboard for workspace commands.
Discovers actions from .vscode/settings.json (actionButtons), Makefile,
package.json (npm/pnpm/yarn/bun), Cargo.toml (including bin/examples),
go.mod (cmd/*), justfile, pyproject.toml, and docker-compose.

Subcommands:
  ui, tui            Launch interactive clickable button TUI (default for 'am actions' / 'am as')
  list, ls           List discovered actions (--json for JSON output)
  run <name|index>   Run a discovered action directly in the foreground

Options:
  -h, --help         Show help`

func handleActions(args []string, showHelp bool, defaultUI bool) {
	if showHelp {
		fmt.Println(actionHelp)
		return
	}

	sub := "ui"
	var subArgs []string
	if len(args) > 0 {
		sub = args[0]
		subArgs = args[1:]
	} else if !defaultUI {
		sub = "ui"
	}

	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: cannot determine working directory: %v\n", err)
		os.Exit(1)
	}

	switch sub {
	case "ui", "tui":
		if err := actions.RunTUI(cwd); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	case "list", "ls":
		jsonOut := false
		for _, a := range subArgs {
			if a == "--json" {
				jsonOut = true
			} else {
				fmt.Fprintf(os.Stderr, "Error: unknown flag %q for 'am action list'\n", a)
				os.Exit(1)
			}
		}
		list, err := actions.Scan(cwd)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		if jsonOut {
			data, err := json.MarshalIndent(list, "", "  ")
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			fmt.Println(string(data))
			return
		}
		if len(list) == 0 {
			fmt.Println("No actions discovered in current directory.")
			return
		}
		for i, a := range list {
			fmt.Printf("%2d. [%-8s] %-22s -> %s\n", i+1, a.Source, a.Name, a.Command)
		}
	case "run":
		if len(subArgs) == 0 {
			fmt.Fprintln(os.Stderr, "Error: missing <name|index> for 'am action run'")
			os.Exit(1)
		}
		query := strings.Join(subArgs, " ")
		list, err := actions.Scan(cwd)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		var chosen *actions.Action
		if idx, convErr := strconv.Atoi(query); convErr == nil && idx >= 1 && idx <= len(list) {
			chosen = &list[idx-1]
		} else {
			qLower := strings.ToLower(query)
			for i := range list {
				if strings.ToLower(list[i].Name) == qLower || strings.ToLower(list[i].Command) == qLower {
					chosen = &list[i]
					break
				}
			}
		}
		if chosen == nil {
			fmt.Fprintf(os.Stderr, "Error: action %q not found (run 'am action list' to inspect)\n", query)
			os.Exit(1)
		}
		fmt.Printf("▶ [%s] %s: %s\n", chosen.Source, chosen.Name, chosen.Command)
		cmd := exec.Command("sh", "-c", chosen.Command)
		cmd.Dir = chosen.Cwd
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown 'am action' subcommand %q\n\n%s\n", sub, actionHelp)
		os.Exit(1)
	}
}
