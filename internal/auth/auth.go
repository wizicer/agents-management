package auth

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"agents_management/internal/config"
	"agents_management/internal/runner"
)

var validNodeNameRegexp = regexp.MustCompile(`^[a-zA-Z0-9_\-\.]+$`)

func validateNodeName(name string) error {
	if name == "" {
		return fmt.Errorf("node name cannot be empty")
	}
	if !validNodeNameRegexp.MatchString(name) {
		return fmt.Errorf("invalid node name %q: must contain only alphanumeric characters, underscores, dashes, or dots", name)
	}
	return nil
}

// AuthManager manages cross-machine SSH grants, revocations, and authorization audits.
type AuthManager struct {
	Runner *runner.Runner
	Cfg    *config.Manager
}

// RemoteKeyEntry describes a public key parsed from remote authorized_keys.
type RemoteKeyEntry struct {
	FromNode    string
	GrantedAt   string
	KeyType     string
	PublicKey   string
	Fingerprint string
}

// DiffResult compares a node's authorization state with the local ledger.
type DiffResult struct {
	Node        string
	FromNode    string
	Status      string // "in_sync", "missing_remote", "unexpected"
	Detail      string
	Fingerprint string
}

// New creates an AuthManager.
func New(r *runner.Runner, cfg *config.Manager) *AuthManager {
	return &AuthManager{
		Runner: r,
		Cfg:    cfg,
	}
}

// HostConfig contains resolved SSH connection properties.
type HostConfig struct {
	Host     string
	HostName string
	User     string
	Port     string
}

// ParseSSHConfigGOutput extracts connection properties from ssh -G output.
func ParseSSHConfigGOutput(raw string, defaultHost string) *HostConfig {
	cfg := &HostConfig{
		Host:     defaultHost,
		HostName: defaultHost,
		Port:     "22",
	}

	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			switch strings.ToLower(fields[0]) {
			case "hostname":
				cfg.HostName = fields[1]
			case "user":
				cfg.User = fields[1]
			case "port":
				cfg.Port = fields[1]
			}
		}
	}
	return cfg
}

// Grant enables key-based SSH access from fromNode to toNode.
func (a *AuthManager) Grant(fromNode, toNode string, noVerify bool) error {
	if err := validateNodeName(fromNode); err != nil {
		return err
	}
	if err := validateNodeName(toNode); err != nil {
		return err
	}
	if fromNode == toNode {
		return fmt.Errorf("source node and destination node cannot be identical (%s)", fromNode)
	}

	// Automatically register both machines in the managed inventory.
	_ = a.Cfg.AddNode(fromNode)
	_ = a.Cfg.AddNode(toNode)

	// [1/4] Read or generate the source node's public key.
	if !a.Runner.Quiet {
		fmt.Printf("🔑 [1/4] Checking SSH public key on %s...\n", fromNode)
	}

	pubKey, isGenerated, err := a.getOrGeneratePublicKey(fromNode)
	if err != nil {
		return fmt.Errorf("failed to get public key from source node %s: %w", fromNode, err)
	}

	keyType, fingerprint := parseKeyMeta(pubKey)
	if !a.Runner.Quiet {
		if isGenerated {
			fmt.Printf("   ✨ No existing key found on %s. Generated new ed25519 key pair (~/.ssh/id_ed25519.pub)\n", fromNode)
			fmt.Printf("   Fingerprint: %s (%s)\n", fingerprint, keyType)
		} else {
			fmt.Printf("   ℹ️  Found existing public key on %s (%s, %s)\n", fromNode, keyType, fingerprint)
		}
	}

	// [2/4] Configure or verify the target's SSH client alias on the source node.
	if !a.Runner.Quiet {
		fmt.Printf("⚙️  [2/4] Ensuring SSH client host configuration on %s for %s...\n", fromNode, toNode)
	}
	if err := a.ensureSSHClientConfig(fromNode, toNode); err != nil {
		return fmt.Errorf("failed to configure SSH client on %s for %s: %w", fromNode, toNode, err)
	}

	// [3/4] Add the public key to the target's authorized_keys.
	if !a.Runner.Quiet {
		fmt.Printf("📝 [3/4] Injecting authorized key into %s with tracking tag...\n", toNode)
	}

	if err := a.injectAuthorizedKey(toNode, fromNode, pubKey); err != nil {
		return fmt.Errorf("failed to inject authorized key into %s: %w", toNode, err)
	}
	if !a.Runner.Quiet {
		fmt.Printf("   ✅ Injected public key into %s authorized_keys (# am-managed: from=%s)\n", toNode, fromNode)
	}

	// Record the grant in the authoritative local authorization ledger.
	if err := a.Cfg.RecordGrant(fromNode, toNode, keyType, fingerprint); err != nil {
		fmt.Printf("⚠️  Warning: failed to record grant into local ledger: %v\n", err)
	}

	// [4/4] Verify a direct connection between the nodes.
	if !noVerify {
		if !a.Runner.Quiet {
			fmt.Printf("🔍 [4/4] Verifying direct connectivity from %s to %s...\n", fromNode, toNode)
		}
		if err := a.verifyDirectConnection(fromNode, toNode); err != nil {
			fmt.Printf("⚠️  Notice: Public key and SSH config were configured, but direct probe from %s to %s failed:\n", fromNode, toNode)
			fmt.Printf("    Probe command: ssh %s \"echo ok\"\n", toNode)
			fmt.Printf("    Error details: %v\n", err)
			fmt.Printf("💡 Routing / Network Notice:\n")
			fmt.Printf("    The controller communicates with %s via its local route, but %s might\n", toNode, fromNode)
			fmt.Printf("    require a different network path (e.g. internal LAN IP, VPN, or firewall exception).\n")
			fmt.Printf("    To adjust the connection rule on %s, you can update its SSH config:\n", fromNode)
			fmt.Printf("        File: ~/.ssh/config (or %%USERPROFILE%%\\.ssh\\config on Windows)\n")
			fmt.Printf("        Host: %s\n", toNode)
			return fmt.Errorf("direct probe from %s to %s failed: %w (use --no-verify to skip direct connectivity check)", fromNode, toNode, err)
		}
		if !a.Runner.Quiet {
			fmt.Printf("✅ Direct connection verified: %s can now access %s seamlessly!\n", fromNode, toNode)
		}
	} else {
		if !a.Runner.Quiet {
			fmt.Println("ℹ️  --no-verify specified: skipped direct connectivity probe.")
		}
	}

	if !a.Runner.Quiet {
		fmt.Printf("🎉 Successfully granted SSH permission from %s to %s.\n", fromNode, toNode)
	}
	return nil
}

