package main

import (
	"fmt"
	"os"
	"strings"

	"agents_management/internal/runner"
	"agents_management/internal/syncer"
	"agents_management/internal/untracked"
	"agents_management/internal/workspace"
)

const version = "0.1.0"

const rootHelp = `Usage: am <command> [arguments] [options]

Agents Management (am) - Distributed workspace & file synchronization tool.

Commands:
  push         Push current Git repository committed history to remote node
  pull         Pull committed Git history from remote node into current repository
  untracked    Synchronize uncommitted & non-ignored files with large-file gatekeeper

Global Options:
  -h, --help      Show help for am or a specific command
  -v, --version   Show am version
  -q, --quiet     Suppress non-error output
  --verbose       Show verbose execution logs (including underlying SSH & Git commands)

Context & Directory Resolution:
  am operates strictly on the Git repository of the current working directory.
  - Automatically identifies the Git top-level root (even if run inside a subfolder).
  - Validates that the repository resides under ~/Works/ (macOS, Linux, or Windows).
  - Matches the identical relative path structure on the remote target host.

Use 'am <command> --help' for detailed information about a specific command.`

const pushHelp = `Usage: am push <node> [options]

Push committed Git history of the current repository to a remote node.

The push target is the remote bare repository (~/Works/.bare/<rel_path>.git).
On successful push, am commands the remote host via SSH to fast-forward its workspace.
If the repository does not exist on the remote host, am automatically initializes it.

Arguments:
  <node>                 Remote node name configured in ~/.ssh/config

Options:
  -b, --branch <name>    Branch to push (defaults to current branch: HEAD)
  --no-checkout          Only push to remote bare repo; do not trigger workspace update
  -f, --force            Force push to remote bare repository (use with caution)
  -h, --help             Show this help message

Dirty Tree Protection:
  If the remote workspace has uncommitted changes, am preserves the commits
  in the remote bare repo, halts the workspace merge, and outputs a warning.

Examples:
  am push gpu-01                           # Push current repo to gpu-01
  am push gpu-01 -b dev                    # Push 'dev' branch to gpu-01`

const pullHelp = `Usage: am pull <node> [options]

Pull committed Git history of the current repository from a remote node.

Arguments:
  <node>                 Remote node name configured in ~/.ssh/config

Options:
  -b, --branch <name>    Branch to pull (defaults to current branch: HEAD)
  --rebase               Use rebase instead of fast-forward merge
  -h, --help             Show this help message

Conflict Handling:
  If incoming commits conflict with local uncommitted changes or divergent history,
  am outputs a detailed list of conflicted files and pauses for manual resolution.

Examples:
  am pull gpu-01                           # Pull current project from gpu-01`

const untrackedHelp = `Usage: am untracked <direction> <node> [options]

Synchronize uncommitted and non-ignored files of the current repository.

Files tracked by Git or matched by .gitignore are excluded automatically.
All candidate files must pass the large-file pre-flight gate before transfer.

Arguments:
  <direction>            Transfer direction: 'push' (local -> remote) or 'pull' (remote -> local)
  <node>                 Remote node name configured in ~/.ssh/config

Options:
  --proto <rsync|tar>    Underlying transfer protocol [default: rsync]
  --max-size <size>      Maximum allowed single file size (e.g. 10M, 25M, 50M) [default: 25M]
  --dry-run              Scan and list candidate files without actually transferring
  --delete               Delete destination files that do not exist on the source
  -h, --help             Show this help message

Large File Gatekeeper:
  Files exceeding --max-size are blocked and reported immediately.

Examples:
  am untracked push gpu-01                 # Push untracked files via rsync
  am untracked push gpu-01 --proto tar     # Push untracked files via tar stream pipe
  am untracked pull gpu-01 --dry-run       # Preview untracked files from remote
  am untracked push gpu-01 --max-size 50M  # Set file limit to 50MB`

