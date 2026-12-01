package nodestatus

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"agents_management/internal/config"
	"agents_management/internal/evac"
	"agents_management/internal/runner"
	"agents_management/internal/ui"
)

var validNodeNameRegexp = regexp.MustCompile(`^[a-zA-Z0-9_\-\.]+$`)

// ValidateNodeName validates the node-name format.
func ValidateNodeName(name string) error {
	if name == "" {
		return fmt.Errorf("node name cannot be empty")
	}
	if !validNodeNameRegexp.MatchString(name) {
		return fmt.Errorf("invalid node name %q: must contain only alphanumeric characters, underscores, dashes, or dots", name)
	}
	return nil
}

// RepoAssociation describes a workspace associated with a node.
type RepoAssociation struct {
	RelPath   string `json:"rel_path"`
	IsDefault bool   `json:"is_default"`
}

// NodePermissions contains inbound and outbound grants from the local ledger.
type NodePermissions struct {
	OutboundGrants []config.GrantRecord `json:"outbound_grants"` // Peers this node can access.
	InboundGrants  []config.GrantRecord `json:"inbound_grants"`  // Peers that can access this node.
}

// RemoteKeyInfo describes a key parsed from remote authorized_keys.
type RemoteKeyInfo struct {
	KeyType     string `json:"key_type"`
	Fingerprint string `json:"fingerprint"`
	Comment     string `json:"comment,omitempty"`
	Managed     bool   `json:"managed"`
	FromNode    string `json:"from_node,omitempty"`
	GrantedAt   string `json:"granted_at,omitempty"`
}

// HostKeyInfo describes the target node's own public key.
type HostKeyInfo struct {
	KeyType     string `json:"key_type"`
	Fingerprint string `json:"fingerprint"`
	Comment     string `json:"comment,omitempty"`
	Path        string `json:"path,omitempty"`
}

// RemoteNodeInfo contains live remote inspection results.
type RemoteNodeInfo struct {
	OS             string          `json:"os"`
	HostKey        *HostKeyInfo    `json:"host_key,omitempty"`
	WorksRepos     []string        `json:"works_repos"`
	AuthorizedKeys []RemoteKeyInfo `json:"authorized_keys"`
	Error          string          `json:"error,omitempty"`
}

// SSHConfigInfo contains connection settings resolved locally through ssh -G.
type SSHConfigInfo struct {
	HostName      string   `json:"hostname,omitempty"`
	User          string   `json:"user,omitempty"`
	Port          string   `json:"port,omitempty"`
	IdentityFiles []string `json:"identity_files,omitempty"`
	ProxyJump     string   `json:"proxy_jump,omitempty"`
	ProxyCommand  string   `json:"proxy_command,omitempty"`
	ControlMaster string   `json:"control_master,omitempty"`
	ForwardAgent  string   `json:"forward_agent,omitempty"`
	Error         string   `json:"error,omitempty"`
}

// NodeStatusReport combines local and remote state for a target node.
type NodeStatusReport struct {
	Node            string            `json:"node"`
	IsRegistered    bool              `json:"is_registered"`
	AddedAt         string            `json:"added_at,omitempty"`
	MaxSize         string            `json:"max_size"`
	SpeedProfile    string            `json:"speed_profile"`
	AssociatedRepos []RepoAssociation `json:"associated_repos"`
	Permissions     NodePermissions   `json:"permissions"`
	SSHConfig       *SSHConfigInfo    `json:"ssh_config,omitempty"`
	Remote          *RemoteNodeInfo   `json:"remote,omitempty"`
	Trash           []evac.TrashEntry `json:"trash,omitempty"`
}

// Inspector collects comprehensive node status.
type Inspector struct {
	Runner *runner.Runner
	Cfg    *config.Manager
}

// New creates an Inspector.
func New(r *runner.Runner, cfg *config.Manager) *Inspector {
	return &Inspector{
		Runner: r,
		Cfg:    cfg,
	}
}

// Options configures node inspection.
type Options struct {
	Node       string
	SSH        bool
	Remote     bool
	Trash      bool
	JSON       bool
	TimeoutSec int
}