// Revoke removes SSH access from fromNode to toNode.
func (a *AuthManager) Revoke(fromNode, toNode string) error {
	if err := validateNodeName(fromNode); err != nil {
		return err
	}
	if err := validateNodeName(toNode); err != nil {
		return err
	}

	if !a.Runner.Quiet {
		fmt.Printf("🗑️  [1/2] Removing authorized key of %s from %s...\n", fromNode, toNode)
	}

	if err := a.removeAuthorizedKey(toNode, fromNode); err != nil {
		return fmt.Errorf("failed to revoke key from %s: %w", toNode, err)
	}

	if !a.Runner.Quiet {
		fmt.Printf("🧹 [2/2] Cleaning up managed SSH client config for %s on %s...\n", toNode, fromNode)
	}

	if err := a.removeSSHClientConfig(fromNode, toNode); err != nil {
		fmt.Printf("⚠️  Warning: failed to remove client config on %s: %v\n", fromNode, err)
	}

	// Also remove the grant from the local ledger.
	if err := a.Cfg.RemoveGrant(fromNode, toNode); err != nil {
		fmt.Printf("⚠️  Warning: failed to remove grant from local ledger: %v\n", err)
	}

	if !a.Runner.Quiet {
		fmt.Printf("✅ Successfully revoked access from %s to %s.\n", fromNode, toNode)
	}
	return nil
}

// ListAuth inspects local, targeted remote, or reconciled authorization state.
func (a *AuthManager) ListAuth(targetNode string, checkRemote, jsonOutput bool) error {
	// Mode 1: inspect actual authorization on a single node.
	if targetNode != "" {
		if err := validateNodeName(targetNode); err != nil {
			return err
		}
		entries, err := a.fetchRemoteManagedKeys(targetNode)
		if err != nil {
			return fmt.Errorf("failed to fetch authorized keys from %s: %w", targetNode, err)
		}
		if jsonOutput {
			if entries == nil {
				entries = []RemoteKeyEntry{}
			}
			data, err := json.MarshalIndent(entries, "", "  ")
			if err != nil {
				return fmt.Errorf("failed to marshal json: %w", err)
			}
			fmt.Println(string(data))
			return nil
		}
		printTargetEntries(targetNode, entries)
		return nil
	}

	// Mode 2: read auth_ledger.json for a fast local report.
	if !checkRemote {
		ledger, err := a.Cfg.LoadLedger()
		if err != nil {
			return fmt.Errorf("failed to load local auth ledger: %w", err)
		}
		if jsonOutput {
			data, err := json.MarshalIndent(ledger, "", "  ")
			if err != nil {
				return fmt.Errorf("failed to marshal json: %w", err)
			}
			fmt.Println(string(data))
			return nil
		}
		printLocalLedger(ledger)
		return nil
	}

	// Mode 3: poll managed nodes and compare remote state with the ledger.
	return a.checkRemoteDrift(jsonOutput)
}

