package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"agents_management/internal/archive"
	"agents_management/internal/auth"
	"agents_management/internal/compare"
	"agents_management/internal/completion"
	"agents_management/internal/config"
	"agents_management/internal/evac"
	"agents_management/internal/file"
	"agents_management/internal/gallery"
	"agents_management/internal/move"
	"agents_management/internal/nodestatus"
	"agents_management/internal/remotessh"
	"agents_management/internal/runner"
	"agents_management/internal/session"
	"agents_management/internal/shelf"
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
  sync         Safely synchronize workspace with remote node (pre-checks divergence & conflicts)
  file         Transfer files and directories without Git (push, pull, node)
  git          Git sync, comparison, evacuation, restore, archive, and workspace node management (push, pull, sync, compare, evac, restore, archive, unarchive, node)
  push         Push Git commits, untracked files (-u), or ignored files (-i) to remote node
  pull         Pull Git commits, untracked files (-u), or ignored files (-i) from remote node
  move, mv     Relocate/rename workspace across local & remote nodes and record move history
  archive      Archive workspace to OneDrive Git bundle and clear local contents (alias: am git archive)
  bundle       Create Git bundle backup in OneDrive without deleting local files (alias: am git bundle)
  unarchive    Restore workspace from archived OneDrive Git bundle (alias: am git unarchive)
  unbundle     Alias for 'am unarchive'

Agent Session & Gallery Commands:
  session      Inspect which local Agent sessions (Antigravity, Codex, Devin) operated on projects
  sessions, ss Shortcut to list local Agent sessions (alias for 'am session list')
  gallery, g   Organize and index workspace documentation & sites (md, html, pdf, site)
  shelf, sh    Publish & update repository deliverables (md, pdf, site zip) to ~/OneDrive/shelf

Access & Node Management Commands:
  ssh          SSH into remote node and land directly inside the workspace directory
  et           Eternal Terminal (et) into remote node and land inside workspace directory
  node         Manage registered target nodes and SSH authorization relationships
  grant        Grant node A permission to access node B via SSH key exchange (alias: am node grant)
  revoke       Revoke node A's permission to access node B (alias: am node revoke)

System & Shell Commands:
  config       Manage global client settings (Ollama URL, model, thinking, etc.)
  install      Install am shell completions (bash/zsh) and configure environment
  completion   Generate shell completion scripts (bash or zsh)

Global Options:
  -h, --help      Show help for am or a specific command
  --version       Show am version (or run 'am version')
  -q, --quiet     Suppress non-error output
  -v, --verbose   Show verbose execution logs (including underlying SSH & Git commands)

Use 'am <command> --help' for detailed information about a specific command.`

const statusHelp = `Usage: am status [node] [options]
       am s [node] [options]

Display comprehensive relationship, upstream/downstream state, and sync status with remote node.
If [node] is omitted, am inspects against the default node configured via 'am git node default'.

Aliases:
  status, s

Arguments:
  [node]                 Remote node name configured in ~/.ssh/config (optional if default node is set)

Options:
  -a, --all              Check status across all associated nodes for current workspace
  --json                 Output status in machine-readable JSON format
  -h, --help             Show this help message

Examples:
  am status                              # Show upstream & sync status with default node
  am status -a                           # Show status overview across all associated nodes`

const sshHelp = `Usage: am ssh [node] [-c "command"] [options]

SSH directly into remote counterpart node and land inside the workspace directory.
If [node] is omitted, targets the default node configured for this workspace.

Arguments:
  [node]                 Target node in ~/.ssh/config (optional if default node is set)

Options:
  -c, --command <cmd>    Execute command inside remote workspace directory instead of opening interactive shell
  -h, --help             Show this help message

Examples:
  am ssh                         # Open interactive shell in workspace on default node
  am ssh node-a                  # Open interactive shell in workspace on node-a
  am ssh -c "git status"         # Run command inside workspace on default node
  am ssh node-a -c "make test"   # Run command inside workspace on node-a`

const etHelp = `Usage: am et [node] [-c "command"] [options]

Connect to remote counterpart node using Eternal Terminal (et) and land inside the workspace directory.
If [node] is omitted, targets the default node configured for this workspace.

Arguments:
  [node]                 Target node in ~/.ssh/config (optional if default node is set)

Options:
  -c, --command <cmd>    Execute command inside remote workspace directory instead of opening interactive shell
  -h, --help             Show this help message

Examples:
  am et                          # Open interactive et shell in workspace on default node
  am et node-a                   # Open interactive et shell in workspace on node-a
  am et -c "git status"          # Run command inside workspace on default node
  am et node-a -c "make test"    # Run command inside workspace on node-a`

const gitNodeHelp = `Usage: am git node <subcommand> [arguments] [options]
       am git node [options]

Manage counterpart node associations for current workspace and operate directly on the default node.

Workspace Association Subcommands:
  default [name]         View or set the default counterpart node for this workspace
  add <node...>          Associate counterpart node(s) with THIS workspace
                         (Note: Differs from global 'am node add', which registers nodes into inventory)
  remove, rm <node...>   Disassociate counterpart node(s) from THIS workspace
                         (Note: Differs from global 'am node remove', which unregisters nodes from inventory)
  list, ls               List counterpart nodes associated with this workspace

Default Node Proxy Subcommands (Operates on this workspace's default node if omitted):
  status, s [node]       Inspect status for default node (or specified node), e.g. -r, -t/--trash, --json
  speed [node] [limit]   View or configure file limit / profile for default node (or specified node)
  slow [node...]         Set default node (or specified node) to cautious slow mode (1MB limit)
  fast [node...]         Set default node (or specified node) to fast mode (300MB limit)
  grant [from] <to>      Grant SSH access from default node to target node (or between specified nodes)
  revoke [from] <to>     Revoke SSH access from default node to target node (or between specified nodes)

Options:
  -h, --help             Show this help message

Examples:
  am git node default node-a       # Set default node for current workspace
  am git node add node-b           # Associate node-b with this workspace
  am git node status -t            # Inspect trash contents on default node`

const gitNodeDefaultHelp = `Usage: am git node default [name] [options]

View or set the default node for the current workspace directory.
Each project workspace under ~/Works/ maintains its own isolated default node.
When setting a default node, if it is not already in the workspace's associated nodes list,
it is automatically added.

Arguments:
  [name]             Remote node name configured in ~/.ssh/config (omit to view current setting)

Options:
  --unset, clear     Clear the configured default node for this workspace
  -h, --help         Show this help message

Examples:
  am git node default node-a       # Set default node for current workspace to node-a
  am git node default              # View current workspace's default node
  am git node default --unset      # Clear default node for current workspace`

const gitNodeAddHelp = `Usage: am git node add <node...> [options]

Associate one or more counterpart nodes with the current workspace directory.
Nodes must already be registered in the managed inventory (~/.config/agents-management/nodes.json).

Arguments:
  <node...>          One or more remote node names configured in ~/.ssh/config

Options:
  -h, --help         Show this help message

Examples:
  am git node add node-a           # Associate node-a with current workspace
  am git node add node-a node-b    # Associate multiple nodes with current workspace`

const gitNodeRemoveHelp = `Usage: am git node remove <node...> [options]
       am git node rm <node...> [options]

Disassociate one or more counterpart nodes from the current workspace directory.
If an associated node being removed is currently configured as the default node,
the default node setting is also cleared.

Arguments:
  <node...>          One or more remote node names to disassociate

Options:
  -h, --help         Show this help message

Aliases:
  remove, rm

Examples:
  am git node remove node-a        # Disassociate node-a from current workspace
  am git node remove node-a node-b # Disassociate multiple nodes`

const compareHelp = `Usage: am compare [target] [options]
       am git compare [target] [options]

Compare Git status and untracked files between current workspace and remote node.

Arguments:
  [target]           Remote node name configured in ~/.ssh/config (or node:path)
                     If omitted, defaults to default node configured via 'am git node default'

Options:
  -a, --all          Compare with all associated nodes for current workspace
  --json             Output comparison results in JSON format
  --timeout <sec>    SSH connection timeout in seconds [default: 5]
  -h, --help         Show this help message

Examples:
  am compare                             # Compare workspace with default node
  am compare -a                          # Compare with all associated nodes`

const sessionHelp = `Usage: am session <subcommand> [arguments] [options]

Inspect which AI Agent sessions (Antigravity, Codex, Devin) have operated on projects.

Subcommands:
  list, ls [directory] [options]          List AI Agent sessions for current workspace or specified directory
  grep [options] <keyword> [directory]    Search for keyword across Agent session transcripts and messages
  fuzzy [options] <query> [directory]     Expand query via local Ollama LLM and search sessions semantically

Shortcuts:
  am ss [options]                         Shortcut for 'am session list'
  am sessions [options]                   Shortcut for 'am session list'
  am ss <subcommand>                      Shortcut for 'am session <subcommand>' (e.g. am ss grep <kw>)

Arguments:
  [directory]                             Project directory to inspect (default: current workspace repository root)

Options for 'list':
  --all                                   List all discovered system-wide directories and their Agent sessions
  --agent, --product <name>               Filter by specific Agent product ("Antigravity", "Codex", "Devin")
  -q, --query <kw>                        Filter sessions matching keyword (title, directory, session ID, agent)
  --interactive, --tui, --ui              Launch interactive TUI browser to inspect sessions and conversation turns
  --json                                  Output results in machine-readable JSON format
  -h, --help                              Show this help message

Options for 'grep':
  -a, --all                               Search across all sessions in all project directories
  -i, --ignore-case                       Perform case-insensitive matching (default)
  -s, --case-sensitive                    Perform case-sensitive matching
  -l, --files-with-matches                Only print matching session summary without snippets
  -m, --max-count <n>                     Max match snippets to display per session (default: 5)
  -C, --context <n>                       Character context length around match (default: 60)
  --agent, --product <name>               Filter by specific Agent product ("Antigravity", "Codex", "Devin")
  --interactive, --tui, --ui              Launch interactive TUI browser to navigate matches and expand clues
  --json                                  Output results in machine-readable JSON format

Examples:
  am session                              # Show available session subcommands
  am session list                         # List Agent sessions for current workspace
  am ss                                   # Shortcut to list Agent sessions for current workspace
  am ss --tui                             # Launch interactive TUI session browser
  am session grep "git commit"            # Search for keyword in current project's Agent sessions
  am ss grep "auth token" --tui           # Interactively navigate keyword matches and expand clues
  am ss grep "error" -l                   # List only matching session names`

const sessionFuzzyHelp = `Usage: am session fuzzy [options] <query> [directory]
       am ss fuzzy [options] <query> [directory]

Use a local Ollama LLM to expand your query into related terms/synonyms and search Agent sessions.

Arguments:
  <query>                     Keyword or natural-language phrase to expand (required)
  [directory]                 Target project directory (default: current workspace repository root)

Options:
  -a, --all                   Search across all sessions in all project directories
  -l, --files-with-matches    Only print matching session summary without snippets
  -m, --max-count <n>         Max match snippets to display per session (default: 5)
  -C, --context <n>           Character context length around match (default: 60)
  --agent, --product <name>   Filter by specific Agent product ("Antigravity", "Codex", "Devin")
  --interactive, --tui, --ui  Launch interactive TUI browser to navigate matches
  --json                      Output results in machine-readable JSON format
  -h, --help                  Show this help message

Configuration (via 'am config'):
  ollama-url                  Ollama API base URL (default: http://127.0.0.1:11434)
  ollama-model                Ollama model name (e.g. openbmb/minicpm5:q8_0)
  ollama-thinking             Enable model thinking mode: true/false (default: false)
  ollama-timeout              Ollama request timeout in seconds (default: 30)
  fuzzy-max-terms             Max expanded keywords from LLM (default: 8)

Examples:
  am config ollama-model openbmb/minicpm5:q8_0
  am session fuzzy "git history rewrite"
  am ss fuzzy "pdf extraction" --all --tui`

const configHelp = `Usage: am config [subcommand] [key] [value]
       am config <key> [value]

Manage global client settings stored in ~/.config/agents-management/settings.json.
(Note: Workspace counterpart nodes are managed via 'am git node'.)

Subcommands:
  list                        List all global config keys, effective values, and defaults
  get <key>                   Get effective value for a config key
  set <key> <value>           Set a config key
  unset <key>                 Reset a config key back to its default

Shortcut forms:
  am config                   Same as 'am config list'
  am config <key>             Same as 'am config get <key>'
  am config <key> <value>     Same as 'am config set <key> <value>'

Supported Keys:
  ollama-url                  Ollama API base URL (default: http://127.0.0.1:11434)
  ollama-model                Ollama model name (e.g. openbmb/minicpm5:q8_0)
  ollama-thinking             Enable model thinking mode (default: false)
  ollama-timeout              Request timeout in seconds (default: 30)
  fuzzy-max-terms             Max expanded terms for 'am session fuzzy' (default: 8)

Environment Overrides:
  AM_OLLAMA_URL, AM_OLLAMA_MODEL, AM_OLLAMA_THINKING`

const moveHelp = `Usage: am move [options] <new-path>
       am mv [options] <new-path>

Relocate or rename the current workspace across local machine and associated remote nodes,
updating settings.json and recording the relocation in ~/.config/agents-management/move_history.json.

Arguments:
  <new-path>               Target path relative to Works/ (e.g. 1-playground/proj) or relative to current dir (e.g. ../proj)

Options:
  -f, --force              Allow moving local & online nodes even when some associated nodes are offline
  -n, --nodes <n1,n2>      Restrict relocation to specific comma-separated node(s)
  --reconcile [node]       Reconcile a remote node still at a historical path from move_history.json
  --history                Display recorded move history (~/.config/agents-management/move_history.json)
  --dry-run                Preview relocation plan without modifying files
  -y, --yes                Skip confirmation prompt
  -h, --help               Show this help message

Examples:
  am move 1-playground/new_proj
  am mv ../renamed_proj -f
  am move --reconcile win-pc
  am move --history`

const shelfHelp = `Usage: am shelf <subcommand> [arguments] [options]
       am sh <subcommand> [arguments] [options]

Publish and maintain repository deliverables (md, pdf, site zip) in ~/OneDrive/shelf.
Items are stored strictly by type under md/, pdf/, and site/ (all HTML/static sites become .zip).

Subcommands:
  scan [options]                  Discover md/pdf/html/site deliverables in current workspace
  add <source> [options]          Add a file or site directory onto the shelf
  update [name] [options]         Re-copy/re-pack items whose source hash changed
  remove, rm <name> [options]     Remove an item from the shelf (and shelf.json)
  rename, mv, move <old> <new>    Rename a shelved item without touching local source files
  list, ls [options]              List shelved items
  tui, ui [options]               Launch interactive TUI browser & manager

Options:
  --name, -n <name>               Custom shelf name (add only; no slashes allowed)
  --whole-dir                     Pack HTML file's entire parent directory into site zip (add only)
  -a, --all                       Include all workspaces (update/list/tui)
  -f, --force                     Overwrite existing target (add) or force re-pack (update)
  --keep-file                     Unregister from shelf.json without deleting shelf file (remove)
  --json                          Output JSON (scan/list)
  -h, --help                      Show this help message

Configuration (via 'am config'):
  shelf-root                      Shelf root directory (default: ~/OneDrive/shelf; env: AM_SHELF_ROOT)
  shelf-tree-threshold            Auto-switch TUI to collapsible tree above N items (default: 30)`

const sessionGrepHelp = `Usage: am session grep [options] <keyword> [directory]
       am ss grep [options] <keyword> [directory]

Search for a keyword across Agent session transcripts, messages, and conversation logs.

Arguments:
  <keyword>                               Search keyword or phrase (required)
  [directory]                             Project directory to inspect (default: current workspace repository root)

Options:
  -a, --all                               Search across all sessions in all project directories
  -i, --ignore-case                       Perform case-insensitive matching (default)
  -s, --case-sensitive                    Perform case-sensitive matching
  -l, --files-with-matches                Only print matching session summary without snippets
  -m, --max-count <n>                     Max match snippets to display per session (default: 5)
  -C, --context <n>                       Character context length around match (default: 60)
  --agent, --product <name>               Filter by specific Agent product ("Antigravity", "Codex", "Devin")
  --interactive, --tui, --ui              Launch interactive TUI browser to navigate matches and expand clues
  --json                                  Output results in machine-readable JSON format
  -h, --help                              Show this help message

Examples:
  am session grep "git commit"            # Search keyword in current project's Agent sessions
  am ss grep "auth token" --all           # Search across all Agent sessions system-wide
  am ss grep "commit" --interactive       # Interactively browse matches and expand upstream/downstream clues
  am ss grep "API_KEY" -m 10              # Show up to 10 matches per session
  am ss grep "bug" -l                     # List only matching session names
  am ss grep "diverged" --json            # Output machine-readable JSON`

