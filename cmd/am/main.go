package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"agents_management/internal/auth"
	"agents_management/internal/compare"
	"agents_management/internal/config"
	"agents_management/internal/file"
	"agents_management/internal/runner"
	"agents_management/internal/session"
	"agents_management/internal/status"
	"agents_management/internal/syncer"
	"agents_management/internal/ui"
	"agents_management/internal/untracked"
	"agents_management/internal/workspace"
)

const version = "0.2.0"

const rootHelp = `Usage: am <command> [arguments] [options]

Agents Management (am) - Distributed workspace synchronization & trust management tool.

Status & Synchronization Commands:
  status, s    Display relationship, upstream/downstream commits, and sync status with remote node
  push         Push Git commits to remote node (node optional if default node is configured)
  pull         Pull Git commits from remote node (node optional if default node is configured)
  compare      Compare Git status and untracked files between current workspace and remote
  untracked    Synchronize uncommitted & non-ignored files with large-file gatekeeper
  file, f      Transfer arbitrary files or directories (ignoring .gitignore) with large-file gatekeeper

Agent Session Commands:
  session      Inspect which local Agent sessions (Antigravity, Codex, Devin) operated on current project

Configuration & Preferences Commands:
  config       Manage global preferences such as default counterpart node (~/.config/agents-management)

Access & Node Management Commands:
  node         Manage registered target nodes (~/.config/agents-management/nodes.json)
  grant        Grant node A permission to access node B via SSH key exchange
  revoke       Revoke node A's permission to access node B
  listauth     List active inter-node authorization relationships in managed pool

Global Options:
  -h, --help      Show help for am or a specific command
  --version       Show am version (or run 'am version')
  -q, --quiet     Suppress non-error output
  -v, --verbose   Show verbose execution logs (including underlying SSH & Git commands)

Use 'am <command> --help' for detailed information about a specific command.`

const statusHelp = `Usage: am status [node] [options]
       am s [node] [options]

Display comprehensive relationship, upstream/downstream state, and sync status with remote node.
If [node] is omitted, am inspects against the default counterpart node configured via 'am config node'.

Aliases:
  status, s

Arguments:
  [node]                 Remote node name configured in ~/.ssh/config (optional if default node is set)

Options:
  --all                  Check status across all managed nodes in inventory
  --json                 Output status in machine-readable JSON format
  -h, --help             Show this help message

Examples:
  am status                              # Show upstream & sync status with default counterpart node
  am status node-a                       # Show status specifically for node-a
  am status --all                        # Show status overview across all registered nodes
  am status --json                       # Output status in JSON format`

const configHelp = `Usage: am config <subcommand> [arguments] [options]

Inspect and manage am global configuration preferences (~/.config/agents-management/settings.json).

Subcommands:
  node [name]        Get or set default counterpart node (use '--unset' or 'clear' to clear)
  list               Display all active configuration preferences

Examples:
  am config node node-a                  # Set default counterpart node to node-a
  am config node                         # View current default counterpart node
  am config node --unset                 # Clear default counterpart node
  am config list                         # View all settings

Use 'am config <subcommand> --help' for details on a specific subcommand.`

const configNodeHelp = `Usage: am config node [name] [options]

Get or set the default counterpart node for the current workspace directory.
Each project workspace under ~/Works/ maintains its own isolated default counterpart node.
When set, commands like 'am push', 'am pull', 'am untracked', 'am file', and 'am status'
run inside this workspace can omit the target node argument and automatically interact
with this counterpart node.

Arguments:
  [name]             Remote node name configured in ~/.ssh/config (omit to view current setting)

Options:
  --unset, clear     Clear the configured default counterpart node for this workspace
  -h, --help         Show this help message

Examples:
  am config node node-a                  # Set default counterpart node for current workspace to node-a
  am config node                         # View current workspace's default counterpart node
  am config node --unset                 # Clear default counterpart node for current workspace`

const compareHelp = `Usage: am compare [target] [options]

Compare Git status and untracked files between current workspace and remote node.

Arguments:
  [target]           Remote node name configured in ~/.ssh/config (or node:path)
                     If omitted, defaults to default counterpart node (or all managed nodes)

Options:
  --all              Compare with all registered nodes in managed inventory
  --json             Output comparison results in JSON format
  --timeout <sec>    SSH connection timeout in seconds [default: 5]
  -h, --help         Show this help message

Examples:
  am compare                             # Compare with default node (or all managed nodes)
  am compare node-a                      # Compare current repository with node-a
  am compare --all                       # Compare with all registered nodes in managed inventory
  am compare node-a --json               # Output comparison in machine-readable JSON format`

const sessionHelp = `Usage: am session[s] [list] [directory] [options]

Inspect which AI Agent sessions (Antigravity, Codex, Devin) have operated on the current project.

Aliases:
  am session, am sessions, am session list, am sessions list

Arguments:
  [directory]        Project directory to inspect (default: current workspace repository root)

Options:
  --all              List all discovered system-wide directories and their Agent sessions
  --agent <name>     Filter by specific Agent product ("Antigravity", "Codex", "Devin")
  -q, --query <kw>   Filter sessions matching keyword (title, directory, session ID, agent)
  --json             Output results in machine-readable JSON format
  -h, --help         Show this help message

Examples:
  am session                             # Show AI Agent sessions for current workspace
  am sessions                            # Alias for 'am session'
  am session list                        # Explicit list subcommand
  am sessions --all                      # Show system-wide directory mapping
  am session --agent Antigravity         # Filter to Antigravity sessions only
  am session --json                      # Output in JSON format`