// checkRemoteDrift polls only nodes.json entries and compares them with the local ledger.
func (a *AuthManager) checkRemoteDrift(jsonOutput bool) error {
	nodes, err := a.Cfg.LoadNodes()
	if err != nil {
		return fmt.Errorf("failed to load managed nodes: %w", err)
	}
	if len(nodes) == 0 {
		if jsonOutput {
			fmt.Println("[]")
			return nil
		}
		fmt.Println("ℹ️  No managed nodes registered in ~/.config/agents-management/nodes.json.")
		return nil
	}

	ledger, err := a.Cfg.LoadLedger()
	if err != nil {
		return fmt.Errorf("failed to load local ledger: %w", err)
	}

	if !a.Runner.Quiet && !jsonOutput {
		fmt.Printf("🔍 Concurrently probing %d managed node(s) for authorization status...\n", len(nodes))
	}

	type nodeResult struct {
		node    string
		entries []RemoteKeyEntry
		err     error
	}

	resultsChan := make(chan nodeResult, len(nodes))
	var wg sync.WaitGroup

	for _, n := range nodes {
		wg.Add(1)
		go func(nodeName string) {
			defer wg.Done()
			entries, err := a.fetchRemoteManagedKeys(nodeName)
			resultsChan <- nodeResult{node: nodeName, entries: entries, err: err}
		}(n.Name)
	}

	wg.Wait()
	close(resultsChan)

	remoteMap := make(map[string][]RemoteKeyEntry)
	for res := range resultsChan {
		if res.err != nil {
			if !jsonOutput {
				fmt.Printf("⚠️  Failed to probe node %s: %v\n", res.node, res.err)
			}
		} else {
			remoteMap[res.node] = res.entries
		}
	}

	// Compare expected and actual authorization.
	var diffs []DiffResult

	// Check whether each expected ledger entry exists remotely.
	for _, g := range ledger.Grants {
		actualEntries, ok := remoteMap[g.To]
		if !ok {
			diffs = append(diffs, DiffResult{
				Node:        g.To,
				FromNode:    g.From,
				Status:      "unreachable",
				Detail:      "Node could not be contacted",
				Fingerprint: g.Fingerprint,
			})
			continue
		}

		var matchedEntry *RemoteKeyEntry
		for i := range actualEntries {
			if actualEntries[i].FromNode == g.From {
				matchedEntry = &actualEntries[i]
				break
			}
		}

		if matchedEntry == nil {
			diffs = append(diffs, DiffResult{
				Node:        g.To,
				FromNode:    g.From,
				Status:      "missing_remote",
				Detail:      "Present in local ledger, missing in authorized_keys",
				Fingerprint: g.Fingerprint,
			})
		} else if matchedEntry.Fingerprint == g.Fingerprint {
			diffs = append(diffs, DiffResult{
				Node:        g.To,
				FromNode:    g.From,
				Status:      "in_sync",
				Detail:      "Matched tag and key fingerprint",
				Fingerprint: g.Fingerprint,
			})
		} else {
			diffs = append(diffs, DiffResult{
				Node:        g.To,
				FromNode:    g.From,
				Status:      "key_mismatch",
				Detail:      fmt.Sprintf("Key fingerprint mismatch (local: %s, remote: %s)", g.Fingerprint, matchedEntry.Fingerprint),
				Fingerprint: g.Fingerprint,
			})
		}
	}

	// Find unexpected remote entries that are absent from the local ledger.
	for toNode, entries := range remoteMap {
		for _, act := range entries {
			expected := false
			for _, g := range ledger.Grants {
				if g.To == toNode && g.From == act.FromNode {
					expected = true
					break
				}
			}
			if !expected {
				diffs = append(diffs, DiffResult{
					Node:        toNode,
					FromNode:    act.FromNode,
					Status:      "unexpected",
					Detail:      "Found in remote authorized_keys, but not in local ledger",
					Fingerprint: act.Fingerprint,
				})
			}
		}
	}

	if jsonOutput {
		if diffs == nil {
			diffs = []DiffResult{}
		}
		data, err := json.MarshalIndent(diffs, "", "  ")
		if err != nil {
			return fmt.Errorf("failed to marshal json: %w", err)
		}
		fmt.Println(string(data))
		return nil
	}

	printDiffResults(diffs)
	return nil
}

// ValidKeyTypes lists supported standard SSH public-key prefixes.
var ValidKeyTypes = map[string]bool{
	"ssh-ed25519":                        true,
	"ssh-rsa":                            true,
	"ecdsa-sha2-nistp256":                true,
	"ecdsa-sha2-nistp384":                true,
	"ecdsa-sha2-nistp521":                true,
	"sk-ssh-ed25519@openssh.com":         true,
	"sk-ecdsa-sha2-nistp256@openssh.com": true,
	"ssh-dss":                            true,
}