const nodeHelp = `Usage: am node <subcommand> [arguments] [options]

Manage managed nodes inventory and SSH authorization relationships.

Subcommands:
  status, s <node>             Display detailed status for a node (associated repos, auth, remote works)
  speed, max-size <node> [val] View or configure default file transfer size limit for a node (fast/slow/size)
  slow <node...>               Shortcut to set node(s) to slow (1M transfer limit)
  fast <node...>               Shortcut to set node(s) to fast (300M transfer limit)
  add <node>                   Register a node into the managed pool (options: --slow, -m <size>)
  remove, rm <node>            Remove a node from the managed pool
  list [options]               List all managed nodes (use -a/--auth for authorization ledger)
  grant <from-node> <to-node>  Grant SSH access between two nodes (alias: am grant)
  revoke <from-node> <to-node> Revoke SSH access between two nodes (alias: am revoke)
  default [node]               View or set default node for current workspace (alias: am git node default)

Aliases:
  'am grant', 'am revoke', and 'am listauth' (equivalent to 'am node list -a') are top-level shortcuts.

Examples:
  am node list -a                        # Display managed nodes and authorization ledger
  am node status node-a                  # Inspect node-a status and associated repositories
  am node add node-a --slow              # Register node-a with cautious transfer limit
  am node grant node-a node-b            # Grant node-a SSH access to node-b

Use 'am node <subcommand> --help' for details on a specific subcommand.`

const galleryHelp = `Usage: am gallery <subcommand> [arguments] [options]
       am g <subcommand> [arguments] [options]

Organize and index workspace documentation & site entries (md, html, pdf, site) into ~/.config/agents-management/gallery.json.

Subcommands:
  update [path]           Scan current (or specified) workspace repo and update its gallery index & summaries
  remove, rm [rel-path]   Remove current (or specified) workspace repo from the gallery index
  list, ls [rel-path]     Display indexed gallery items (supports --json)

Supported Assets:
  md                      Extracts heading title and strips Markdown markup into plain summary
  html                    Extracts <title>, <meta description>, and falls back to <body> text
  pdf                     Extracts text via 'mtb pdf extract --stdout' and builds summary (cached by file hash)
  site                    Detects 'make serve', 'npm run serve', and 'dist/index.html' as separate site entries

Environment Variables:
  AM_GALLERY_SUMMARY_LEN  Override maximum summary length in characters (default: 200)

Examples:
  am gallery update                      # Index/refresh docs & sites in current workspace
  am gallery remove                      # Remove current workspace from gallery index
  am gallery remove 2-scripts/old_repo   # Remove by relative path under ~/Works/
  am gallery list --json                 # Print full gallery index as JSON`

const nodeSpeedHelp = `Usage: am node speed <node> [value] [options]
       am node max-size <node> [value] [options]

View or configure the default maximum file transfer size for a managed node.

Presets:
  fast               Set limit to 300M (default high-speed profile)
  slow               Set limit to 1M (cautious low-speed profile)
  0, unlimited       Remove single file size limit

Custom Size:
  Any standard size representation (e.g. 500K, 10M, 50M, 100M, 1G)

Arguments:
  <node>             Target node name configured in ~/.ssh/config
  [value]            Preset ("fast", "slow") or specific size ("1M", "50M", "300M", "0")
                     If omitted, displays the current limit for this node

Options:
  -h, --help         Show this help message

Aliases:
  speed, max-size
  am node slow <node...>  (shortcut for 'am node speed <node> slow')
  am node fast <node...>  (shortcut for 'am node speed <node> fast')

Examples:
  am node speed node-a             # View current limit for node-a
  am node speed node-a slow        # Set node-a to cautious slow profile (1M)
  am node speed node-a 50M         # Set custom limit of 50 MB`

const nodeStatusHelp = `Usage: am node status <node> [options]
       am node s <node> [options]

Display comprehensive status for a target node, including associated workspace
repositories, inter-node authorization permissions, and optional remote inspection.

Arguments:
  <node>             Target node name configured in ~/.ssh/config

Options:
  --ssh              Display resolved local ~/.ssh/config details (IP/HostName, User, Port, ProxyJump, etc.)
  -r, --remote       Probe remote node via SSH to inspect Works projects and authorized keys
  -t, --trash        List all trash contents in .trash on target node
  --timeout <sec>    SSH connection timeout in seconds [default: 5]
  --json             Output results in machine-readable JSON format
  -h, --help         Show this help message

Aliases:
  status, s

Examples:
  am node status node-a            # View local status (associated repos, auth permissions)
  am node status node-a --ssh      # Inspect resolved local SSH config (HostName/IP, User, Port, Proxy)
  am node status node-a -r         # Inspect remote Works directory and authorized keys
  am node status node-a -t         # List trash contents (.trash) on target node`

const nodeListHelp = `Usage: am node list [options]

List all registered nodes currently managed in ~/.config/agents-management/nodes.json.
Displays configured file size transfer limits (max-size) and network profiles (fast/slow/custom).
With --auth / -a: displays inter-node SSH authorization status (equivalent to 'am listauth').

Options:
  -a, --auth         Show SSH authorization relationships from ledger
  --check            With --auth: poll remote nodes in pool and show drift table
  --timeout <sec>    With --auth: SSH connection timeout in seconds [default: 3]
  --json             Output result in JSON format
  -h, --help         Show this help message

Aliases:
  list, ls

Examples:
  am node list                           # Display all managed nodes with limits
  am node list -a                        # Display authorization relationships
  am node list -a --check                # Probe remote nodes for key drift`

const nodeAddHelp = `Usage: am node add <node> [options]

Register a target node into the managed inventory pool (~/.config/agents-management/nodes.json).

Managed nodes are the designated pool polled during 'am listauth --check'.
By default, newly registered nodes are assigned the 'fast' profile (300M limit).

Arguments:
  <node>                 Target node name configured in ~/.ssh/config

Options:
  --slow                 Set initial transfer limit to 1M (slow network profile)
  --fast                 Set initial transfer limit to 300M (fast profile, default)
  -m, --max-size <size>  Specify a custom initial transfer limit (e.g. 50M, 10M, 0)
  -h, --help             Show this help message

Examples:
  am node add node-a                     # Register node-a (default: 300M)
  am node add node-a --slow              # Register node-a with 1M slow limit
  am node add node-a -m 50M              # Register node-a with 50M custom limit`

const nodeRmHelp = `Usage: am node remove <node> [options]
       am node rm <node> [options]

Remove a target node from the managed inventory pool (~/.config/agents-management/nodes.json).

Removing a node stops am from polling it during 'am listauth --check'.

Arguments:
  <node>         Target node name configured in ~/.ssh/config to remove

Options:
  -h, --help     Show this help message

Aliases:
  remove, rm, del

Examples:
  am node remove node-a                  # Remove node-a from managed pool`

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

const gitHelp = `Usage: am git <command> [arguments] [options]

Git distributed repository synchronization and comparison commands.

Commands:
  sync [node] [options]       Safely sync workspace with remote node (no-divergence pull/push)
  push [node] [options]       Push Git commits, untracked files (-u), or ignored files (-i)
  pull [node] [options]       Pull Git commits, untracked files (-u), or ignored files (-i)
  compare [node] [options]    Compare Git status and untracked files with remote node
  evac [node] [options]       Safely evacuate remote workspace to .trash with metadata (alias: evacuate)
  restore [node] [options]    Restore previously evacuated workspace from remote .trash
  archive [options]           Bundle repo to OneDrive and clean local contents (requires -f or [y/N] confirmation)
  bundle [options]            Backup repo as verifiable git bundle to OneDrive (keeps local directory intact)
  unarchive [path] [options]  Restore an archived/bundled Git repository from OneDrive (alias: unbundle)
  node [subcommand]           Manage workspace-scoped counterpart nodes (default, add, remove, list)

Aliases:
  'am sync', 'am push', and 'am pull' can be run directly as top-level shortcuts.

Examples:
  am git sync                            # Safely sync with default node
  am git push -u .                       # Push untracked files across workspace
  am git status                          # Show status overview with default node

Use 'am git <command> --help' for details on a specific command.`

const syncHelp = `Usage: am sync [node] [options]
       am sync [node] -w [seconds] [options]
       am sync [node] -u <path...> [options]
       am sync [node] -i <path...> [options]
       am git sync [node] [options]

Safely synchronize current workspace with a counterpart node.
Performs pre-flight divergence and dirty-tree safety checks before syncing:
strictly aborts if branches have diverged, working trees are dirty, or branch names mismatch.
When clean and linear, fast-forwards by pulling updates or pushing commits.

Modes:
  (default)              One-shot bidirectional safe synchronization
  -w, --watch [sec]      Watch mode: periodically check for updates and auto-sync (default: 30s)
  -u, --untracked        Sync untracked files bidirectionally (specify paths or '.')
  -i, --ignored          Sync ignored files bidirectionally (bypassing .gitignore)

Arguments:
  [node]                 Target node name (optional if default node configured via 'am git node default')
  <path...>              Target file or directory paths (required when -u or -i is used)

Options:
  -w, --watch [sec]      Watch mode with periodic auto-sync (default: 30s, e.g. -w 10)
  -t, --timeout <min>    Watch timeout in minutes (default: 120 = 2h, 0 = unlimited; keys: 'e' +30m, 'd' -30m)
  -b, --branch <name>    Specify branch to sync (defaults to current active branch)
  --dry-run              Inspect and preview sync actions without transferring data
  -h, --help             Show this help message

Aliases:
  am sync [node]
  am git sync [node]

Examples:
  am sync                                # Safely sync with default node
  am sync -w                             # Auto-sync every 30s (press 'r' to refresh immediately)
  am sync -w 10                          # Auto-sync with default node every 10s
  am sync -u .                           # Sync commits and untracked files
  am sync --dry-run                      # Preview sync actions without performing them`

const installHelp = `Usage: am install [options]

Install shell completion scripts (Bash and Zsh) and configure shell startup files.
Automatically generates completion definitions under ~/.config/agents-management/
and injects idempotent source blocks into ~/.zshrc or ~/.bashrc / ~/.bash_profile.

Options:
  --zsh          Install Zsh completion only
  --bash         Install Bash completion only
  --dry-run      Preview actions without modifying any files
  --uninstall    Remove completion scripts and restore shell startup files
  -h, --help     Show this help message

Examples:
  am install                     # Automatically install and configure for both Zsh and Bash
  am install --zsh               # Install Zsh completion only
  am install --dry-run           # Preview configuration changes without writing
  am install --uninstall         # Clean up installed completion scripts and shell blocks`

const completionHelp = `Usage: am completion <shell>

Generate shell autocompletion script for the specified shell (bash or zsh).

Arguments:
  <shell>        Target shell: 'bash' or 'zsh'

Options:
  -h, --help     Show this help message

Examples:
  am completion zsh              # Output Zsh completion script
  am completion bash             # Output Bash completion script
  eval "$(am completion zsh)"    # Load Zsh completion directly into current shell`

const gitEvacHelp = `Usage: am git evac [node] [options]
       am git evacuate [node] [options]

Safely evacuate and clean up the current project workspace on a remote node.
Moves the remote workspace directory into ~/Works/.trash (or C:/Works/.trash)
and records evacuation timestamp and details in .trash/metadata.json for future LRU deletion.

Pre-flight Safety Gatekeeper:
  If the remote workspace has uncommitted changes (dirty working tree) or unmerged
  commits (remote ahead/diverged), evacuation is strictly blocked unless '-f' is provided.

Arguments:
  [node]                 Remote node name (optional if default node configured via 'am git node default')

Options:
  -f, --force            Force evacuation even if remote has uncommitted changes or ahead commits
  --dry-run              Preview evacuation actions without actually moving files
  -h, --help             Show this help message

Aliases:
  evac, evacuate

Examples:
  am git evac                            # Evacuate current workspace on default node
  am git evac -f                         # Force evacuate despite uncommitted changes`

const gitRestoreHelp = `Usage: am git restore [node] [options]

Restore a previously evacuated project workspace from .trash on a remote node.
Restores the workspace directory back to its original location under Works.

Arguments:
  [node]                 Remote node name configured in ~/.ssh/config (optional if default node is set)

Options:
  --from <name>          Specify specific trash backup directory name (defaults to latest backup for current workspace)
  -f, --force            Overwrite remote destination if it already exists
  -l, --list             List restorable workspace backups in .trash on target node
  --dry-run              Preview restoration actions without actually moving files
  -h, --help             Show this help message

Aliases:
  restore

Examples:
  am git restore                         # Restore latest backup of current workspace from default node
  am git restore -l                      # List restorable trash backups on default node`

const gitArchiveHelp = `Usage: am git archive [options]
       am git archive tui

Archive an inactive Git repository into a verifiable timestamped git bundle under ~/OneDrive/Backup/git
(override via AM_ARCHIVE_DIR), then clean local contents into System Trash while preserving the empty
last-level directory. Without '-f', prompts for [y/N] confirmation (default: No) before deleting.
(For non-destructive backup without deleting local files, use 'am git bundle'.)

Subcommands:
  tui, ui                Launch interactive TUI manager to inspect, verify, restore, or trash archives

Pre-flight Checks:
  1. All workspace-associated remote nodes must be reachable and have NO workspace copy remaining (e.g. evacuated).
  2. Local repository must have >= 1 commit and a clean working tree (unless --ignore-checks is provided).

Options:
  -f, --force, -y        Skip interactive [y/N] delete confirmation
  --ignore-checks        Bypass remote/dirty-tree pre-flight safety checks
  --with-ignored, -i     Additionally pack gitignored files into a companion <ts>.ignored.tar.gz
  --purge                Permanently delete local contents instead of moving to System Trash (still preserves empty dir)
  --tui, --ui, --interactive   Launch interactive TUI archive manager (same as 'am git archive tui')
  --dry-run              Preview archive plan without creating bundle or deleting local files
  -h, --help             Show this help message

Examples:
  am git archive -f                      # Verify remotes & clean tree, bundle to OneDrive, move local to Trash
  am git archive                         # Same as above, but prompts [y/N] before deleting local contents
  am git archive tui                     # Open interactive archive manager (auto-focuses current project if archived)
  am git archive -f --with-ignored       # Also back up gitignored files (.env, data, etc.)
  am git archive -f --purge              # Permanently delete local contents after verifying bundle`

const gitBundleHelp = `Usage: am git bundle [options]
       am git bundle tui

Back up the current Git repository as a verifiable timestamped git bundle under ~/OneDrive/Backup/git
(override via AM_ARCHIVE_DIR) WITHOUT deleting or modifying any local files.

Subcommands:
  tui, ui                Launch interactive TUI archive manager

Options:
  --with-ignored, -i     Additionally pack gitignored files into a companion <ts>.ignored.tar.gz
  --tui, --ui, --interactive   Launch interactive TUI archive manager
  --dry-run              Preview backup plan without creating bundle files
  -h, --help             Show this help message

Examples:
  am git bundle                          # Create timestamped git bundle backup in OneDrive (local untouched)
  am git bundle --with-ignored           # Also back up gitignored files (.env, data, etc.)
  am git bundle tui                      # Browse, verify, or restore existing bundles`

const gitUnarchiveHelp = `Usage: am git unarchive [rel-path] [options]
       am git unbundle [rel-path] [options]

Restore a previously archived Git repository from its timestamped bundle under ~/OneDrive/Backup/git
(defaults to the latest timestamp). Can be run inside the preserved empty directory or with <rel-path>.

Arguments:
  [rel-path]             Relative workspace path under ~/Works/ (optional if run inside target directory)

Options:
  --from <timestamp>     Restore a specific archived timestamp (default: latest)
  -l, --list             List available archived repositories or timestamped versions
  --delete-bundle        Delete the archived snapshot from OneDrive after successful restore
  -f, --force            Overwrite target directory contents if non-empty
  --tui, --ui, --interactive   Launch interactive TUI archive manager
  --dry-run              Preview restoration plan without modifying disk
  -h, --help             Show this help message

Aliases:
  unarchive, unbundle

Examples:
  am git unarchive                       # Restore latest archive into current empty workspace directory
  am git unarchive 2-scripts/demo        # Restore latest archive of 2-scripts/demo into ~/Works/2-scripts/demo
  am git unarchive -l                    # List archived repositories / timestamps`

const pushHelp = `Usage: am push [node] [options]
       am push [node] -u <path...> [options]
       am push [node] -i <path...> [options]
       am git push [node] [options]

Push Git commits, untracked files (-u), or ignored files (-i) to a remote node.
If [node] is omitted, the default node for this workspace is used.

Modes:
  (default)              Push committed Git history to remote bare repo & update remote workspace
  -u, --untracked        Push uncommitted, non-ignored files (must specify target paths or '.')
  -i, --ignored          Push ignored files (e.g. build artifacts, target/) bypassing .gitignore

Arguments:
  [node]                 Remote node name (optional if default node configured via 'am git node default')
                         NOTE: When using -u/-i, the node must be placed BEFORE the flag.
  <path...>              One or more file or directory paths to synchronize (required for -u and -i)
                         (Specify '.' to synchronize the entire workspace)

Git Mode Options:
  -b, --branch <name>    Branch to push (defaults to current branch: HEAD)
  --no-checkout          Only push to remote bare repo; do not trigger workspace update
  -f, --force            Force push to remote bare repository (use with caution)

File / Transfer Options (for -u and -i):
  --proto <rsync|tar>    Underlying transfer protocol [default: rsync]
  -m, --max-size <size>  Maximum allowed single file size (e.g. 10M, 50M, 100M, or 0 for unlimited) [default: node limit, e.g. 300M (fast) / 1M (slow)]
  -m0                    Shortcut for '-m 0' (unlimited file size, bypass gatekeeper)
  -s, --skip-large       Skip files exceeding max-size threshold and transfer remaining files
  -f, --force            Force transfer, completely bypassing large-file gatekeeper (equivalent to -m0)
  --dry-run              Scan and list candidate files without actually transferring

Wildcard Note:
  When using wildcards (e.g. *.zip, data/*.png), enclose them in quotes ("*.zip")
  to prevent your local shell from expanding them prematurely against local files.

Examples:
  am push                                # Push Git commits to default node
  am push -u .                           # Push untracked files across workspace
  am push -i "*.zip"                     # Push ignored files matching pattern`