const nodeHelp = `Usage: am node <subcommand> [arguments] [options]

Manage managed nodes in ~/.config/agents-management/nodes.json.

Subcommands:
  add <node>       Register a node into the managed pool
  rm <node>        Remove a node from the managed pool
  list             List all registered nodes currently managed by am

Examples:
  am node add node-a                     # Register node-a
  am node rm old-server                  # Unregister node old-server
  am node list                           # Display all managed nodes

Use 'am node <subcommand> --help' for details on a specific subcommand.`

const nodeListHelp = `Usage: am node list [options]

List all registered nodes currently managed in ~/.config/agents-management/nodes.json.

Managed nodes are the designated pool polled during 'am listauth --check'.

Options:
  -h, --help     Show this help message

Aliases:
  list, ls

Examples:
  am node list                           # Display all managed nodes`

const nodeAddHelp = `Usage: am node add <node> [options]

Register a target node into the managed inventory pool (~/.config/agents-management/nodes.json).

Managed nodes are the designated pool polled during 'am listauth --check'.

Arguments:
  <node>         Target node name configured in ~/.ssh/config

Options:
  -h, --help     Show this help message

Examples:
  am node add node-a                     # Register node-a into managed pool`

const nodeRmHelp = `Usage: am node rm <node> [options]

Remove a target node from the managed inventory pool (~/.config/agents-management/nodes.json).

Removing a node stops am from polling it during 'am listauth --check'.

Arguments:
  <node>         Target node name configured in ~/.ssh/config to remove

Options:
  -h, --help     Show this help message

Aliases:
  rm, del, remove

Examples:
  am node rm node-a                      # Remove node-a from managed pool`

const grantHelp = `Usage: am grant <from-node> <to-node> [options]

Grant <from-node> direct SSH access to <to-node>.

The controller retrieves or generates <from-node>'s public key,
and injects it into <to-node>'s authorized_keys with metadata tagging.
Both nodes are automatically registered into the managed pool if absent.
Updates local authorization ledger (~/.config/agents-management/auth_ledger.json).

Arguments:
  <from-node>    Source node name in ~/.ssh/config (requesting access)
  <to-node>      Destination node name in ~/.ssh/config (granting access)

Options:
  --no-verify    Skip direct connectivity test after granting access
  -h, --help     Show this help message

Examples:
  am grant node-a node-b                 # Authorize node-a to access node-b
  am grant gpu-01 storage-srv --no-verify # Authorize without running probe`

const revokeHelp = `Usage: am revoke <from-node> <to-node> [options]

Revoke <from-node>'s SSH access to <to-node>.

Safely removes <from-node>'s tagged public key from <to-node>'s authorized_keys
and removes the record from the local authorization ledger.

Arguments:
  <from-node>    Source node name in ~/.ssh/config (to be revoked)
  <to-node>      Destination node name in ~/.ssh/config

Options:
  -h, --help     Show this help message

Examples:
  am revoke node-a node-b                # Revoke node-a's access to node-b`

const listauthHelp = `Usage: am listauth [node] [options]

List active inter-node SSH authorization status in the managed pool.

Default behavior: directly reads local ledger (~/.config/agents-management/auth_ledger.json).
With --check: concurrently probes remote nodes in managed pool and shows diff vs local ledger.

Arguments:
  [node]             Target node name to inspect (optional, directly probes that single node)

Options:
  --check            Poll remote nodes in managed pool and compare against local ledger (Diff)
  --timeout <sec>    SSH connection timeout in seconds [default: 3]
  --json             Output result in JSON format
  -h, --help         Show this help message

Examples:
  am listauth                            # Fast view from local authority ledger (0.01s)
  am listauth --check                    # Concurrently probe remote nodes and show drift table
  am listauth node-a                     # Directly inspect node-a's actual authorized_keys`

const pushHelp = `Usage: am push [node] [options]

Push committed Git history of the current repository to a remote node.

The push target is the remote bare repository (C:/Works/.bare/... on Windows, ~/Works/.bare/... on POSIX).
On successful push, am commands the remote host via SSH to fast-forward its workspace.
If the repository does not exist on the remote host, am automatically initializes it.

Arguments:
  [node]                 Remote node name (optional if default node configured via 'am config node')

Options:
  -b, --branch <name>    Branch to push (defaults to current branch: HEAD)
  --no-checkout          Only push to remote bare repo; do not trigger workspace update
  -f, --force            Force push to remote bare repository (use with caution)
  -h, --help             Show this help message

Examples:
  am push                                # Push current repo to default counterpart node
  am push node-a                         # Push current repo to node-a
  am push gpu-01 -b dev                  # Push 'dev' branch to gpu-01`

const pullHelp = `Usage: am pull [node] [options]

Pull committed Git history of the current repository from a remote node.

Arguments:
  [node]                 Remote node name (optional if default node configured via 'am config node')

Options:
  -b, --branch <name>    Branch to pull (defaults to current branch: HEAD)
  --rebase               Use rebase instead of fast-forward merge
  -h, --help             Show this help message

Examples:
  am pull                                # Pull current project from default counterpart node
  am pull node-a                         # Pull current project from node-a`