// ExtractAndValidatePublicKey extracts and validates a single-line SSH public key.
func ExtractAndValidatePublicKey(raw string) (string, error) {
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && ValidKeyTypes[fields[0]] {
			// Require valid Base64 in the second field.
			decoded, err := base64.StdEncoding.DecodeString(fields[1])
			if err == nil && len(decoded) > 0 {
				return line, nil
			}
		}
	}

	trimmed := strings.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", fmt.Errorf("no output received (empty string)")
	}
	preview := trimmed
	if len(preview) > 120 {
		preview = preview[:117] + "..."
	}
	return "", fmt.Errorf("no valid SSH public key found in output (preview: %q)", preview)
}

// getOrGeneratePublicKey reads or generates a remote public key and reports whether it is new.
func (a *AuthManager) getOrGeneratePublicKey(node string) (string, bool, error) {
	env, err := a.Runner.DetectNodeEnv(node)
	if err != nil {
		return "", false, err
	}

	var rawOutput string

	if env.IsWindows {
		// On Windows, run the PowerShell script through EncodedCommand.
		// Locate .ssh public keys using USERPROFILE, falling back to HOME.
		psScript := `
$userDir = if ($env:USERPROFILE) { $env:USERPROFILE } elseif ($HOME) { $HOME } else { '' }
if (-not $userDir) { Write-Error "cannot locate user profile path on Windows"; exit 1 }
$sshDir = Join-Path $userDir '.ssh'
$ed = Join-Path $sshDir 'id_ed25519.pub'
$rsa = Join-Path $sshDir 'id_rsa.pub'
$ecdsa = Join-Path $sshDir 'id_ecdsa.pub'

if (Test-Path $ed) {
	Write-Output "STATUS:EXISTING"
	Get-Content $ed -Raw
} elseif (Test-Path $rsa) {
	Write-Output "STATUS:EXISTING"
	Get-Content $rsa -Raw
} elseif (Test-Path $ecdsa) {
	Write-Output "STATUS:EXISTING"
	Get-Content $ecdsa -Raw
} else {
	New-Item -ItemType Directory -Force $sshDir | Out-Null
	$privKey = Join-Path $sshDir 'id_ed25519'
	& ssh-keygen -t ed25519 -N '""' -f $privKey -q
	if (Test-Path $ed) {
		Write-Output "STATUS:GENERATED"
		Get-Content $ed -Raw
	} else {
		Write-Error "ssh-keygen failed to generate key at $ed"
		exit 1
	}
}
`
		res, err := a.Runner.RunPowerShell(node, psScript)
		if err != nil {
			return "", false, fmt.Errorf("failed to retrieve/generate public key on Windows node %s: %w (stderr: %s)", node, err, res.Stderr)
		}
		rawOutput = res.Stdout
	} else {
		// POSIX platform.
		shCmd := `sh -c '
			if [ -f ~/.ssh/id_ed25519.pub ]; then
				echo "STATUS:EXISTING"
				cat ~/.ssh/id_ed25519.pub
			elif [ -f ~/.ssh/id_rsa.pub ]; then
				echo "STATUS:EXISTING"
				cat ~/.ssh/id_rsa.pub
			elif [ -f ~/.ssh/id_ecdsa.pub ]; then
				echo "STATUS:EXISTING"
				cat ~/.ssh/id_ecdsa.pub
			else
				mkdir -p ~/.ssh && chmod 700 ~/.ssh
				ssh-keygen -t ed25519 -N "" -f ~/.ssh/id_ed25519 -q
				echo "STATUS:GENERATED"
				cat ~/.ssh/id_ed25519.pub
			fi
		'`
		res, err := a.Runner.RunSSH(node, shCmd)
		if err != nil {
			return "", false, fmt.Errorf("failed to retrieve/generate public key on node %s: %w (stderr: %s)", node, err, res.Stderr)
		}
		rawOutput = res.Stdout
	}

	isGenerated := strings.Contains(rawOutput, "STATUS:GENERATED")
	pubKey, err := ExtractAndValidatePublicKey(rawOutput)
	if err != nil {
		return "", false, fmt.Errorf("invalid public key obtained from source node %s: %w", node, err)
	}
	return pubKey, isGenerated, nil
}

// ResolveLocalSSHConfig resolves HostName, User, and Port on the local control machine.
func (a *AuthManager) ResolveLocalSSHConfig(node string) (*HostConfig, error) {
	res, err := a.Runner.RunLocal("", "ssh", "-G", node)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve local ssh config for %s: %w", node, err)
	}
	return ParseSSHConfigGOutput(res.Stdout, node), nil
}