const pullHelp = `Usage: am pull [node] [options]
       am pull [node] -u <path...> [options]
       am pull [node] -i <path...> [options]
       am git pull [node] [options]

Pull Git commits, untracked files (-u), or ignored files (-i) from a remote node.
If [node] is omitted, the default node for this workspace is used.

Modes:
  (default)              Pull committed Git history from remote node into current workspace
  -u, --untracked        Pull uncommitted, non-ignored files (must specify target paths or '.')
  -i, --ignored          Pull ignored files (e.g. build artifacts, target/) bypassing .gitignore

Arguments:
  [node]                 Remote node name (optional if default node configured via 'am git node default')
                         NOTE: When using -u/-i, the node must be placed BEFORE the flag.
  <path...>              One or more file or directory paths to synchronize (required for -u and -i)
                         (Specify '.' to synchronize the entire workspace)

Git Mode Options:
  -b, --branch <name>    Branch to pull (defaults to current branch: HEAD)
  --rebase               Use rebase instead of fast-forward merge
  -f, --force            Force pull rewritten remote history (force-pushes remote to bare and hard-resets local branch; requires clean local tracked tree)

File / Transfer Options (for -u and -i):
  --proto <rsync|tar>    Underlying transfer protocol [default: rsync]
  -m, --max-size <size>  Maximum allowed single file size (e.g. 10M, 50M, 100M, or 0 for unlimited) [default: node limit, e.g. 300M (fast) / 1M (slow)]
  -m0                    Shortcut for '-m 0' (unlimited file size, bypass gatekeeper)
  -s, --skip-large       Skip files exceeding max-size threshold and transfer remaining files
  -f, --force            Force transfer, completely bypassing large-file gatekeeper (equivalent to -m0)
  --dry-run              Scan and list candidate files without transferring

Wildcard Note:
  When using wildcards (e.g. *.zip, data/*.png), enclose them in quotes ("*.zip")
  to prevent your local shell from expanding them prematurely against local files.

Examples:
  am pull                                # Pull Git commits from default node
  am pull -u .                           # Pull untracked files from default node
  am pull -i "*.zip"                     # Pull ignored files matching pattern`

const untrackedHelp = `Usage: am untracked <direction> [node] [options]

Synchronize uncommitted and non-ignored files of the current repository.

Files tracked by Git or matched by .gitignore are excluded automatically.
All candidate files must pass the large-file pre-flight gate before transfer.

Arguments:
  <direction>            Transfer direction: 'push' (local -> remote) or 'pull' (remote -> local)
  [node]                 Remote node name (optional if default node configured via 'am git node default')

Options:
  --proto <rsync|tar>    Underlying transfer protocol [default: rsync]
  -m, --max-size <size>  Maximum allowed single file size (e.g. 10M, 50M, 100M, or 0 for unlimited) [default: node limit, e.g. 300M (fast) / 1M (slow)]
  -s, --skip-large       Skip files exceeding max-size threshold and transfer remaining files
  -f, --force            Force transfer, completely bypassing large-file gatekeeper (equivalent to -m 0)
  --dry-run              Scan and list candidate files without actually transferring
  -h, --help             Show this help message

Examples:
  am untracked push                      # Push untracked files to default node via rsync
  am untracked pull node-a               # Pull untracked files from node-a
 
Use 'am untracked <direction> --help' for details on a specific direction.`

const untrackedPushHelp = `Usage: am untracked push [node] [options]

Push uncommitted and non-ignored files of current repository to a remote node.

Files tracked by Git or matched by .gitignore are excluded automatically.
All candidate files must pass the large-file pre-flight gate before transfer.

Arguments:
  [node]                 Remote node name (optional if default node configured via 'am git node default')

Options:
  --proto <rsync|tar>    Underlying transfer protocol [default: rsync]
  -m, --max-size <size>  Maximum allowed single file size (e.g. 10M, 50M, 100M, or 0 for unlimited) [default: node limit, e.g. 300M (fast) / 1M (slow)]
  -s, --skip-large       Skip files exceeding max-size threshold and transfer remaining files
  -f, --force            Force transfer, completely bypassing large-file gatekeeper (equivalent to -m 0)
  --dry-run              Scan and list candidate files without actually transferring
  -h, --help             Show this help message

Examples:
  am untracked push                      # Push untracked files to default node
  am untracked push -s                   # Push untracked files skipping oversized files`

const untrackedPullHelp = `Usage: am untracked pull [node] [options]

Pull uncommitted and non-ignored files from a remote node into current repository.

Files tracked by Git or matched by .gitignore are excluded automatically.
All candidate files must pass the large-file pre-flight gate before transfer.

Arguments:
  [node]                 Remote node name (optional if default node configured via 'am git node default')

Options:
  --proto <rsync|tar>    Underlying transfer protocol [default: rsync]
  -m, --max-size <size>  Maximum allowed single file size (e.g. 10M, 50M, 100M, or 0 for unlimited) [default: node limit, e.g. 300M (fast) / 1M (slow)]
  -s, --skip-large       Skip files exceeding max-size threshold and transfer remaining files
  -f, --force            Force transfer, completely bypassing large-file gatekeeper (equivalent to -m 0)
  --dry-run              Scan and list candidate files without actually transferring
  -h, --help             Show this help message

Examples:
  am untracked pull                      # Pull untracked files from default node
  am untracked pull -s                   # Pull untracked files skipping oversized files`

const fileHelp = `Usage: am file <push|pull> <path...> [options]
       am file node <list|add|default|remove> [node...]

Transfer files without requiring Git. Workspace node bindings are shared with
'am git node'. In Git, the workspace is the repository root; otherwise it is the
current directory under the Works root (AM_WORKS_ROOT overrides the local root).
Non-Git subdirectories do not inherit parent bindings.

Options:
  --node <name>         Override the workspace default node
  --proto <rsync|tar>    Transfer protocol [default: rsync]
  -m, --max-size <size> Maximum single file size [default: node limit]
  -m0                  Disable the size limit
  -s, --skip-large      Report and skip oversized files
  -f, --force           Bypass the size limit (same as -m0)
  --follow-symlinks     Copy link targets, including targets outside the workspace
  --dry-run             List eligible files and sizes without transferring

Paths are relative to the current directory and retain workspace-relative layout.
Quote wildcards: "*.zip" matches filenames recursively; "data/*.csv" matches only
files directly in data; "data/*/result.csv" matches one directory level. Supports
*, ?, and character classes; ** is not supported. Missing paths/patterns fail
before transfer. Directories recurse; '.' selects the workspace from its root.
Git metadata is excluded. By default symbolic links are reported and skipped.
With --follow-symlinks, broken links and cycles fail before transfer. Only regular
files are copied; empty directories are not preserved. Existing destination files
may be overwritten; destination-only files are never deleted. --force affects
only the size limit. Each selected file's size and the total are displayed.

Examples:
  am file node default node-a
  am file push "*.zip"
  am file pull "data/*.csv" --node node-b
  am file push data/ --follow-symlinks
  am file pull . --dry-run

Node commands: list (ls), add <node...>, default [node], remove (rm) <node...>.
Use 'am file push --help' or 'am file pull --help' for this transfer help.`

const filePushHelp = fileHelp
const filePullHelp = fileHelp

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
	case "git":
		if len(subArgs) > 0 {
			switch subArgs[0] {
			case "sync":
				fmt.Println(syncHelp)
				return
			case "push":
				fmt.Println(pushHelp)
				return
			case "pull":
				fmt.Println(pullHelp)
				return
			case "compare":
				fmt.Println(compareHelp)
				return
			case "evac", "evacuate":
				fmt.Println(gitEvacHelp)
				return
			case "restore":
				fmt.Println(gitRestoreHelp)
				return
			case "archive":
				fmt.Println(gitArchiveHelp)
				return
			case "bundle":
				fmt.Println(gitBundleHelp)
				return
			case "unarchive", "unbundle":
				fmt.Println(gitUnarchiveHelp)
				return
			case "node":
				if len(subArgs) > 1 {
					switch subArgs[1] {
					case "default":
						fmt.Println(gitNodeDefaultHelp)
						return
					case "add":
						fmt.Println(gitNodeAddHelp)
						return
					case "rm", "remove":
						fmt.Println(gitNodeRemoveHelp)
						return
					case "status", "s":
						fmt.Println(nodeStatusHelp)
						return
					case "speed", "max-size", "slow", "fast":
						fmt.Println(nodeSpeedHelp)
						return
					case "grant":
						fmt.Println(grantHelp)
						return
					case "revoke":
						fmt.Println(revokeHelp)
						return
					}
				}
				fmt.Println(gitNodeHelp)
				return
			}
		}
		fmt.Println(gitHelp)
	case "file":
		fmt.Println(fileHelp)
	case "config":
		fmt.Println(configHelp)
	case "sync":
		fmt.Println(syncHelp)
	case "push":
		fmt.Println(pushHelp)
	case "pull":
		fmt.Println(pullHelp)
	case "move", "mv":
		fmt.Println(moveHelp)
	case "archive":
		fmt.Println(gitArchiveHelp)
	case "bundle":
		fmt.Println(gitBundleHelp)
	case "unarchive", "unbundle":
		fmt.Println(gitUnarchiveHelp)
	case "session", "sessions", "ss":
		if len(subArgs) > 0 {
			switch subArgs[0] {
			case "grep":
				fmt.Println(sessionGrepHelp)
				return
			case "fuzzy":
				fmt.Println(sessionFuzzyHelp)
				return
			}
		}
		fmt.Println(sessionHelp)
	case "gallery", "g":
		fmt.Println(galleryHelp)
	case "shelf", "sh":
		handleShelf(nil, subArgs, true)
	case "ssh":
		fmt.Println(sshHelp)
	case "et":
		fmt.Println(etHelp)
	case "grant":
		fmt.Println(grantHelp)
	case "revoke":
		fmt.Println(revokeHelp)
	case "install":
		fmt.Println(installHelp)
	case "completion":
		fmt.Println(completionHelp)
	case "node":
		if len(subArgs) > 0 {
			switch subArgs[0] {
			case "status", "s":
				fmt.Println(nodeStatusHelp)
				return
			case "speed", "max-size", "slow", "fast":
				fmt.Println(nodeSpeedHelp)
				return
			case "list", "ls":
				fmt.Println(nodeListHelp)
				return
			case "add":
				fmt.Println(nodeAddHelp)
				return
			case "rm", "del", "remove":
				fmt.Println(nodeRmHelp)
				return
			case "grant":
				fmt.Println(grantHelp)
				return
			case "revoke":
				fmt.Println(revokeHelp)
				return
			}
		}
		fmt.Println(nodeHelp)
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
		case "--":
			remainingArgs = append(remainingArgs, os.Args[i:]...)
			i = len(os.Args)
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
	case "git":
		if len(subArgs) == 0 {
			if showHelp {
				fmt.Println(gitHelp)
				os.Exit(0)
			}
			fmt.Println(gitHelp)
			return
		}
		gitSubCmd := subArgs[0]
		gitArgs := subArgs[1:]
		switch gitSubCmd {
		case "sync":
			handleGitSync(r, cfgMgr, gitArgs, showHelp)
		case "push":
			handlePush(r, cfgMgr, gitArgs, showHelp)
		case "pull":
			handlePull(r, cfgMgr, gitArgs, showHelp)
		case "compare":
			handleCompare(r, cfgMgr, gitArgs, showHelp)
		case "evac", "evacuate":
			handleEvac(r, cfgMgr, gitArgs, showHelp)
		case "restore":
			handleRestore(r, cfgMgr, gitArgs, showHelp)
		case "archive":
			handleArchive(r, cfgMgr, gitArgs, showHelp, false)
		case "bundle":
			handleArchive(r, cfgMgr, gitArgs, showHelp, true)
		case "unarchive", "unbundle":
			handleUnarchive(r, cfgMgr, gitArgs, showHelp)
		case "node":
			handleGitNode(r, cfgMgr, gitArgs, showHelp)
		default:
			if gitSubCmd == "-h" || gitSubCmd == "--help" || showHelp {
				fmt.Println(gitHelp)
				os.Exit(0)
			}
			fmt.Fprintf(os.Stderr, "Error: unknown git command %q\n\n%s\n", gitSubCmd, gitHelp)
			os.Exit(1)
		}
	case "config":
		handleConfig(cfgMgr, subArgs, showHelp)
	case "sync":
		handleGitSync(r, cfgMgr, subArgs, showHelp)
	case "push":
		handlePush(r, cfgMgr, subArgs, showHelp)
	case "pull":
		handlePull(r, cfgMgr, subArgs, showHelp)
	case "move", "mv":
		handleMove(r, cfgMgr, subArgs, showHelp)
	case "archive":
		handleArchive(r, cfgMgr, subArgs, showHelp, false)
	case "bundle":
		handleArchive(r, cfgMgr, subArgs, showHelp, true)
	case "unarchive", "unbundle":
		handleUnarchive(r, cfgMgr, subArgs, showHelp)
	case "session":
		handleSession(r, subArgs, showHelp)
	case "sessions", "ss":
		handleSessionShortcut(r, subArgs, showHelp)
	case "gallery", "g":
		handleGallery(r, subArgs, showHelp)
	case "shelf", "sh":
		handleShelf(cfgMgr, subArgs, showHelp)
	case "ssh":
		handleSSH(r, cfgMgr, subArgs, showHelp)
	case "et":
		handleET(r, cfgMgr, subArgs, showHelp)
	case "node":
		handleNode(r, cfgMgr, subArgs, showHelp)
	case "grant":
		handleGrant(r, cfgMgr, subArgs, showHelp)
	case "revoke":
		handleRevoke(r, cfgMgr, subArgs, showHelp)
	case "install":
		handleInstall(subArgs, showHelp)
	case "completion":
		handleCompletion(subArgs, showHelp)
	case "__complete":
		if len(subArgs) > 0 && subArgs[0] == "nodes" {
			handleCompleteNodes(cfgMgr)
			return
		}
	case "compare":
		fmt.Fprintf(os.Stderr, "Error: 'am compare' has moved to 'am git compare'.\n👉 Run: am git compare %s\n", strings.Join(subArgs, " "))
		os.Exit(1)
	case "untracked":
		hint := "am push -u <path> or am pull -u <path>"
		if len(subArgs) > 0 && (subArgs[0] == "push" || subArgs[0] == "pull") {
			action := subArgs[0]
			rest := strings.Join(subArgs[1:], " ")
			if rest != "" {
				hint = fmt.Sprintf("am %s %s -u <path>", action, rest)
			} else {
				hint = fmt.Sprintf("am %s -u <path>", action)
			}
		}
		fmt.Fprintf(os.Stderr, "Error: 'am untracked' has moved to 'am push -u' and 'am pull -u'.\n👉 Run: %s\n", hint)
		os.Exit(1)
	case "file":
		handleFile(r, cfgMgr, subArgs, showHelp)
	case "listauth":
		fmt.Fprintf(os.Stderr, "Error: 'am listauth' has moved to 'am node list -a' (or 'am node list --auth').\n👉 Run: am node list -a %s\n", strings.Join(subArgs, " "))
		os.Exit(1)
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown command %q\n\n%s\n", subCmd, rootHelp)
		os.Exit(1)
	}
}