// Inspect collects and prints the specified node's status.
func (i *Inspector) Inspect(opts Options) error {
	if err := ValidateNodeName(opts.Node); err != nil {
		return err
	}

	report, err := i.BuildReport(opts)
	if err != nil {
		return err
	}

	if opts.JSON {
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return fmt.Errorf("failed to marshal json: %w", err)
		}
		fmt.Println(string(data))
		return nil
	}

	PrintReport(report)
	return nil
}

// BuildReport gathers report data in local or remote mode.
func (i *Inspector) BuildReport(opts Options) (*NodeStatusReport, error) {
	node := opts.Node

	maxSize := i.Cfg.GetNodeMaxSize(node)
	report := &NodeStatusReport{
		Node:            node,
		MaxSize:         maxSize,
		SpeedProfile:    config.FormatSpeedProfile(maxSize),
		AssociatedRepos: []RepoAssociation{},
		Permissions: NodePermissions{
			OutboundGrants: []config.GrantRecord{},
			InboundGrants:  []config.GrantRecord{},
		},
	}

	// 1. Check registration in nodes.json.
	managedNodes, err := i.Cfg.LoadNodes()
	if err == nil {
		for _, n := range managedNodes {
			if n.Name == node {
				report.IsRegistered = true
				report.AddedAt = n.AddedAt
				break
			}
		}
	}

	// 2. Find associated local workspace repositories.
	settings, err := i.Cfg.LoadSettings()
	if err == nil && settings.Workspaces != nil {
		for relPath, ws := range settings.Workspaces {
			isAssociated := false
			if ws.DefaultNode == node {
				isAssociated = true
			} else {
				for _, n := range ws.Nodes {
					if n == node {
						isAssociated = true
						break
					}
				}
			}

			if isAssociated {
				report.AssociatedRepos = append(report.AssociatedRepos, RepoAssociation{
					RelPath:   relPath,
					IsDefault: ws.DefaultNode == node,
				})
			}
		}

		// Sort paths alphabetically.
		sort.Slice(report.AssociatedRepos, func(a, b int) bool {
			return report.AssociatedRepos[a].RelPath < report.AssociatedRepos[b].RelPath
		})
	}

	// 3. Check the authorization ledger.
	ledger, err := i.Cfg.LoadLedger()
	if err == nil && ledger.Grants != nil {
		for _, g := range ledger.Grants {
			if g.From == node {
				report.Permissions.OutboundGrants = append(report.Permissions.OutboundGrants, g)
			}
			if g.To == node {
				report.Permissions.InboundGrants = append(report.Permissions.InboundGrants, g)
			}
		}
	}

	// 4. Configure timeouts for remote inspection and trash discovery.
	if opts.Remote || opts.Trash {
		if opts.TimeoutSec > 0 {
			i.Runner.ConnectTimeout = opts.TimeoutSec
		} else if i.Runner.ConnectTimeout == 0 {
			i.Runner.ConnectTimeout = 5
		}
	}

	if opts.SSH {
		report.SSHConfig = i.resolveLocalSSHConfig(node)
	}

	if opts.Remote {
		remoteInfo := i.fetchRemoteNodeInfo(node)
		report.Remote = remoteInfo
	}

	// 5. Inspect remote trash archives when --trash is requested.
	if opts.Trash {
		trashEntries, err := evac.FetchRemoteTrash(i.Runner, node)
		if err != nil {
			if report.Remote == nil {
				report.Remote = &RemoteNodeInfo{
					WorksRepos:     []string{},
					AuthorizedKeys: []RemoteKeyInfo{},
					Error:          fmt.Sprintf("failed to inspect remote .trash: %v", err),
				}
			}
		} else {
			report.Trash = trashEntries
		}
	}

	return report, nil
}