// checkHostConfigExists checks whether a node's SSH configuration defines targetHost.
func (a *AuthManager) checkHostConfigExists(node, targetHost string, isWindows bool) (bool, error) {
	if isWindows {
		psScript := fmt.Sprintf(`
$userDir = if ($env:USERPROFILE) { $env:USERPROFILE } elseif ($HOME) { $HOME } else { '' }
$cfgFile = Join-Path $userDir '.ssh\config'
if (Test-Path $cfgFile) {
	$content = Get-Content $cfgFile -Raw -ErrorAction SilentlyContinue
	if ($content -match '(?i)(?:^|\r?\n)\s*Host\s+.*\b' + [regex]::Escape('%s') + '\b') {
		Write-Output "EXISTS"
	}
}
`, targetHost)
		res, err := a.Runner.RunPowerShell(node, psScript)
		if err != nil {
			return false, err
		}
		return strings.Contains(res.Stdout, "EXISTS"), nil
	}

	// POSIX platform.
	shScript := fmt.Sprintf(`sh -c '
		if [ -f ~/.ssh/config ]; then
			if grep -E -i "^[[:space:]]*Host[[:space:]]+.*\<"%s"\>" ~/.ssh/config >/dev/null 2>&1; then
				echo "EXISTS"
			fi
		fi
	'`, targetHost)
	res, err := a.Runner.RunSSH(node, shScript)
	if err != nil {
		return false, err
	}
	return strings.Contains(res.Stdout, "EXISTS"), nil
}

// ensureSSHClientConfig provisions an SSH alias so the source can resolve and reach the target.
func (a *AuthManager) ensureSSHClientConfig(fromNode, toNode string) error {
	env, err := a.Runner.DetectNodeEnv(fromNode)
	if err != nil {
		return err
	}

	// 1. Check whether the alias already exists on the source.
	exists, err := a.checkHostConfigExists(fromNode, toNode, env.IsWindows)
	if err != nil {
		return fmt.Errorf("failed to check existing SSH config on %s: %w", fromNode, err)
	}
	if exists {
		if !a.Runner.Quiet {
			fmt.Printf("   ℹ️  Host alias %q is already configured in %s's SSH config. Keeping existing rule.\n", toNode, fromNode)
		}
		return nil
	}

	// 2. Resolve target connection properties locally.
	targetCfg, err := a.ResolveLocalSSHConfig(toNode)
	if err != nil {
		return fmt.Errorf("failed to resolve connection configuration for %s: %w", toNode, err)
	}

	// 3. Build the SSH client configuration block.
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# am-managed: target=%s\n", toNode))
	sb.WriteString(fmt.Sprintf("Host %s\n", toNode))
	sb.WriteString(fmt.Sprintf("    HostName %s\n", targetCfg.HostName))
	if targetCfg.User != "" {
		sb.WriteString(fmt.Sprintf("    User %s\n", targetCfg.User))
	}
	if targetCfg.Port != "" && targetCfg.Port != "22" {
		sb.WriteString(fmt.Sprintf("    Port %s\n", targetCfg.Port))
	}
	block := strings.TrimSpace(sb.String())

	if !a.Runner.Quiet {
		fmt.Printf("   📝 Generated SSH client rule for %s on %s:\n", toNode, fromNode)
		for _, line := range strings.Split(block, "\n") {
			fmt.Printf("       %s\n", line)
		}
	}

	// 4. Append the block to the source node's SSH configuration.
	if env.IsWindows {
		psScript := fmt.Sprintf(`
$userDir = if ($env:USERPROFILE) { $env:USERPROFILE } elseif ($HOME) { $HOME } else { '' }
if (-not $userDir) { Write-Error "cannot locate user profile on Windows"; exit 1 }
$sshDir = Join-Path $userDir '.ssh'
New-Item -ItemType Directory -Force $sshDir | Out-Null
$cfgFile = Join-Path $sshDir 'config'
if (-not (Test-Path $cfgFile)) {
	New-Item -ItemType File -Force $cfgFile | Out-Null
}
$content = Get-Content $cfgFile -Raw -ErrorAction SilentlyContinue
$targetPattern = '(?i)^#\s*am-managed:\s*target=' + [regex]::Escape('%s') + '(?:\s|$)'
if (-not $content -or $content -notmatch $targetPattern) {
	[System.IO.File]::AppendAllLines($cfgFile, [string[]]@("", "%s"), (New-Object System.Text.UTF8Encoding($false)))
}
`, toNode, strings.ReplaceAll(block, "\n", "`r`n"))
		_, err := a.Runner.RunPowerShell(fromNode, psScript)
		return err
	}

	// POSIX
	shScript := fmt.Sprintf(`sh -c '
		mkdir -p ~/.ssh && chmod 700 ~/.ssh;
		touch ~/.ssh/config && chmod 600 ~/.ssh/config;
		if ! grep -E -q "^[[:space:]]*# am-managed:[[:space:]]*target=%s([[:space:]]|$)" ~/.ssh/config; then
			printf "\n%s\n" >> ~/.ssh/config && chmod 600 ~/.ssh/config;
		fi
	'`, toNode, block)
	_, err = a.Runner.RunSSH(fromNode, shScript)
	return err
}