const untrackedHelp = `Usage: am untracked <direction> [node] [options]

Synchronize uncommitted and non-ignored files of the current repository.

Files tracked by Git or matched by .gitignore are excluded automatically.
All candidate files must pass the large-file pre-flight gate before transfer.

Arguments:
  <direction>            Transfer direction: 'push' (local -> remote) or 'pull' (remote -> local)
  [node]                 Remote node name (optional if default node configured via 'am config node')

Options:
  --proto <rsync|tar>    Underlying transfer protocol [default: rsync]
  -m, --max-size <size>  Maximum allowed single file size (e.g. 10M, 50M, 100M, or 0 for unlimited) [default: 25M]
  -s, --skip-large       Skip files exceeding max-size threshold and transfer remaining files
  -f, --force            Force transfer, completely bypassing large-file gatekeeper (equivalent to -m 0)
  --dry-run              Scan and list candidate files without actually transferring
  -h, --help             Show this help message

Examples:
  am untracked push                      # Push untracked files to default node via rsync
  am untracked push node-a               # Push untracked files to node-a via rsync
  am untracked push -s                   # Push untracked files skipping oversized files
  am untracked push -f                   # Force push all untracked files bypassing limit
  am untracked push --proto tar          # Push untracked files to default node via tar stream
  am untracked pull -s                   # Pull untracked files while skipping oversized files
  am untracked pull -m 100M              # Pull untracked files allowing up to 100MB
  am untracked pull --dry-run            # Preview untracked files from default node
 
Use 'am untracked <direction> --help' for details on a specific direction.`

const untrackedPushHelp = `Usage: am untracked push [node] [options]

Push uncommitted and non-ignored files of current repository to a remote node.

Files tracked by Git or matched by .gitignore are excluded automatically.
All candidate files must pass the large-file pre-flight gate before transfer.

Arguments:
  [node]                 Remote node name (optional if default node configured via 'am config node')

Options:
  --proto <rsync|tar>    Underlying transfer protocol [default: rsync]
  -m, --max-size <size>  Maximum allowed single file size (e.g. 10M, 50M, 100M, or 0 for unlimited) [default: 25M]
  -s, --skip-large       Skip files exceeding max-size threshold and transfer remaining files
  -f, --force            Force transfer, completely bypassing large-file gatekeeper (equivalent to -m 0)
  --dry-run              Scan and list candidate files without actually transferring
  -h, --help             Show this help message

Examples:
  am untracked push                      # Push untracked files to default node via rsync
  am untracked push node-a               # Push untracked files via rsync
  am untracked push -s                   # Push untracked files skipping oversized files
  am untracked push -f                   # Force push all untracked files bypassing limit
  am untracked push -m 100M              # Push untracked files allowing up to 100MB
  am untracked push --proto tar          # Push untracked files via tar stream pipe
  am untracked push --dry-run            # Preview untracked candidate files without transferring`

const untrackedPullHelp = `Usage: am untracked pull [node] [options]

Pull uncommitted and non-ignored files from a remote node into current repository.

Files tracked by Git or matched by .gitignore are excluded automatically.
All candidate files must pass the large-file pre-flight gate before transfer.

Arguments:
  [node]                 Remote node name (optional if default node configured via 'am config node')

Options:
  --proto <rsync|tar>    Underlying transfer protocol [default: rsync]
  -m, --max-size <size>  Maximum allowed single file size (e.g. 10M, 50M, 100M, or 0 for unlimited) [default: 25M]
  -s, --skip-large       Skip files exceeding max-size threshold and transfer remaining files
  -f, --force            Force transfer, completely bypassing large-file gatekeeper (equivalent to -m 0)
  --dry-run              Scan and list candidate files without actually transferring
  -h, --help             Show this help message

Examples:
  am untracked pull                      # Pull untracked files from default node
  am untracked pull node-a               # Pull untracked files from node-a
  am untracked pull -s                   # Pull untracked files skipping oversized files
  am untracked pull -f                   # Force pull all untracked files bypassing limit
  am untracked pull -m 100M              # Pull untracked files allowing up to 100MB
  am untracked pull --dry-run            # Preview remote untracked files without transferring`