func handleNode(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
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
	case "status", "s":
		handleNodeStatus(r, cfg, actionArgs, hasHelp)
		return
	case "speed", "max-size":
		handleNodeSpeed(cfg, actionArgs, hasHelp)
		return
	case "slow":
		handleNodeShortcutSpeed(cfg, actionArgs, "slow", hasHelp)
		return
	case "fast":
		handleNodeShortcutSpeed(cfg, actionArgs, "fast", hasHelp)
		return
	case "grant":
		handleGrant(r, cfg, actionArgs, hasHelp)
		return
	case "revoke":
		handleRevoke(r, cfg, actionArgs, hasHelp)
		return
	case "add":
		var initialMaxSize = config.DefaultFastMaxSize
		var positional []string

		for i := 0; i < len(actionArgs); i++ {
			arg := actionArgs[i]
			if arg == "-h" || arg == "--help" {
				hasHelp = true
			} else if arg == "--slow" {
				initialMaxSize = "slow"
			} else if arg == "--fast" {
				initialMaxSize = "fast"
			} else if arg == "-m" || arg == "--max-size" {
				if i+1 < len(actionArgs) {
					initialMaxSize = actionArgs[i+1]
					i++
				}
			} else if strings.HasPrefix(arg, "-m=") || strings.HasPrefix(arg, "--max-size=") {
				parts := strings.SplitN(arg, "=", 2)
				initialMaxSize = parts[1]
			} else if !strings.HasPrefix(arg, "-") {
				positional = append(positional, arg)
			}
		}

		if hasHelp {
			fmt.Println(nodeAddHelp)
			os.Exit(0)
		}
		if len(positional) < 1 {
			fmt.Fprintf(os.Stderr, "Error: missing required argument <node>\n\n%s\n", nodeAddHelp)
			os.Exit(1)
		}
		nodeName := positional[0]
		if err := cfg.AddNodeWithMaxSize(nodeName, initialMaxSize); err != nil {
			fmt.Fprintf(os.Stderr, "Error adding node: %v\n", err)
			os.Exit(1)
		}
		resolved, _ := config.ResolveSizePreset(initialMaxSize)
		profile := config.FormatSpeedProfile(resolved)
		fmt.Printf("✅ Registered node %s into managed inventory (limit: %s, %s).\n", ui.BoldCyan(nodeName), ui.Bold(resolved), profile)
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
		var hasAuthFlag bool
		var authArgs []string
		for _, a := range actionArgs {
			if a == "-a" || a == "--auth" {
				hasAuthFlag = true
			} else {
				authArgs = append(authArgs, a)
			}
		}
		if hasAuthFlag {
			handleListAuth(r, cfg, authArgs, hasHelp)
			return
		}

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
		fmt.Printf("%-18s %-12s %-22s %-25s\n", "NODE NAME", "MAX SIZE", "PROFILE", "REGISTERED AT")
		fmt.Println(strings.Repeat("-", 80))
		for _, n := range nodes {
			maxSize := n.GetMaxSize()
			profile := config.FormatSpeedProfile(maxSize)
			fmt.Printf("%-18s %-12s %-22s %-25s\n", n.Name, maxSize, profile, n.AddedAt)
		}
		fmt.Printf("\nTotal %d node(s) in managed inventory.\n", len(nodes))
	case "default":
		handleGitNode(r, cfg, append([]string{"default"}, args[1:]...), globalHelp)
	default:
		if action == "-h" || action == "--help" || hasHelp {
			fmt.Println(nodeHelp)
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "Error: unknown node action %q\n\n%s\n", action, nodeHelp)
		os.Exit(1)
	}
}