// removeSSHClientConfig removes the managed target block from the source's SSH configuration.
func (a *AuthManager) removeSSHClientConfig(fromNode, toNode string) error {
	if err := validateNodeName(toNode); err != nil {
		return err
	}
	env, err := a.Runner.DetectNodeEnv(fromNode)
	if err != nil {
		return err
	}

	if env.IsWindows {
		psScript := fmt.Sprintf(`
$userDir = if ($env:USERPROFILE) { $env:USERPROFILE } elseif ($HOME) { $HOME } else { '' }
$cfgFile = Join-Path $userDir '.ssh\config'
if (Test-Path $cfgFile) {
	$lines = Get-Content $cfgFile
	$out = @()
	$inTarget = $false
	$tagPattern = '(?i)^#\s*am-managed:.*?\btarget=' + [regex]::Escape('%s') + '(?:\s|$)'
	$hostPattern = '(?i)^\s*Host\s+' + [regex]::Escape('%s') + '(?:\s|$)'
	foreach ($line in $lines) {
		if ($line -match $tagPattern) {
			$inTarget = $true
			continue
		}
		if ($inTarget) {
			if ($line -match $hostPattern) {
				continue
			}
			if ($line -match '^\s+\S') {
				continue
			}
			if ([string]::IsNullOrWhiteSpace($line)) {
				$inTarget = $false
				continue
			}
			$inTarget = $false
		}
		$out += $line
	}
	[System.IO.File]::WriteAllLines($cfgFile, [string[]]$out, (New-Object System.Text.UTF8Encoding($false)))
}
`, toNode, toNode)
		_, err := a.Runner.RunPowerShell(fromNode, psScript)
		return err
	}

	// On POSIX, remove the entire managed target block, including its Host and indented settings.
	shScript := fmt.Sprintf(`if [ -f ~/.ssh/config ]; then awk -v target='%s' '
		BEGIN { in_target = 0 }
		$0 ~ "^[[:space:]]*# am-managed:[[:space:]]*target=" target "([[:space:]]|$)" {
			in_target = 1
			next
		}
		in_target {
			if ($0 ~ "^[[:space:]]*Host[[:space:]]+" target "([[:space:]]|$)") {
				next
			}
			if ($0 ~ "^[[:space:]]+[^[:space:]]") {
				next
			}
			if ($0 ~ "^[[:space:]]*$") {
				in_target = 0
				next
			}
			in_target = 0
		}
		{ print }
	' ~/.ssh/config > ~/.ssh/config.tmp && mv ~/.ssh/config.tmp ~/.ssh/config && chmod 600 ~/.ssh/config; fi`, toNode)
	_, err = a.Runner.RunSSH(fromNode, shScript)
	return err
}