const fileHelp = `Usage: am file <direction> [node] <path...> [options]
       am f <direction> [node] <path...> [options]

Transfer arbitrary files or directories between local and remote workspace.
Unlike 'am untracked', this command does NOT respect .gitignore, allowing
transfer of build artifacts (e.g. target/, dist/), caches, or private configs.
Shares the large-file pre-flight gatekeeper and dual-protocol transfer mechanisms.

Aliases:
  file, f

Arguments:
  <direction>            Transfer direction: 'push' (local -> remote) or 'pull' (remote -> local)
  [node]                 Remote node name (optional if default node configured via 'am config node')
  <path...>              One or more file or directory paths to transfer (relative or absolute)

Options:
  --proto <rsync|tar>    Underlying transfer protocol [default: rsync]
  -m, --max-size <size>  Maximum allowed single file size (e.g. 10M, 50M, 100M, or 0 for unlimited) [default: 25M]
  -s, --skip-large       Skip files exceeding max-size threshold and transfer remaining files
  -f, --force            Force transfer, completely bypassing large-file gatekeeper (equivalent to -m 0)
  --dry-run              Scan and list candidate files without actually transferring
  -h, --help             Show this help message

Examples:
  am file push target                    # Push 'target' folder to default counterpart node
  am f push target                       # Using 'f' alias
  am file push node-a target             # Push 'target' folder to node-a
  am file push dist/ build/app.bin       # Push multiple directories and files to default node
  am file push target -s                 # Push skipping oversized files
  am file push target -f                 # Force push bypassing size limit
  am file push target -m 100M            # Allow larger files up to 100MB
  am file pull target                    # Pull remote 'target' folder from default node
  am file pull ref -s                    # Pull remote 'ref' folder while skipping oversized files
  am file pull ref -f                    # Force pull all files in 'ref'
  am file pull ref -m 100M               # Pull allowing files up to 100MB
  am file pull node-a target --dry-run   # Preview remote files before pulling

Use 'am file <direction> --help' for details on a specific direction.`

const filePushHelp = `Usage: am file push [node] <path...> [options]
       am f push [node] <path...> [options]

Push arbitrary files or directories from current repository to a remote node.
Ignores .gitignore so build directories (like target/) can be fully transferred.
Candidate files must pass the large-file pre-flight gate before transfer.

Arguments:
  [node]                 Remote node name (optional if default node configured via 'am config node')
  <path...>              One or more file or directory paths to transfer

Options:
  --proto <rsync|tar>    Underlying transfer protocol [default: rsync]
  -m, --max-size <size>  Maximum allowed single file size (e.g. 10M, 50M, 100M, or 0 for unlimited) [default: 25M]
  -s, --skip-large       Skip files exceeding max-size threshold and transfer remaining files
  -f, --force            Force transfer, completely bypassing large-file gatekeeper (equivalent to -m 0)
  --dry-run              Scan and list candidate files without transferring
  -h, --help             Show this help message

Examples:
  am file push target                    # Push 'target' directory to default node
  am f push target -s                    # Push skipping oversized files
  am file push target -f                 # Force push bypassing size limits
  am file push target -m 100M            # Allow larger files up to 100MB
  am file push node-a target             # Push 'target' directory to node-a
  am file push dist/ build/app.bin       # Push multiple directories and files
  am file push target --dry-run          # Preview candidate files without transferring`

const filePullHelp = `Usage: am file pull [node] <path...> [options]
       am f pull [node] <path...> [options]

Pull arbitrary files or directories from a remote node into current repository.
Ignores .gitignore so build directories (like target/) can be retrieved.
Candidate files must pass the large-file pre-flight gate before transfer.

Arguments:
  [node]                 Remote node name (optional if default node configured via 'am config node')
  <path...>              One or more file or directory paths to transfer

Options:
  --proto <rsync|tar>    Underlying transfer protocol [default: rsync]
  -m, --max-size <size>  Maximum allowed single file size (e.g. 10M, 50M, 100M, or 0 for unlimited) [default: 25M]
  -s, --skip-large       Skip files exceeding max-size threshold and transfer remaining files
  -f, --force            Force transfer, completely bypassing large-file gatekeeper (equivalent to -m 0)
  --dry-run              Scan and list candidate files without transferring
  -h, --help             Show this help message

Examples:
  am file pull target                    # Pull 'target' directory from default node
  am f pull ref -s                       # Pull files skipping oversized items
  am file pull ref -f                    # Force pull all files bypassing size limits
  am file pull ref -m 100M               # Pull with higher size limit
  am file pull node-a target             # Pull 'target' directory from node-a
  am file pull target --dry-run          # Preview remote files without transferring`