// fetchRemoteNodeInfo inspects the remote environment, keys, projects, and authorizations.
func (i *Inspector) fetchRemoteNodeInfo(node string) *RemoteNodeInfo {
	remoteInfo := &RemoteNodeInfo{
		WorksRepos:     []string{},
		AuthorizedKeys: []RemoteKeyInfo{},
	}

	env, err := i.Runner.DetectNodeEnv(node)
	if err != nil {
		remoteInfo.Error = fmt.Sprintf("failed to connect via SSH: %v", err)
		return remoteInfo
	}
	remoteInfo.OS = env.OS

	// 1. Read the remote node's own public key.
	remoteInfo.HostKey = i.fetchRemoteHostKey(node, env)

	// 2. Find project repositories under the remote Works directory.
	remoteInfo.WorksRepos = i.fetchRemoteWorksRepos(node, env)

	// 3. Read remote authorized_keys entries.
	remoteInfo.AuthorizedKeys = i.fetchRemoteAuthorizedKeys(node, env)

	return remoteInfo
}

// fetchRemoteHostKey reads the remote node's public key without generating one.
func (i *Inspector) fetchRemoteHostKey(node string, env *runner.NodeEnv) *HostKeyInfo {
	var rawOutput string
	if env.IsWindows {
		psScript := `
$userDir = if ($env:USERPROFILE) { $env:USERPROFILE } elseif ($HOME) { $HOME } else { '' }
if ($userDir) {
	$sshDir = Join-Path $userDir '.ssh'
	$ed = Join-Path $sshDir 'id_ed25519.pub'
	$rsa = Join-Path $sshDir 'id_rsa.pub'
	$ecdsa = Join-Path $sshDir 'id_ecdsa.pub'
	if (Test-Path $ed) {
		Write-Output "PATH:~/.ssh/id_ed25519.pub"
		Get-Content $ed -Raw
	} elseif (Test-Path $rsa) {
		Write-Output "PATH:~/.ssh/id_rsa.pub"
		Get-Content $rsa -Raw
	} elseif (Test-Path $ecdsa) {
		Write-Output "PATH:~/.ssh/id_ecdsa.pub"
		Get-Content $ecdsa -Raw
	}
}
`
		res, err := i.Runner.RunPowerShell(node, psScript)
		if err == nil {
			rawOutput = res.Stdout
		}
	} else {
		shCmd := `sh -c '
			if [ -f ~/.ssh/id_ed25519.pub ]; then
				echo "PATH:~/.ssh/id_ed25519.pub"
				cat ~/.ssh/id_ed25519.pub
			elif [ -f ~/.ssh/id_rsa.pub ]; then
				echo "PATH:~/.ssh/id_rsa.pub"
				cat ~/.ssh/id_rsa.pub
			elif [ -f ~/.ssh/id_ecdsa.pub ]; then
				echo "PATH:~/.ssh/id_ecdsa.pub"
				cat ~/.ssh/id_ecdsa.pub
			fi
		'`
		res, err := i.Runner.RunSSH(node, shCmd)
		if err == nil {
			rawOutput = res.Stdout
		}
	}

	if rawOutput == "" {
		return nil
	}

	keyPath := ""
	scanner := bufio.NewScanner(strings.NewReader(rawOutput))
	var keyLine string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "PATH:") {
			keyPath = strings.TrimPrefix(line, "PATH:")
			continue
		}
		if isSSHKeyLine(line) {
			keyLine = line
			break
		}
	}

	if keyLine == "" {
		return nil
	}

	keyType, fingerprint, comment := ParseKeyMeta(keyLine)
	return &HostKeyInfo{
		KeyType:     keyType,
		Fingerprint: fingerprint,
		Comment:     comment,
		Path:        keyPath,
	}
}