func handleNodeStatus(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	var sshCfg bool
	var remote bool
	var trash bool
	var jsonOutput bool
	var timeoutSec int
	var targetNode string
	hasHelp := globalHelp

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			hasHelp = true
		} else if arg == "--ssh" {
			sshCfg = true
		} else if arg == "-r" || arg == "--remote" {
			remote = true
		} else if arg == "-t" || arg == "--trash" {
			trash = true
		} else if arg == "--json" {
			jsonOutput = true
		} else if arg == "--timeout" {
			if i+1 < len(args) {
				timeoutSec, _ = strconv.Atoi(args[i+1])
				i++
			}
		} else if strings.HasPrefix(arg, "--timeout=") {
			parts := strings.SplitN(arg, "=", 2)
			timeoutSec, _ = strconv.Atoi(parts[1])
		} else if !strings.HasPrefix(arg, "-") {
			if targetNode == "" {
				targetNode = arg
			}
		}
	}

	if hasHelp {
		fmt.Println(nodeStatusHelp)
		os.Exit(0)
	}

	if targetNode == "" {
		fmt.Fprintf(os.Stderr, "Error: missing required argument <node>\n\n%s\n", nodeStatusHelp)
		os.Exit(1)
	}

	inspector := nodestatus.New(r, cfg)
	opts := nodestatus.Options{
		Node:       targetNode,
		SSH:        sshCfg,
		Remote:     remote,
		Trash:      trash,
		JSON:       jsonOutput,
		TimeoutSec: timeoutSec,
	}

	if err := inspector.Inspect(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleNodeSpeed(cfg *config.Manager, args []string, globalHelp bool) {
	hasHelp := globalHelp
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			hasHelp = true
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	if hasHelp {
		fmt.Println(nodeSpeedHelp)
		os.Exit(0)
	}

	if len(positional) == 0 {
		fmt.Fprintf(os.Stderr, "Error: missing required argument <node>\n\n%s\n", nodeSpeedHelp)
		os.Exit(1)
	}

	nodeName := positional[0]
	if err := nodestatus.ValidateNodeName(nodeName); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	// 查看模式
	if len(positional) == 1 {
		maxSize := cfg.GetNodeMaxSize(nodeName)
		profile := config.FormatSpeedProfile(maxSize)
		fmt.Printf("🎯 Node %s file limit: %s (%s)\n", ui.BoldCyan(nodeName), ui.Bold(maxSize), profile)
		return
	}

	// 设置模式
	val := positional[1]
	if err := cfg.SetNodeMaxSize(nodeName, val); err != nil {
		fmt.Fprintf(os.Stderr, "Error setting file limit: %v\n", err)
		os.Exit(1)
	}

	resolved, _ := config.ResolveSizePreset(val)
	profile := config.FormatSpeedProfile(resolved)
	fmt.Printf("✅ Set file limit for node %s to %s (%s).\n", ui.BoldCyan(nodeName), ui.Bold(resolved), profile)
}

func handleNodeShortcutSpeed(cfg *config.Manager, args []string, preset string, globalHelp bool) {
	hasHelp := globalHelp
	var nodes []string

	for _, arg := range args {
		if arg == "-h" || arg == "--help" {
			hasHelp = true
		} else if !strings.HasPrefix(arg, "-") {
			nodes = append(nodes, arg)
		}
	}

	if hasHelp {
		fmt.Println(nodeSpeedHelp)
		os.Exit(0)
	}

	if len(nodes) == 0 {
		fmt.Fprintf(os.Stderr, "Error: missing target node(s) for 'am node %s'\n\nUsage: am node %s <node...>\n", preset, preset)
		os.Exit(1)
	}

	resolved, _ := config.ResolveSizePreset(preset)
	profile := config.FormatSpeedProfile(resolved)

	for _, nodeName := range nodes {
		if err := nodestatus.ValidateNodeName(nodeName); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			continue
		}
		if err := cfg.SetNodeMaxSize(nodeName, preset); err != nil {
			fmt.Fprintf(os.Stderr, "Error setting node %s: %v\n", nodeName, err)
			continue
		}
		fmt.Printf("✅ Set node %s file limit to %s (%s).\n", ui.BoldCyan(nodeName), ui.Bold(resolved), profile)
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
		} else if arg == "--all" || arg == "-a" {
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
	if !ws.IsGitRepo {
		fmt.Fprintf(os.Stderr, "Error: current workspace %q is not a Git repository.\n👉 Run 'am pull [node]' to clone from remote counterpart first.\n", ws.RepoRoot)
		os.Exit(1)
	}

	var target string
	if len(positional) > 0 {
		target = positional[0]
	} else if !allNodes {
		defaultNode, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
		if defaultNode != "" {
			target = defaultNode
		} else {
			wsNodes, _ := cfg.GetWorkspaceNodes(ws.RelPath)
			if len(wsNodes) > 0 {
				var colored []string
				for _, n := range wsNodes {
					colored = append(colored, ui.BoldCyan(n))
				}
				fmt.Fprintf(os.Stderr, "Error: no default node configured for this workspace.\n\nAssociated nodes: %s\n\n👉 Run 'am git node default <node>' to set default node, or run 'am git compare -a' to compare all.\n", strings.Join(colored, ", "))
				os.Exit(1)
			}
			fmt.Fprintf(os.Stderr, "Error: %s\n", formatMissingNodeError(cfg, "git compare"))
			os.Exit(1)
		}
	}

	cmp := compare.New(r, ws, cfg)
	if err := cmp.Compare(target, jsonOutput); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleEvac(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	var force bool
	var dryRun bool
	var positional []string
	hasHelp := globalHelp

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			hasHelp = true
		} else if arg == "-f" || arg == "--force" {
			force = true
		} else if arg == "--dry-run" {
			dryRun = true
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	if hasHelp {
		fmt.Println(gitEvacHelp)
		os.Exit(0)
	}

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	if !ws.IsGitRepo {
		fmt.Fprintf(os.Stderr, "Error: current workspace %q is not a Git repository.\n👉 Run 'am pull [node]' to clone from remote counterpart first.\n", ws.RepoRoot)
		os.Exit(1)
	}

	var targetNode string
	if len(positional) > 0 {
		targetNode = positional[0]
	}

	mgr := evac.New(r, ws, cfg)
	opts := evac.EvacOptions{
		Node:   targetNode,
		Force:  force,
		DryRun: dryRun,
	}

	if err := mgr.Evacuate(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleRestore(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	var fromBackup string
	var force bool
	var dryRun bool
	var listOnly bool
	var positional []string
	hasHelp := globalHelp

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			hasHelp = true
		} else if arg == "-f" || arg == "--force" {
			force = true
		} else if arg == "-l" || arg == "--list" {
			listOnly = true
		} else if arg == "--dry-run" {
			dryRun = true
		} else if arg == "--from" {
			if i+1 < len(args) {
				fromBackup = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "--from=") {
			parts := strings.SplitN(arg, "=", 2)
			fromBackup = parts[1]
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	if hasHelp {
		fmt.Println(gitRestoreHelp)
		os.Exit(0)
	}

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	if !ws.IsGitRepo {
		fmt.Fprintf(os.Stderr, "Error: current workspace %q is not a Git repository.\n👉 Run 'am pull [node]' to clone from remote counterpart first.\n", ws.RepoRoot)
		os.Exit(1)
	}

	var targetNode string
	if len(positional) > 0 {
		targetNode = positional[0]
	}

	mgr := evac.New(r, ws, cfg)
	opts := evac.RestoreOptions{
		Node:     targetNode,
		From:     fromBackup,
		Force:    force,
		DryRun:   dryRun,
		ListOnly: listOnly,
	}

	if err := mgr.Restore(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleArchive(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool, backupOnly bool) {
	var force bool
	var ignoreChecks bool
	var purge bool
	var withIgnored bool
	var dryRun bool
	var removeDir bool
	var tuiMode bool

	helpText := gitArchiveHelp
	cmdLabel := "am git archive"
	if backupOnly {
		helpText = gitBundleHelp
		cmdLabel = "am git bundle"
	}

	for _, arg := range args {
		switch arg {
		case "-h", "--help":
			fmt.Println(helpText)
			os.Exit(0)
		case "tui", "ui", "--tui", "--ui", "--interactive":
			tuiMode = true
		case "-f", "--force", "-y", "--yes":
			force = true
		case "--ignore-checks":
			ignoreChecks = true
		case "--purge", "--permanent":
			purge = true
		case "--with-ignored", "-i":
			withIgnored = true
		case "--dry-run":
			dryRun = true
		case "-d", "--remove-dir", "--rmdir":
			removeDir = true
		default:
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(os.Stderr, "Error: unknown flag %q for '%s'\n\n%s\n", arg, cmdLabel, helpText)
				os.Exit(1)
			}
			fmt.Fprintf(os.Stderr, "Error: unknown subcommand %q for '%s'\n\n%s\n", arg, cmdLabel, helpText)
			os.Exit(1)
		}
	}

	if globalHelp {
		fmt.Println(helpText)
		os.Exit(0)
	}

	if tuiMode {
		ws, _ := workspace.DetectContext()
		mgr := archive.New(r, ws, cfg)
		if err := mgr.RunArchiveTUI(); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	if !ws.IsGitRepo {
		fmt.Fprintf(os.Stderr, "Error: current directory %q is not a Git repository.\n", ws.RepoRoot)
		os.Exit(1)
	}

	mgr := archive.New(r, ws, cfg)
	opts := archive.ArchiveOptions{
		BackupOnly:   backupOnly,
		Force:        force,
		IgnoreChecks: ignoreChecks,
		Purge:        purge,
		WithIgnored:  withIgnored,
		DryRun:       dryRun,
		RemoveDir:    removeDir,
	}

	if err := mgr.Archive(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleUnarchive(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	var fromTS string
	var listOnly bool
	var deleteBundle bool
	var force bool
	var dryRun bool
	var tuiMode bool
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" || globalHelp {
			fmt.Println(gitUnarchiveHelp)
			os.Exit(0)
		} else if arg == "--tui" || arg == "--ui" || arg == "--interactive" {
			tuiMode = true
		} else if arg == "-l" || arg == "--list" {
			listOnly = true
		} else if arg == "--delete-bundle" {
			deleteBundle = true
		} else if arg == "-f" || arg == "--force" {
			force = true
		} else if arg == "--dry-run" {
			dryRun = true
		} else if arg == "--from" {
			if i+1 < len(args) {
				fromTS = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "--from=") {
			fromTS = strings.SplitN(arg, "=", 2)[1]
		} else if strings.HasPrefix(arg, "-") {
			fmt.Fprintf(os.Stderr, "Error: unknown flag %q for 'am git unarchive'\n\n%s\n", arg, gitUnarchiveHelp)
			os.Exit(1)
		} else {
			positional = append(positional, arg)
		}
	}

	var targetRelPath string
	if len(positional) > 0 {
		targetRelPath = positional[0]
	}

	ws, _ := workspace.DetectContext()

	mgr := archive.New(r, ws, cfg)
	if tuiMode {
		if err := mgr.RunArchiveTUI(); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		return
	}
	opts := archive.UnarchiveOptions{
		TargetRelPath: targetRelPath,
		From:          fromTS,
		ListOnly:      listOnly,
		DeleteBundle:  deleteBundle,
		Force:         force,
		DryRun:        dryRun,
	}

	if err := mgr.Unarchive(opts); err != nil {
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
		} else if arg == "--all" || arg == "-a" {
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
	if !ws.IsGitRepo {
		fmt.Fprintf(os.Stderr, "Error: current workspace %q is not a Git repository.\n👉 Run 'am pull [node]' to clone from remote counterpart first.\n", ws.RepoRoot)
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

func handleGitNode(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	handleWorkspaceNode(r, cfg, args, globalHelp, "git")
}

func handleWorkspaceNode(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool, namespace string) {
	nodeError := func(format string, values ...any) {
		fmt.Fprintf(os.Stderr, strings.ReplaceAll(format, "am git", "am "+namespace), values...)
	}

	ws, wsErr := workspace.DetectContext()
	if wsErr != nil {
		nodeError("Error: 'am git node' operates on a workspace under ~/Works/.\n%v\n", wsErr)
		os.Exit(1)
	}

	if len(args) == 0 {
		fmt.Println(strings.ReplaceAll(gitNodeHelp, "am git", "am "+namespace))
		fmt.Println()
		printWorkspaceNodesFor(cfg, ws.RelPath, namespace)
		return
	}

	subCmd := args[0]
	subArgs := args[1:]

	if subCmd == "-h" || subCmd == "--help" || globalHelp {
		fmt.Println(strings.ReplaceAll(gitNodeHelp, "am git", "am "+namespace))
		fmt.Println()
		printWorkspaceNodesFor(cfg, ws.RelPath, namespace)
		return
	}

	hasHelp := false
	for _, a := range subArgs {
		if a == "-h" || a == "--help" {
			hasHelp = true
			break
		}
	}

	switch subCmd {
	case "default":
		if hasHelp || subCmd == "-h" || subCmd == "--help" {
			fmt.Println(strings.ReplaceAll(gitNodeDefaultHelp, "am git", "am "+namespace))
			os.Exit(0)
		}

		if len(subArgs) == 0 {
			def, err := cfg.GetWorkspaceDefaultNode(ws.RelPath)
			if err != nil {
				nodeError("Error loading configuration: %v\n", err)
				os.Exit(1)
			}
			nodes, _ := cfg.GetWorkspaceNodes(ws.RelPath)

			if def == "" {
				fmt.Println("ℹ️  No default node configured for this workspace.")
				if len(nodes) > 0 {
					var colored []string
					for _, n := range nodes {
						colored = append(colored, ui.BoldCyan(n))
					}
					fmt.Printf("Associated nodes: %s\n\n", strings.Join(colored, ", "))
				}
				fmt.Printf("👉 Use 'am %s node default <node>' to set one.\n", namespace)
			} else {
				fmt.Printf("🎯 Default node: %s\n", ui.BoldCyan(def))
				if len(nodes) > 0 {
					fmt.Println("\n📋 Associated nodes:")
					for _, n := range nodes {
						if n == def {
							fmt.Printf("  * %s (default)\n", ui.BoldCyan(n))
						} else {
							fmt.Printf("    %s\n", n)
						}
					}
				}
			}
			return
		}

		target := subArgs[0]
		if target == "--clear" || target == "--unset" || target == "clear" || target == "unset" {
			if err := cfg.ClearWorkspaceDefaultNode(ws.RelPath); err != nil {
				nodeError("Error clearing default node for workspace: %v\n", err)
				os.Exit(1)
			}
			fmt.Printf("✅ Cleared default node for workspace '%s'.\n", ws.RelPath)
			return
		}

		// 检查 target 是否在全局托管清单中，若不存在则拦截提示
		managedNodes, _ := cfg.LoadNodes()
		isRegistered := false
		for _, n := range managedNodes {
			if n.Name == target {
				isRegistered = true
				break
			}
		}
		if !isRegistered {
			var avail []string
			for _, n := range managedNodes {
				avail = append(avail, ui.BoldCyan(n.Name))
			}
			errMsg := fmt.Sprintf("Error: node %q is not registered in the managed nodes inventory (~/.config/agents-management/nodes.json).", target)
			if len(avail) > 0 {
				errMsg += fmt.Sprintf("\nRegistered nodes: %s", strings.Join(avail, ", "))
			}
			errMsg += fmt.Sprintf("\n👉 Run 'am node add %s' first to register it globally, then set as default.", target)
			fmt.Fprintln(os.Stderr, errMsg)
			os.Exit(1)
		}

		if err := cfg.SetWorkspaceDefaultNode(ws.RelPath, target); err != nil {
			nodeError("Error saving workspace default node: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("✅ Set default node for workspace '%s' to %s (and added to associated nodes).\n", ws.RelPath, ui.BoldCyan(target))

	case "add":
		if hasHelp || subCmd == "-h" || subCmd == "--help" {
			fmt.Println(strings.ReplaceAll(gitNodeAddHelp, "am git", "am "+namespace))
			os.Exit(0)
		}

		if len(subArgs) == 0 {
			nodeError("Error: missing node argument.\n\n%s\n", gitNodeAddHelp)
			os.Exit(1)
		}

		managedNodes, _ := cfg.LoadNodes()
		for _, target := range subArgs {
			isRegistered := false
			for _, n := range managedNodes {
				if n.Name == target {
					isRegistered = true
					break
				}
			}
			if !isRegistered {
				var avail []string
				for _, n := range managedNodes {
					avail = append(avail, ui.BoldCyan(n.Name))
				}
				errMsg := fmt.Sprintf("Error: node %q is not registered in the managed nodes inventory (~/.config/agents-management/nodes.json).", target)
				if len(avail) > 0 {
					errMsg += fmt.Sprintf("\nRegistered nodes: %s", strings.Join(avail, ", "))
				}
				errMsg += fmt.Sprintf("\n👉 Run 'am node add %s' first to register it globally, then associate it.", target)
				fmt.Fprintln(os.Stderr, errMsg)
				os.Exit(1)
			}

			if err := cfg.AddWorkspaceNode(ws.RelPath, target); err != nil {
				nodeError("Error adding node %q to workspace: %v\n", target, err)
				os.Exit(1)
			}
			fmt.Printf("✅ Associated node %s with workspace '%s'.\n", ui.BoldCyan(target), ws.RelPath)
		}

	case "rm", "remove":
		if hasHelp || subCmd == "-h" || subCmd == "--help" {
			fmt.Println(strings.ReplaceAll(gitNodeRemoveHelp, "am git", "am "+namespace))
			os.Exit(0)
		}

		if len(subArgs) == 0 {
			nodeError("Error: missing node argument.\n\n%s\n", gitNodeRemoveHelp)
			os.Exit(1)
		}

		for _, target := range subArgs {
			if err := cfg.RemoveWorkspaceNode(ws.RelPath, target); err != nil {
				nodeError("Error removing node %q from workspace: %v\n", target, err)
				os.Exit(1)
			}
			fmt.Printf("✅ Removed node association %s from workspace '%s'.\n", ui.BoldCyan(target), ws.RelPath)
		}

	case "list", "ls":
		if hasHelp {
			fmt.Println(strings.ReplaceAll(gitNodeHelp, "am git", "am "+namespace))
			os.Exit(0)
		}
		printWorkspaceNodesFor(cfg, ws.RelPath, namespace)

	case "status", "s":
		if hasHelp {
			fmt.Println(nodeStatusHelp)
			os.Exit(0)
		}
		hasPositional := false
		for _, a := range subArgs {
			if !strings.HasPrefix(a, "-") {
				hasPositional = true
				break
			}
		}
		if !hasPositional {
			def, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
			if def == "" {
				nodeError("Error: no default node configured for workspace '%s'.\n👉 Specify a node or set default: am git node default <node>\n", ws.RelPath)
				os.Exit(1)
			}
			subArgs = append(subArgs, def)
		}
		handleNodeStatus(r, cfg, subArgs, false)

	case "slow", "fast":
		if hasHelp {
			fmt.Println(nodeSpeedHelp)
			os.Exit(0)
		}
		hasPositional := false
		for _, a := range subArgs {
			if !strings.HasPrefix(a, "-") {
				hasPositional = true
				break
			}
		}
		if !hasPositional {
			def, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
			if def == "" {
				nodeError("Error: no default node configured for workspace '%s'.\n👉 Specify target node(s) or set default: am git node default <node>\n", ws.RelPath)
				os.Exit(1)
			}
			subArgs = append(subArgs, def)
		}
		handleNodeShortcutSpeed(cfg, subArgs, subCmd, false)

	case "speed", "max-size":
		if hasHelp {
			fmt.Println(nodeSpeedHelp)
			os.Exit(0)
		}
		var positional []string
		for _, a := range subArgs {
			if !strings.HasPrefix(a, "-") {
				positional = append(positional, a)
			}
		}
		if len(positional) == 0 {
			def, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
			if def == "" {
				nodeError("Error: no default node configured for workspace '%s'.\n👉 Specify <node> or set default: am git node default <node>\n", ws.RelPath)
				os.Exit(1)
			}
			handleNodeSpeed(cfg, []string{def}, false)
		} else if len(positional) == 1 {
			val := positional[0]
			managedNodes, _ := cfg.LoadNodes()
			isNodeName := false
			for _, n := range managedNodes {
				if n.Name == val {
					isNodeName = true
					break
				}
			}
			if !isNodeName {
				if _, err := config.ResolveSizePreset(val); err == nil {
					def, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
					if def == "" {
						nodeError("Error: no default node configured for workspace '%s'.\n👉 Specify <node> <limit> or set default: am git node default <node>\n", ws.RelPath)
						os.Exit(1)
					}
					handleNodeSpeed(cfg, []string{def, val}, false)
					return
				}
			}
			handleNodeSpeed(cfg, subArgs, false)
		} else {
			handleNodeSpeed(cfg, subArgs, false)
		}

	case "grant":
		if hasHelp {
			fmt.Println(grantHelp)
			os.Exit(0)
		}
		var positional []string
		var flags []string
		for _, a := range subArgs {
			if !strings.HasPrefix(a, "-") {
				positional = append(positional, a)
			} else {
				flags = append(flags, a)
			}
		}
		if len(positional) == 0 {
			fmt.Println(grantHelp)
			os.Exit(0)
		} else if len(positional) == 1 {
			def, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
			if def == "" {
				nodeError("Error: no default node configured for workspace '%s'.\n👉 Please specify both <from-node> and <to-node>\n", ws.RelPath)
				os.Exit(1)
			}
			grantArgs := append([]string{def, positional[0]}, flags...)
			handleGrant(r, cfg, grantArgs, false)
		} else {
			handleGrant(r, cfg, subArgs, false)
		}

	case "revoke":
		if hasHelp {
			fmt.Println(revokeHelp)
			os.Exit(0)
		}
		var positional []string
		var flags []string
		for _, a := range subArgs {
			if !strings.HasPrefix(a, "-") {
				positional = append(positional, a)
			} else {
				flags = append(flags, a)
			}
		}
		if len(positional) == 0 {
			fmt.Println(revokeHelp)
			os.Exit(0)
		} else if len(positional) == 1 {
			def, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
			if def == "" {
				nodeError("Error: no default node configured for workspace '%s'.\n👉 Please specify both <from-node> and <to-node>\n", ws.RelPath)
				os.Exit(1)
			}
			revokeArgs := append([]string{def, positional[0]}, flags...)
			handleRevoke(r, cfg, revokeArgs, false)
		} else {
			handleRevoke(r, cfg, subArgs, false)
		}

	default:
		if hasHelp || subCmd == "-h" || subCmd == "--help" {
			fmt.Println(strings.ReplaceAll(gitNodeHelp, "am git", "am "+namespace))
			os.Exit(0)
		}
		nodeError("Error: unknown git node subcommand %q\n\n%s\n", subCmd, gitNodeHelp)
		os.Exit(1)
	}
}

func printWorkspaceNodes(cfg *config.Manager, relPath string) {
	printWorkspaceNodesFor(cfg, relPath, "git")
}

func printWorkspaceNodesFor(cfg *config.Manager, relPath, namespace string) {
	def, _ := cfg.GetWorkspaceDefaultNode(relPath)
	nodes, _ := cfg.GetWorkspaceNodes(relPath)

	if len(nodes) == 0 {
		fmt.Printf("ℹ️  No associated counterpart nodes configured for workspace '%s'.\n", relPath)
		fmt.Printf("👉 Use 'am %s node default <node>' to set default node, or 'am %s node add <node>' to associate nodes.\n", namespace, namespace)
		return
	}

	fmt.Printf("📋 Associated Counterpart Nodes for workspace '%s':\n\n", relPath)
	for _, n := range nodes {
		if n == def {
			fmt.Printf("  * %s (default)\n", ui.BoldCyan(n))
		} else {
			fmt.Printf("    %s\n", n)
		}
	}
	if namespace == "git" {
		fmt.Println("\n💡 Tip: Run 'am status -a' or 'am git compare -a' to inspect all associated nodes.")
	}
}

func handleSession(r *runner.Runner, args []string, globalHelp bool) {
	if globalHelp || len(args) == 0 {
		fmt.Println(sessionHelp)
		return
	}

	subCmd := args[0]
	subArgs := args[1:]

	if subCmd == "-h" || subCmd == "--help" {
		fmt.Println(sessionHelp)
		return
	}

	switch subCmd {
	case "list", "ls":
		executeSessionList(r, subArgs, false)
	case "grep":
		executeSessionGrep(r, subArgs, false)
	case "fuzzy":
		executeSessionFuzzy(r, subArgs, false)
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown session subcommand %q\n\n%s\n", subCmd, sessionHelp)
		os.Exit(1)
	}
}

func handleSessionShortcut(r *runner.Runner, args []string, globalHelp bool) {
	if globalHelp {
		fmt.Println(sessionHelp)
		return
	}

	if len(args) == 0 {
		executeSessionList(r, nil, false)
		return
	}

	subCmd := args[0]
	if subCmd == "-h" || subCmd == "--help" {
		fmt.Println(sessionHelp)
		return
	}

	switch subCmd {
	case "list", "ls":
		executeSessionList(r, args[1:], false)
	case "grep":
		executeSessionGrep(r, args[1:], false)
	case "fuzzy":
		executeSessionFuzzy(r, args[1:], false)
	default:
		// am ss [cmd] / am sessions [cmd]: 若不是已知子命令，作为 am session list 的参数透明透传
		// 例如 am ss --all, am ss -q keyword, am ss /path/to/project
		executeSessionList(r, args, false)
	}
}

func executeSessionList(r *runner.Runner, args []string, globalHelp bool) {
	var allDirs bool
	var jsonOutput bool
	var interactive bool
	var productFilter string
	var queryKeyword string
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" || globalHelp {
			fmt.Println(sessionHelp)
			os.Exit(0)
		} else if arg == "--all" {
			allDirs = true
		} else if arg == "--json" {
			jsonOutput = true
		} else if arg == "--interactive" || arg == "--tui" || arg == "--ui" {
			interactive = true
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
		TargetDir:   targetDir,
		AllDirs:     allDirs,
		Product:     productFilter,
		Query:       queryKeyword,
		JSON:        jsonOutput,
		Interactive: interactive,
	}

	if err := mgr.List(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func executeSessionGrep(r *runner.Runner, args []string, globalHelp bool) {
	var allDirs bool
	var jsonOutput bool
	var listOnly bool
	var caseSensitive bool
	var interactive bool
	var productFilter string
	var maxCount int
	var contextLen int = 60
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" || globalHelp {
			fmt.Println(sessionGrepHelp)
			os.Exit(0)
		} else if arg == "--all" || arg == "-a" {
			allDirs = true
		} else if arg == "--json" {
			jsonOutput = true
		} else if arg == "--interactive" || arg == "--tui" || arg == "--ui" {
			interactive = true
		} else if arg == "-l" || arg == "--files-with-matches" {
			listOnly = true
		} else if arg == "-s" || arg == "--case-sensitive" {
			caseSensitive = true
		} else if arg == "-i" || arg == "--ignore-case" {
			caseSensitive = false
		} else if arg == "-m" || arg == "--max-count" {
			if i+1 < len(args) {
				if n, err := strconv.Atoi(args[i+1]); err == nil && n > 0 {
					maxCount = n
				}
				i++
			}
		} else if strings.HasPrefix(arg, "--max-count=") {
			parts := strings.SplitN(arg, "=", 2)
			if n, err := strconv.Atoi(parts[1]); err == nil && n > 0 {
				maxCount = n
			}
		} else if arg == "-C" || arg == "--context" {
			if i+1 < len(args) {
				if n, err := strconv.Atoi(args[i+1]); err == nil && n > 0 {
					contextLen = n
				}
				i++
			}
		} else if strings.HasPrefix(arg, "--context=") {
			parts := strings.SplitN(arg, "=", 2)
			if n, err := strconv.Atoi(parts[1]); err == nil && n > 0 {
				contextLen = n
			}
		} else if arg == "--agent" || arg == "--product" {
			if i+1 < len(args) {
				productFilter = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "--agent=") || strings.HasPrefix(arg, "--product=") {
			parts := strings.SplitN(arg, "=", 2)
			productFilter = parts[1]
		} else if !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
		}
	}

	if len(positional) == 0 {
		fmt.Fprintf(os.Stderr, "Error: missing search keyword.\n\n%s\n", sessionGrepHelp)
		os.Exit(1)
	}

	keyword := positional[0]
	var targetDir string
	if len(positional) > 1 {
		targetDir = positional[1]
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
	opts := session.GrepOptions{
		Keyword:       keyword,
		TargetDir:     targetDir,
		AllDirs:       allDirs,
		Product:       productFilter,
		CaseSensitive: caseSensitive,
		MaxCount:      maxCount,
		ContextLen:    contextLen,
		ListOnly:      listOnly,
		JSON:          jsonOutput,
		Interactive:   interactive,
	}

	if err := mgr.Grep(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func executeSessionFuzzy(r *runner.Runner, args []string, globalHelp bool) {
	if globalHelp {
		fmt.Println(sessionFuzzyHelp)
		return
	}

	var allDirs bool
	var listOnly bool
	var jsonOutput bool
	var interactive bool
	var productFilter string
	maxCount := 0
	contextLen := 60
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			fmt.Println(sessionFuzzyHelp)
			return
		case "-a", "--all":
			allDirs = true
		case "-l", "--files-with-matches":
			listOnly = true
		case "--json":
			jsonOutput = true
		case "--interactive", "--tui", "--ui":
			interactive = true
		case "-m", "--max-count":
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "Error: %s requires a number\n", arg)
				os.Exit(1)
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n <= 0 {
				fmt.Fprintf(os.Stderr, "Error: invalid max-count %q\n", args[i])
				os.Exit(1)
			}
			maxCount = n
		case "-C", "--context":
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "Error: %s requires a number\n", arg)
				os.Exit(1)
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n <= 0 {
				fmt.Fprintf(os.Stderr, "Error: invalid context length %q\n", args[i])
				os.Exit(1)
			}
			contextLen = n
		case "--agent", "--product":
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "Error: %s requires an agent name\n", arg)
				os.Exit(1)
			}
			i++
			productFilter = args[i]
		default:
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(os.Stderr, "Error: unknown option %q for 'am session fuzzy'\n\n%s\n", arg, sessionFuzzyHelp)
				os.Exit(1)
			}
			positional = append(positional, arg)
		}
	}

	if len(positional) == 0 {
		fmt.Fprintf(os.Stderr, "Error: missing search query.\n\n%s\n", sessionFuzzyHelp)
		os.Exit(1)
	}

	query := positional[0]
	var targetDir string
	if len(positional) > 1 {
		targetDir = positional[1]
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
	opts := session.FuzzyOptions{
		Query:       query,
		TargetDir:   targetDir,
		AllDirs:     allDirs,
		Product:     productFilter,
		MaxCount:    maxCount,
		ContextLen:  contextLen,
		ListOnly:    listOnly,
		JSON:        jsonOutput,
		Interactive: interactive,
	}

	if err := mgr.Fuzzy(opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleConfig(cfgMgr *config.Manager, args []string, globalHelp bool) {
	if globalHelp {
		fmt.Println(configHelp)
		return
	}

	for _, a := range args {
		if a == "-h" || a == "--help" {
			fmt.Println(configHelp)
			return
		}
	}

	if len(args) == 0 || args[0] == "list" {
		items, err := cfgMgr.ListConfig()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("Global configuration (~/.config/agents-management/settings.json):")
		for _, it := range items {
			val := it.Value
			if val == "" {
				val = "(unset)"
			}
			tag := "(set)"
			if it.IsDefault {
				tag = "(default)"
			}
			fmt.Printf("  %-18s %-28s %s\n", it.Key, val, ui.Dim(tag))
		}
		return
	}

	switch args[0] {
	case "get":
		if len(args) < 2 {
			fmt.Fprintf(os.Stderr, "Error: 'am config get' requires <key>\n\n%s\n", configHelp)
			os.Exit(1)
		}
		val, _, err := cfgMgr.GetConfigValue(args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(val)
	case "set":
		if len(args) < 3 {
			fmt.Fprintf(os.Stderr, "Error: 'am config set' requires <key> <value>\n\n%s\n", configHelp)
			os.Exit(1)
		}
		if err := cfgMgr.SetConfigValue(args[1], args[2]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("✅ Set %s = %s\n", args[1], args[2])
	case "unset":
		if len(args) < 2 {
			fmt.Fprintf(os.Stderr, "Error: 'am config unset' requires <key>\n\n%s\n", configHelp)
			os.Exit(1)
		}
		if err := cfgMgr.UnsetConfigValue(args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("✅ Unset %s (reverted to default)\n", args[1])
	default:
		if len(args) == 1 {
			val, _, err := cfgMgr.GetConfigValue(args[0])
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			fmt.Println(val)
			return
		}
		if len(args) == 2 {
			if err := cfgMgr.SetConfigValue(args[0], args[1]); err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			fmt.Printf("✅ Set %s = %s\n", args[0], args[1])
			return
		}
		fmt.Fprintf(os.Stderr, "Error: too many arguments for 'am config'\n\n%s\n", configHelp)
		os.Exit(1)
	}
}

func shelfSubcommandHelp(subCmd string) string {
	switch subCmd {
	case "scan":
		return `Usage: am shelf scan [options]

Discover md/pdf/html/site deliverables in the current workspace.

Options:
  --json    Output results in JSON format
  -h, --help
            Show this help message`
	case "add":
		return `Usage: am shelf add <source> [options]

Add a file (md/pdf/html) or site directory onto ~/OneDrive/shelf.

Arguments:
  <source>              Path to file or directory to shelve (required)

Options:
  -n, --name <name>     Custom shelf name (no slashes allowed)
  --whole-dir           Pack HTML file's entire parent directory into site zip
  -f, --force           Overwrite existing target on shelf
  -h, --help            Show this help message

Examples:
  am sh add README.md
  am sh add dist/ --name my-slides
  am sh add index.html --whole-dir`
	case "update":
		return `Usage: am shelf update [name] [options]

Re-copy/re-pack shelved items whose local source hash changed.

Arguments:
  [name]                Specific shelved item name (optional)

Options:
  -a, --all             Update across all workspaces
  -f, --force           Force re-pack even if hash unchanged
  -h, --help            Show this help message`
	case "remove", "rm":
		return `Usage: am shelf remove <name> [options]
       am shelf rm <name> [options]

Remove an item from the shelf and shelf.json.

Arguments:
  <name>                Shelved item name (required)

Options:
  --keep-file           Unregister from shelf.json without deleting shelf file
  -h, --help            Show this help message`
	case "rename", "mv", "move":
		return `Usage: am shelf rename <old_name> <new_name>
       am shelf mv <old_name> <new_name>

Rename a shelved item without touching local source files.`
	case "list", "ls":
		return `Usage: am shelf list [options]
       am shelf ls [options]

List shelved items.

Options:
  -a, --all             List items across all workspaces
  --json                Output results in JSON format
  -h, --help            Show this help message`
	case "tui", "ui":
		return `Usage: am shelf tui [options]
       am shelf ui [options]

Launch interactive TUI browser & manager for shelved items.

Options:
  -a, --all             Include items from all workspaces
  -h, --help            Show this help message`
	default:
		return shelfHelp
	}
}

func handleShelf(cfg *config.Manager, args []string, globalHelp bool) {
	if len(args) == 0 {
		fmt.Println(shelfHelp)
		return
	}

	subCmd := args[0]
	subArgs := args[1:]
	if subCmd == "-h" || subCmd == "--help" {
		fmt.Println(shelfHelp)
		return
	}
	if globalHelp {
		fmt.Println(shelfSubcommandHelp(subCmd))
		return
	}

	for _, a := range subArgs {
		if a == "-h" || a == "--help" {
			fmt.Println(shelfSubcommandHelp(subCmd))
			return
		}
	}

	ws, wsErr := workspace.DetectContext()
	if wsErr != nil {
		ws = nil
	}
	mgr, err := shelf.New(cfg, ws)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	switch subCmd {
	case "scan":
		jsonOut := false
		for _, a := range subArgs {
			if a == "--json" {
				jsonOut = true
			}
		}
		cands, sErr := mgr.Scan()
		if sErr != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", sErr)
			os.Exit(1)
		}
		if jsonOut {
			data, _ := json.MarshalIndent(cands, "", "  ")
			fmt.Println(string(data))
			return
		}
		if len(cands) == 0 {
			fmt.Println("ℹ️  No deliverable candidates (md, pdf, html, dist) found in current workspace.")
			return
		}
		fmt.Printf("🔍 Found %d deliverable candidate(s) in %s:\n", len(cands), ws.RelPath)
		for _, c := range cands {
			statusTag := ui.Dim("[not shelved]")
			switch c.Status {
			case shelf.StatusUpToDate:
				statusTag = ui.Green("[synced: " + c.ShelfRelPath + "]")
			case shelf.StatusOutdated:
				statusTag = ui.Yellow("[outdated: " + c.ShelfRelPath + "]")
			}
			fmt.Printf("  [%-4s] %-36s %s (default: %s)\n", c.Type, c.SourceRelPath, statusTag, c.SuggestedName)
		}

	case "add":
		var customName string
		var wholeDir, force bool
		var positional []string
		for i := 0; i < len(subArgs); i++ {
			a := subArgs[i]
			switch a {
			case "--name", "-n", "--as":
				if i+1 >= len(subArgs) {
					fmt.Fprintf(os.Stderr, "Error: %s requires a name\n", a)
					os.Exit(1)
				}
				i++
				customName = subArgs[i]
			case "--whole-dir":
				wholeDir = true
			case "-f", "--force":
				force = true
			default:
				if strings.HasPrefix(a, "-") {
					fmt.Fprintf(os.Stderr, "Error: unknown option %q for 'am shelf add'\n", a)
					os.Exit(1)
				}
				positional = append(positional, a)
			}
		}
		if len(positional) == 0 {
			fmt.Fprintf(os.Stderr, "Error: 'am shelf add' requires <source>\n\n%s\n", shelfSubcommandHelp("add"))
			os.Exit(1)
		}
		item, addErr := mgr.Add(shelf.AddOptions{
			Source:   positional[0],
			Name:     customName,
			WholeDir: wholeDir,
			Force:    force,
		})
		if addErr != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", addErr)
			os.Exit(1)
		}
		fmt.Printf("✅ Shelved %s -> %s (%s)\n", item.SourceRelPath, ui.Green(item.ShelfRelPath), filepath.Join(mgr.ShelfRoot, filepath.FromSlash(item.ShelfRelPath)))

	case "update":
		var targetName string
		var allRepos, force bool
		for _, a := range subArgs {
			switch a {
			case "-a", "--all":
				allRepos = true
			case "-f", "--force":
				force = true
			default:
				if strings.HasPrefix(a, "-") {
					fmt.Fprintf(os.Stderr, "Error: unknown option %q for 'am shelf update'\n", a)
					os.Exit(1)
				}
				targetName = a
			}
		}
		results, uErr := mgr.Update(shelf.UpdateOptions{
			Name:  targetName,
			All:   allRepos,
			Force: force,
		})
		if uErr != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", uErr)
			os.Exit(1)
		}
		if len(results) == 0 {
			fmt.Println("ℹ️  No matching shelved items to update.")
			return
		}
		for _, r := range results {
			switch r.Action {
			case "updated":
				fmt.Printf("🔄 Updated %s (%s)\n", ui.Green(r.Item.ShelfRelPath), r.Item.SourceRelPath)
			case "unchanged":
				fmt.Printf("✓  Unchanged %s\n", ui.Dim(r.Item.ShelfRelPath))
			case "missing_source":
				fmt.Printf("⚠️  Missing source for %s (%s/%s)\n", r.Item.ShelfRelPath, r.Item.RepoRelPath, r.Item.SourceRelPath)
			}
		}

	case "remove", "rm":
		var keepFile bool
		var positional []string
		for _, a := range subArgs {
			switch a {
			case "--keep-file":
				keepFile = true
			default:
				if strings.HasPrefix(a, "-") {
					fmt.Fprintf(os.Stderr, "Error: unknown option %q for 'am shelf remove'\n", a)
					os.Exit(1)
				}
				positional = append(positional, a)
			}
		}
		if len(positional) == 0 {
			fmt.Fprintf(os.Stderr, "Error: 'am shelf remove' requires <name>\n\n%s\n", shelfSubcommandHelp("remove"))
			os.Exit(1)
		}
		removed, rmErr := mgr.Remove(shelf.RemoveOptions{
			Name:     positional[0],
			KeepFile: keepFile,
		})
		if rmErr != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", rmErr)
			os.Exit(1)
		}
		fmt.Printf("🗑️  Removed %s from shelf\n", removed.ShelfRelPath)

	case "rename", "mv", "move":
		if len(subArgs) < 2 {
			fmt.Fprintf(os.Stderr, "Error: 'am shelf rename' requires <old_name> <new_name>\n\n%s\n", shelfSubcommandHelp("rename"))
			os.Exit(1)
		}
		renamed, rnErr := mgr.Rename(subArgs[0], subArgs[1])
		if rnErr != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", rnErr)
			os.Exit(1)
		}
		fmt.Printf("✅ Renamed -> %s\n", ui.Green(renamed.ShelfRelPath))

	case "list", "ls":
		var allRepos, jsonOut bool
		for _, a := range subArgs {
			switch a {
			case "-a", "--all":
				allRepos = true
			case "--json":
				jsonOut = true
			}
		}
		items, lErr := mgr.List(allRepos)
		if lErr != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", lErr)
			os.Exit(1)
		}
		if jsonOut {
			data, _ := json.MarshalIndent(items, "", "  ")
			fmt.Println(string(data))
			return
		}
		if len(items) == 0 {
			fmt.Println("ℹ️  No shelved items found.")
			return
		}
		fmt.Printf("📚 Shelf (%s):\n", mgr.ShelfRoot)
		for _, it := range items {
			fmt.Printf("  [%-4s] %-28s  <- %s (%s)\n", it.Type, it.ShelfRelPath, it.SourceRelPath, it.RepoRelPath)
		}

	case "tui", "ui":
		allRepos := false
		treeThreshold := 0
		for i := 0; i < len(subArgs); i++ {
			a := subArgs[i]
			switch a {
			case "-a", "--all":
				allRepos = true
			case "--tree-threshold":
				if i+1 >= len(subArgs) {
					fmt.Fprintf(os.Stderr, "Error: --tree-threshold requires a positive integer\n")
					os.Exit(1)
				}
				i++
				n, convErr := strconv.Atoi(subArgs[i])
				if convErr != nil || n <= 0 {
					fmt.Fprintf(os.Stderr, "Error: invalid --tree-threshold %q\n", subArgs[i])
					os.Exit(1)
				}
				treeThreshold = n
			}
		}
		if tErr := mgr.RunTUI(allRepos, treeThreshold); tErr != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", tErr)
			os.Exit(1)
		}

	default:
		fmt.Fprintf(os.Stderr, "Error: unknown shelf subcommand %q\n\n%s\n", subCmd, shelfHelp)
		os.Exit(1)
	}
}

func handleGallery(r *runner.Runner, args []string, globalHelp bool) {
	if globalHelp || len(args) == 0 {
		fmt.Println(galleryHelp)
		return
	}

	subCmd := args[0]
	subArgs := args[1:]

	if subCmd == "-h" || subCmd == "--help" {
		fmt.Println(galleryHelp)
		return
	}

	switch subCmd {
	case "update":
		var targetArg string
		for _, a := range subArgs {
			if a == "-h" || a == "--help" {
				fmt.Println(galleryHelp)
				return
			}
			if !strings.HasPrefix(a, "-") && targetArg == "" {
				targetArg = a
			}
		}
		repoRoot, relPath, err := resolveGalleryRepo(targetArg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		if !r.Quiet {
			fmt.Printf("🔍 Scanning gallery assets in %s...\n", ui.BoldCyan(relPath))
		}
		rg, stats, err := gallery.Update(repoRoot, relPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		for _, w := range stats.Warnings {
			fmt.Fprintf(os.Stderr, "⚠️  %s\n", w)
		}
		if !r.Quiet {
			fmt.Printf("✅ Gallery updated for %s: %d item(s) (%d newly parsed, %d cached by hash).\n",
				ui.BoldCyan(rg.RepoRelPath), stats.TotalItems, stats.NewlyParsed, stats.CacheHits)
		}

	case "remove", "rm":
		var targetArg string
		for _, a := range subArgs {
			if a == "-h" || a == "--help" {
				fmt.Println(galleryHelp)
				return
			}
			if !strings.HasPrefix(a, "-") && targetArg == "" {
				targetArg = a
			}
		}
		relPath, err := resolveGalleryRelPathForRemove(targetArg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		removed, err := gallery.Remove(relPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		if !r.Quiet {
			if removed {
				fmt.Printf("🗑️  Removed %s from gallery index.\n", ui.BoldCyan(relPath))
			} else {
				fmt.Printf("ℹ️  No gallery record found for %s.\n", relPath)
			}
		}

	case "list", "ls":
		var jsonOutput bool
		var filterRel string
		for _, a := range subArgs {
			if a == "-h" || a == "--help" {
				fmt.Println(galleryHelp)
				return
			} else if a == "--json" {
				jsonOutput = true
			} else if !strings.HasPrefix(a, "-") && filterRel == "" {
				filterRel = strings.Trim(filepath.ToSlash(filepath.Clean(a)), "/")
			}
		}
		if err := gallery.PrintList(filterRel, jsonOutput); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}

	default:
		fmt.Fprintf(os.Stderr, "Error: unknown gallery subcommand %q\n\n%s\n", subCmd, galleryHelp)
		os.Exit(1)
	}
}

func resolveGalleryRepo(targetArg string) (string, string, error) {
	if strings.TrimSpace(targetArg) == "" {
		ws, err := workspace.DetectContext()
		if err != nil {
			return "", "", err
		}
		return ws.RepoRoot, ws.RelPath, nil
	}

	worksRoot, err := workspace.GetWorksRoot()
	if err != nil {
		return "", "", err
	}
	if realRoot, rErr := filepath.EvalSymlinks(worksRoot); rErr == nil {
		worksRoot = realRoot
	}

	absPath := targetArg
	if !filepath.IsAbs(absPath) {
		// 先尝试按相对 ~/Works/ 解析，若不存在再按相对 cwd 解析
		candidate := filepath.Join(worksRoot, filepath.FromSlash(targetArg))
		if fi, sErr := os.Stat(candidate); sErr == nil && fi.IsDir() {
			absPath = candidate
		} else {
			absPath, _ = filepath.Abs(targetArg)
		}
	}
	if realAbs, rErr := filepath.EvalSymlinks(absPath); rErr == nil {
		absPath = realAbs
	}

	fi, err := os.Stat(absPath)
	if err != nil || !fi.IsDir() {
		return "", "", fmt.Errorf("target directory %q does not exist", targetArg)
	}
	rel, err := filepath.Rel(worksRoot, absPath)
	if err != nil || strings.HasPrefix(rel, "..") || rel == "." {
		return "", "", fmt.Errorf("target directory %q must be a project subdirectory under %s", absPath, worksRoot)
	}
	return absPath, filepath.ToSlash(rel), nil
}

func resolveGalleryRelPathForRemove(targetArg string) (string, error) {
	if strings.TrimSpace(targetArg) == "" {
		ws, err := workspace.DetectContext()
		if err != nil {
			return "", err
		}
		return ws.RelPath, nil
	}

	if filepath.IsAbs(targetArg) {
		worksRoot, err := workspace.GetWorksRoot()
		if err == nil {
			if realRoot, rErr := filepath.EvalSymlinks(worksRoot); rErr == nil {
				worksRoot = realRoot
			}
			cleanAbs := filepath.Clean(targetArg)
			if realAbs, rErr := filepath.EvalSymlinks(cleanAbs); rErr == nil {
				cleanAbs = realAbs
			}
			if rel, rErr := filepath.Rel(worksRoot, cleanAbs); rErr == nil && !strings.HasPrefix(rel, "..") && rel != "." {
				return filepath.ToSlash(rel), nil
			}
		}
	}

	clean := strings.Trim(filepath.ToSlash(filepath.Clean(targetArg)), "/")
	if clean == "" || clean == "." || strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("invalid gallery relative path: %q", targetArg)
	}
	return clean, nil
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
	sb.WriteString(fmt.Sprintf("\nRun 'am git node default <node>' to set default node, or specify: 'am %s <node>'.", cmdName))
	return sb.String()
}

func handleGitSync(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	var branch string
	var dryRun bool
	var hasHelp = globalHelp

	var isWatch bool
	var watchInterval time.Duration = 30 * time.Second
	var watchTimeout time.Duration = syncer.DefaultWatchTimeout
	var watchNoTimeout bool

	var isUntracked bool
	var isIgnored bool
	var hasModeFlag bool
	var activeModeFlag string

	proto := "rsync"
	var customMaxSize string
	var hasCustomMaxSize bool
	var skipLarge bool
	var forceFile bool

	var positionalBefore []string
	var positionalAfter []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			hasHelp = true
		} else if arg == "-w" || arg == "--watch" {
			isWatch = true
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				if secs, err := strconv.Atoi(args[i+1]); err == nil && secs > 0 {
					watchInterval = time.Duration(secs) * time.Second
					i++
				}
			}
		} else if strings.HasPrefix(arg, "-w=") || strings.HasPrefix(arg, "--watch=") {
			isWatch = true
			parts := strings.SplitN(arg, "=", 2)
			if secs, err := strconv.Atoi(parts[1]); err == nil && secs > 0 {
				watchInterval = time.Duration(secs) * time.Second
			}
		} else if arg == "-t" || arg == "--timeout" {
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "Error: %s requires a number of minutes (0 for unlimited)\n", arg)
				os.Exit(1)
			}
			i++
			mins, err := strconv.Atoi(args[i])
			if err != nil || mins < 0 {
				fmt.Fprintf(os.Stderr, "Error: invalid timeout %q (expected non-negative minutes, 0 for unlimited)\n", args[i])
				os.Exit(1)
			}
			if mins == 0 {
				watchNoTimeout = true
				watchTimeout = 0
			} else {
				watchNoTimeout = false
				watchTimeout = time.Duration(mins) * time.Minute
			}
		} else if strings.HasPrefix(arg, "-t=") || strings.HasPrefix(arg, "--timeout=") {
			parts := strings.SplitN(arg, "=", 2)
			mins, err := strconv.Atoi(parts[1])
			if err != nil || mins < 0 {
				fmt.Fprintf(os.Stderr, "Error: invalid timeout %q (expected non-negative minutes, 0 for unlimited)\n", parts[1])
				os.Exit(1)
			}
			if mins == 0 {
				watchNoTimeout = true
				watchTimeout = 0
			} else {
				watchNoTimeout = false
				watchTimeout = time.Duration(mins) * time.Minute
			}
		} else if arg == "-u" || arg == "--untracked" {
			if isIgnored {
				fmt.Fprintf(os.Stderr, "Error: cannot specify both '-u' (--untracked) and '-i' (--ignored) in the same command.\n")
				os.Exit(1)
			}
			isUntracked = true
			hasModeFlag = true
			activeModeFlag = arg
		} else if arg == "-i" || arg == "--ignored" {
			if isUntracked {
				fmt.Fprintf(os.Stderr, "Error: cannot specify both '-u' (--untracked) and '-i' (--ignored) in the same command.\n")
				os.Exit(1)
			}
			isIgnored = true
			hasModeFlag = true
			activeModeFlag = arg
		} else if arg == "-b" || arg == "--branch" {
			if i+1 < len(args) {
				branch = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "-b=") || strings.HasPrefix(arg, "--branch=") {
			parts := strings.SplitN(arg, "=", 2)
			branch = parts[1]
		} else if arg == "--dry-run" {
			dryRun = true
		} else if arg == "-f" || arg == "--force" {
			forceFile = true
		} else if arg == "-m0" || arg == "-m=0" || arg == "--max-size=0" {
			customMaxSize = "0"
			hasCustomMaxSize = true
			forceFile = true
		} else if arg == "-m" || arg == "--max-size" {
			if i+1 < len(args) {
				customMaxSize = args[i+1]
				hasCustomMaxSize = true
				if customMaxSize == "0" {
					forceFile = true
				}
				i++
			}
		} else if strings.HasPrefix(arg, "-m=") || strings.HasPrefix(arg, "--max-size=") {
			parts := strings.SplitN(arg, "=", 2)
			customMaxSize = parts[1]
			hasCustomMaxSize = true
			if customMaxSize == "0" {
				forceFile = true
			}
		} else if arg == "-s" || arg == "--skip-large" {
			skipLarge = true
		} else if arg == "--proto" {
			if i+1 < len(args) {
				proto = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "--proto=") {
			parts := strings.SplitN(arg, "=", 2)
			proto = parts[1]
		} else if !strings.HasPrefix(arg, "-") {
			if !hasModeFlag {
				positionalBefore = append(positionalBefore, arg)
			} else {
				positionalAfter = append(positionalAfter, arg)
			}
		}
	}

	if hasHelp {
		fmt.Println(syncHelp)
		os.Exit(0)
	}

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if !ws.IsGitRepo {
		fmt.Fprintf(os.Stderr, "Error: current workspace %q is not a Git repository.\nCannot sync an uninitialized directory.\n👉 Run: am pull [node] (to clone repository first), or run 'git init'\n", ws.RepoRoot)
		os.Exit(1)
	}

	defaultNode, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
	var targetNode string

	if len(positionalBefore) == 0 {
		if defaultNode == "" {
			fmt.Fprintf(os.Stderr, "Error: %s\n", formatMissingNodeError(cfg, "sync"))
			os.Exit(1)
		}
		targetNode = defaultNode
	} else if len(positionalBefore) == 1 {
		candidate := positionalBefore[0]
		isRegistered := false
		nodes, _ := cfg.LoadNodes()
		for _, n := range nodes {
			if n.Name == candidate {
				isRegistered = true
				break
			}
		}

		if !isRegistered && !hasModeFlag {
			localTarget := filepath.Join(ws.RepoRoot, candidate)
			if _, err := os.Stat(localTarget); err == nil || candidate == "." || strings.Contains(candidate, "/") || strings.Contains(candidate, "\\") {
				fmt.Fprintf(os.Stderr, "Error: %q is a local path, but 'am sync' only synchronizes Git branch commits.\n👉 Did you mean: am sync -u %s or am sync -i %s?\n",
					candidate, candidate, candidate)
				os.Exit(1)
			}
		}
		targetNode = candidate
	} else {
		fmt.Fprintf(os.Stderr, "Error: unexpected argument before mode flag. Usage: am sync [node] [options]\n")
		os.Exit(1)
	}

	if hasModeFlag && len(positionalAfter) == 0 {
		fmt.Fprintf(os.Stderr, "Error: missing required path for flag '%s'.\nUsage: am sync [node] %s <path...>\n(To synchronize all files in workspace, specify '.')\n",
			activeModeFlag, activeModeFlag)
		os.Exit(1)
	}

	maxSize := customMaxSize
	if !hasCustomMaxSize {
		maxSize = cfg.GetNodeMaxSize(targetNode)
	}

	if _, recErr := move.CheckAndReconcileRemote(r, cfg, targetNode, ws.RelPath, false); recErr != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", recErr)
		os.Exit(1)
	}

	s := syncer.New(r, ws)
	comp := compare.New(r, ws, cfg)

	if isWatch {
		watchOpts := syncer.WatchSyncOptions{
			Interval:  watchInterval,
			Timeout:   watchTimeout,
			NoTimeout: watchNoTimeout,
			Branch:    branch,
			DryRun:    dryRun,
			Proto:     proto,
			MaxSize:   maxSize,
			SkipLarge: skipLarge,
			Force:     forceFile,
		}
		if isUntracked {
			watchOpts.UntrackedPaths = positionalAfter
		}
		if isIgnored {
			watchOpts.IgnoredPaths = positionalAfter
		}

		if err := s.WatchSync(targetNode, comp, watchOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Error during sync watch: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// 单次执行模式 (One-shot safe sync)
	if !dryRun {
		if _, recErr := move.CheckAndReconcileRemote(r, cfg, targetNode, ws.RelPath, false); recErr != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", recErr)
			os.Exit(1)
		}
	}

	opts := syncer.SafeSyncOptions{
		Branch: branch,
		DryRun: dryRun,
	}

	if err := s.SafeSync(targetNode, comp, opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error during sync: %v\n", err)
		os.Exit(1)
	}

	if isUntracked {
		uMgr := untracked.New(r, ws)
		syncOptsPush := untracked.SyncOptions{
			Direction: "push",
			Node:      targetNode,
			Paths:     positionalAfter,
			Proto:     proto,
			MaxSize:   maxSize,
			SkipLarge: skipLarge,
			Force:     forceFile,
			DryRun:    dryRun,
		}
		if err := uMgr.Sync(syncOptsPush); err != nil {
			fmt.Fprintf(os.Stderr, "Error syncing untracked files (push): %v\n", err)
			os.Exit(1)
		}

		syncOptsPull := syncOptsPush
		syncOptsPull.Direction = "pull"
		if err := uMgr.Sync(syncOptsPull); err != nil {
			fmt.Fprintf(os.Stderr, "Error syncing untracked files (pull): %v\n", err)
			os.Exit(1)
		}
	}

	if isIgnored {
		fMgr := file.New(r, ws)
		syncOptsPush := file.SyncOptions{
			Direction: "push",
			Node:      targetNode,
			Paths:     positionalAfter,
			Proto:     proto,
			MaxSize:   maxSize,
			SkipLarge: skipLarge,
			Force:     forceFile,
			DryRun:    dryRun,
		}
		if err := fMgr.Sync(syncOptsPush); err != nil {
			fmt.Fprintf(os.Stderr, "Error syncing ignored files (push): %v\n", err)
			os.Exit(1)
		}

		syncOptsPull := syncOptsPush
		syncOptsPull.Direction = "pull"
		if err := fMgr.Sync(syncOptsPull); err != nil {
			fmt.Fprintf(os.Stderr, "Error syncing ignored files (pull): %v\n", err)
			os.Exit(1)
		}
	}
}

func handleMove(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	if globalHelp {
		fmt.Println(moveHelp)
		return
	}

	var force bool
	var dryRun bool
	var yes bool
	var showHistory bool
	var reconcileMode bool
	var reconcileNode string
	var nodesList []string
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "-h", "--help":
			fmt.Println(moveHelp)
			return
		case "-f", "--force":
			force = true
		case "--dry-run":
			dryRun = true
		case "-y", "--yes":
			yes = true
		case "--history":
			showHistory = true
		case "--reconcile":
			reconcileMode = true
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				reconcileNode = args[i]
			}
		case "-n", "--nodes":
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "Error: %s requires comma-separated node names\n", arg)
				os.Exit(1)
			}
			i++
			for _, part := range strings.Split(args[i], ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					nodesList = append(nodesList, trimmed)
				}
			}
		default:
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(os.Stderr, "Error: unknown option %q for 'am move'\n\n%s\n", arg, moveHelp)
				os.Exit(1)
			}
			positional = append(positional, arg)
		}
	}

	if showHistory {
		records, err := cfg.ListMoveHistory()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		if len(records) == 0 {
			fmt.Println("ℹ️  No workspace move history recorded yet.")
			return
		}
		fmt.Println("Move History (~/.config/agents-management/move_history.json):")
		for _, rec := range records {
			fmt.Printf("  %s  %s -> %s\n", ui.Dim(rec.MovedAt), rec.From, ui.Green(rec.To))
		}
		return
	}

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if reconcileMode {
		targetNode := reconcileNode
		if targetNode == "" {
			defNode, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
			if defNode == "" {
				fmt.Fprintf(os.Stderr, "Error: %s\n", formatMissingNodeError(cfg, "move --reconcile"))
				os.Exit(1)
			}
			targetNode = defNode
		}
		reconciled, err := move.CheckAndReconcileRemote(r, cfg, targetNode, ws.RelPath, yes)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		if !reconciled {
			fmt.Printf("ℹ️  Node %s does not need reconciliation for %s.\n", targetNode, ws.RelPath)
		}
		return
	}

	if len(positional) == 0 {
		fmt.Fprintf(os.Stderr, "Error: missing <new-path>.\n\n%s\n", moveHelp)
		os.Exit(1)
	}

	opts := move.Options{
		Target: positional[0],
		Nodes:  nodesList,
		Force:  force,
		DryRun: dryRun,
		Yes:    yes,
	}
	if err := move.Execute(r, cfg, ws, opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handlePush(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	handleTransfer(r, cfg, "push", args, globalHelp)
}

func handlePull(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	handleTransfer(r, cfg, "pull", args, globalHelp)
}

func handleTransfer(r *runner.Runner, cfg *config.Manager, direction string, args []string, globalHelp bool) {
	var branch string
	var noCheckout bool
	var rebase bool
	var gitForce bool

	var isUntracked bool
	var isIgnored bool
	var hasModeFlag bool
	var activeModeFlag string

	proto := "rsync"
	var customMaxSize string
	var hasCustomMaxSize bool
	var skipLarge bool
	var forceFile bool
	var dryRun bool
	var hasHelp = globalHelp

	var positionalBefore []string
	var positionalAfter []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			hasHelp = true
		} else if arg == "-u" || arg == "--untracked" {
			if isIgnored {
				fmt.Fprintf(os.Stderr, "Error: cannot specify both '-u' (--untracked) and '-i' (--ignored) in the same command.\n")
				os.Exit(1)
			}
			isUntracked = true
			hasModeFlag = true
			activeModeFlag = arg
		} else if arg == "-i" || arg == "--ignored" {
			if isUntracked {
				fmt.Fprintf(os.Stderr, "Error: cannot specify both '-u' (--untracked) and '-i' (--ignored) in the same command.\n")
				os.Exit(1)
			}
			isIgnored = true
			hasModeFlag = true
			activeModeFlag = arg
		} else if arg == "-b" || arg == "--branch" {
			if i+1 < len(args) {
				branch = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "-b=") || strings.HasPrefix(arg, "--branch=") {
			parts := strings.SplitN(arg, "=", 2)
			branch = parts[1]
		} else if arg == "--no-checkout" {
			noCheckout = true
		} else if arg == "--rebase" {
			rebase = true
		} else if arg == "-f" || arg == "--force" {
			gitForce = true
			forceFile = true
		} else if arg == "-m0" || arg == "-m=0" || arg == "--max-size=0" {
			customMaxSize = "0"
			hasCustomMaxSize = true
			forceFile = true
		} else if arg == "-m" || arg == "--max-size" {
			if i+1 < len(args) {
				customMaxSize = args[i+1]
				hasCustomMaxSize = true
				if customMaxSize == "0" {
					forceFile = true
				}
				i++
			}
		} else if strings.HasPrefix(arg, "-m=") || strings.HasPrefix(arg, "--max-size=") {
			parts := strings.SplitN(arg, "=", 2)
			customMaxSize = parts[1]
			hasCustomMaxSize = true
			if customMaxSize == "0" {
				forceFile = true
			}
		} else if arg == "-s" || arg == "--skip-large" {
			skipLarge = true
		} else if arg == "--dry-run" {
			dryRun = true
		} else if arg == "--proto" {
			if i+1 < len(args) {
				proto = args[i+1]
				i++
			}
		} else if strings.HasPrefix(arg, "--proto=") {
			parts := strings.SplitN(arg, "=", 2)
			proto = parts[1]
		} else if !strings.HasPrefix(arg, "-") {
			if !hasModeFlag {
				positionalBefore = append(positionalBefore, arg)
			} else {
				positionalAfter = append(positionalAfter, arg)
			}
		}
	}

	if hasHelp {
		if direction == "push" {
			fmt.Println(pushHelp)
		} else {
			fmt.Println(pullHelp)
		}
		os.Exit(0)
	}

	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	defaultNode, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)

	if hasModeFlag {
		if !ws.IsGitRepo {
			fmt.Fprintf(os.Stderr, "Error: current workspace %q is not a Git repository.\nCannot synchronize untracked or ignored files in an uninitialized directory.\n👉 Run: am pull [node] (to clone repository first)\n", ws.RepoRoot)
			os.Exit(1)
		}
		// -u 或 -i 模式: 验证 node 必须在 flag 之前，path 必须在 flag 之后
		if len(positionalBefore) > 1 {
			fmt.Fprintf(os.Stderr, "Error: unexpected argument %q before flag '%s'.\nWhen using %s, the remote node must precede the flag, followed by target paths:\n👉 Run: am %s %s %s %s\n",
				positionalBefore[1], activeModeFlag, activeModeFlag, direction, positionalBefore[0], activeModeFlag, positionalBefore[1])
			os.Exit(1)
		}

		var targetNode string
		if len(positionalBefore) == 1 {
			targetNode = positionalBefore[0]
		} else {
			if defaultNode == "" {
				fmt.Fprintf(os.Stderr, "Error: %s\n", formatMissingNodeError(cfg, direction+" "+activeModeFlag))
				os.Exit(1)
			}
			targetNode = defaultNode
		}

		maxSize := customMaxSize
		if !hasCustomMaxSize {
			maxSize = cfg.GetNodeMaxSize(targetNode)
		}

		if len(positionalAfter) == 0 {
			fmt.Fprintf(os.Stderr, "Error: missing required path for flag '%s'.\nUsage: am %s [node] %s <path...>\n(To synchronize all files in workspace, specify '.')\n",
				activeModeFlag, direction, activeModeFlag)
			os.Exit(1)
		}
		paths := positionalAfter

		if isUntracked {
			mgr := untracked.New(r, ws)
			opts := untracked.SyncOptions{
				Direction: direction,
				Node:      targetNode,
				Paths:     paths,
				Proto:     proto,
				MaxSize:   maxSize,
				SkipLarge: skipLarge,
				Force:     forceFile,
				DryRun:    dryRun,
			}
			if err := mgr.Sync(opts); err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			return
		}

		if isIgnored {
			mgr := file.New(r, ws)
			opts := file.SyncOptions{
				Direction: direction,
				Node:      targetNode,
				Paths:     paths,
				Proto:     proto,
				MaxSize:   maxSize,
				SkipLarge: skipLarge,
				Force:     forceFile,
				DryRun:    dryRun,
			}
			if err := mgr.Sync(opts); err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			return
		}
		return
	}

	// 纯 Git 提交同步模式
	var targetNode string
	if len(positionalBefore) == 0 {
		if defaultNode == "" {
			fmt.Fprintf(os.Stderr, "Error: %s\n", formatMissingNodeError(cfg, direction))
			os.Exit(1)
		}
		targetNode = defaultNode
	} else if len(positionalBefore) == 1 {
		candidate := positionalBefore[0]
		isRegistered := false
		nodes, _ := cfg.LoadNodes()
		for _, n := range nodes {
			if n.Name == candidate {
				isRegistered = true
				break
			}
		}

		if !isRegistered {
			// 诊断检查: 是否是本地路径或带路径分隔符
			localTarget := filepath.Join(ws.RepoRoot, candidate)
			if _, err := os.Stat(localTarget); err == nil || candidate == "." || strings.Contains(candidate, "/") || strings.Contains(candidate, "\\") {
				fmt.Fprintf(os.Stderr, "Error: %q is a local path, but Git %s only synchronizes branch commits.\n👉 Did you mean: am %s -i %s (ignored) or am %s -u %s (untracked)?\n",
					candidate, direction, direction, candidate, direction, candidate)
				os.Exit(1)
			}
		}
		targetNode = candidate
	} else {
		// 传入了多个位置参数 (例如 am push node-a target/)
		fmt.Fprintf(os.Stderr, "Error: Git %s only accepts [node], got multiple arguments: %v\n👉 Did you mean: am %s %s -i %s or am %s %s -u %s?\n",
			direction, positionalBefore, direction, positionalBefore[0], strings.Join(positionalBefore[1:], " "), direction, positionalBefore[0], strings.Join(positionalBefore[1:], " "))
		os.Exit(1)
	}

	if _, recErr := move.CheckAndReconcileRemote(r, cfg, targetNode, ws.RelPath, false); recErr != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", recErr)
		os.Exit(1)
	}

	s := syncer.New(r, ws)
	if direction == "push" {
		if !ws.IsGitRepo {
			fmt.Fprintf(os.Stderr, "Error: current workspace %q is not a Git repository.\nCannot push commits from an uninitialized directory.\n👉 Run: am pull %s (to clone repository first), or run 'git init'\n", ws.RepoRoot, targetNode)
			os.Exit(1)
		}
		opts := syncer.PushOptions{
			Branch:     branch,
			NoCheckout: noCheckout,
			Force:      gitForce,
		}
		if err := s.Push(targetNode, opts); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	} else {
		opts := syncer.PullOptions{
			Branch: branch,
			Rebase: rebase,
			Force:  gitForce,
		}
		if err := s.Pull(targetNode, opts); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	}
}

