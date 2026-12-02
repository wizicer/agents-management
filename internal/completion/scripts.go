package completion

// GenZshCompletion returns the complete Zsh completion script.
func GenZshCompletion() string {
	return `#compdef am

# ------------------------------------------------------------------------------
# Zsh completion script for agents-management (am)
# Generated automatically by 'am completion zsh' or 'am install'
# ------------------------------------------------------------------------------

_am_nodes() {
    local -a nodes
    if command -v am >/dev/null 2>&1; then
        nodes=(${(f)"$(am __complete nodes 2>/dev/null)"})
    fi
    if [[ ${#nodes} -eq 0 && -f "$HOME/.config/agents-management/nodes.json" ]]; then
        nodes=($(grep -o '"name": "[^"]*"' "$HOME/.config/agents-management/nodes.json" 2>/dev/null | cut -d'"' -f4))
    fi
    _describe -t nodes 'counterpart node' nodes
}

_am_commands() {
    local -a commands
    commands=(
        'status:Display relationship, upstream/downstream commits, and sync status'
        's:Alias for status'
        'sync:Safely synchronize workspace with remote node (pre-checks divergence)'
        'file:Transfer files without Git and manage shared workspace nodes'
        'git:Git sync, comparison, evacuation, restore, and node management'
        'push:Push Git commits, untracked (-u), or ignored files (-i)'
        'pull:Pull Git commits, untracked (-u), or ignored files (-i)'
        'move:Relocate or rename workspace across local and remote nodes'
        'mv:Alias for move'
        'archive:Archive workspace to Git bundle and clear local contents'
        'bundle:Create Git bundle backup without deleting local files'
        'unarchive:Restore workspace from archived Git bundle'
        'unbundle:Alias for unarchive'
        'ssh:SSH into remote node and land inside workspace directory'
        'et:Eternal Terminal (et) into remote node and land inside workspace directory'
        'node:Manage registered counterpart nodes and SSH authorization'
        'grant:Grant node A permission to access node B'
        'revoke:Revoke node A access to node B'
        'session:Manage and inspect AI Agent sessions (subcommands: list, grep, fuzzy)'
        'sessions:List AI Agent sessions (shortcut for am session list)'
        'ss:List AI Agent sessions (shortcut for am session list)'
        'shelf:Publish and update workspace deliverables (md, pdf, site zip) to shelf'
        'sh:Alias for shelf'
        'action:Interactive PM2-style button dashboard for workspace commands'
        'actions:Launch interactive button dashboard (alias for am action ui)'
        'as:Alias for am actions'
        'config:Manage global client settings (Ollama URL, model, thinking, etc.)'
        'install:Install am CLI shell completions and configuration'
        'completion:Generate shell completion script (bash or zsh)'
        'version:Show am version'
        'help:Show help for am or a specific command'
    )
    if (( $+commands[hc] )); then
        commands+=(
            'hc:Probe, read, and send messages to Herdr terminal panes (probe, read, send)'
            'herdr:Alias for hc'
        )
    fi
    _describe -t commands 'command' commands
}

_am() {
    local curcontext="$curcontext" state line
    typeset -A opt_args

    local -a global_opts
    global_opts=(
        '(-h --help)'{-h,--help}'[Show help for command]'
        '(--version)'--version'[Show am version]'
        '(-q --quiet)'{-q,--quiet}'[Suppress non-error output]'
        '(-v --verbose)'{-v,--verbose}'[Show verbose execution logs]'
    )

    _arguments -C \
        $global_opts \
        '1: :_am_commands' \
        '*:: :->args'

    case $state in
    args)
        case $words[1] in
        status|s)
            _arguments \
                $global_opts \
                '(-a --all)'{-a,--all}'[Check status across all associated nodes]' \
                '(--json)'--json'[Output status in JSON format]' \
                '1: :_am_nodes'
            ;;
        sync)
            _arguments \
                $global_opts \
                '(-w --watch)'{-w,--watch}'[Watch mode: periodically check and auto-sync]:seconds:' \
                '(-t --timeout)'{-t,--timeout}'[Watch timeout in minutes (default 120, 0=unlimited)]:minutes:' \
                '(-u --untracked)'{-u,--untracked}'[Synchronize untracked files]:path:_files' \
                '(-i --ignored)'{-i,--ignored}'[Synchronize gitignored files]:path:_files' \
                '(-b --branch)'{-b,--branch}'[Specify branch to sync]:branch:' \
                '(--dry-run)'--dry-run'[Preview sync actions without transferring data]' \
                '1: :_am_nodes' \
                '*: :_files'
            ;;
        push|pull)
            _arguments \
                $global_opts \
                '(-b --branch)'{-b,--branch}'[Branch name]:branch:' \
                '(-u --untracked)'{-u,--untracked}'[Synchronize untracked files]:path:_files' \
                '(-i --ignored)'{-i,--ignored}'[Synchronize gitignored files]:path:_files' \
                '(-m --max-size)'{-m,--max-size}'[Max file size limit (e.g. 50M, 0=unlimited)]:size:' \
                '(-s --skip-large)'{-s,--skip-large}'[Skip files exceeding size limit]' \
                '(-f --force)'{-f,--force}'[Force transfer bypassing limit or check]' \
                '(--dry-run)'--dry-run'[Preview file transfer actions]' \
                '1: :_am_nodes' \
                '*: :_files'
            ;;
        move|mv)
            _arguments \
                $global_opts \
                '(-f --force)'{-f,--force}'[Allow moving even if some associated nodes are offline]' \
                '(-n --nodes)'{-n,--nodes}'[Restrict to specific comma-separated nodes]:nodes:' \
                '(--reconcile)'--reconcile'[Reconcile a remote node still at a historical path]:node:_am_nodes' \
                '(--history)'--history'[Show recorded move history]' \
                '(--dry-run)'--dry-run'[Preview relocation plan]' \
                '(-y --yes)'{-y,--yes}'[Skip confirmation prompt]' \
                '1:target:_files -/'
            ;;
        archive|bundle)
            _arguments \
                $global_opts \
                '(-i --with-ignored)'{-i,--with-ignored}'[Also archive gitignored files]' \
                '(--purge)'--purge'[Permanently purge local files instead of moving to Trash]' \
                '(-d --remove-dir --rmdir)'{-d,--remove-dir,--rmdir}'[Remove empty workspace directory after archiving]' \
                '(-f --force -y --yes)'{-f,--force,-y,--yes}'[Skip confirmation prompt]' \
                '(--ignore-checks)'--ignore-checks'[Skip remote/dirty pre-flight checks]' \
                '(--tui --ui --interactive)'{--tui,--ui,--interactive}'[Launch interactive TUI archive manager]' \
                '(--dry-run)'--dry-run'[Preview archive plan]' \
                '1:subcommand:(tui ui)'
            ;;
        unarchive|unbundle)
            _arguments \
                $global_opts \
                '(--from)'--from'[Restore specific timestamp version]:timestamp:' \
                '(-l --list)'{-l,--list}'[List available archived versions]' \
                '(-a --all)'{-a,--all}'[Show all archived repositories in tree view]' \
                '(--delete-bundle)'--delete-bundle'[Delete bundle after restoring]' \
                '(-f --force)'{-f,--force}'[Force restore into non-empty directory]' \
                '(--tui --ui --interactive)'{--tui,--ui,--interactive}'[Launch interactive TUI archive manager]' \
                '(--dry-run)'--dry-run'[Preview restore plan]' \
                '1:subcommand:(tui ui)'
            ;;
        file)
            if (( CURRENT == 2 )); then
                local -a file_commands
                file_commands=('push:Push files' 'pull:Pull files' 'node:Manage shared workspace nodes')
                _describe -t commands 'file command' file_commands
            elif [[ $words[2] == node ]]; then
                if (( CURRENT == 3 )); then
                    local -a file_node_commands
                    file_node_commands=('list:List bindings' 'ls:Alias for list' 'add:Associate nodes' 'default:Set default node' 'remove:Remove bindings' 'rm:Alias for remove')
                    _describe -t commands 'node command' file_node_commands
                else
                    _arguments $global_opts '*:node:_am_nodes'
                fi
            else
                _arguments $global_opts \
                    '--node[Remote node]:node:_am_nodes' \
                    '--proto[Transfer protocol]:protocol:(rsync tar)' \
                    '(-m --max-size)'{-m,--max-size}'[Maximum single file size]:size:' \
                    '-m0[Unlimited file size]' \
                    '(-s --skip-large)'{-s,--skip-large}'[Skip oversized files]' \
                    '(-f --force)'{-f,--force}'[Bypass size limit]' \
                    '--follow-symlinks[Copy symbolic link targets]' \
                    '--dry-run[Show files and sizes without transferring]' \
                    '*:path:_files'
            fi
            ;;
        git)
            local -a git_cmds
            git_cmds=(
                'sync:Safely sync workspace with remote node'
                'push:Push Git commits, untracked (-u), or ignored files (-i)'
                'pull:Pull Git commits, untracked (-u), or ignored files (-i)'
                'compare:Compare Git status and untracked files with remote node'
                'evac:Safely evacuate remote workspace to .trash'
                'restore:Restore previously evacuated workspace from .trash'
                'archive:Bundle repo to OneDrive and clean local dir (requires -f or [y/N])'
                'bundle:Backup repo as git bundle to OneDrive (keeps local dir intact)'
                'unarchive:Restore repo from OneDrive archive bundle'
                'unbundle:Alias for unarchive'
                'node:Manage workspace-scoped counterpart nodes'
            )
            if (( CURRENT == 2 )); then
                _describe -t git_cmds 'git subcommand' git_cmds
            else
                case $words[2] in
                sync)
                    _arguments \
                        $global_opts \
                        '(-w --watch)'{-w,--watch}'[Watch mode: periodically check and auto-sync]:seconds:' \
                '(-t --timeout)'{-t,--timeout}'[Watch timeout in minutes (default 120, 0=unlimited)]:minutes:' \
                        '(-u --untracked)'{-u,--untracked}'[Untracked files]:path:_files' \
                        '(-i --ignored)'{-i,--ignored}'[Ignored files]:path:_files' \
                        '(-b --branch)'{-b,--branch}'[Branch]:branch:' \
                        '(--dry-run)'--dry-run'[Preview actions]' \
                        '1: :_am_nodes' \
                        '*: :_files'
                    ;;
                push|pull)
                    _arguments \
                        $global_opts \
                        '(-b --branch)'{-b,--branch}'[Branch]:branch:' \
                        '(-u --untracked)'{-u,--untracked}'[Untracked files]:path:_files' \
                        '(-i --ignored)'{-i,--ignored}'[Ignored files]:path:_files' \
                        '(-m --max-size)'{-m,--max-size}'[Max size limit]:size:' \
                        '(-s --skip-large)'{-s,--skip-large}'[Skip large files]' \
                        '(-f --force)'{-f,--force}'[Force action]' \
                        '(--dry-run)'--dry-run'[Preview actions]' \
                        '1: :_am_nodes' \
                        '*: :_files'
                    ;;
                compare)
                    _arguments \
                        $global_opts \
                        '(-a --all)'{-a,--all}'[Compare across all associated nodes]' \
                        '(--json)'--json'[Output in JSON format]' \
                        '1: :_am_nodes'
                    ;;
                evac|evacuate)
                    _arguments \
                        $global_opts \
                        '(-f --force)'{-f,--force}'[Force evacuation]' \
                        '(--dry-run)'--dry-run'[Preview evacuation]' \
                        '1: :_am_nodes'
                    ;;
                restore)
                    _arguments \
                        $global_opts \
                        '(-f --force)'{-f,--force}'[Force restore even if remote destination exists]' \
                        '(-l --list)'{-l,--list}'[List restorable workspace backups in .trash]' \
                        '(--dry-run)'--dry-run'[Preview restore actions without moving files]' \
                        '(--from)'--from'[Specify trash backup directory name]:name:' \
                        '1: :_am_nodes'
                    ;;
                archive)
                    _arguments \
                        $global_opts \
                        '(-i --with-ignored)'{-i,--with-ignored}'[Additionally pack gitignored files]' \
                        '(--purge)'--purge'[Permanently delete local contents instead of Trash]' \
                        '(-d --remove-dir --rmdir)'{-d,--remove-dir,--rmdir}'[Remove empty workspace directory after archiving]' \
                        '(-f --force -y --yes)'{-f,--force,-y,--yes}'[Skip interactive delete confirmation]' \
                        '(--ignore-checks)'--ignore-checks'[Bypass remote/dirty-tree pre-flight checks]' \
                        '(--tui --ui --interactive)'{--tui,--ui,--interactive}'[Launch interactive TUI archive manager]' \
                        '(--dry-run)'--dry-run'[Preview archive plan without modifying files]' \
                        '1:subcommand:(tui ui)'
                    ;;
                bundle)
                    _arguments \
                        $global_opts \
                        '(-i --with-ignored)'{-i,--with-ignored}'[Additionally pack gitignored files]' \
                        '(--tui --ui --interactive)'{--tui,--ui,--interactive}'[Launch interactive TUI archive manager]' \
                        '(--dry-run)'--dry-run'[Preview backup plan without creating files]' \
                        '1:subcommand:(tui ui)'
                    ;;
                unarchive|unbundle)
                    _arguments \
                        $global_opts \
                        '(--from)'--from'[Restore specific timestamp version]:timestamp:' \
                        '(-l --list)'{-l,--list}'[List available archived versions]' \
                        '(-a --all)'{-a,--all}'[Show all archived repositories in tree view]' \
                        '(--delete-bundle)'--delete-bundle'[Delete bundle after restore]' \
                        '(-f --force)'{-f,--force}'[Overwrite non-empty target directory]' \
                        '(--tui --ui --interactive)'{--tui,--ui,--interactive}'[Launch interactive TUI archive manager]' \
                        '(--dry-run)'--dry-run'[Preview unarchive plan without modifying files]' \
                        '1:subcommand:(tui ui)'
                    ;;
                node)
                    local -a git_node_cmds
                    git_node_cmds=(
                        'default:View or set default counterpart node'
                        'add:Associate counterpart node(s) with workspace'
                        'remove:Disassociate counterpart node(s)'
                        'rm:Alias for remove'
                        'list:List associated counterpart nodes'
                        'status:Inspect status for default or specified node'
                        's:Alias for status'
                        'speed:Configure or view transfer size limits'
                        'slow:Set node to slow mode (1MB limit)'
                        'fast:Set node to fast mode (300MB limit)'
                        'grant:Grant SSH access from default node'
                        'revoke:Revoke SSH access from default node'
                    )
                    if (( CURRENT == 3 )); then
                        _describe -t git_node_cmds 'git node subcommand' git_node_cmds
                    else
                        case $words[3] in
                        default)
                            _arguments \
                                $global_opts \
                                '(--unset)'--unset'[Clear default node]' \
                                '1: :_am_nodes'
                            ;;
                        add|rm|remove)
                            _arguments \
                                $global_opts \
                                '*: :_am_nodes'
                            ;;
                        status|s)
                            _arguments \
                                $global_opts \
                                '(--ssh)'--ssh'[Display resolved local SSH config (HostName, User, Port, Proxy)]' \
                                '(-r --remote)'{-r,--remote}'[Probe remote host in real-time]' \
                                '(-t --trash)'{-t,--trash}'[List all trash contents in .trash]' \
                                '(--json)'--json'[Output in JSON format]' \
                                '1: :_am_nodes'
                            ;;
                        slow|fast|speed|max-size)
                            _arguments \
                                $global_opts \
                                '1: :_am_nodes'
                            ;;
                        grant|revoke)
                            _arguments \
                                $global_opts \
                                '1:target node:_am_nodes' \
                                '2:optional to node:_am_nodes'
                            ;;
                        esac
                    fi
                    ;;
                esac
            fi
            ;;
        ssh|et)
            _arguments \
                $global_opts \
                '(-c --command)'{-c,--command}'[Execute command inside remote workspace]:command:' \
                '1: :_am_nodes'
            ;;
        node)
            local -a node_cmds
            node_cmds=(
                'status:Display node overview and details'
                's:Alias for status'
                'speed:Configure transfer size limits (fast/slow/size)'
                'max-size:Alias for speed'
                'slow:Set node transfer limit to 1MB'
                'fast:Set node transfer limit to 300MB'
                'list:List all registered nodes'
                'ls:Alias for list'
                'add:Register target node into managed inventory'
                'remove:Remove node from managed inventory'
                'rm:Alias for remove'
                'grant:Authorize node A to access node B'
                'revoke:Revoke node A access to node B'
                'default:Get or set default node for current workspace (shortcut for am git node default)'
            )
            if (( CURRENT == 2 )); then
                _describe -t node_cmds 'node subcommand' node_cmds
            else
                case $words[2] in
                default)
                    _arguments $global_opts '1: :_am_nodes'
                    ;;
                status|s)
                    _arguments \
                        $global_opts \
                        '(-r --remote)'{-r,--remote}'[Probe remote host in real-time]' \
                        '(-t --trash)'{-t,--trash}'[List all trash contents in .trash]' \
                        '(--json)'--json'[Output in JSON format]' \
                        '1: :_am_nodes'
                    ;;
                speed|max-size|slow|fast)
                    _arguments \
                        $global_opts \
                        '1: :_am_nodes'
                    ;;
                list|ls)
                    _arguments \
                        $global_opts \
                        '(-a --auth)'{-a,--auth}'[Display SSH authorization matrix]' \
                        '(--check)'--check'[Probe remote authorized_keys concurrently]' \
                        '(--json)'--json'[Output in JSON format]' \
                        '1: :_am_nodes'
                    ;;
                add)
                    _arguments \
                        $global_opts \
                        '(--slow)'--slow'[Preset speed limit to 1MB]' \
                        '(--fast)'--fast'[Preset speed limit to 300MB]' \
                        '(-m --max-size)'{-m,--max-size}'[Custom size limit]:size:'
                    ;;
                rm|del|remove)
                    _arguments \
                        $global_opts \
                        '*: :_am_nodes'
                    ;;
                grant|revoke)
                    _arguments \
                        $global_opts \
                        '1:source node:_am_nodes' \
                        '2:target node:_am_nodes'
                    ;;
                esac
            fi
            ;;
        grant|revoke)
            _arguments \
                $global_opts \
                '1:source node:_am_nodes' \
                '2:target node:_am_nodes'
            ;;
        session)
            if (( CURRENT == 2 )); then
                local -a session_cmds
                session_cmds=(
                    'list:List AI Agent sessions for current workspace or specified directory'
                    'ls:Alias for list'
                    'grep:Search for keyword across Agent session transcripts and messages'
                    'fuzzy:Expand query via local Ollama LLM and search sessions semantically'
                    'resume:Resume an Agent session by ID'
                    'tui:Launch interactive TUI session browser'
                    'ui:Alias for tui'
                )
                _describe -t session_cmds 'subcommand' session_cmds
            else
                case $words[2] in
                list|ls)
                    _arguments \
                        $global_opts \
                        '(-a --all)'{-a,--all}'[Scan all active workspaces]' \
                        '(-p --product --agent)'{-p,--product,--agent}'[Filter by product (antigravity/codex/devin)]:product:(antigravity codex devin)' \
                        '(-q --query)'{-q,--query}'[Filter sessions by keyword]:query:' \
                        '(--interactive --tui --ui --ui)'{--interactive,--tui,--ui}'[Interactive TUI session explorer]' \
                        '(--json)'--json'[Output in JSON format]' \
                        '1:directory:_files -/'
                    ;;
                grep)
                    _arguments \
                        $global_opts \
                        '(-a --all)'{-a,--all}'[Search across all active workspaces]' \
                        '(-i --ignore-case)'{-i,--ignore-case}'[Case-insensitive matching]' \
                        '(-s --case-sensitive)'{-s,--case-sensitive}'[Case-sensitive matching]' \
                        '(-l --files-with-matches)'{-l,--files-with-matches}'[Only print matching session summary]' \
                        '(-m --max-count)'{-m,--max-count}'[Max matches per session]:count:' \
                        '(-C --context)'{-C,--context}'[Context radius around match]:chars:' \
                        '(-p --product --agent)'{-p,--product,--agent}'[Filter by product (antigravity/codex/devin)]:product:(antigravity codex devin)' \
                        '(--interactive --tui --ui --ui)'{--interactive,--tui,--ui}'[Interactive TUI session explorer]' \
                        '(--json)'--json'[Output in JSON format]' \
                        '1:keyword:' \
                        '2:directory:_files -/'
                    ;;
                fuzzy)
                    _arguments \
                        $global_opts \
                        '(-a --all)'{-a,--all}'[Search across all active workspaces]' \
                        '(-l --files-with-matches)'{-l,--files-with-matches}'[Only print matching session summary]' \
                        '(-m --max-count)'{-m,--max-count}'[Max matches per session]:count:' \
                        '(-C --context)'{-C,--context}'[Context radius around match]:chars:' \
                        '(-p --product --agent)'{-p,--product,--agent}'[Filter by product (antigravity/codex/devin)]:product:(antigravity codex devin)' \
                        '(--interactive --tui --ui --ui)'{--interactive,--tui,--ui}'[Interactive TUI session explorer]' \
                        '(--json)'--json'[Output in JSON format]' \
                        '1:query:' \
                        '2:directory:_files -/'
                    ;;
                esac
            fi
            ;;
        sessions|ss)
            if (( CURRENT == 2 )) && [[ "$words[2]" != -* ]]; then
                local -a ss_cmds
                ss_cmds=(
                    'list:List AI Agent sessions'
                    'ls:Alias for list'
                    'grep:Search for keyword across Agent sessions'
                    'fuzzy:Expand query via local Ollama LLM and search sessions semantically'
                    'resume:Resume an Agent session by ID'
                    'tui:Launch interactive TUI session browser'
                    'ui:Alias for tui'
                )
                _describe -t ss_cmds 'subcommand' ss_cmds
            fi
            if [[ "$words[2]" == "grep" ]]; then
                _arguments \
                    $global_opts \
                    '(-a --all)'{-a,--all}'[Search across all active workspaces]' \
                    '(-i --ignore-case)'{-i,--ignore-case}'[Case-insensitive matching]' \
                    '(-s --case-sensitive)'{-s,--case-sensitive}'[Case-sensitive matching]' \
                    '(-l --files-with-matches)'{-l,--files-with-matches}'[Only print matching session summary]' \
                    '(-m --max-count)'{-m,--max-count}'[Max matches per session]:count:' \
                    '(-C --context)'{-C,--context}'[Context radius around match]:chars:' \
                    '(-p --product --agent)'{-p,--product,--agent}'[Filter by product (antigravity/codex/devin)]:product:(antigravity codex devin)' \
                    '(--interactive --tui --ui --ui)'{--interactive,--tui,--ui}'[Interactive TUI session explorer]' \
                    '(--json)'--json'[Output in JSON format]' \
                    '1:keyword:' \
                    '2:directory:_files -/'
            elif [[ "$words[2]" == "fuzzy" ]]; then
                _arguments \
                    $global_opts \
                    '(-a --all)'{-a,--all}'[Search across all active workspaces]' \
                    '(-l --files-with-matches)'{-l,--files-with-matches}'[Only print matching session summary]' \
                    '(-m --max-count)'{-m,--max-count}'[Max matches per session]:count:' \
                    '(-C --context)'{-C,--context}'[Context radius around match]:chars:' \
                    '(-p --product --agent)'{-p,--product,--agent}'[Filter by product (antigravity/codex/devin)]:product:(antigravity codex devin)' \
                    '(--interactive --tui --ui --ui)'{--interactive,--tui,--ui}'[Interactive TUI session explorer]' \
                    '(--json)'--json'[Output in JSON format]' \
                    '1:query:' \
                    '2:directory:_files -/'
            else
                _arguments \
                    $global_opts \
                    '(-a --all)'{-a,--all}'[Scan all active workspaces]' \
                    '(-p --product --agent)'{-p,--product,--agent}'[Filter by product (antigravity/codex/devin)]:product:(antigravity codex devin)' \
                    '(-q --query)'{-q,--query}'[Filter sessions by keyword]:query:' \
                    '(--interactive --tui --ui --ui)'{--interactive,--tui,--ui}'[Interactive TUI session explorer]' \
                    '(--json)'--json'[Output in JSON format]' \
                    '1:directory:_files -/'
            fi
            ;;
        action|actions|as)
            if (( CURRENT == 2 )); then
                local -a action_cmds
                action_cmds=(
                    'ui:Launch interactive clickable button dashboard'
                    'tui:Alias for ui'
                    'list:List discovered actions'
                    'ls:Alias for list'
                    'run:Run a discovered action directly'
                )
                _describe -t action_cmds 'action subcommand' action_cmds
            elif [[ $words[2] == "list" || $words[2] == "ls" ]]; then
                _arguments $global_opts '(--json)'--json'[Output actions as JSON]'
            fi
            ;;
        hc|herdr)
            if (( CURRENT == 2 )); then
                local -a hc_cmds
                hc_cmds=(
                    'probe:Inspect basic info of a Herdr pane/terminal'
                    'read:Print screen and history of a Herdr pane/terminal'
                    'send:Send text to a Herdr pane/terminal with optional loop & delays'
                    'space:Manage the current Herdr space (exit, close)'
                    'exit:Alias for am hc space exit'
                )
                _describe -t hc_cmds 'hc subcommand' hc_cmds
            else
                case $words[2] in
                probe)
                    _arguments \
                        $global_opts \
                        '(--json)'--json'[Output combined JSON metadata]' \
                        '1:target:(p partner)'
                    ;;
                read)
                    _arguments \
                        $global_opts \
                        '(--lines -n)'{--lines,-n}'[Lines of history above screen]:lines:' \
                        '(--json)'--json'[JSON output]' \
                        '1:target:(p partner)'
                    ;;
                send)
                    _arguments \
                        $global_opts \
                        '(-t --target)'{-t,--target}'[Target panel/terminal]:target:(p partner)' \
                        '(-f --file)'{-f,--file}'[Read message content from file]:file:_files' \
                        '(-d --delay)'{-d,--delay}'[Wait before sending the first message]:duration:' \
                        '(-i --interval)'{-i,--interval}'[Wait between consecutive sends]:duration:' \
                        '(-n --count)'{-n,--count}'[Repeat count (0=infinite)]:count:' \
                        '(--loop)'--loop'[Repeat indefinitely]' \
                        '(--stop-on-error)'--stop-on-error'[Abort loop on first send failure]' \
                        '(-w --wait)'{-w,--wait}'[Wait for the turn to finish (optional timeout)]::seconds:' \
                        '(--force)'--force'[Pass --force to hc send]' \
                        '(--if)'--if'[Only send if status matches]:status:(idle working)' \
                        '(--json)'--json'[JSON output]' \
                        '1:message:'
                    ;;
                space)
                    if (( CURRENT == 3 )); then
                        local -a space_cmds
                        space_cmds=(
                            'exit:Exit all other terminals in current space, then exit self'
                            'close:Alias for exit'
                        )
                        _describe -t space_cmds 'space subcommand' space_cmds
                    elif [[ $words[3] == "exit" || $words[3] == "close" ]]; then
                        _arguments \
                            $global_opts \
                            '(-y --yes)'{-y,--yes}'[Skip confirmation prompt]' \
                            '(--timeout)'--timeout'[Max wait time for other terminals to exit]:duration:'
                    fi
                    ;;
                exit)
                    _arguments \
                        $global_opts \
                        '(-y --yes)'{-y,--yes}'[Skip confirmation prompt]' \
                        '(--timeout)'--timeout'[Max wait time for other terminals to exit]:duration:'
                    ;;
                esac
            fi
            ;;
        config)
            if (( CURRENT == 2 )); then
                local -a config_cmds
                config_cmds=(
                    'list:List all global config keys and values'
                    'get:Get a config key value'
                    'set:Set a config key value'
                    'unset:Reset a config key to default'
                    'ollama-url:Ollama API base URL'
                    'ollama-model:Ollama model name'
                    'ollama-thinking:Enable Ollama thinking mode (true/false)'
                    'ollama-timeout:Ollama request timeout in seconds'
                    'fuzzy-max-terms:Max expanded terms for session fuzzy'
                    'shelf-root:Shelf storage root directory (default ~/OneDrive/shelf)'
                    'shelf-tree-threshold:Auto-switch shelf TUI to tree view above N items (default 30)'
                )
                _describe -t config_cmds 'config action or key' config_cmds
            elif (( CURRENT == 3 )); then
                case $words[2] in
                get|set|unset)
                    local -a config_keys
                    config_keys=(
                        'ollama-url:Ollama API base URL'
                        'ollama-model:Ollama model name'
                        'ollama-thinking:Enable Ollama thinking mode (true/false)'
                        'ollama-timeout:Ollama request timeout in seconds'
                        'fuzzy-max-terms:Max expanded terms for session fuzzy'
                        'shelf-root:Shelf storage root directory (default ~/OneDrive/shelf)'
                        'shelf-tree-threshold:Auto-switch shelf TUI to tree view above N items (default 30)'
                    'shelf-tree-threshold:Auto-switch shelf TUI to tree view above N items (default 30)'
                    )
                    _describe -t config_keys 'config key' config_keys
                    ;;
                ollama-thinking)
                    _values 'boolean' true false
                    ;;
                esac
            elif (( CURRENT == 4 )) && [[ "$words[2]" == "set" ]] && [[ "$words[3]" == "ollama-thinking" ]]; then
                _values 'boolean' true false
            fi
            ;;
        shelf|sh)
            if (( CURRENT == 2 )); then
                local -a shelf_cmds
                shelf_cmds=(
                    'scan:Discover deliverables in current workspace'
                    'add:Publish a file or site directory to the shelf'
                    'update:Re-pack/copy items whose source hash changed'
                    'remove:Remove an item from the shelf'
                    'rm:Alias for remove'
                    'rename:Rename a shelved item'
                    'mv:Alias for rename'
                    'move:Alias for rename'
                    'list:List shelved items'
                    'ls:Alias for list'
                    'tui:Launch interactive shelf TUI'
                    'ui:Alias for tui'
                )
                _describe -t shelf_cmds 'shelf subcommand' shelf_cmds
            else
                case $words[2] in
                add)
                    _arguments $global_opts '(-n --name --as)'{-n,--name,--as}'[Custom shelf name]:name:' '(--whole-dir)'--whole-dir'[Pack whole parent directory]' '(-f --force)'{-f,--force}'[Overwrite existing]' '1:source:_files'
                    ;;
                update)
                    _arguments $global_opts '(-a --all)'{-a,--all}'[Update across all workspaces]' '(-f --force)'{-f,--force}'[Force re-pack]' '1:name:'
                    ;;
                remove|rm)
                    _arguments $global_opts '(--keep-file)'--keep-file'[Keep physical file]' '1:name:'
                    ;;
                scan|list|ls)
                    _arguments $global_opts '(-a --all)'{-a,--all}'[Include all workspaces]' '(--json)'--json'[Output in JSON format]'
                    ;;
                tui|ui)
                    _arguments $global_opts '(-a --all)'{-a,--all}'[Include all workspaces]' '(--tree-threshold)'--tree-threshold'[Auto-switch to tree view above N items]:count:'
                    ;;
                esac
            fi
            ;;
        completion)
            _arguments \
                $global_opts \
                '1:shell:(bash zsh)'
            ;;
        install)
            _arguments \
                $global_opts \
                '(--zsh)'--zsh'[Install Zsh completion only]' \
                '(--bash)'--bash'[Install Bash completion only]' \
                '(--dry-run)'--dry-run'[Preview actions without modifying files]' \
                '(--uninstall)'--uninstall'[Remove shell completion configurations]'
            ;;
        esac
        ;;
    esac
}

if [ -n "$ZSH_VERSION" ]; then
    if ! type compdef >/dev/null 2>&1; then
        autoload -Uz compinit && compinit -C 2>/dev/null || compinit 2>/dev/null || true
    fi
    if type compdef >/dev/null 2>&1; then
        compdef _am am
    fi
fi
`
}