// fetchRemoteWorksRepos finds Git projects under remote Works, including symlinked external drives.
func (i *Inspector) fetchRemoteWorksRepos(node string, env *runner.NodeEnv) []string {
	var rawOutput string
	if env.IsWindows {
		psScript := `$w = if (Test-Path 'C:\Works') { 'C:\Works' } elseif ($env:USERPROFILE -and (Test-Path (Join-Path $env:USERPROFILE 'Works'))) { Join-Path $env:USERPROFILE 'Works' } else { '' }
if ($w) {
    $realWorks = (Get-Item -LiteralPath $w).FullName
    Get-ChildItem -LiteralPath $realWorks -Recurse -Depth 6 -Filter .git -Directory -Force -ErrorAction SilentlyContinue |
        Where-Object { $_.FullName -notmatch '[\\/](\.bare|\.trash|node_modules|\.cache)[\\/]' } |
        ForEach-Object {
            $parent = $_.Parent.FullName
            if ($parent.StartsWith($realWorks, [System.StringComparison]::OrdinalIgnoreCase)) {
                $rel = $parent.Substring($realWorks.Length).TrimStart('\', '/')
                $rel -replace '\\', '/'
            }
        } |
        Sort-Object -Unique
}`
		res, err := i.Runner.RunPowerShell(node, psScript)
		if err == nil {
			rawOutput = res.Stdout
		}
	} else {
		// On POSIX, cd into $HOME/Works to follow symlinks to external drives transparently.
		// Prune .git directories after printing them to avoid traversing their object databases.
		shCmd := `sh -c '
w="$HOME/Works"
if [ -d "$w" ]; then
    cd "$w" 2>/dev/null || exit 0
    find . \( -name .bare -o -name .trash -o -name node_modules -o -name .cache \) -prune -o -name .git -prune -print 2>/dev/null | while read -r line; do
        repo="${line%/.git}"
        repo="${repo#./}"
        [ -n "$repo" ] && [ "$repo" != "." ] && echo "$repo"
    done | sort -u
fi
'`
		res, err := i.Runner.RunSSH(node, shCmd)
		if err == nil {
			rawOutput = res.Stdout
		}
	}

	var repos []string
	scanner := bufio.NewScanner(strings.NewReader(rawOutput))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			repos = append(repos, line)
		}
	}
	return repos
}

// fetchRemoteAuthorizedKeys reads and parses remote authorization files.
func (i *Inspector) fetchRemoteAuthorizedKeys(node string, env *runner.NodeEnv) []RemoteKeyInfo {
	var rawOutput string
	if env.IsWindows {
		psScript := `
$userDir = if ($env:USERPROFILE) { $env:USERPROFILE } elseif ($HOME) { $HOME } else { '' }
$targets = @()
if ($userDir) {
	$userAuth = Join-Path $userDir '.ssh\authorized_keys'
	if (Test-Path $userAuth) { $targets += $userAuth }
}
$adminAuth = Join-Path $env:ProgramData 'ssh\administrators_authorized_keys'
if (Test-Path $adminAuth) { $targets += $adminAuth }

foreach ($file in $targets) {
	if (Test-Path $file) {
		Get-Content $file
	}
}
`
		res, err := i.Runner.RunPowerShell(node, psScript)
		if err == nil {
			rawOutput = res.Stdout
		}
	} else {
		res, err := i.Runner.RunSSH(node, `cat ~/.ssh/authorized_keys 2>/dev/null || true`)
		if err == nil {
			rawOutput = res.Stdout
		}
	}

	return ParseAuthorizedKeys(rawOutput)
}

// ParseAuthorizedKeys parses raw authorized_keys text.
func ParseAuthorizedKeys(raw string) []RemoteKeyInfo {
	var entries []RemoteKeyInfo
	seenFingerprint := make(map[string]bool)
	scanner := bufio.NewScanner(strings.NewReader(raw))
	var lastTag string

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		if strings.HasPrefix(line, "# am-managed:") {
			lastTag = line
			continue
		}

		if isSSHKeyLine(line) {
			keyType, fp, comment := ParseKeyMeta(line)
			if fp == "" || fp == "unknown" || fp == "invalid" {
				lastTag = ""
				continue
			}

			if seenFingerprint[fp] {
				lastTag = ""
				continue
			}
			seenFingerprint[fp] = true

			entry := RemoteKeyInfo{
				KeyType:     keyType,
				Fingerprint: fp,
				Comment:     comment,
			}

			if lastTag != "" {
				entry.Managed = true
				entry.FromNode = extractTagParam(lastTag, "from")
				entry.GrantedAt = extractTagParam(lastTag, "granted_at")
			}

			entries = append(entries, entry)
			lastTag = ""
		} else {
			lastTag = ""
		}
	}

	return entries
}