func handleUntracked(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	proto := "rsync"
	var customMaxSize string
	var hasCustomMaxSize bool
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
		} else if arg == "-m0" || arg == "-m=0" || arg == "--max-size=0" {
			customMaxSize = "0"
			hasCustomMaxSize = true
			force = true
		} else if arg == "-m" || arg == "--max-size" {
			if i+1 < len(args) {
				customMaxSize = args[i+1]
				hasCustomMaxSize = true
				if customMaxSize == "0" {
					force = true
				}
				i++
			}
		} else if strings.HasPrefix(arg, "-m=") || strings.HasPrefix(arg, "--max-size=") {
			parts := strings.SplitN(arg, "=", 2)
			customMaxSize = parts[1]
			hasCustomMaxSize = true
			if customMaxSize == "0" {
				force = true
			}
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
	if !ws.IsGitRepo {
		fmt.Fprintf(os.Stderr, "Error: current workspace %q is not a Git repository.\n👉 Run 'am pull [node]' to clone from remote counterpart first.\n", ws.RepoRoot)
		os.Exit(1)
	}

	var node string
	var paths []string
	if len(positional) >= 2 {
		node = positional[1]
		if len(positional) > 2 {
			paths = positional[2:]
		}
	} else {
		defaultNode, _ := cfg.GetWorkspaceDefaultNode(ws.RelPath)
		if defaultNode != "" {
			node = defaultNode
		} else {
			fmt.Fprintf(os.Stderr, "Error: %s\n", formatMissingNodeError(cfg, "untracked "+direction))
			os.Exit(1)
		}
	}

	maxSize := customMaxSize
	if !hasCustomMaxSize {
		maxSize = cfg.GetNodeMaxSize(node)
	}

	mgr := untracked.New(r, ws)
	opts := untracked.SyncOptions{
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

func handleFile(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	if len(args) == 0 || globalHelp {
		fmt.Println(fileHelp)
		return
	}
	if args[0] == "node" {
		handleFileNode(r, cfg, args[1:])
		return
	}
	opts, err := parseFileTransferArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n\n%s\n", err, fileHelp)
		os.Exit(1)
	}
	if opts == nil {
		fmt.Println(fileHelp)
		return
	}
	ws, err := workspace.DetectContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	if opts.Node == "" {
		opts.Node, err = cfg.GetWorkspaceDefaultNode(ws.RelPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error loading workspace node: %v\n", err)
			os.Exit(1)
		}
	}
	if opts.Node == "" {
		fmt.Fprintln(os.Stderr, "Error: no default node. Use 'am file node default <node>' or --node <node>.")
		os.Exit(1)
	}
	if opts.MaxSize == "" {
		opts.MaxSize = cfg.GetNodeMaxSize(opts.Node)
	}
	if err := file.New(r, ws).Sync(*opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

// parseFileTransferArgs never guesses whether a positional argument is a node.
func parseFileTransferArgs(args []string) (*file.SyncOptions, error) {
	opts := &file.SyncOptions{Proto: "rsync"}
	if len(args) == 0 {
		return nil, fmt.Errorf("missing direction")
	}
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--help" || arg == "-h" {
			return nil, nil
		}
	}
	opts.Direction = args[0]
	if opts.Direction != "push" && opts.Direction != "pull" {
		return nil, fmt.Errorf("unknown file command %q", opts.Direction)
	}
	literal := false
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if literal {
			opts.Paths = append(opts.Paths, arg)
			continue
		}
		key, value, hasValue := strings.Cut(arg, "=")
		switch key {
		case "--":
			literal = true
		case "--node", "--proto", "-m", "--max-size":
			if !hasValue {
				i++
				if i >= len(args) || strings.HasPrefix(args[i], "-") {
					return nil, fmt.Errorf("%s requires a value", key)
				}
				value = args[i]
			}
			if value == "" {
				return nil, fmt.Errorf("%s requires a nonempty value", key)
			}
			switch key {
			case "--node":
				opts.Node = value
			case "--proto":
				opts.Proto = value
			default:
				opts.MaxSize = value
			}
		case "-m0":
			opts.MaxSize = "0"
		case "-s", "--skip-large":
			opts.SkipLarge = true
		case "-f", "--force":
			opts.Force = true
		case "--dry-run":
			opts.DryRun = true
		case "--follow-symlinks":
			opts.FollowSymlinks = true
		default:
			if strings.HasPrefix(arg, "-") {
				return nil, fmt.Errorf("unknown option %q", arg)
			}
			opts.Paths = append(opts.Paths, arg)
		}
		if hasValue && strings.HasPrefix(key, "-") && key != "--node" && key != "--proto" && key != "-m" && key != "--max-size" {
			return nil, fmt.Errorf("option %s does not accept a value", key)
		}
	}
	if len(opts.Paths) == 0 {
		return nil, fmt.Errorf("at least one path is required; use '.' for all files")
	}
	return opts, nil
}