// printHelp 根据提供的完整参数链路由打印最具体的帮助文档
func printHelp(args []string) {
	if len(args) == 0 {
		fmt.Println(rootHelp)
		return
	}

	cmd := args[0]
	subArgs := args[1:]

	switch cmd {
	case "status", "s":
		fmt.Println(statusHelp)
	case "config":
		if len(subArgs) > 0 && (subArgs[0] == "node") {
			fmt.Println(configNodeHelp)
			return
		}
		fmt.Println(configHelp)
	case "push":
		fmt.Println(pushHelp)
	case "pull":
		fmt.Println(pullHelp)
	case "compare":
		fmt.Println(compareHelp)
	case "session", "sessions":
		fmt.Println(sessionHelp)
	case "grant":
		fmt.Println(grantHelp)
	case "revoke":
		fmt.Println(revokeHelp)
	case "listauth":
		fmt.Println(listauthHelp)
	case "node":
		if len(subArgs) > 0 {
			switch subArgs[0] {
			case "list", "ls":
				fmt.Println(nodeListHelp)
				return
			case "add":
				fmt.Println(nodeAddHelp)
				return
			case "rm", "del", "remove":
				fmt.Println(nodeRmHelp)
				return
			}
		}
		fmt.Println(nodeHelp)
	case "untracked":
		if len(subArgs) > 0 {
			switch subArgs[0] {
			case "push":
				fmt.Println(untrackedPushHelp)
				return
			case "pull":
				fmt.Println(untrackedPullHelp)
				return
			}
		}
		fmt.Println(untrackedHelp)
	case "file", "f":
		if len(subArgs) > 0 {
			switch subArgs[0] {
			case "push":
				fmt.Println(filePushHelp)
				return
			case "pull":
				fmt.Println(filePullHelp)
				return
			}
		}
		fmt.Println(fileHelp)
	default:
		fmt.Println(rootHelp)
	}
}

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
		case "--version":
			showVersion = true
		case "-q", "--quiet":
			quiet = true
		case "-v", "--verbose":
			verbose = true
		default:
			remainingArgs = append(remainingArgs, arg)
		}
	}

	if showVersion || (len(remainingArgs) == 1 && remainingArgs[0] == "version") {
		fmt.Printf("am version %s\n", version)
		os.Exit(0)
	}

	if len(remainingArgs) == 0 {
		fmt.Println(rootHelp)
		os.Exit(0)
	}

	subCmd := remainingArgs[0]
	subArgs := remainingArgs[1:]

	if subCmd == "version" {
		fmt.Printf("am version %s\n", version)
		os.Exit(0)
	}

	// 支持 "am help <subcmd>..." 或全局/子级带 -h/--help 标志
	if subCmd == "help" {
		printHelp(subArgs)
		os.Exit(0)
	}

	if showHelp || (len(subArgs) > 0 && (subArgs[0] == "-h" || subArgs[0] == "--help")) {
		printHelp(remainingArgs)
		os.Exit(0)
	}

	r := runner.New(verbose, quiet)
	cfgMgr, err := config.New()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error initializing config manager: %v\n", err)
		os.Exit(1)
	}

	switch subCmd {
	case "status", "s":
		handleStatus(r, cfgMgr, subArgs, showHelp)
	case "config":
		handleConfig(r, cfgMgr, subArgs, showHelp)
	case "push":
		handlePush(r, cfgMgr, subArgs, showHelp)
	case "pull":
		handlePull(r, cfgMgr, subArgs, showHelp)
	case "compare":
		handleCompare(r, cfgMgr, subArgs, showHelp)
	case "session", "sessions":
		handleSession(r, subArgs, showHelp)
	case "untracked":
		handleUntracked(r, cfgMgr, subArgs, showHelp)
	case "file", "f":
		handleFile(r, cfgMgr, subArgs, showHelp)
	case "node":
		handleNode(cfgMgr, subArgs, showHelp)
	case "grant":
		handleGrant(r, cfgMgr, subArgs, showHelp)
	case "revoke":
		handleRevoke(r, cfgMgr, subArgs, showHelp)
	case "listauth":
		handleListAuth(r, cfgMgr, subArgs, showHelp)
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown command %q\n\n%s\n", subCmd, rootHelp)
		os.Exit(1)
	}
}