// isSSHKeyLine checks for a standard SSH public key on a line.
func isSSHKeyLine(line string) bool {
	fields := strings.Fields(line)
	for i, f := range fields {
		if validKeyPrefix(f) && i+1 < len(fields) {
			return true
		}
	}
	return false
}

func validKeyPrefix(prefix string) bool {
	switch prefix {
	case "ssh-ed25519", "ssh-rsa", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521",
		"sk-ssh-ed25519@openssh.com", "sk-ecdsa-sha2-nistp256@openssh.com", "ssh-dss":
		return true
	default:
		return false
	}
}

// ParseKeyMeta extracts a key's type, fingerprint, and comment.
func ParseKeyMeta(pubKey string) (string, string, string) {
	fields := strings.Fields(strings.TrimSpace(pubKey))
	keyIdx := -1
	for i, f := range fields {
		if validKeyPrefix(f) {
			keyIdx = i
			break
		}
	}

	if keyIdx == -1 || keyIdx+1 >= len(fields) {
		return "unknown", "unknown", ""
	}

	keyType := fields[keyIdx]
	keyB64 := fields[keyIdx+1]

	keyBytes, err := base64.StdEncoding.DecodeString(keyB64)
	if err != nil {
		return keyType, "invalid", ""
	}

	hash := sha256.Sum256(keyBytes)
	fp := "SHA256:" + strings.TrimRight(base64.StdEncoding.EncodeToString(hash[:]), "=")

	var comment string
	if len(fields) > keyIdx+2 {
		comment = strings.Join(fields[keyIdx+2:], " ")
	}

	return keyType, fp, comment
}

func extractTagParam(tag, key string) string {
	target := key + "="
	idx := strings.Index(tag, target)
	if idx == -1 {
		return ""
	}
	sub := tag[idx+len(target):]
	end := strings.IndexAny(sub, " \t\r\n")
	if end == -1 {
		return sub
	}
	return sub[:end]
}