func main() {
	if len(os.Args) < 2 {
		fmt.Println(rootHelp)
		os.Exit(0)
	}

	var verbose, quiet, showVersion, showHelp bool
	var remainingArgs []string

	for i := 1; i < len(os.Args); i++ {
		arg := os.Args[i]
		switch arg {
		case "-h", "--help":
			showHelp = true
		case "-v", "--version":
			showVersion = true
		case "-q", "--quiet":
			quiet = true
		case "--verbose":
			verbose = true
		default:
			remainingArgs = append(remainingArgs, arg)
		}
	}

	if showVersion {
		fmt.Printf("am version %s\n", version)
		os.Exit(0)
	}

	if len(remainingArgs) == 0 {
		fmt.Println(rootHelp)
		os.Exit(0)
	}

	subCmd := remainingArgs[0]
	subArgs := remainingArgs[1:]

	r := runner.New(verbose, quiet)

	switch subCmd {
	case "push":
		handlePush(r, subArgs, showHelp)
	case "pull":
		handlePull(r, subArgs, showHelp)
	case "untracked":
		handleUntracked(r, subArgs, showHelp)
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown command %q\n\n%s\n", subCmd, rootHelp)
		os.Exit(1)
	}
}

func handlePush(r *runner.Runner, args []string, globalHelp bool) {
	var branch string
	var noCheckout bool
	var force bool
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" || globalHelp {
			fmt.Println(pushHelp)
			os.Exit(0)
		} else if arg == "--no-checkout" {
			noCheckout = true
		} else if arg == "-f" || arg == "--force" {
			force = true
		} else if arg == "-b" || arg == "--branch" {
			if i+1 < len(args) {
				branch = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "-b=") || strings.HasPrefix(arg, "--branch=") {
			parts := strings.SplitN(arg, "=", 2)
			branch = parts[1]
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	if len(positional) < 1 {
		fmt.Fprintf(os.Stderr, "Error: missing required argument <node>\n\n%s\n", pushHelp)
		os.Exit(1)
	}

	node := positional[0]

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	s := syncer.New(r, ws)
	opts := syncer.PushOptions{
		Branch:     branch,
		NoCheckout: noCheckout,
		Force:      force,
	}

	if err := s.Push(node, opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handlePull(r *runner.Runner, args []string, globalHelp bool) {
	var branch string
	var rebase bool
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" || globalHelp {
			fmt.Println(pullHelp)
			os.Exit(0)
		} else if arg == "--rebase" {
			rebase = true
		} else if arg == "-b" || arg == "--branch" {
			if i+1 < len(args) {
				branch = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "-b=") || strings.HasPrefix(arg, "--branch=") {
			parts := strings.SplitN(arg, "=", 2)
			branch = parts[1]
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	if len(positional) < 1 {
		fmt.Fprintf(os.Stderr, "Error: missing required argument <node>\n\n%s\n", pullHelp)
		os.Exit(1)
	}

	node := positional[0]

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	s := syncer.New(r, ws)
	opts := syncer.PullOptions{
		Branch: branch,
		Rebase: rebase,
	}

	if err := s.Pull(node, opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleUntracked(r *runner.Runner, args []string, globalHelp bool) {
	proto := "rsync"
	maxSize := "25M"
	var dryRun bool
	var deleteRemote bool
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" || globalHelp {
			fmt.Println(untrackedHelp)
			os.Exit(0)
		} else if arg == "--dry-run" {
			dryRun = true
		} else if arg == "--delete" {
			deleteRemote = true
		} else if arg == "--proto" {
			if i+1 < len(args) {
				proto = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "--proto=") {
			parts := strings.SplitN(arg, "=", 2)
			proto = parts[1]
		} else if arg == "--max-size" {
			if i+1 < len(args) {
				maxSize = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "--max-size=") {
			parts := strings.SplitN(arg, "=", 2)
			maxSize = parts[1]
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	if len(positional) < 2 {
		fmt.Fprintf(os.Stderr, "Error: untracked requires <direction> ('push'|'pull') and <node>\n\n%s\n", untrackedHelp)
		os.Exit(1)
	}

	direction := positional[0]
	node := positional[1]

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	mgr := untracked.New(r, ws)
	opts := untracked.SyncOptions{
		Direction: direction,
		Node:      node,
		Proto:     proto,
		MaxSize:   maxSize,
		DryRun:    dryRun,
		Delete:    deleteRemote,
	}

	if err := mgr.Sync(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