// Node mutations use the same implementation and settings as 'am git node'.
func handleFileNode(r *runner.Runner, cfg *config.Manager, args []string) {
	for _, arg := range args {
		if arg == "-h" || arg == "--help" {
			fmt.Println(fileHelp)
			return
		}
	}
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch args[0] {
	case "list", "ls", "add", "default", "remove", "rm":
		handleWorkspaceNode(r, cfg, args, false, "file")
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown file node command %q\n", args[0])
		os.Exit(1)
	}
}

func handleInstall(args []string, globalHelp bool) {
	var installZsh bool
	var installBash bool
	var dryRun bool
	var uninstall bool
	var hasHelp = globalHelp

	for _, arg := range args {
		switch arg {
		case "-h", "--help":
			hasHelp = true
		case "--zsh":
			installZsh = true
		case "--bash":
			installBash = true
		case "--dry-run":
			dryRun = true
		case "--uninstall":
			uninstall = true
		default:
			if strings.HasPrefix(arg, "-") {
				fmt.Fprintf(os.Stderr, "Error: unknown option %q\n\n%s\n", arg, installHelp)
				os.Exit(1)
			}
		}
	}

	if hasHelp {
		fmt.Println(installHelp)
		os.Exit(0)
	}

	opts := completion.InstallOptions{
		InstallZsh:  installZsh,
		InstallBash: installBash,
		DryRun:      dryRun,
		Uninstall:   uninstall,
	}

	if uninstall {
		if !dryRun {
			fmt.Println("🗑️  Uninstalling agents-management (am) shell completions...")
		} else {
			fmt.Println("🔍 [DRY RUN] Previewing uninstallation of shell completions...")
		}
		res, err := completion.RunInstall(opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error uninstalling completions: %v\n", err)
			os.Exit(1)
		}
		for _, cfg := range res.UninstalledConfigs {
			fmt.Printf("   Removed from %s\n", ui.Bold(cfg))
		}
		fmt.Println("✅ Shell completions successfully uninstalled.")
		return
	}

	if !dryRun {
		fmt.Println("📦 Installing shell completions for agents-management (am)...")
	} else {
		fmt.Println("🔍 [DRY RUN] Previewing installation of shell completions...")
	}

	res, err := completion.RunInstall(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error installing completions: %v\n", err)
		os.Exit(1)
	}

	for _, f := range res.GeneratedFiles {
		fmt.Printf("✅ Generated completion: %s\n", ui.Bold(f))
	}
	for _, c := range res.ModifiedConfigs {
		fmt.Printf("✅ Configured shell startup: %s\n", ui.BoldCyan(c))
	}
	for _, w := range res.Warnings {
		fmt.Printf("⚠️  Notice: %s\n", w)
	}

	executablePath, err := os.Executable()
	if err == nil {
		execDir := filepath.Dir(executablePath)
		pathEnv := os.Getenv("PATH")
		inPath := false
		for _, p := range filepath.SplitList(pathEnv) {
			if p == execDir {
				inPath = true
				break
			}
		}
		if !inPath {
			fmt.Printf("\n⚠️  [PATH NOTICE] The binary directory %s is not in your current $PATH.\n", ui.BoldYellow(execDir))
			fmt.Printf("   To run 'am' from anywhere, ensure %s is added to PATH in your ~/.zshrc or ~/.bashrc:\n", execDir)
			fmt.Printf("   export PATH=\"%s:$PATH\"\n", execDir)
		}
	}

	if dryRun {
		fmt.Println("\n💡 Dry-run preview complete. Run 'am install' without --dry-run to apply.")
		return
	}

	fmt.Println("\n🎉 Shell completion installation completed successfully!")
	fmt.Println("💡 To activate completions immediately in your current terminal session:")
	if len(res.ModifiedConfigs) > 0 {
		for _, c := range res.ModifiedConfigs {
			fmt.Printf("   source %s\n", c)
		}
	} else {
		fmt.Println("   source ~/.zshrc   (for Zsh)")
		fmt.Println("   source ~/.bashrc  (for Bash)")
	}
}