func handleNode(cfg *config.Manager, args []string, globalHelp bool) {
	if len(args) == 0 {
		fmt.Println(nodeHelp)
		os.Exit(0)
	}

	action := args[0]
	actionArgs := args[1:]

	hasHelp := globalHelp
	for _, a := range actionArgs {
		if a == "-h" || a == "--help" {
			hasHelp = true
			break
		}
	}

	switch action {
	case "add":
		if hasHelp {
			fmt.Println(nodeAddHelp)
			os.Exit(0)
		}
		if len(actionArgs) < 1 {
			fmt.Fprintf(os.Stderr, "Error: missing required argument <node>\n\n%s\n", nodeAddHelp)
			os.Exit(1)
		}
		nodeName := actionArgs[0]
		if err := cfg.AddNode(nodeName); err != nil {
			fmt.Fprintf(os.Stderr, "Error adding node: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("✅ Registered node %s into managed inventory.\n", nodeName)
	case "rm", "remove", "del":
		if hasHelp {
			fmt.Println(nodeRmHelp)
			os.Exit(0)
		}
		if len(actionArgs) < 1 {
			fmt.Fprintf(os.Stderr, "Error: missing required argument <node>\n\n%s\n", nodeRmHelp)
			os.Exit(1)
		}
		nodeName := actionArgs[0]
		if err := cfg.RemoveNode(nodeName); err != nil {
			fmt.Fprintf(os.Stderr, "Error removing node: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("✅ Removed node %s from managed inventory.\n", nodeName)
	case "list", "ls":
		if hasHelp {
			fmt.Println(nodeListHelp)
			os.Exit(0)
		}
		nodes, err := cfg.LoadNodes()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error loading nodes: %v\n", err)
			os.Exit(1)
		}
		if len(nodes) == 0 {
			fmt.Println("ℹ️  No managed nodes registered yet. Use 'am node add <node>' to add one.")
			return
		}
		fmt.Printf("📋 Managed Nodes Pool (~/.config/agents-management/nodes.json):\n\n")
		fmt.Printf("%-20s %-25s\n", "NODE NAME", "REGISTERED AT")
		fmt.Println(strings.Repeat("-", 45))
		for _, n := range nodes {
			fmt.Printf("%-20s %-25s\n", n.Name, n.AddedAt)
		}
		fmt.Printf("\nTotal %d node(s) in managed inventory.\n", len(nodes))
	default:
		if action == "-h" || action == "--help" || hasHelp {
			fmt.Println(nodeHelp)
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "Error: unknown node action %q\n\n%s\n", action, nodeHelp)
		os.Exit(1)
	}
}

func handleGrant(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	var noVerify bool
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" || globalHelp {
			fmt.Println(grantHelp)
			os.Exit(0)
		} else if arg == "--no-verify" {
			noVerify = true
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	if len(positional) < 2 {
		fmt.Fprintf(os.Stderr, "Error: grant requires <from-node> and <to-node>\n\n%s\n", grantHelp)
		os.Exit(1)
	}

	fromNode := positional[0]
	toNode := positional[1]

	authMgr := auth.New(r, cfg)
	if err := authMgr.Grant(fromNode, toNode, noVerify); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleRevoke(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" || globalHelp {
			fmt.Println(revokeHelp)
			os.Exit(0)
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	if len(positional) < 2 {
		fmt.Fprintf(os.Stderr, "Error: revoke requires <from-node> and <to-node>\n\n%s\n", revokeHelp)
		os.Exit(1)
	}

	fromNode := positional[0]
	toNode := positional[1]

	authMgr := auth.New(r, cfg)
	if err := authMgr.Revoke(fromNode, toNode); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleListAuth(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	var checkRemote bool
	var jsonOutput bool
	timeout := 3
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" || globalHelp {
			fmt.Println(listauthHelp)
			os.Exit(0)
		} else if arg == "--check" || arg == "--diff" || arg == "--remote" {
			checkRemote = true
		} else if arg == "--json" {
			jsonOutput = true
		} else if arg == "--timeout" {
			if i+1 < len(args) {
				if t, err := strconv.Atoi(args[i+1]); err == nil && t > 0 {
					timeout = t
				}
				i++
			}
		} else if strings.HasPrefix(arg, "--timeout=") {
			parts := strings.SplitN(arg, "=", 2)
			if t, err := strconv.Atoi(parts[1]); err == nil && t > 0 {
				timeout = t
			}
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	r.ConnectTimeout = timeout

	var targetNode string
	if len(positional) > 0 {
		targetNode = positional[0]
	}

	authMgr := auth.New(r, cfg)
	if err := authMgr.ListAuth(targetNode, checkRemote, jsonOutput); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleCompare(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	var jsonOutput bool
	var allNodes bool
	timeout := 5
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" || globalHelp {
			fmt.Println(compareHelp)
			os.Exit(0)
		} else if arg == "--all" {
			allNodes = true
		} else if arg == "--json" {
			jsonOutput = true
		} else if arg == "--timeout" {
			if i+1 < len(args) {
				if t, err := strconv.Atoi(args[i+1]); err == nil && t > 0 {
					timeout = t
				}
				i++
			}
		} else if strings.HasPrefix(arg, "--timeout=") {
			parts := strings.SplitN(arg, "=", 2)
			if t, err := strconv.Atoi(parts[1]); err == nil && t > 0 {
				timeout = t
			}
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	r.ConnectTimeout = timeout

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	var target string
	if len(positional) > 0 {
		target = positional[0]
	} else if !allNodes {
		defaultNode, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
		if defaultNode != "" {
			target = defaultNode
		}
	}

	cmp := compare.New(r, ws, cfg)
	if err := cmp.Compare(target, jsonOutput); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleStatus(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	var jsonOutput bool
	var allNodes bool
	timeout := 5
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" || globalHelp {
			fmt.Println(statusHelp)
			os.Exit(0)
		} else if arg == "--all" {
			allNodes = true
		} else if arg == "--json" {
			jsonOutput = true
		} else if arg == "--timeout" {
			if i+1 < len(args) {
				if t, err := strconv.Atoi(args[i+1]); err == nil && t > 0 {
					timeout = t
				}
				i++
			}
		} else if strings.HasPrefix(arg, "--timeout=") {
			parts := strings.SplitN(arg, "=", 2)
			if t, err := strconv.Atoi(parts[1]); err == nil && t > 0 {
				timeout = t
			}
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	r.ConnectTimeout = timeout

	var targetNode string
	if len(positional) > 0 {
		targetNode = positional[0]
	}

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	statusMgr := status.New(r, ws, cfg)
	opts := status.StatusOptions{
		TargetNode: targetNode,
		AllNodes:   allNodes,
		JSON:       jsonOutput,
	}

	if err := statusMgr.Inspect(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleConfig(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	if len(args) == 0 {
		fmt.Println(configHelp)
		os.Exit(0)
	}

	subCmd := args[0]
	subArgs := args[1:]

	hasHelp := globalHelp
	for _, a := range subArgs {
		if a == "-h" || a == "--help" {
			hasHelp = true
			break
		}
	}

	switch subCmd {
	case "node":
		if hasHelp {
			fmt.Println(configNodeHelp)
			os.Exit(0)
		}

		ws, wsErr := workspace.DetectContext()
		if wsErr != nil {
			fmt.Fprintf(os.Stderr, "Error: 'am config node' operates on the current workspace repository.\n%v\n", wsErr)
			os.Exit(1)
		}

		if len(subArgs) == 0 {
			def, err := cfg.GetWorkspaceDefaultNode(ws.RelPath)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error loading configuration: %v\n", err)
				os.Exit(1)
			}
			if def == "" {
				nodes, _ := cfg.LoadNodes()
				var coloredNames []string
				for _, n := range nodes {
					coloredNames = append(coloredNames, ui.BoldCyan(n.Name))
				}
				fmt.Println("ℹ️  No default counterpart node configured for this directory.")
				if len(coloredNames) > 0 {
					fmt.Printf("\nAvailable nodes: %s\n\n", strings.Join(coloredNames, ", "))
				}
				fmt.Println("Use 'am config node <node>' to set one.")
			} else {
				fmt.Printf("🎯 Default counterpart node: %s\n", ui.BoldCyan(def))
			}
			return
		}

		target := subArgs[0]
		if target == "--clear" || target == "--unset" || target == "clear" || target == "unset" || target == "rm" {
			if err := cfg.ClearWorkspaceDefaultNode(ws.RelPath); err != nil {
				fmt.Fprintf(os.Stderr, "Error clearing default node for workspace: %v\n", err)
				os.Exit(1)
			}
			fmt.Printf("✅ Cleared default counterpart node for workspace '%s'.\n", ws.RelPath)
			return
		}

		if err := cfg.SetWorkspaceDefaultNode(ws.RelPath, target); err != nil {
			fmt.Fprintf(os.Stderr, "Error saving workspace default node: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("✅ Default counterpart node for workspace '%s' set to %s.\n", ws.RelPath, target)

		// 检查该节点是否已在托管清单中；若不存在则顺便登记
		nodes, _ := cfg.LoadNodes()
		found := false
		for _, n := range nodes {
			if n.Name == target {
				found = true
				break
			}
		}
		if !found {
			if err := cfg.AddNode(target); err == nil {
				fmt.Printf("ℹ️  Also registered %s into managed nodes pool.\n", target)
			}
		}
	default:
		if hasHelp || subCmd == "-h" || subCmd == "--help" {
			fmt.Println(configHelp)
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "Error: unknown config subcommand %q\n\n%s\n", subCmd, configHelp)
		os.Exit(1)
	}
}

func handleSession(r *runner.Runner, args []string, globalHelp bool) {
	var allDirs bool
	var jsonOutput bool
	var productFilter string
	var queryKeyword string
	var positional []string

	// 如果第一个参数是 list 或 ls，忽略该子动词 (支持 am session list 和 am sessions list)
	if len(args) > 0 && (args[0] == "list" || args[0] == "ls") {
		args = args[1:]
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" || globalHelp {
			fmt.Println(sessionHelp)
			os.Exit(0)
		} else if arg == "--all" {
			allDirs = true
		} else if arg == "--json" {
			jsonOutput = true
		} else if arg == "--agent" || arg == "--product" {
			if i+1 < len(args) {
				productFilter = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "--agent=") || strings.HasPrefix(arg, "--product=") {
			parts := strings.SplitN(arg, "=", 2)
			productFilter = parts[1]
		} else if arg == "-q" || arg == "--query" {
			if i+1 < len(args) {
				queryKeyword = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "--query=") {
			parts := strings.SplitN(arg, "=", 2)
			queryKeyword = parts[1]
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	var targetDir string
	if len(positional) > 0 {
		targetDir = positional[0]
	}

	var wsInfo *workspace.Info
	if targetDir == "" && !allDirs {
		ws, err := workspace.DetectContext()
		if err == nil {
			wsInfo = ws
			targetDir = ws.RepoRoot
		} else {
			cwd, _ := os.Getwd()
			targetDir = cwd
		}
	}

	mgr := session.New(r, wsInfo)
	opts := session.SessionOptions{
		TargetDir: targetDir,
		AllDirs:   allDirs,
		Product:   productFilter,
		Query:     queryKeyword,
		JSON:      jsonOutput,
	}

	if err := mgr.List(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

// formatMissingNodeError 生成没有配置默认节点时的清晰格式化错误提示
func formatMissingNodeError(cfg *config.Manager, cmdName string) string {
	nodes, _ := cfg.LoadNodes()
	var coloredNames []string
	for _, n := range nodes {
		coloredNames = append(coloredNames, ui.BoldCyan(n.Name))
	}

	var sb strings.Builder
	sb.WriteString("no counterpart node configured for this directory.\n")
	if len(coloredNames) > 0 {
		sb.WriteString(fmt.Sprintf("\nAvailable nodes: %s\n", strings.Join(coloredNames, ", ")))
	}
	sb.WriteString(fmt.Sprintf("\nRun 'am config node <node>' to set counterpart, or specify: 'am %s <node>'.", cmdName))
	return sb.String()
}

func handlePush(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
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

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	var node string
	if len(positional) > 0 {
		node = positional[0]
	} else {
		defaultNode, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
		if defaultNode != "" {
			node = defaultNode
		} else {
			fmt.Fprintf(os.Stderr, "Error: %s\n", formatMissingNodeError(cfg, "push"))
			os.Exit(1)
		}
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

func handlePull(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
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

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	var node string
	if len(positional) > 0 {
		node = positional[0]
	} else {
		defaultNode, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
		if defaultNode != "" {
			node = defaultNode
		} else {
			fmt.Fprintf(os.Stderr, "Error: %s\n", formatMissingNodeError(cfg, "pull"))
			os.Exit(1)
		}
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

func handleUntracked(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	proto := "rsync"
	maxSize := "25M"
	var dryRun bool
	var skipLarge bool
	var force bool
	var hasHelp = globalHelp
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			hasHelp = true
		} else if arg == "--dry-run" {
			dryRun = true
		} else if arg == "-s" || arg == "--skip-large" {
			skipLarge = true
		} else if arg == "-f" || arg == "--force" {
			force = true
		} else if arg == "--proto" {
			if i+1 < len(args) {
				proto = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "--proto=") {
			parts := strings.SplitN(arg, "=", 2)
			proto = parts[1]
		} else if arg == "-m" || arg == "--max-size" {
			if i+1 < len(args) {
				maxSize = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "-m=") || strings.HasPrefix(arg, "--max-size=") {
			parts := strings.SplitN(arg, "=", 2)
			maxSize = parts[1]
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	if hasHelp {
		if len(positional) > 0 {
			switch positional[0] {
			case "push":
				fmt.Println(untrackedPushHelp)
				os.Exit(0)
			case "pull":
				fmt.Println(untrackedPullHelp)
				os.Exit(0)
			}
		}
		fmt.Println(untrackedHelp)
		os.Exit(0)
	}

	if len(positional) < 1 {
		fmt.Fprintf(os.Stderr, "Error: missing direction ('push' or 'pull')\n\n%s\n", untrackedHelp)
		os.Exit(1)
	}

	direction := positional[0]
	if direction != "push" && direction != "pull" {
		fmt.Fprintf(os.Stderr, "Error: invalid direction %q (must be 'push' or 'pull')\n\n%s\n", direction, untrackedHelp)
		os.Exit(1)
	}

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	var node string
	if len(positional) >= 2 {
		node = positional[1]
	} else {
		defaultNode, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
		if defaultNode != "" {
			node = defaultNode
		} else {
			fmt.Fprintf(os.Stderr, "Error: %s\n", formatMissingNodeError(cfg, "untracked "+direction))
			os.Exit(1)
		}
	}

	mgr := untracked.New(r, ws)
	opts := untracked.SyncOptions{
		Direction: direction,
		Node:      node,
		Proto:     proto,
		MaxSize:   maxSize,
		SkipLarge: skipLarge,
		Force:     force,
		DryRun:    dryRun,
	}

	if err := mgr.Sync(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleFile(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	proto := "rsync"
	maxSize := "25M"
	var dryRun bool
	var skipLarge bool
	var force bool
	var hasHelp = globalHelp
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			hasHelp = true
		} else if arg == "--dry-run" {
			dryRun = true
		} else if arg == "-s" || arg == "--skip-large" {
			skipLarge = true
		} else if arg == "-f" || arg == "--force" {
			force = true
		} else if arg == "--proto" {
			if i+1 < len(args) {
				proto = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "--proto=") {
			parts := strings.SplitN(arg, "=", 2)
			proto = parts[1]
		} else if arg == "-m" || arg == "--max-size" {
			if i+1 < len(args) {
				maxSize = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "-m=") || strings.HasPrefix(arg, "--max-size=") {
			parts := strings.SplitN(arg, "=", 2)
			maxSize = parts[1]
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	if hasHelp {
		if len(positional) > 0 {
			switch positional[0] {
			case "push":
				fmt.Println(filePushHelp)
				os.Exit(0)
			case "pull":
				fmt.Println(filePullHelp)
				os.Exit(0)
			}
		}
		fmt.Println(fileHelp)
		os.Exit(0)
	}

	if len(positional) < 2 {
		fmt.Fprintf(os.Stderr, "Error: missing required argument(s). Usage: am file <direction> [node] <path...>\n\n%s\n", fileHelp)
		os.Exit(1)
	}

	direction := positional[0]
	if direction != "push" && direction != "pull" {
		fmt.Fprintf(os.Stderr, "Error: invalid direction %q (must be 'push' or 'pull')\n\n%s\n", direction, fileHelp)
		os.Exit(1)
	}

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	defaultNode, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
	var node string
	var paths []string

	if len(positional) == 2 {
		// e.g. am file push target
		if defaultNode == "" {
			fmt.Fprintf(os.Stderr, "Error: %s\n", formatMissingNodeError(cfg, "file "+direction))
			os.Exit(1)
		}
		node = defaultNode
		paths = []string{positional[1]}
	} else {
		// len(positional) >= 3
		candidate := positional[1]
		isExplicitNode := false
		if defaultNode != "" && candidate == defaultNode {
			isExplicitNode = true
		} else {
			nodes, _ := cfg.LoadNodes()
			for _, n := range nodes {
				if n.Name == candidate {
					isExplicitNode = true
					break
				}
			}
		}

		if isExplicitNode {
			node = candidate
			paths = positional[2:]
		} else if defaultNode != "" {
			// Check if candidate is an existing local file or directory
			if _, err := os.Stat(candidate); err == nil {
				// It exists locally as a path! So candidate is a path, and node is defaultNode
				node = defaultNode
				paths = positional[1:]
			} else {
				// Treat candidate as node
				node = candidate
				paths = positional[2:]
			}
		} else {
			node = candidate
			paths = positional[2:]
		}
	}

	mgr := file.New(r, ws)
	opts := file.SyncOptions{
		Direction: direction,
		Node:      node,
		Paths:     paths,
		Proto:     proto,
		MaxSize:   maxSize,
		SkipLarge: skipLarge,
		Force:     force,
		DryRun:    dryRun,
	}

	if err := mgr.Sync(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