// injectAuthorizedKey appends a public key with an am-managed tag on the target.
func (a *AuthManager) injectAuthorizedKey(toNode, fromNode, pubKey string) error {
	// Validate the public key.
	cleanPubKey, err := ExtractAndValidatePublicKey(pubKey)
	if err != nil {
		return fmt.Errorf("cannot inject invalid public key: %w", err)
	}

	env, err := a.Runner.DetectNodeEnv(toNode)
	if err != nil {
		return err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	tagComment := fmt.Sprintf("# am-managed: from=%s granted_at=%s", fromNode, now)
	parts := strings.Fields(cleanPubKey)
	keyBase64 := parts[1]

	if env.IsWindows {
		// On Windows, support both the user's authorized_keys and the administrators group file.
		psScript := fmt.Sprintf(`
$userDir = if ($env:USERPROFILE) { $env:USERPROFILE } elseif ($HOME) { $HOME } else { '' }
$targets = @()
if ($userDir) {
	$userSSH = Join-Path $userDir '.ssh'
	New-Item -ItemType Directory -Force $userSSH | Out-Null
	$targets += (Join-Path $userSSH 'authorized_keys')
}
$adminAuth = Join-Path $env:ProgramData 'ssh\administrators_authorized_keys'
if (Test-Path (Split-Path $adminAuth)) {
	$targets += $adminAuth
}

$keyB64 = '%s'
$tag = '%s'
$fullKey = '%s'

foreach ($file in $targets) {
	if (-not (Test-Path $file)) {
		New-Item -ItemType File -Force $file | Out-Null
	}
	$content = Get-Content $file -Raw -ErrorAction SilentlyContinue
	if (-not $content -or $content -notmatch [regex]::Escape($keyB64)) {
		[System.IO.File]::AppendAllLines($file, [string[]]@($tag, $fullKey), (New-Object System.Text.UTF8Encoding($false)))
	}
}
`, keyBase64, tagComment, cleanPubKey)

		res, err := a.Runner.RunPowerShell(toNode, psScript)
		if err != nil {
			return fmt.Errorf("failed to inject authorized key on Windows node %s: %w (stderr: %s)", toNode, err, res.Stderr)
		}
		return nil
	}

	// On POSIX, append the entry and enforce mode 600.
	shScript := fmt.Sprintf(`sh -c '
		mkdir -p ~/.ssh && chmod 700 ~/.ssh;
		touch ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys;
		if ! grep -q "%s" ~/.ssh/authorized_keys; then
			printf "\n%s\n%s\n" >> ~/.ssh/authorized_keys;
		fi
	'`, keyBase64, tagComment, cleanPubKey)
	res, err := a.Runner.RunSSH(toNode, shScript)
	if err != nil {
		return fmt.Errorf("failed to inject authorized key on node %s: %w (stderr: %s)", toNode, err, res.Stderr)
	}
	return nil
}

// removeAuthorizedKey removes only target entries associated with fromNode.
func (a *AuthManager) removeAuthorizedKey(toNode, fromNode string) error {
	if err := validateNodeName(fromNode); err != nil {
		return err
	}
	env, err := a.Runner.DetectNodeEnv(toNode)
	if err != nil {
		return err
	}

	if env.IsWindows {
		psScript := fmt.Sprintf(`
$userDir = if ($env:USERPROFILE) { $env:USERPROFILE } elseif ($HOME) { $HOME } else { '' }
$targets = @()
if ($userDir) {
	$userAuth = Join-Path $userDir '.ssh\authorized_keys'
	if (Test-Path $userAuth) { $targets += $userAuth }
}
$adminAuth = Join-Path $env:ProgramData 'ssh\administrators_authorized_keys'
if (Test-Path $adminAuth) { $targets += $adminAuth }

$tagPattern = '(?i)^#\s*am-managed:.*?\bfrom=' + [regex]::Escape('%s') + '(?:\s|$)'

foreach ($file in $targets) {
	$lines = Get-Content $file
	$out = @()
	$inTarget = $false
	foreach ($line in $lines) {
		if ($line -match $tagPattern) {
			$inTarget = $true
			continue
		}
		if ($inTarget) {
			if ([string]::IsNullOrWhiteSpace($line)) {
				continue
			}
			if ($line -match '^(ssh-|ecdsa-|sk-)') {
				$inTarget = $false
				continue
			}
			$inTarget = $false
		}
		$out += $line
	}
	[System.IO.File]::WriteAllLines($file, [string[]]$out, (New-Object System.Text.UTF8Encoding($false)))
}
`, fromNode)
		res, err := a.Runner.RunPowerShell(toNode, psScript)
		if err != nil {
			return fmt.Errorf("failed to remove authorized key on Windows node %s: %w (stderr: %s)", toNode, err, res.Stderr)
		}
		return nil
	}

	// On POSIX, remove the exact managed source tag and its following public-key line.
	shScript := fmt.Sprintf(`if [ -f ~/.ssh/authorized_keys ]; then awk -v from='%s' '
		BEGIN { in_target = 0 }
		$0 ~ "^[[:space:]]*# am-managed:[[:space:]]*from=" from "([[:space:]]|$)" {
			in_target = 1
			next
		}
		in_target {
			if ($0 ~ "^[[:space:]]*$") {
				next
			}
			if ($0 ~ "^[[:space:]]*(ssh-|ecdsa-|sk-)") {
				in_target = 0
				next
			}
			in_target = 0
		}
		{ print }
	' ~/.ssh/authorized_keys > ~/.ssh/authorized_keys.tmp && mv ~/.ssh/authorized_keys.tmp ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys; fi`, fromNode)
	res, err := a.Runner.RunSSH(toNode, shScript)
	if err != nil {
		return fmt.Errorf("failed to remove authorized key on node %s: %w (stderr: %s)", toNode, err, res.Stderr)
	}
	return nil
}

// verifyDirectConnection tests key-based access directly from fromNode to toNode.
func (a *AuthManager) verifyDirectConnection(fromNode, toNode string) error {
	probeCmd := fmt.Sprintf("ssh -o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=accept-new %s \"echo ok\"", toNode)
	res, err := a.Runner.RunSSH(fromNode, probeCmd)
	if err != nil {
		return fmt.Errorf("probe failed: %w (stderr: %s)", err, res.Stderr)
	}
	if !strings.Contains(res.Stdout, "ok") {
		return fmt.Errorf("unexpected probe response: %s", res.Stdout)
	}
	return nil
}

// fetchRemoteManagedKeys reads a remote node's am-managed authorization entries.
func (a *AuthManager) fetchRemoteManagedKeys(node string) ([]RemoteKeyEntry, error) {
	env, err := a.Runner.DetectNodeEnv(node)
	if err != nil {
		return nil, err
	}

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
		res, err := a.Runner.RunPowerShell(node, psScript)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch authorized keys from Windows node %s: %w (stderr: %s)", node, err, res.Stderr)
		}
		rawOutput = res.Stdout
	} else {
		res, err := a.Runner.RunSSH(node, `cat ~/.ssh/authorized_keys 2>/dev/null || true`)
		if err != nil {
			return nil, fmt.Errorf("failed to fetch authorized keys from node %s: %w (stderr: %s)", node, err, res.Stderr)
		}
		rawOutput = res.Stdout
	}

	return parseManagedAuthorizedKeys(rawOutput), nil
}