func handleCompletion(args []string, globalHelp bool) {
	if globalHelp || len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(completionHelp)
		os.Exit(0)
	}

	shell := strings.ToLower(args[0])
	switch shell {
	case "zsh":
		fmt.Print(completion.GenZshCompletion())
	case "bash":
		fmt.Print(completion.GenBashCompletion())
	default:
		fmt.Fprintf(os.Stderr, "Error: unsupported shell %q. Supported shells: 'zsh', 'bash'\n\n%s\n", shell, completionHelp)
		os.Exit(1)
	}
}

func handleCompleteNodes(cfg *config.Manager) {
	nodes, err := cfg.LoadNodes()
	if err != nil {
		return
	}
	for _, n := range nodes {
		fmt.Println(n.Name)
	}
}

func handleSSH(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	handleRemoteShell(r, cfg, args, globalHelp, "ssh", sshHelp, remotessh.BuildSSHArgs)
}

func handleET(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool) {
	handleRemoteShell(r, cfg, args, globalHelp, "et", etHelp, remotessh.BuildETArgs)
}

func handleRemoteShell(r *runner.Runner, cfg *config.Manager, args []string, globalHelp bool, cmdName, helpText string, buildFn func(string, string, bool, string) (string, []string, error)) {
	var remoteCmd string
	var hasHelp = globalHelp
	var positional []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			hasHelp = true
		} else if arg == "-c" || arg == "--command" {
			if i+1 < len(args) {
				remoteCmd = args[i+1]
				i++
			} else {
				fmt.Fprintf(os.Stderr, "Error: flag '%s' requires a command string argument.\n\n%s\n", arg, helpText)
				os.Exit(1)
			}
		} else if strings.HasPrefix(arg, "-c=") || strings.HasPrefix(arg, "--command=") {
			parts := strings.SplitN(arg, "=", 2)
			remoteCmd = parts[1]
		} else if strings.HasPrefix(arg, "-") {
			fmt.Fprintf(os.Stderr, "Error: unknown option %q\n\n%s\n", arg, helpText)
			os.Exit(1)
		} else {
			positional = append(positional, arg)
		}
	}

	if hasHelp {
		fmt.Println(helpText)
		os.Exit(0)
	}

	if len(positional) > 1 {
		fmt.Fprintf(os.Stderr, "Error: 'am %s' only accepts [node], got multiple arguments: %v\n👉 Did you mean: am %s %s -c %q?\n\n%s\n",
			cmdName, positional, cmdName, positional[0], strings.Join(positional[1:], " "), helpText)
		os.Exit(1)
	}

	ws, wsErr := workspace.DetectContext()
	var relPath string
	var defaultNode string
	if wsErr == nil {
		relPath = ws.RelPath
		defaultNode, _ = cfg.GetWorkspaceDefaultNode(ws.RelPath)
	}

	var targetNode string
	if len(positional) == 1 {
		targetNode = positional[0]
	} else {
		if defaultNode == "" {
			if wsErr != nil {
				fmt.Fprintf(os.Stderr, "Error: cannot detect workspace context: %v\n👉 To connect to a node directly, specify the node: am %s <node>\n", wsErr, cmdName)
			} else {
				fmt.Fprintf(os.Stderr, "Error: %s\n", formatMissingNodeError(cfg, cmdName))
			}
			os.Exit(1)
		}
		targetNode = defaultNode
	}

	// 探测远端操作系统环境 (Linux/macOS vs Windows)
	// 若探测因网络或认证暂时受阻，回退至默认 POSIX 并由原生命令接管展示交互提示
	isWindows := false
	env, err := r.DetectNodeEnv(targetNode)
	if err == nil && env != nil {
		isWindows = env.IsWindows
	}

	binPath, binArgs, err := buildFn(targetNode, relPath, isWindows, remoteCmd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error building %s command: %v\n", strings.ToUpper(cmdName), err)
		os.Exit(1)
	}

	if r.Verbose {
		fmt.Fprintf(os.Stderr, "➜ [exec] %s %s\n", binPath, strings.Join(binArgs[1:], " "))
	}

	if err := remotessh.ExecuteProcess(binPath, binArgs); err != nil {
		fmt.Fprintf(os.Stderr, "Error executing %s: %v\n", strings.ToUpper(cmdName), err)
		os.Exit(1)
	}
}