// PrintReport formats a node status report.
func PrintReport(report *NodeStatusReport) {
	fmt.Printf("📦 Node Status: %s\n", ui.BoldCyan(report.Node))

	// 1. Registration state.
	if report.IsRegistered {
		if report.AddedAt != "" {
			fmt.Printf("  • Inventory:   %s (added: %s)\n", ui.Green("Registered"), report.AddedAt)
		} else {
			fmt.Printf("  • Inventory:   %s\n", ui.Green("Registered"))
		}
		fmt.Printf("  • File Limit:  %s (%s)\n", ui.Bold(report.MaxSize), report.SpeedProfile)
	} else {
		fmt.Printf("  • Inventory:   %s (~/.config/agents-management/nodes.json)\n", ui.Yellow("Unregistered"))
		fmt.Printf("  • File Limit:  %s (%s)\n", ui.Bold(report.MaxSize), report.SpeedProfile)
	}
	fmt.Println()

	// 2. Associated local workspaces.
	fmt.Printf("📁 Associated Workspace Repositories (%d):\n", len(report.AssociatedRepos))
	if len(report.AssociatedRepos) == 0 {
		fmt.Println("  ℹ️  No workspace repositories associated with this node.")
	} else {
		for _, repo := range report.AssociatedRepos {
			if repo.IsDefault {
				fmt.Printf("  * %s %s\n", ui.BoldCyan(repo.RelPath), ui.BoldGreen("(default)"))
			} else {
				fmt.Printf("    %s\n", repo.RelPath)
			}
		}
	}
	fmt.Println()

	// 3. Authorization ledger.
	fmt.Println("🔐 Inter-Node Permissions (auth_ledger.json):")
	if len(report.Permissions.OutboundGrants) == 0 {
		fmt.Println("  • Outbound: None (no outgoing access granted to other nodes)")
	} else {
		fmt.Printf("  • Outbound (Can access %d node(s)):\n", len(report.Permissions.OutboundGrants))
		for _, g := range report.Permissions.OutboundGrants {
			fp := g.Fingerprint
			if len(fp) > 24 {
				fp = fp[:23] + "..."
			}
			fmt.Printf("    ➔ %-16s (%s, %s, granted: %s)\n", ui.Bold(g.To), g.KeyType, fp, g.GrantedAt)
		}
	}

	if len(report.Permissions.InboundGrants) == 0 {
		fmt.Println("  • Inbound:  None (no incoming access granted from other nodes)")
	} else {
		fmt.Printf("  • Inbound (Accessible by %d node(s)):\n", len(report.Permissions.InboundGrants))
		for _, g := range report.Permissions.InboundGrants {
			fp := g.Fingerprint
			if len(fp) > 24 {
				fp = fp[:23] + "..."
			}
			fmt.Printf("    ⬅️ %-16s (%s, %s, granted: %s)\n", ui.Bold(g.From), g.KeyType, fp, g.GrantedAt)
		}
	}

	// 3b. Locally resolved SSH configuration when --ssh is requested.
	if report.SSHConfig != nil {
		fmt.Println()
		fmt.Printf("🔌 SSH Config (ssh -G %s):\n", report.Node)
		if report.SSHConfig.Error != "" {
			fmt.Printf("  ⚠️  %s\n", ui.Yellow(report.SSHConfig.Error))
		} else {
			if report.SSHConfig.HostName != "" {
				fmt.Printf("  • HostName:      %s\n", ui.BoldCyan(report.SSHConfig.HostName))
			}
			if report.SSHConfig.User != "" {
				fmt.Printf("  • User:          %s\n", report.SSHConfig.User)
			}
			if report.SSHConfig.Port != "" {
				fmt.Printf("  • Port:          %s\n", report.SSHConfig.Port)
			}
			if report.SSHConfig.ProxyJump != "" {
				fmt.Printf("  • ProxyJump:     %s\n", report.SSHConfig.ProxyJump)
			}
			if report.SSHConfig.ProxyCommand != "" {
				fmt.Printf("  • ProxyCommand:  %s\n", report.SSHConfig.ProxyCommand)
			}
			if len(report.SSHConfig.IdentityFiles) > 0 {
				fmt.Printf("  • IdentityFile:  %s\n", strings.Join(report.SSHConfig.IdentityFiles, ", "))
			}
			if report.SSHConfig.ControlMaster != "" && report.SSHConfig.ControlMaster != "no" && report.SSHConfig.ControlMaster != "false" {
				fmt.Printf("  • ControlMaster: %s\n", report.SSHConfig.ControlMaster)
			}
			if report.SSHConfig.ForwardAgent == "yes" || report.SSHConfig.ForwardAgent == "true" {
				fmt.Printf("  • ForwardAgent:  %s\n", report.SSHConfig.ForwardAgent)
			}
		}
	}

	// 4. Remote trash entries when --trash is requested.
	if report.Trash != nil {
		fmt.Printf("\n🗑️  Remote Trash Contents on %s (.trash):\n", ui.BoldCyan(report.Node))
		if len(report.Trash) == 0 {
			fmt.Println("  (Empty - no evacuated items in .trash)")
		} else {
			fmt.Printf("  Total: %d evacuated workspace(s)\n\n", len(report.Trash))
			for i, t := range report.Trash {
				branchInfo := ""
				if t.Branch != "" || t.HeadCommit != "" {
					branchInfo = fmt.Sprintf(" (%s@%s)", t.Branch, t.HeadCommit)
				}
				fmt.Printf("  %d. %s%s\n", i+1, ui.Bold(t.RelPath), branchInfo)
				if t.EvacuatedAt != "" {
					fmt.Printf("     • Evacuated At:  %s\n", t.EvacuatedAt)
				}
				fmt.Printf("     • Trash Path:    %s\n", t.TrashPath)
				fmt.Printf("     • Original Path: %s\n", t.OriginalPath)
				if t.Forced {
					fmt.Printf("     • Forced:        %s\n", ui.Yellow("true"))
				}
			}
		}
	}

	// 5. Remote inspection results, or a hint when inspection is disabled.
	if report.Remote == nil {
		if report.Trash == nil {
			fmt.Printf("\n💡 Tip: Run 'am node status %s -r' to inspect remote Works projects, or '-t' to inspect .trash contents.\n", report.Node)
		}
		return
	}

	fmt.Printf("\n🌐 Remote Node Inspection (%s):\n", ui.BoldCyan(report.Node))
	rem := report.Remote
	if rem.Error != "" {
		fmt.Printf("  ❌ Remote connection failed: %s\n", rem.Error)
		return
	}

	fmt.Printf("  • Operating System: %s\n\n", ui.Bold(rem.OS))

	// 4.1 Host Public Key
	fmt.Println("  🔑 Host Public Key:")
	if rem.HostKey == nil {
		fmt.Println("     (no standard public key found in ~/.ssh)")
	} else {
		comment := ""
		if rem.HostKey.Comment != "" {
			comment = fmt.Sprintf(" (%s)", rem.HostKey.Comment)
		}
		pathInfo := ""
		if rem.HostKey.Path != "" {
			pathInfo = fmt.Sprintf(" [%s]", rem.HostKey.Path)
		}
		fmt.Printf("     %s %s%s%s\n", rem.HostKey.KeyType, ui.Bold(rem.HostKey.Fingerprint), comment, pathInfo)
	}
	fmt.Println()

	// 4.2 Remote Works Repositories
	fmt.Printf("  📂 Remote Works Projects (%d):\n", len(rem.WorksRepos))
	if len(rem.WorksRepos) == 0 {
		fmt.Println("     (no git repositories found under Works)")
	} else {
		for _, r := range rem.WorksRepos {
			fmt.Printf("     • %s\n", r)
		}
	}
	fmt.Println()

	// 4.3 Remote Authorized Keys
	fmt.Printf("  📋 Remote Authorized Keys (%d):\n", len(rem.AuthorizedKeys))
	if len(rem.AuthorizedKeys) == 0 {
		fmt.Println("     (no keys found in authorized_keys)")
	} else {
		for _, k := range rem.AuthorizedKeys {
			comment := ""
			if k.Comment != "" {
				comment = fmt.Sprintf(" (%s)", k.Comment)
			}
			if k.Managed {
				fmt.Printf("     • %s %s%s\n", k.KeyType, k.Fingerprint, comment)
				fmt.Printf("       %s\n", ui.BoldGreen(fmt.Sprintf("🏷️  am-managed: from=%s, granted_at=%s", k.FromNode, k.GrantedAt)))
			} else {
				fmt.Printf("     • %s %s%s\n", k.KeyType, k.Fingerprint, comment)
			}
		}
	}

	if report.Trash == nil {
		fmt.Printf("\n💡 Tip: Run 'am node status %s -t' (or --trash) to inspect remote .trash contents.\n", report.Node)
	}
}

