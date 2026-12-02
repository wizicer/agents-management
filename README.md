# Agents Management

**Keep development workspaces, agent sessions, and deliverables organized across machines.**

Agents Management (`am`) is a command-line tool for developers working with coding
agents on multiple computers. Synchronize Git workspaces over SSH, transfer files,
inspect local agent sessions, and back up or archive finished projects.

- **Continue work on another machine.** Compare workspaces, synchronize committed
  history, and transfer untracked or ignored files when you need them.
- **Find the conversation behind a change.** Browse, search, and resume local
  Codex, Antigravity, and Devin sessions.
- **Keep projects and outputs manageable.** Move workspaces across nodes, create
  verified Git bundles, and collect Markdown, PDF, and static-site deliverables.
- **Manage SSH relationships.** Register nodes and grant or revoke access between
  them with a local authorization ledger.

[Installation](#installation) · [Quick start](#quick-start) ·
[Workflows](#workflows) · [Configuration](#configuration) ·
[Automation and coding agents](#automation-and-coding-agents)

## Installation

### macOS: prebuilt binary

The first macOS distribution round is validated locally. The public commands
below become available after the first GitHub Release and tap update are published.
Packages are built for Apple Silicon (`arm64`) and Intel (`amd64`).

With Homebrew:

```sh
brew install wizicer/tap/am
am --version
```

Homebrew installs Bash and Zsh completions. It manages upgrades and removal:

```sh
brew upgrade wizicer/tap/am
brew uninstall wizicer/tap/am
```

Without Homebrew, download the installer and run it:

```sh
curl -fsSL https://raw.githubusercontent.com/wizicer/agents-management/main/install.sh -o install-am.sh
sh install-am.sh
```

The installer selects your Mac's architecture, verifies the release checksum,
checks the executable, and installs it into `~/.local/bin` without administrator
privileges. It does not change shell startup files. Add that directory to your
`PATH` if needed. To select a version or another directory:

```sh
sh install-am.sh --version 0.2.0 --bin-dir "$HOME/bin"
```

Re-run the installer to upgrade or select a previous release. Use the original
installation channel to manage that installation. You can also download a
platform archive and `checksums.txt` from [GitHub Releases](https://github.com/wizicer/agents-management/releases).
Go is only needed when building from source.

### Build from source

Install Go **1.26.3 or later**, then run these commands from a checkout of this
repository:

```sh
go install ./cmd/am
am --version
am --help
```

Make sure Go's executable installation directory is on your `PATH`: `GOBIN` if
configured, otherwise the `bin` directory under `go env GOPATH`.

To build a binary in the checkout instead:

```sh
make build
./am --help
```

### Runtime dependencies

| Workflow | Requirements |
| --- | --- |
| Git synchronization and remote commands | Git, OpenSSH, and an SSH connection to each target node |
| File transfers | `rsync` on both ends, or `tar` on both ends with `--proto tar` |
| Windows remote nodes | OpenSSH, PowerShell, Git for Windows, and `tar` for file transfers |
| Agent session databases | `sqlite3` for SQLite-backed session stores |
| Resume a session | The corresponding `codex`, `agy`, or `devin` executable |
| Fuzzy session search | A running Ollama server and a configured model |
| Eternal Terminal connections | A working Eternal Terminal installation |
| Herdr integration | `hc`; pane and partner resolution also use `herdr-app` |

Interactive views use terminal facilities such as `stty`. Desktop opening and
preview actions depend on the host platform; Quick Look previews use macOS.

### Shell completion

```sh
am install --dry-run
am install
```

`am install` configures Bash and Zsh completion and updates their startup files.
It installs shell integration for an existing `am` binary. Use
`am install --uninstall` to remove that integration.

## Quick start

The examples below use a POSIX shell and a target called `node-a`. Replace the
example SSH address and username with your own.

### 1. Configure SSH

Add a host entry to your SSH client configuration:

```sshconfig
Host node-a
    HostName 192.0.2.10
    User developer
```

Verify that authentication works and Git is available on the target:

```sh
ssh node-a "git --version"
```

### 2. Select a workspace

Start in an existing Git repository with at least one commit and a clean working
tree, under your Works directory:

```sh
cd "$HOME/Works/my-project"
```

The default Works root is `~/Works` on macOS/Linux and `C:\Works` on Windows.
`AM_WORKS_ROOT` overrides the local root. Projects are identified by their path
relative to that root, so `team/my-project` maps to the corresponding workspace
on the remote machine. Remote workspace paths follow the remote Works layout.

### 3. Register the node and synchronize

```sh
am node add node-a
am git node default node-a
am sync --dry-run
am sync
am status
```

Node registration is global. The default node and associated node list belong to
the current workspace. Setting a default also associates that node with the
workspace.

Git synchronization uses a bare repository under the remote Works root's `.bare`
directory and a separate working copy. A first push can create both. `am sync`
checks for dirty trees, branch mismatches, and diverged history before selecting
a push, pull, or no-op action.

## Workflows

### Synchronize and compare

```sh
am status --all
am git compare node-a
am sync --dry-run
am sync
am sync --watch 10 --timeout 60
```

Watch mode checks every 10 seconds in this example and stops after 60 minutes.
Its defaults are a 30-second interval and a two-hour timeout.

Use `am push node-a` or `am pull node-a` when you want to choose a direction.
Committed Git history is the default transfer mode. Select paths explicitly for
untracked or ignored files:

```sh
am push node-a --untracked data/ --dry-run
am pull node-a --ignored "*.zip" --dry-run
```

Quote wildcard patterns so your shell does not expand them before `am` sees them.

### Transfer files without Git

```sh
am file node default node-a
am file push "data/*.csv" --dry-run
am file push "data/*.csv"
am file pull results/ --node node-a --proto tar --dry-run
```

`am file` works in Git repositories and standalone directories under the Works
root. It retains workspace-relative paths and excludes Git metadata. It can copy
files regardless of `.gitignore`; existing destination files may be overwritten,
while destination-only files are kept. Symbolic links are skipped unless
`--follow-symlinks` is supplied.

Transfers apply a per-file size limit. Use `am node speed node-a` to inspect or
change the node's limit, or `--max-size` and `--skip-large` for an individual
transfer.

### Find and resume agent sessions

```sh
am session list
am session grep "git history rewrite"
am session list --ui
am session resume SESSION_ID
```

Session inspection reads local agent stores without rewriting the originals.
Historical workspace paths and repository fingerprints help associate sessions
after a workspace moves. Discovery depends on the installed agent's local storage
format. Resuming a session launches the corresponding agent CLI.

For query expansion, select a model already available on your Ollama server:

```sh
am config set ollama-model MODEL_NAME
am session fuzzy "recover a moved workspace"
```

Fuzzy search sends the query to the configured Ollama endpoint, expands it into
related terms, and searches local session text. It does not require an embedding
index. The default endpoint is `http://127.0.0.1:11434`.

### Back up and archive projects

```sh
am git bundle --dry-run
am git bundle
am git archive --dry-run
am git archive ui
am git unarchive --list
```

`am git bundle` creates and verifies a timestamped backup without deleting local
workspace files. `am git archive` additionally clears the local workspace after
preflight checks and confirmation; by default, it moves contents to system Trash
and preserves the empty project directory. Associated remote workspace copies
must be cleared before archiving. `am git evac` moves a remote workspace into its
Works `.trash` directory, and `am git restore` restores it.

Git bundles contain committed history, not uncommitted or untracked work. Add
`--with-ignored` to store ignored files in a companion archive. Backups default to
`~/OneDrive/Backup/git`; set `AM_ARCHIVE_DIR` to use another location. OneDrive is
not required when an alternative archive directory is configured.

### Move a workspace

```sh
am move --dry-run team/renamed-project
am move team/renamed-project
am move --history
```

Moves update associated local state and archive locations and record path history
for later reconciliation. Use `am move --reconcile node-a` to reconcile a node
still using a historical workspace path.

### Collect deliverables

```sh
am shelf scan
am shelf add README.md
am shelf add site/ --name project-site
am shelf update
am shelf list --all
am shelf ui
```

The shelf stores Markdown and PDF files and packages HTML/static sites as ZIP
files with metadata. `site/` in the example is a directory containing your static
site. The default shelf root is `~/OneDrive/shelf`; configure another location
with `am config set shelf-root "~/deliverables"`.

### Manage access and open remote terminals

```sh
am node list
am node status node-a --ssh
am node grant node-a node-b
am node revoke node-a node-b
am ssh node-a
am et node-a
```

Grant and revoke operate on SSH authorization relationships between the named
nodes and update a local ledger. Both nodes must be registered and reachable as
required by the operation. `am ssh` and `am et` open the remote workspace directly.

### Work with Herdr panes

When `hc` is available, `am hc` (also `am herdr`) exposes pane inspection,
scrollback reading, and message sending:

```sh
am hc probe --json
am hc read --lines 50
am hc send "Run the test suite" --wait 60
```

The default target is the partner pane associated with `HC_TERMINAL_ID`. See
`am hc send --help` for explicit targets, file input, delays, and repeated sends.

## Configuration

```sh
am config list
am config get shelf-root
am config set fuzzy-max-terms 8
am config unset ollama-model
```

Client state defaults to `~/.config/agents-management`:

| File | Purpose |
| --- | --- |
| `settings.json` | Global settings and workspace node associations |
| `nodes.json` | Registered nodes, transfer limits, and cached platform information |
| `auth_ledger.json` | Managed SSH authorization records |
| `move_history.json` | Historical workspace paths |
| `shelf.json` | Deliverable source mappings and hashes |

| Environment variable | Purpose |
| --- | --- |
| `AM_CONFIG_DIR` | Override the client state directory |
| `AM_WORKS_ROOT` | Override the local Works root |
| `AM_ARCHIVE_DIR` | Override the Git archive directory |
| `AM_SHELF_ROOT` | Override the shelf root |
| `AM_SHELF_TREE_THRESHOLD` | Override the shelf's automatic tree-view threshold |
| `AM_OLLAMA_URL` | Override the Ollama endpoint |
| `AM_OLLAMA_MODEL` | Override the query-expansion model |
| `AM_OLLAMA_THINKING` | Override the Ollama thinking setting |

Where available, environment overrides take precedence over saved settings.
Treat client state, session output, SSH inspection, and backups as potentially
private: they may contain machine names, paths, conversation text, or ignored
files.

## Automation and coding agents

Use command-specific help to discover available flags, JSON output, and preview
modes:

```sh
am sync --help
am status --json
am git compare --json
am session list --json
am shelf scan --json
```

JSON support is command-specific. For changes, inspect state first, preview with
`--dry-run` where supported, then execute and inspect the result. Previewing a
remote operation may still require an SSH connection. Flags such as `--force`
have different meanings across commands; read that command's help before using
them in automation.

Interactive views support both `ui` and `tui`. Removal commands use `remove`,
with `rm` retained as an alias. Examples here use full command and option names.

## Development

```sh
go test ./...
go build ./cmd/am
```

The entry point and command help are in [cmd/am](cmd/am). Implementation packages
live under [internal](internal). Read [agents.md](agents.md) for repository
conventions, including command/help/completion synchronization and commit rules.
For packaging, local installation checks, and the tagged-release workflow, see
[the release guide](docs/releasing.md).

## License

[MIT](LICENSE). Copyright (c) 2026 Icer.