// GenBashCompletion returns the complete Bash completion script.
func GenBashCompletion() string {
	return `# ------------------------------------------------------------------------------
# Bash completion script for agents-management (am)
# Generated automatically by 'am completion bash' or 'am install'
# ------------------------------------------------------------------------------

_am_get_nodes() {
    local nodes=""
    if command -v am >/dev/null 2>&1; then
        nodes=$(am __complete nodes 2>/dev/null)
    fi
    if [ -z "$nodes" ] && [ -f "$HOME/.config/agents-management/nodes.json" ]; then
        nodes=$(grep -o '"name": "[^"]*"' "$HOME/.config/agents-management/nodes.json" 2>/dev/null | cut -d'"' -f4)
    fi
    echo "$nodes"
}

_am_completion() {
    local cur prev words cword
    if declare -F _init_completion >/dev/null 2>&1; then
        _init_completion || return
    else
        COMPREPLY=()
        cur="${COMP_WORDS[COMP_CWORD]}"
        prev="${COMP_WORDS[COMP_CWORD-1]}"
        words=("${COMP_WORDS[@]}")
        cword=$COMP_CWORD
    fi

    local commands="status s sync git file push pull move mv archive bundle unarchive unbundle ssh et node grant revoke session sessions ss shelf sh action actions as config install completion version help"
    if command -v hc >/dev/null 2>&1; then
        commands="$commands hc herdr"
    fi
    local nodes=$(_am_get_nodes)

    if [ $cword -eq 1 ]; then
        if [[ "$cur" == -* ]]; then
            COMPREPLY=($(compgen -W "-h --help -v --verbose -q --quiet --version" -- "$cur"))
        else
            COMPREPLY=($(compgen -W "$commands" -- "$cur"))
        fi
        return 0
    fi

    local cmd="${words[1]}"

    case "$cmd" in
    status|s)
        if [[ "$cur" == -* ]]; then
            COMPREPLY=($(compgen -W "-a --all --json -h --help" -- "$cur"))
        else
            COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
        fi
        ;;
    sync)
        if [[ "$cur" == -* ]]; then
            COMPREPLY=($(compgen -W "-w --watch -t --timeout -u --untracked -i --ignored -b --branch --dry-run -h --help" -- "$cur"))
        elif [[ "$prev" == "-u" || "$prev" == "--untracked" || "$prev" == "-i" || "$prev" == "--ignored" ]]; then
            COMPREPLY=($(compgen -f -- "$cur"))
        else
            COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
        fi
        ;;
    push|pull)
        if [[ "$cur" == -* ]]; then
            COMPREPLY=($(compgen -W "-b --branch -u --untracked -i --ignored -m --max-size -s --skip-large -f --force --dry-run -h --help" -- "$cur"))
        elif [[ "$prev" == "-u" || "$prev" == "--untracked" || "$prev" == "-i" || "$prev" == "--ignored" ]]; then
            COMPREPLY=($(compgen -f -- "$cur"))
        else
            COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
        fi
        ;;
    file)
        if [ $cword -eq 2 ]; then
            COMPREPLY=($(compgen -W "push pull node -h --help" -- "$cur"))
        elif [[ "${words[2]}" == node ]]; then
            if [ $cword -eq 3 ]; then
                COMPREPLY=($(compgen -W "list ls add default remove rm -h --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
            fi
        elif [[ "$prev" == --node ]]; then
            COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
        elif [[ "$prev" == --proto ]]; then
            COMPREPLY=($(compgen -W "rsync tar" -- "$cur"))
        elif [[ "$prev" == -m || "$prev" == --max-size ]]; then
            COMPREPLY=()
        elif [[ "$cur" == -* ]]; then
            COMPREPLY=($(compgen -W "--node --proto -m --max-size -m0 -s --skip-large -f --force --follow-symlinks --dry-run -h --help" -- "$cur"))
        else
            COMPREPLY=($(compgen -f -- "$cur"))
        fi
        ;;
    git)
        local git_cmds="sync push pull compare evac evacuate restore archive bundle unarchive unbundle node"
        if [ $cword -eq 2 ]; then
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-h --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "$git_cmds" -- "$cur"))
            fi
            return 0
        fi

        local git_subcmd="${words[2]}"
        case "$git_subcmd" in
        sync)
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-w --watch -t --timeout -u --untracked -i --ignored -b --branch --dry-run -h --help" -- "$cur"))
            elif [[ "$prev" == "-u" || "$prev" == "--untracked" || "$prev" == "-i" || "$prev" == "--ignored" ]]; then
                COMPREPLY=($(compgen -f -- "$cur"))
            else
                COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
            fi
            ;;
        push|pull)
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-b --branch -u --untracked -i --ignored -m --max-size -s --skip-large -f --force --dry-run -h --help" -- "$cur"))
            elif [[ "$prev" == "-u" || "$prev" == "--untracked" || "$prev" == "-i" || "$prev" == "--ignored" ]]; then
                COMPREPLY=($(compgen -f -- "$cur"))
            else
                COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
            fi
            ;;
        compare)
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-a --all --json -h --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
            fi
            ;;
        evac|evacuate)
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-f --force --dry-run -h --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
            fi
            ;;
        restore)
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-f --force -l --list --dry-run --from -h --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
            fi
            ;;
        archive)
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-i --with-ignored --purge -d --remove-dir --rmdir -f --force -y --yes --ignore-checks --tui --ui --interactive --dry-run -h --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "tui ui" -- "$cur"))
            fi
            ;;
        bundle)
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-i --with-ignored --tui --ui --interactive --dry-run -h --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "tui ui" -- "$cur"))
            fi
            ;;
        unarchive|unbundle)
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "--from -l --list -a --all --delete-bundle -f --force --tui --ui --interactive --dry-run -h --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "tui ui" -- "$cur"))
            fi
            ;;
        node)
            local git_node_cmds="default add remove rm list ls status s speed max-size slow fast grant revoke"
            if [ $cword -eq 3 ]; then
                COMPREPLY=($(compgen -W "$git_node_cmds" -- "$cur"))
            else
                case "${words[3]}" in
                default)
                    if [[ "$cur" == -* ]]; then
                        COMPREPLY=($(compgen -W "--unset -h --help" -- "$cur"))
                    else
                        COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
                    fi
                    ;;
                add|rm|remove)
                    COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
                    ;;
                status|s)
                    if [[ "$cur" == -* ]]; then
                        COMPREPLY=($(compgen -W "--ssh -r --remote -t --trash --json -h --help" -- "$cur"))
                    else
                        COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
                    fi
                    ;;
                speed|max-size|slow|fast|grant|revoke)
                    COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
                    ;;
                esac
            fi
            ;;
        esac
        ;;
    node)
        local node_cmds="status s speed max-size slow fast list ls add remove rm del grant revoke default"
        if [ $cword -eq 2 ]; then
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-h --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "$node_cmds" -- "$cur"))
            fi
            return 0
        fi

        local node_subcmd="${words[2]}"
        case "$node_subcmd" in
        status|s)
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "--ssh -r --remote -t --trash --json -h --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
            fi
            ;;
        speed|max-size|slow|fast)
            COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
            ;;
        list|ls)
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-a --auth --check --json -h --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
            fi
            ;;
        add)
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "--slow --fast -m --max-size -h --help" -- "$cur"))
            fi
            ;;
        rm|remove|del)
            COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
            ;;
        grant|revoke)
            COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
            ;;
        esac
        ;;
    ssh|et)
        if [[ "$cur" == -* ]]; then
            COMPREPLY=($(compgen -W "-c --command -h --help" -- "$cur"))
        else
            COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
        fi
        ;;
    grant|revoke)
        COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
        ;;
    session)
        if [ $cword -eq 2 ]; then
            COMPREPLY=($(compgen -W "list ls grep fuzzy resume tui ui -h --help" -- "$cur"))
        elif [ $cword -ge 3 ]; then
            case "${words[2]}" in
            list|ls)
                if [[ "$cur" == -* ]]; then
                    COMPREPLY=($(compgen -W "-a --all -p --product --agent -q --query --interactive --tui --ui --json -h --help" -- "$cur"))
                elif [[ "$prev" == "-p" || "$prev" == "--product" || "$prev" == "--agent" ]]; then
                    COMPREPLY=($(compgen -W "antigravity codex devin" -- "$cur"))
                else
                    COMPREPLY=($(compgen -d -- "$cur"))
                fi
                ;;
            grep)
                if [[ "$cur" == -* ]]; then
                    COMPREPLY=($(compgen -W "-a --all -i --ignore-case -s --case-sensitive -l --files-with-matches -m --max-count -C --context -p --product --agent --interactive --tui --ui --json -h --help" -- "$cur"))
                elif [[ "$prev" == "-p" || "$prev" == "--product" || "$prev" == "--agent" ]]; then
                    COMPREPLY=($(compgen -W "antigravity codex devin" -- "$cur"))
                else
                    COMPREPLY=($(compgen -d -- "$cur"))
                fi
                ;;
            fuzzy)
                if [[ "$cur" == -* ]]; then
                    COMPREPLY=($(compgen -W "-a --all -l --files-with-matches -m --max-count -C --context -p --product --agent --interactive --tui --ui --json -h --help" -- "$cur"))
                elif [[ "$prev" == "-p" || "$prev" == "--product" || "$prev" == "--agent" ]]; then
                    COMPREPLY=($(compgen -W "antigravity codex devin" -- "$cur"))
                else
                    COMPREPLY=($(compgen -d -- "$cur"))
                fi
                ;;
            esac
        fi
        ;;
    sessions|ss)
        if [[ "${words[2]}" == "grep" ]]; then
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-a --all -i --ignore-case -s --case-sensitive -l --files-with-matches -m --max-count -C --context -p --product --agent --interactive --tui --ui --json -h --help" -- "$cur"))
            elif [[ "$prev" == "-p" || "$prev" == "--product" || "$prev" == "--agent" ]]; then
                COMPREPLY=($(compgen -W "antigravity codex devin" -- "$cur"))
            else
                COMPREPLY=($(compgen -d -- "$cur"))
            fi
        elif [[ "${words[2]}" == "fuzzy" ]]; then
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-a --all -l --files-with-matches -m --max-count -C --context -p --product --agent --interactive --tui --ui --json -h --help" -- "$cur"))
            elif [[ "$prev" == "-p" || "$prev" == "--product" || "$prev" == "--agent" ]]; then
                COMPREPLY=($(compgen -W "antigravity codex devin" -- "$cur"))
            else
                COMPREPLY=($(compgen -d -- "$cur"))
            fi
        else
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-a --all -p --product --agent -q --query --interactive --tui --ui --json -h --help" -- "$cur"))
            elif [[ "$prev" == "-p" || "$prev" == "--product" || "$prev" == "--agent" ]]; then
                COMPREPLY=($(compgen -W "antigravity codex devin" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "list ls grep fuzzy" -- "$cur") $(compgen -d -- "$cur"))
            fi
        fi
        ;;
    config)
        if [ $cword -eq 2 ]; then
            COMPREPLY=($(compgen -W "list get set unset ollama-url ollama-model ollama-thinking ollama-timeout fuzzy-max-terms shelf-root shelf-tree-threshold -h --help" -- "$cur"))
        elif [ $cword -eq 3 ]; then
            case "${words[2]}" in
            get|set|unset)
                COMPREPLY=($(compgen -W "ollama-url ollama-model ollama-thinking ollama-timeout fuzzy-max-terms shelf-root shelf-tree-threshold" -- "$cur"))
                ;;
            ollama-thinking)
                COMPREPLY=($(compgen -W "true false" -- "$cur"))
                ;;
            esac
        elif [ $cword -eq 4 ] && [[ "${words[2]}" == "set" ]] && [[ "${words[3]}" == "ollama-thinking" ]]; then
            COMPREPLY=($(compgen -W "true false" -- "$cur"))
        fi
        ;;
    completion)
        COMPREPLY=($(compgen -W "bash zsh" -- "$cur"))
        ;;
    install)
        COMPREPLY=($(compgen -W "--zsh --bash --dry-run --uninstall -h --help" -- "$cur"))
        ;;
    move|mv)
        if [[ "$cur" == -* ]]; then
            COMPREPLY=($(compgen -W "-f --force -n --nodes --reconcile --history --dry-run -y --yes -h --help" -- "$cur"))
        elif [[ "$prev" == "--reconcile" || "$prev" == "-n" || "$prev" == "--nodes" ]]; then
            COMPREPLY=($(compgen -W "$nodes" -- "$cur"))
        else
            COMPREPLY=($(compgen -d -- "$cur"))
        fi
        ;;
    archive|bundle)
        if [[ "$cur" == -* ]]; then
            COMPREPLY=($(compgen -W "-i --with-ignored --purge -d --remove-dir --rmdir -f --force -y --yes --ignore-checks --tui --ui --interactive --dry-run -h --help" -- "$cur"))
        else
            COMPREPLY=($(compgen -W "tui ui" -- "$cur"))
        fi
        ;;
    unarchive|unbundle)
        if [[ "$cur" == -* ]]; then
            COMPREPLY=($(compgen -W "--from -l --list -a --all --delete-bundle -f --force --tui --ui --interactive --dry-run -h --help" -- "$cur"))
        else
            COMPREPLY=($(compgen -W "tui ui" -- "$cur"))
        fi
        ;;
    shelf|sh)
        if [ $cword -eq 2 ]; then
            COMPREPLY=($(compgen -W "scan add update remove rm rename mv move list ls tui ui -h --help" -- "$cur"))
        elif [[ "$cur" == -* ]]; then
            COMPREPLY=($(compgen -W "-n --name --as --whole-dir -a --all -f --force --keep-file --json -h --help" -- "$cur"))
        else
            COMPREPLY=($(compgen -f -- "$cur"))
        fi
        ;;
    action|actions|as)
        if [ $cword -eq 2 ]; then
            COMPREPLY=($(compgen -W "ui tui list ls run -h --help" -- "$cur"))
        elif [[ "${words[2]}" == "list" || "${words[2]}" == "ls" ]] && [[ "$cur" == -* ]]; then
            COMPREPLY=($(compgen -W "--json -h --help" -- "$cur"))
        fi
        ;;
    hc|herdr)
        if [ $cword -eq 2 ]; then
            COMPREPLY=($(compgen -W "probe read send space exit -h --help" -- "$cur"))
        elif [ "${words[2]}" = "exit" ]; then
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-y --yes --timeout -h --help" -- "$cur"))
            fi
        elif [ "${words[2]}" = "space" ]; then
            if [ $cword -eq 3 ]; then
                COMPREPLY=($(compgen -W "exit close -h --help" -- "$cur"))
            elif [[ "${words[3]}" == "exit" || "${words[3]}" == "close" ]] && [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-y --yes --timeout -h --help" -- "$cur"))
            fi
        elif [ "${words[2]}" = "probe" ]; then
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "--json -h --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "p partner" -- "$cur"))
            fi
        elif [ "${words[2]}" = "read" ]; then
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "--lines -n --json -h --help" -- "$cur"))
            else
                COMPREPLY=($(compgen -W "p partner" -- "$cur"))
            fi
        elif [ "${words[2]}" = "send" ]; then
            if [[ "$cur" == -* ]]; then
                COMPREPLY=($(compgen -W "-t --target -f --file -d --delay -i --interval -n --count --loop --stop-on-error -w --wait --force --if --json -h --help" -- "$cur"))
            elif [[ "$prev" == "--target" || "$prev" == "-t" ]]; then
                COMPREPLY=($(compgen -W "p partner" -- "$cur"))
            elif [[ "$prev" == "--file" || "$prev" == "-f" ]]; then
                COMPREPLY=($(compgen -f -- "$cur"))
            elif [[ "$prev" == "--if" ]]; then
                COMPREPLY=($(compgen -W "idle working" -- "$cur"))
            fi
        fi
        ;;
    esac

    return 0
}

if type complete >/dev/null 2>&1; then
    complete -F _am_completion am
fi
`
}
