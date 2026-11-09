package auth

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"time"

	"agents_management/internal/config"
	"agents_management/internal/runner"
)

// AuthManager 提供跨机权限授权、吊销与对照盘点业务
type AuthManager struct {
	Runner *runner.Runner
	Cfg    *config.Manager
}

// RemoteKeyEntry 记录从远端 authorized_keys 中解析出的单条公钥信息
type RemoteKeyEntry struct {
	FromNode    string
	GrantedAt   string
	KeyType     string
	PublicKey   string
	Fingerprint string
}

// DiffResult 保存单一节点授权与本地账本的对比结果
type DiffResult struct {
	Node        string
	FromNode    string
	Status      string // "in_sync", "missing_remote", "unexpected"
	Detail      string
	Fingerprint string
}

// New 创建 AuthManager
func New(r *runner.Runner, cfg *config.Manager) *AuthManager {
	return &AuthManager{
		Runner: r,
		Cfg:    cfg,
	}
}

// Grant 授予 fromNode 到 toNode 的 SSH 免密访问权限
func (a *AuthManager) Grant(fromNode, toNode string, noVerify bool) error {
	if fromNode == toNode {
		return fmt.Errorf("source node and destination node cannot be identical (%s)", fromNode)
	}

	// 自动将两台机器登记至受控节点清单
	_ = a.Cfg.AddNode(fromNode)
	_ = a.Cfg.AddNode(toNode)

	if !a.Runner.Quiet {
		fmt.Printf("🔑 [1/3] Retrieving or generating public key from %s...\n", fromNode)
	}

	pubKey, err := a.getOrGeneratePublicKey(fromNode)
	if err != nil {
		return fmt.Errorf("failed to get public key from source node %s: %w", fromNode, err)
	}

	keyType, fingerprint := parseKeyMeta(pubKey)

	if !a.Runner.Quiet {
		fmt.Printf("📝 [2/3] Injecting authorized key into %s with tracking tag...\n", toNode)
	}

	if err := a.injectAuthorizedKey(toNode, fromNode, pubKey); err != nil {
		return fmt.Errorf("failed to inject authorized key into %s: %w", toNode, err)
	}

	// 登记至本地权威权限账本
	if err := a.Cfg.RecordGrant(fromNode, toNode, keyType, fingerprint); err != nil {
		fmt.Printf("⚠️  Warning: failed to record grant into local ledger: %v\n", err)
	}

	// 执行闭环探活
	if !noVerify {
		if !a.Runner.Quiet {
			fmt.Printf("🔍 [3/3] Verifying direct connectivity from %s to %s...\n", fromNode, toNode)
		}
		if err := a.verifyDirectConnection(fromNode, toNode); err != nil {
			fmt.Printf("⚠️  Notice: Key was injected successfully, but direct probe from %s to %s failed (firewall/internal routing might block):\n    %v\n", fromNode, toNode, err)
			return nil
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

// Revoke 吊销 fromNode 到 toNode 的 SSH 访问权限
func (a *AuthManager) Revoke(fromNode, toNode string) error {
	if !a.Runner.Quiet {
		fmt.Printf("🗑️  Removing authorized key of %s from %s...\n", fromNode, toNode)
	}

	if err := a.removeAuthorizedKey(toNode, fromNode); err != nil {
		return fmt.Errorf("failed to revoke key from %s: %w", toNode, err)
	}

	// 同步从本地账本注销
	if err := a.Cfg.RemoveGrant(fromNode, toNode); err != nil {
		fmt.Printf("⚠️  Warning: failed to remove grant from local ledger: %v\n", err)
	}

	if !a.Runner.Quiet {
		fmt.Printf("✅ Successfully revoked access from %s to %s.\n", fromNode, toNode)
	}
	return nil
}

// ListAuth 查询授权状态 (本地模式 / 单机靶向 / 远程轮询对照)
func (a *AuthManager) ListAuth(targetNode string, checkRemote, jsonOutput bool) error {
	// 模式 1: 单机靶向直接查实际授权
	if targetNode != "" {
		entries, err := a.fetchRemoteManagedKeys(targetNode)
		if err != nil {
			return fmt.Errorf("failed to fetch authorized keys from %s: %w", targetNode, err)
		}
		printTargetEntries(targetNode, entries)
		return nil
	}

	// 模式 2: 默认本地快速版 (读取 auth_ledger.json)
	if !checkRemote {
		ledger, err := a.Cfg.LoadLedger()
		if err != nil {
			return fmt.Errorf("failed to load local auth ledger: %w", err)
		}
		printLocalLedger(ledger)
		return nil
	}

	// 模式 3: 远程受控轮询并对照 (Check/Diff)
	return a.checkRemoteDrift()
}

// checkRemoteDrift 仅轮询 nodes.json 中的受控机器并与本地账本对照
func (a *AuthManager) checkRemoteDrift() error {
	nodes, err := a.Cfg.LoadNodes()
	if err != nil {
		return fmt.Errorf("failed to load managed nodes: %w", err)
	}
	if len(nodes) == 0 {
		fmt.Println("ℹ️  No managed nodes registered in ~/.config/agents-management/nodes.json.")
		return nil
	}

	ledger, err := a.Cfg.LoadLedger()
	if err != nil {
		return fmt.Errorf("failed to load local ledger: %w", err)
	}

	if !a.Runner.Quiet {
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
			fmt.Printf("⚠️  Failed to probe node %s: %v\n", res.node, res.err)
		} else {
			remoteMap[res.node] = res.entries
		}
	}

	// 对照比对
	var diffs []DiffResult

	// 检查期望账本中的条目是否在远端存在
	for _, g := range ledger.Grants {
		actualEntries, ok := remoteMap[g.To]
		if !ok {
			diffs = append(diffs, DiffResult{
				Node:     g.To,
				FromNode: g.From,
				Status:   "unreachable",
				Detail:   "Node could not be contacted",
			})
			continue
		}

		found := false
		for _, act := range actualEntries {
			if act.FromNode == g.From {
				found = true
				break
			}
		}

		if found {
			diffs = append(diffs, DiffResult{
				Node:        g.To,
				FromNode:    g.From,
				Status:      "in_sync",
				Detail:      "Matched local ledger and remote authorized_keys",
				Fingerprint: g.Fingerprint,
			})
		} else {
			diffs = append(diffs, DiffResult{
				Node:        g.To,
				FromNode:    g.From,
				Status:      "missing_remote",
				Detail:      "Present in local ledger, missing in authorized_keys",
				Fingerprint: g.Fingerprint,
			})
		}
	}

	// 检查远端存在但不在本地账本中的非预期条目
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

	printDiffResults(diffs)
	return nil
}

// ValidKeyTypes 支持的常见标准 SSH 公钥类型前缀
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

// ExtractAndValidatePublicKey 从命令输出中提取并严格校验有效的单行 SSH 公钥
func ExtractAndValidatePublicKey(raw string) (string, error) {
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && ValidKeyTypes[fields[0]] {
			// 校验第二段是否为合法 Base64 编码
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

// getOrGeneratePublicKey 连入源节点嗅探或静默生成公钥
func (a *AuthManager) getOrGeneratePublicKey(node string) (string, error) {
	env, err := a.Runner.DetectNodeEnv(node)
	if err != nil {
		return "", err
	}

	var rawOutput string

	if env.IsWindows {
		// Windows 平台：使用 EncodedCommand 执行 PowerShell 脚本
		// 优先使用 $env:USERPROFILE，回退使用 $HOME，定位 .ssh\id_*.pub
		psScript := `
$userDir = if ($env:USERPROFILE) { $env:USERPROFILE } elseif ($HOME) { $HOME } else { '' }
if (-not $userDir) { Write-Error "cannot locate user profile path on Windows"; exit 1 }
$sshDir = Join-Path $userDir '.ssh'
$ed = Join-Path $sshDir 'id_ed25519.pub'
$rsa = Join-Path $sshDir 'id_rsa.pub'
$ecdsa = Join-Path $sshDir 'id_ecdsa.pub'

if (Test-Path $ed) { Get-Content $ed -Raw }
elseif (Test-Path $rsa) { Get-Content $rsa -Raw }
elseif (Test-Path $ecdsa) { Get-Content $ecdsa -Raw }
else {
	New-Item -ItemType Directory -Force $sshDir | Out-Null
	$privKey = Join-Path $sshDir 'id_ed25519'
	& ssh-keygen -t ed25519 -N '""' -f $privKey -q
	if (Test-Path $ed) { Get-Content $ed -Raw }
	else { Write-Error "ssh-keygen failed to generate key at $ed"; exit 1 }
}
`
		res, err := a.Runner.RunPowerShell(node, psScript)
		if err != nil {
			return "", fmt.Errorf("failed to retrieve/generate public key on Windows node %s: %w (stderr: %s)", node, err, res.Stderr)
		}
		rawOutput = res.Stdout
	} else {
		// POSIX 平台
		shCmd := `sh -c '
			if [ -f ~/.ssh/id_ed25519.pub ]; then cat ~/.ssh/id_ed25519.pub;
			elif [ -f ~/.ssh/id_rsa.pub ]; then cat ~/.ssh/id_rsa.pub;
			elif [ -f ~/.ssh/id_ecdsa.pub ]; then cat ~/.ssh/id_ecdsa.pub;
			else
				mkdir -p ~/.ssh && chmod 700 ~/.ssh;
				ssh-keygen -t ed25519 -N "" -f ~/.ssh/id_ed25519 -q;
				cat ~/.ssh/id_ed25519.pub;
			fi
		'`
		res, err := a.Runner.RunSSH(node, shCmd)
		if err != nil {
			return "", fmt.Errorf("failed to retrieve/generate public key on node %s: %w (stderr: %s)", node, err, res.Stderr)
		}
		rawOutput = res.Stdout
	}

	pubKey, err := ExtractAndValidatePublicKey(rawOutput)
	if err != nil {
		return "", fmt.Errorf("invalid public key obtained from source node %s: %w", node, err)
	}
	return pubKey, nil
}

// injectAuthorizedKey 向目标节点追加授权公钥 (附带 am-managed 标签)
func (a *AuthManager) injectAuthorizedKey(toNode, fromNode, pubKey string) error {
	// 校验公钥合法性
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
		// Windows: 考虑当前用户 .ssh\authorized_keys 与管理员组 administrators_authorized_keys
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
		Add-Content -Path $file -Value @($tag, $fullKey) -Encoding utf8
	}
}
`, keyBase64, tagComment, cleanPubKey)

		res, err := a.Runner.RunPowerShell(toNode, psScript)
		if err != nil {
			return fmt.Errorf("failed to inject authorized key on Windows node %s: %w (stderr: %s)", toNode, err, res.Stderr)
		}
		return nil
	}

	// POSIX: 追加并校准 chmod 600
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

// removeAuthorizedKey 精准从目标机 authorized_keys 中剔除属于 fromNode 的条目
func (a *AuthManager) removeAuthorizedKey(toNode, fromNode string) error {
	env, err := a.Runner.DetectNodeEnv(toNode)
	if err != nil {
		return err
	}

	tagPrefix := fmt.Sprintf("# am-managed: from=%s", fromNode)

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

$tagPrefix = '%s'

foreach ($file in $targets) {
	$lines = Get-Content $file
	$out = @()
	$skipNext = $false
	foreach ($line in $lines) {
		if ($line -like "*$tagPrefix*") {
			$skipNext = $true
			continue
		}
		if ($skipNext -and -not [string]::IsNullOrWhiteSpace($line)) {
			$skipNext = $false
			continue
		}
		$skipNext = $false
		$out += $line
	}
	$out | Set-Content -Path $file -Encoding utf8
}
`, tagPrefix)
		res, err := a.Runner.RunPowerShell(toNode, psScript)
		if err != nil {
			return fmt.Errorf("failed to remove authorized key on Windows node %s: %w (stderr: %s)", toNode, err, res.Stderr)
		}
		return nil
	}

	// POSIX: 逐行扫描过滤
	shScript := fmt.Sprintf(`sh -c '
		if [ -f ~/.ssh/authorized_keys ]; then
			awk "
				/%s/ { skip=1; next }
				skip && NF { skip=0; next }
				{ skip=0; print }
			" ~/.ssh/authorized_keys > ~/.ssh/authorized_keys.tmp && mv ~/.ssh/authorized_keys.tmp ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys
		fi
	'`, tagPrefix)
	res, err := a.Runner.RunSSH(toNode, shScript)
	if err != nil {
		return fmt.Errorf("failed to remove authorized key on node %s: %w (stderr: %s)", toNode, err, res.Stderr)
	}
	return nil
}

// verifyDirectConnection 从 fromNode 直连 toNode 测试免密有效性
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

// fetchRemoteManagedKeys 读取单个远程节点上属于 am-managed 的授权公钥列表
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

		// 公钥行
		if lastTag != "" && (strings.HasPrefix(line, "ssh-") || strings.HasPrefix(line, "ecdsa-") || strings.HasPrefix(line, "sk-")) {
			fromNode := extractTagParam(lastTag, "from")
			grantedAt := extractTagParam(lastTag, "granted_at")
			keyType, fingerprint := parseKeyMeta(line)

			// 避免 Windows user auth 和 admin auth 重复包含相同公钥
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
		case "unexpected":
			statusText = "⚠️  unexpected"
		default:
			statusText = "❌ " + d.Status
		}
		fmt.Printf("%-16s %-16s %-16s %s\n", d.Node, d.FromNode, statusText, d.Detail)
	}
}