func (i *Inspector) resolveLocalSSHConfig(node string) *SSHConfigInfo {
	res, err := i.Runner.RunLocal("", "ssh", "-G", node)
	if err != nil {
		return &SSHConfigInfo{
			Error: fmt.Sprintf("failed to resolve local SSH config via 'ssh -G %s': %v", node, err),
		}
	}
	return ParseSSHConfigOutput(res.Stdout)
}

// ParseSSHConfigOutput extracts connection properties from ssh -G output.
func ParseSSHConfigOutput(raw string) *SSHConfigInfo {
	info := &SSHConfigInfo{}
	seenID := make(map[string]bool)

	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		parts := strings.SplitN(trimmed, " ", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(parts[0]))
		val := strings.TrimSpace(parts[1])
		if val == "" || strings.EqualFold(val, "none") {
			continue
		}

		switch key {
		case "hostname":
			info.HostName = val
		case "user":
			info.User = val
		case "port":
			info.Port = val
		case "identityfile":
			if !seenID[val] {
				seenID[val] = true
				info.IdentityFiles = append(info.IdentityFiles, val)
			}
		case "proxyjump":
			info.ProxyJump = val
		case "proxycommand":
			info.ProxyCommand = val
		case "controlmaster":
			info.ControlMaster = val
		case "forwardagent":
			info.ForwardAgent = val
		}
	}
	return info
}