func parseManagedAuthorizedKeys(raw string) []RemoteKeyEntry {
	var entries []RemoteKeyEntry
	seenKey := make(map[string]bool)
	scanner := bufio.NewScanner(strings.NewReader(raw))
	var lastTag string

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		if strings.HasPrefix(line, "# am-managed: from=") {
			lastTag = line
			continue
		}

		// Public-key line.
		if lastTag != "" && (strings.HasPrefix(line, "ssh-") || strings.HasPrefix(line, "ecdsa-") || strings.HasPrefix(line, "sk-")) {
			fromNode := extractTagParam(lastTag, "from")
			grantedAt := extractTagParam(lastTag, "granted_at")
			keyType, fingerprint := parseKeyMeta(line)

			// Deduplicate keys that appear in both Windows user and administrator authorization files.
			keyID := fromNode + ":" + fingerprint
			if !seenKey[keyID] {
				seenKey[keyID] = true
				entries = append(entries, RemoteKeyEntry{
					FromNode:    fromNode,
					GrantedAt:   grantedAt,
					KeyType:     keyType,
					PublicKey:   line,
					Fingerprint: fingerprint,
				})
			}
			lastTag = ""
		}
	}

	return entries
}

func parseKeyMeta(pubKey string) (string, string) {
	parts := strings.Fields(strings.TrimSpace(pubKey))
	if len(parts) < 2 {
		return "unknown", "unknown"
	}
	keyType := parts[0]
	keyBytes, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		return keyType, "invalid"
	}
	hash := sha256.Sum256(keyBytes)
	fp := "SHA256:" + strings.TrimRight(base64.StdEncoding.EncodeToString(hash[:]), "=")
	return keyType, fp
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

func printLocalLedger(ledger *config.AuthLedger) {
	if len(ledger.Grants) == 0 {
		fmt.Println("ℹ️  Local authority ledger is empty. No grants issued yet.")
		return
	}

	fmt.Printf("📋 Local Authority Ledger (~/.config/agents-management/auth_ledger.json):\n\n")
	fmt.Printf("%-18s %-18s %-12s %-22s %-20s\n", "SOURCE (FROM)", "TARGET (TO)", "KEY TYPE", "FINGERPRINT", "GRANTED AT")
	fmt.Println(strings.Repeat("-", 94))
	for _, g := range ledger.Grants {
		fp := g.Fingerprint
		if len(fp) > 20 {
			fp = fp[:19] + "..."
		}
		fmt.Printf("%-18s %-18s %-12s %-22s %-20s\n", g.From, g.To, g.KeyType, fp, g.GrantedAt)
	}
	fmt.Printf("\nTotal %d active grant(s) recorded in local ledger.\n", len(ledger.Grants))
}

func printTargetEntries(node string, entries []RemoteKeyEntry) {
	if len(entries) == 0 {
		fmt.Printf("ℹ️  No am-managed authorized keys found on node %s.\n", node)
		return
	}

	fmt.Printf("📋 Actual Authorized Keys on %s:\n\n", node)
	fmt.Printf("%-18s %-12s %-24s %-20s\n", "AUTHORIZED FROM", "KEY TYPE", "FINGERPRINT", "GRANTED AT")
	fmt.Println(strings.Repeat("-", 78))
	for _, e := range entries {
		fmt.Printf("%-18s %-12s %-24s %-20s\n", e.FromNode, e.KeyType, e.Fingerprint, e.GrantedAt)
	}
}

func printDiffResults(diffs []DiffResult) {
	if len(diffs) == 0 {
		fmt.Println("ℹ️  No authorization mappings detected.")
		return
	}

	fmt.Printf("🔍 Remote Authorization Drift Check (vs Local Ledger):\n\n")
	fmt.Printf("%-16s %-16s %-16s %s\n", "TARGET (NODE)", "SOURCE (FROM)", "STATUS", "DETAIL")
	fmt.Println(strings.Repeat("-", 80))

	for _, d := range diffs {
		var statusText string
		switch d.Status {
		case "in_sync":
			statusText = "✅ in_sync"
		case "missing_remote":
			statusText = "⚠️  missing_remote"
		case "key_mismatch":
			statusText = "⚠️  key_mismatch"
		case "unexpected":
			statusText = "⚠️  unexpected"
		default:
			statusText = "❌ " + d.Status
		}
		fmt.Printf("%-16s %-16s %-16s %s\n", d.Node, d.FromNode, statusText, d.Detail)
	}
}
