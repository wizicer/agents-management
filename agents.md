### Git Commit Guidelines

- **Commit promptly and atomically**: Commit completed features or code changes promptly rather than accumulating large changes. Keep each commit cohesive. Files with different responsibilities, such as application logic, data, or configuration assets, must be committed separately.
- **Stage explicit paths only**: Other work may be in progress in this repository. Never use `git add .`, `git add -A`, `git add --all`, or another blanket staging operation. Explicitly name only the files or directories relevant to the commit.
- **Protect the staging area and history**: Before any commit operation, inspect the staging area. If it already contains pending changes, stop and notify the user. Never append to or overwrite that staging state automatically, and never amend an existing commit without explicit permission.
- **Prevent local information leaks**: Before committing, inspect the staged content. Do not hardcode system absolute paths or local URI schemes; use relative paths or environment variables instead. Never commit private local configuration, tokens, or cache data.
- **No AI tool attribution or generation statements**: Do not add AI tool attribution, co-author trailers, or generation statements to commit messages, tags, pull requests, release notes, issues, or source files.
- **Report uncommitted work**: If changes are left uncommitted at the user's request or because committing them could contaminate the normal repository, recommend a compliant English commit message at each step that includes code changes. Also list every uncommitted file, including both staged and unstaged changes. During normal development without these concerns, commit directly without asking for confirmation.
- **Keep code readable**: Never write code that is unreadable or difficult to maintain. Follow standard formatting and line-breaking conventions. Do not compress multiple statements, long expressions, or large implementations onto a single line.
- **Explain each commit**: After completing changes and creating commits, explain each commit separately. Describe why the change was needed, what was changed, and its potential impact or associated risks. Do not simply repeat the commit message.
- **Maintain a single source of truth**: Keep one authoritative source for each repository state and avoid redundant build artifacts. Never commit files derived from source by command-line or build tools. If it is unclear whether a file violates this rule or has a special reason to be tracked, stop and ask the user before committing it.

### CLI Terminology and Aliases

- **Use `remove` as the canonical deletion verb**: Prefer the full name in command design, help, and examples, such as `remove, rm`, `am node remove`, and `am git node remove`. Every command that supports `rm` must also support `remove`; retain `rm` for compatibility and convenient interactive use.
- **Use full names in messages**: Error messages, guidance, help, and examples must prefer full command, subcommand, and option names, such as `am shelf list --all`. Short aliases may appear as supplementary hints.
- **Keep the root namespace small**: Do not add root-level shortcuts for new commands unless the user specifically requests them.
- **Keep interactive aliases consistent**: Every `tui` subcommand or `--tui` option must also provide the corresponding `ui` or `--ui` alias.
- **Synchronize CLI changes**: When adding or changing commands, subcommands, or options, update the help in `cmd/am/main.go` and the Zsh/Bash completions in `internal/completion/scripts.go`. After validation, run `go install ./cmd/am`.
- **Centralize global configuration**: Add new global client settings through `am config` (`settings.json`) and `AM_*` environment variables.
- **Migrate path-indexed state together**: `am move` currently migrates `settings.json`, `shelf.json`, `move_history.json`, archive/backup directories, and paths used by `am git restore`. External agent session storage remains read-only; historical paths are linked through `move_history.json` and the `first_commit_hash` fingerprint. Any new local persistent state indexed by workspace `rel_path` must also be integrated into path migration in `internal/move/`.

### Design and Delivery

- **Design substantial features first**: For complex or high-risk features, such as moving directories across machines, interactive TUIs, or external service integrations, present a concise design covering the core approach, key concerns, and open choices. Align on the design before implementation.
