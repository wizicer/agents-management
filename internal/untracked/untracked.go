package untracked

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

// SyncOptions 保存 untracked 同步的全部配置选项
type SyncOptions struct {
	Direction string   // "push" 或 "pull"
	Node      string   // 目标远程节点
	Paths     []string // 指定同步的目标相对路径列表 (为空或包含 "." 则全量)
	Proto     string   // "rsync" 或 "tar" (默认: "rsync")
	MaxSize   string   // 例如 "25M", "50MB", "0" (默认: "25M")
	SkipLarge bool     // 略过超出大小限制的大文件继续传输其余文件
	Force     bool     // 强制传输，完全绕过大文件门禁检查 (相当于 -m 0)
	DryRun    bool
}

// FileInfo 记录待同步文件的路径与体积
type FileInfo struct {
	RelPath   string
	SizeBytes int64
}

// UntrackedManager 管理未追踪文件的门禁扫描与双协议同步
type UntrackedManager struct {
	Runner *runner.Runner
	WS     *workspace.Info
}

// New 创建 UntrackedManager 实例
func New(r *runner.Runner, ws *workspace.Info) *UntrackedManager {
	return &UntrackedManager{
		Runner: r,
		WS:     ws,
	}
}

// Sync 执行未追踪文件的安全门禁扫描与传输 (支持跨平台适配)
func (m *UntrackedManager) Sync(opts SyncOptions) error {
	proto := strings.ToLower(opts.Proto)
	if proto == "" {
		proto = "rsync"
	}
	if proto != "rsync" && proto != "tar" {
		return fmt.Errorf("unsupported protocol %q: must be 'rsync' or 'tar'", opts.Proto)
	}

	var maxBytes int64
	if opts.Force {
		maxBytes = 0
	} else {
		var err error
		maxBytes, err = parseByteSize(opts.MaxSize)
		if err != nil {
			return fmt.Errorf("invalid --max-size format: %w", err)
		}
	}

	env, err := m.Runner.DetectNodeEnv(opts.Node)
	if err != nil {
		return fmt.Errorf("failed to detect remote environment for %s: %w", opts.Node, err)
	}

	if opts.Direction == "push" {
		return m.syncPush(opts, proto, maxBytes, env)
	} else if opts.Direction == "pull" {
		return m.syncPull(opts, proto, maxBytes, env)
	}

	return fmt.Errorf("invalid direction %q: must be 'push' or 'pull'", opts.Direction)
}

// syncPush 从本地将未追踪文件推送至远端
func (m *UntrackedManager) syncPush(opts SyncOptions, proto string, maxBytes int64, env *runner.NodeEnv) error {
	candidateFiles, err := m.getLocalUntrackedFiles()
	if err != nil {
		return fmt.Errorf("failed to scan local untracked files: %w", err)
	}

	if len(opts.Paths) > 0 {
		candidateFiles = FilterFilesByPaths(candidateFiles, opts.Paths)
	}

	if len(candidateFiles) == 0 {
		if !m.Runner.Quiet {
			if len(opts.Paths) > 0 {
				fmt.Printf("ℹ️  No untracked files found under specified path(s) %v. Nothing to synchronize.\n", opts.Paths)
			} else {
				fmt.Println("ℹ️  No untracked (and non-ignored) files found. Nothing to synchronize.")
			}
		}
		return nil
	}

	var validFiles []string
	var blockedFiles []FileInfo

	for _, rel := range candidateFiles {
		fullPath := filepath.Join(m.WS.RepoRoot, filepath.FromSlash(rel))
		fi, err := os.Stat(fullPath)
		if err != nil {
			continue
		}
		if fi.IsDir() {
			continue
		}

		if maxBytes > 0 && fi.Size() > maxBytes {
			blockedFiles = append(blockedFiles, FileInfo{
				RelPath:   rel,
				SizeBytes: fi.Size(),
			})
		} else {
			validFiles = append(validFiles, rel)
		}
	}

	if len(blockedFiles) > 0 {
		isCautiousLimit := maxBytes > 0 && maxBytes <= 5*1024*1024

		if opts.SkipLarge {
			if isCautiousLimit {
				fmt.Fprintf(os.Stderr, "\n🐢 Caution: Target node '%s' is in cautious mode (limit: %s).\n", opts.Node, opts.MaxSize)
				fmt.Fprintf(os.Stderr, "   Skipped %d untracked file(s) exceeding %s to prevent saturating bandwidth:\n", len(blockedFiles), opts.MaxSize)
			} else {
				fmt.Fprintf(os.Stderr, "\n⚠️  [LARGE FILE GATEKEEPER] Skipped %d untracked file(s) exceeding limit (%s):\n", len(blockedFiles), opts.MaxSize)
			}
			for _, f := range blockedFiles {
				fmt.Fprintf(os.Stderr, "   ⏭️  %-40s %s\n", f.RelPath, formatBytes(f.SizeBytes))
			}
			if len(validFiles) == 0 {
				fmt.Println("ℹ️  No remaining untracked files to transfer after skipping oversized files.")
				return nil
			}
		} else {
			if isCautiousLimit {
				fmt.Fprintf(os.Stderr, "\n🐢 Caution: Target node '%s' is configured with a cautious file limit of %s.\n", opts.Node, opts.MaxSize)
				fmt.Fprintf(os.Stderr, "   Pre-flight check blocked push of %d file(s) exceeding %s:\n", len(blockedFiles), opts.MaxSize)
			} else {
				fmt.Fprintf(os.Stderr, "\n❌ Large-file pre-flight gatekeeper blocked push to %s:\n", opts.Node)
			}
			for _, f := range blockedFiles {
				fmt.Fprintf(os.Stderr, "   ⛔ %-40s %s (exceeds limit %s)\n", f.RelPath, formatBytes(f.SizeBytes), opts.MaxSize)
			}
			fmt.Fprintf(os.Stderr, "\n💡 Options to proceed:\n")
			fmt.Fprintf(os.Stderr, "   • Force override:   re-run with '-f' (or '--force') to bypass size limit\n")
			fmt.Fprintf(os.Stderr, "   • Raise size limit: re-run with '-m <size>' (e.g. '-m 50M' or '-m 0' for unlimited)\n")
			fmt.Fprintf(os.Stderr, "   • Skip large files: re-run with '-s' (or '--skip-large') to ignore oversized files and continue\n")
			return fmt.Errorf("pre-flight check failed: %d file(s) exceed maximum allowed size (%s)", len(blockedFiles), opts.MaxSize)
		}
	}

	if opts.DryRun {
		fmt.Printf("🔍 [DRY-RUN] %d untracked file(s) eligible for push to %s:\n", len(validFiles), opts.Node)
		for _, rel := range validFiles {
			fmt.Printf("   + %s\n", rel)
		}
		return nil
	}

	if !m.Runner.Quiet {
		fmt.Printf("📦 Synchronizing %d untracked file(s) to %s via [%s]...\n", len(validFiles), opts.Node, proto)
	}

	tmpList, err := os.CreateTemp("", "am-untracked-*.txt")
	if err != nil {
		return fmt.Errorf("failed to create temporary file list: %w", err)
	}
	defer os.Remove(tmpList.Name())

	writer := bufio.NewWriter(tmpList)
	for _, rel := range validFiles {
		writer.WriteString(rel + "\n")
	}
	writer.Flush()
	tmpList.Close()

	if env.IsWindows {
		// Windows 目标节点 (固定基准 C:/Works)
		psWorkDir := fmt.Sprintf("C:/Works/%s", m.WS.RelPath)
		m.Runner.RunSSH(opts.Node, fmt.Sprintf("powershell -NoProfile -Command \"New-Item -ItemType Directory -Force -Path %s\"", psWorkDir))

		if proto == "tar" {
			// Windows 10/11 内置系统 tar.exe
			tarPackCmd := fmt.Sprintf("tar -cf - -T %s | ssh %s \"powershell -NoProfile -Command \\\"tar -xf - -C %s\\\"\"", tmpList.Name(), opts.Node, psWorkDir)
			_, err := m.Runner.RunLocal(m.WS.RepoRoot, "bash", "-c", tarPackCmd)
			if err != nil {
				return fmt.Errorf("tar stream push to Windows node failed: %w", err)
			}
		} else {
			// rsync push
			rsyncDest := fmt.Sprintf("%s:/cygdrive/c/Works/%s/", opts.Node, m.WS.RelPath)
			rsyncArgs := []string{"-az", "--progress", "--files-from=" + tmpList.Name(), "./", rsyncDest}
			if err := m.runRsyncStream(rsyncArgs); err != nil {
				return fmt.Errorf("rsync push to Windows node failed (hint: consider using --proto tar if remote has no rsync): %w", err)
			}
		}
	} else {
		// POSIX 目标节点
		remoteWorkDir := fmt.Sprintf("~/Works/%s", m.WS.RelPath)
		m.Runner.RunSSH(opts.Node, fmt.Sprintf("mkdir -p %s", remoteWorkDir))

		if proto == "rsync" {
			rsyncArgs := []string{"-az", "--progress", "--files-from=" + tmpList.Name(), "./", fmt.Sprintf("%s:%s/", opts.Node, remoteWorkDir)}
			if err := m.runRsyncStream(rsyncArgs); err != nil {
				return fmt.Errorf("rsync push failed: %w", err)
			}
		} else {
			tarPackCmd := fmt.Sprintf("tar -cf - -T %s | ssh %s \"tar -xf - -C %s/\"", tmpList.Name(), opts.Node, remoteWorkDir)
			_, err := m.Runner.RunLocal(m.WS.RepoRoot, "bash", "-c", tarPackCmd)
			if err != nil {
				return fmt.Errorf("tar stream push failed: %w", err)
			}
		}
	}

	if !m.Runner.Quiet {
		fmt.Printf("✅ Successfully synchronized %d file(s) to %s.\n", len(validFiles), opts.Node)
	}
	return nil
}

// parseRemoteFileList 解析包含 "大小 相对路径" 的远端扫描输出
func parseRemoteFileList(stdout string) []FileInfo {
	var files []FileInfo
	scanner := bufio.NewScanner(strings.NewReader(stdout))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, " ", 2)
		if len(parts) == 2 {
			var size int64
			fmt.Sscanf(parts[0], "%d", &size)
			rel := strings.Trim(parts[1], "\"")
			files = append(files, FileInfo{
				RelPath:   rel,
				SizeBytes: size,
			})
		}
	}
	return files
}

// syncPull 从远端拉取未追踪文件
func (m *UntrackedManager) syncPull(opts SyncOptions, proto string, maxBytes int64, env *runner.NodeEnv) error {
	var candidateFiles []FileInfo
	var remoteWorkDir string

	if env.IsWindows {
		remoteWorkDir = fmt.Sprintf("C:/Works/%s", m.WS.RelPath)
		if !m.Runner.Quiet {
			fmt.Printf("🔍 Scanning remote untracked files on Windows node %s:%s...\n", opts.Node, remoteWorkDir)
		}
		scanCmd := fmt.Sprintf("powershell -NoProfile -Command \"cd '%s'; git -c core.quotepath=false status --porcelain -uall | Select-String '^\\?\\? ' | ForEach-Object { \\$p = \\$_.Line.Substring(3).Trim('\"'); if (Test-Path -LiteralPath \\$p) { \\$len = (Get-Item -LiteralPath \\$p).Length; \\\"\\$len \\$p\\\" } }\"", remoteWorkDir)
		res, err := m.Runner.RunSSH(opts.Node, scanCmd)
		if err != nil {
			return fmt.Errorf("failed to scan remote untracked files on Windows node %s: %w", opts.Node, err)
		}
		candidateFiles = parseRemoteFileList(res.Stdout)
	} else {
		remoteWorkDir = fmt.Sprintf("~/Works/%s", m.WS.RelPath)
		if !m.Runner.Quiet {
			fmt.Printf("🔍 Scanning remote untracked files on %s:%s...\n", opts.Node, remoteWorkDir)
		}
		scanCmd := fmt.Sprintf("cd %s && git -c core.quotepath=false status --porcelain -uall | grep '^?? ' | cut -c4- | sed -e 's/^\"//' -e 's/\"$//' | while IFS= read -r f; do [ -f \"$f\" ] && wc -c < \"$f\" | tr -d ' ' | tr '\\n' ' ' && echo \"$f\"; done", remoteWorkDir)
		res, err := m.Runner.RunSSH(opts.Node, scanCmd)
		if err != nil {
			return fmt.Errorf("failed to scan remote untracked files on %s: %w", opts.Node, err)
		}
		candidateFiles = parseRemoteFileList(res.Stdout)
	}

	if len(opts.Paths) > 0 {
		candidateFiles = FilterFileInfosByPaths(candidateFiles, opts.Paths)
	}

	if len(candidateFiles) == 0 {
		if !m.Runner.Quiet {
			if len(opts.Paths) > 0 {
				fmt.Printf("ℹ️  No remote untracked files found under specified path(s) %v on %s.\n", opts.Paths, opts.Node)
			} else {
				fmt.Println("ℹ️  No remote untracked files found.")
			}
		}
		return nil
	}

	// 大文件门禁检查 (F9)
	var oversized []FileInfo
	var totalSize int64
	for _, fi := range candidateFiles {
		totalSize += fi.SizeBytes
		if maxBytes > 0 && fi.SizeBytes > maxBytes {
			oversized = append(oversized, fi)
		}
	}

	if len(oversized) > 0 {
		if opts.SkipLarge {
			var eligibleFiles []FileInfo
			var skippedSize int64
			oversizedMap := make(map[string]bool)
			for _, fi := range oversized {
				oversizedMap[fi.RelPath] = true
				skippedSize += fi.SizeBytes
			}
			for _, fi := range candidateFiles {
				if !oversizedMap[fi.RelPath] {
					eligibleFiles = append(eligibleFiles, fi)
				}
			}

			isCautiousLimit := maxBytes > 0 && maxBytes <= 5*1024*1024
			if isCautiousLimit {
				fmt.Fprintf(os.Stderr, "🐢 Caution: Target node '%s' is in cautious mode (limit: %s).\n", opts.Node, opts.MaxSize)
				fmt.Fprintf(os.Stderr, "   Skipped %d untracked file(s) exceeding %s to prevent saturating bandwidth:\n", len(oversized), opts.MaxSize)
			} else {
				fmt.Fprintf(os.Stderr, "⚠️  [LARGE FILE GATEKEEPER] Skipped %d untracked file(s) exceeding limit (%s):\n", len(oversized), opts.MaxSize)
			}
			for _, fi := range oversized {
				fmt.Fprintf(os.Stderr, "   ⏭️  %-40s %s\n", fi.RelPath, formatBytes(fi.SizeBytes))
			}

			if len(eligibleFiles) == 0 {
				fmt.Println("ℹ️  No remaining untracked files to transfer after skipping oversized files.")
				return nil
			}
			candidateFiles = eligibleFiles
			totalSize -= skippedSize
		} else {
			isCautiousLimit := maxBytes > 0 && maxBytes <= 5*1024*1024
			if isCautiousLimit {
				fmt.Fprintf(os.Stderr, "🐢 Caution: Target node '%s' is configured with a cautious file limit of %s.\n", opts.Node, opts.MaxSize)
				fmt.Fprintf(os.Stderr, "   Pre-flight check blocked pull of %d file(s) exceeding %s:\n", len(oversized), opts.MaxSize)
			} else {
				fmt.Fprintf(os.Stderr, "❌ Large-file pre-flight gatekeeper blocked pull from %s:\n", opts.Node)
			}
			for _, fi := range oversized {
				fmt.Fprintf(os.Stderr, "   ⛔ %-40s %s (exceeds limit %s)\n", fi.RelPath, formatBytes(fi.SizeBytes), opts.MaxSize)
			}
			fmt.Fprintf(os.Stderr, "\n💡 Options to proceed:\n")
			fmt.Fprintf(os.Stderr, "   • Force override:   re-run with '-f' (or '--force') to bypass size limit\n")
			fmt.Fprintf(os.Stderr, "   • Raise size limit: re-run with '-m <size>' (e.g. '-m 50M' or '-m 0' for unlimited)\n")
			fmt.Fprintf(os.Stderr, "   • Skip large files: re-run with '-s' (or '--skip-large') to ignore oversized files and continue\n")
			return fmt.Errorf("pre-flight check failed: %d file(s) exceed maximum allowed size (%s)", len(oversized), opts.MaxSize)
		}
	}

	if opts.DryRun {
		fmt.Printf("🔍 [DRY-RUN] %d remote untracked file(s) eligible for pull from %s (total: %s):\n", len(candidateFiles), opts.Node, formatBytes(totalSize))
		for _, fi := range candidateFiles {
			fmt.Printf("   + %-40s %s\n", fi.RelPath, formatBytes(fi.SizeBytes))
		}
		return nil
	}

	// 执行实际传输 (F1: 无论 rsync 还是 tar 均精准只传输未跟踪文件，绝不拉取 .git 或已跟踪文件)
	tmpList, err := os.CreateTemp("", "am-untracked-pull-*.txt")
	if err != nil {
		return fmt.Errorf("failed to create temporary file list for pull: %w", err)
	}
	defer os.Remove(tmpList.Name())

	for _, fi := range candidateFiles {
		tmpList.WriteString(fi.RelPath + "\n")
	}
	tmpList.Close()

	if env.IsWindows || proto == "tar" {
		if env.IsWindows {
			tarPullCmd := fmt.Sprintf("cat %s | ssh %s \"powershell -NoProfile -Command \\\"cd '%s'; tar.exe -cf - -T -\\\"\" | tar -xf - -C %s/", tmpList.Name(), opts.Node, remoteWorkDir, m.WS.RepoRoot)
			_, err := m.Runner.RunLocal(m.WS.RepoRoot, "bash", "-c", tarPullCmd)
			if err != nil {
				return fmt.Errorf("tar stream pull from Windows node failed: %w", err)
			}
		} else {
			tarPullCmd := fmt.Sprintf("cat %s | ssh %s \"cd %s && tar -cf - -T -\" | tar -xf - -C %s/", tmpList.Name(), opts.Node, remoteWorkDir, m.WS.RepoRoot)
			_, err := m.Runner.RunLocal(m.WS.RepoRoot, "bash", "-c", tarPullCmd)
			if err != nil {
				return fmt.Errorf("tar stream pull failed: %w", err)
			}
		}
	} else {
		// POSIX rsync 分支：使用本地临时文件作为 --files-from 清单
		rsyncArgs := []string{
			"-az",
			"--progress",
			"--files-from=" + tmpList.Name(),
			fmt.Sprintf("%s:%s/", opts.Node, remoteWorkDir),
			"./",
		}
		if err = m.runRsyncStream(rsyncArgs); err != nil {
			return fmt.Errorf("rsync pull failed: %w", err)
		}
	}

	if !m.Runner.Quiet {
		fmt.Printf("✅ Successfully pulled %d untracked file(s) (%s) from %s.\n", len(candidateFiles), formatBytes(totalSize), opts.Node)
	}
	return nil
}

func (m *UntrackedManager) runRsyncStream(args []string) error {
	if m.Runner.Verbose {
		fmt.Fprintf(os.Stderr, "➜ [rsync] %s\n", strings.Join(args, " "))
	}
	cmd := exec.Command("rsync", args...)
	cmd.Dir = m.WS.RepoRoot
	if !m.Runner.Quiet {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}
	return cmd.Run()
}

// getLocalUntrackedFiles 扫描本地 Git 工作区获取 ?? 标记且未被 ignore 的文件
func (m *UntrackedManager) getLocalUntrackedFiles() ([]string, error) {
	res, err := m.Runner.RunLocal(m.WS.RepoRoot, "git", "-c", "core.quotepath=false", "status", "--porcelain", "-uall")
	if err != nil {
		return nil, err
	}

	var files []string
	scanner := bufio.NewScanner(strings.NewReader(res.Stdout))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "?? ") {
			rel := strings.TrimPrefix(line, "?? ")
			rel = strings.Trim(rel, "\"")
			files = append(files, rel)
		}
	}

	return files, nil
}

// ParseByteSize 解析 "300M", "1M", "50MB", "1024K", "0" 为字节数
func ParseByteSize(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	if s == "" {
		return 300 * 1024 * 1024, nil
	}
	if s == "0" || s == "NONE" || s == "UNLIMITED" || s == "OFF" {
		return 0, nil
	}

	var multiplier int64 = 1
	if strings.HasSuffix(s, "MB") || strings.HasSuffix(s, "M") {
		multiplier = 1024 * 1024
		s = strings.TrimSuffix(strings.TrimSuffix(s, "MB"), "M")
	} else if strings.HasSuffix(s, "KB") || strings.HasSuffix(s, "K") {
		multiplier = 1024
		s = strings.TrimSuffix(strings.TrimSuffix(s, "KB"), "K")
	} else if strings.HasSuffix(s, "GB") || strings.HasSuffix(s, "G") {
		multiplier = 1024 * 1024 * 1024
		s = strings.TrimSuffix(strings.TrimSuffix(s, "GB"), "G")
	} else if strings.HasSuffix(s, "B") {
		s = strings.TrimSuffix(s, "B")
	}

	val, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, err
	}
	if val <= 0 {
		return 0, nil
	}
	return val * multiplier, nil
}

var parseByteSize = ParseByteSize

// FormatBytes 将字节数转换为人类可读字符串
func FormatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

var formatBytes = FormatBytes

// MatchPathPattern 检查给定相对文件路径 cleanF 是否匹配指定的路径过滤器 cp (支持目录前缀与 Glob 通配符)
func MatchPathPattern(cleanF, cp string) bool {
	if cleanF == cp {
		return true
	}
	if strings.HasPrefix(cleanF, cp+"/") {
		return true
	}
	if strings.ContainsAny(cp, "*?[]") {
		if matched, err := filepath.Match(cp, cleanF); err == nil && matched {
			return true
		}
		if !strings.Contains(cp, "/") {
			base := filepath.Base(cleanF)
			if matched, err := filepath.Match(cp, base); err == nil && matched {
				return true
			}
		}
	}
	return false
}

// FilterFilesByPaths 根据指定的相对路径列表过滤未跟踪文件
// 若 paths 为空，或包含 "."，则返回全量 files；否则保留匹配前缀或模式的文件
func FilterFilesByPaths(files []string, paths []string) []string {
	if len(paths) == 0 {
		return files
	}
	var cleanPaths []string
	for _, p := range paths {
		p = strings.TrimSpace(p)
		p = filepath.ToSlash(filepath.Clean(p))
		if p == "." || p == "" {
			return files
		}
		p = strings.TrimPrefix(p, "./")
		cleanPaths = append(cleanPaths, p)
	}

	var filtered []string
	for _, f := range files {
		cleanF := filepath.ToSlash(filepath.Clean(f))
		cleanF = strings.TrimPrefix(cleanF, "./")
		for _, cp := range cleanPaths {
			if MatchPathPattern(cleanF, cp) {
				filtered = append(filtered, f)
				break
			}
		}
	}
	return filtered
}

// FilterFileInfosByPaths 根据指定的相对路径列表过滤 FileInfo 列表
func FilterFileInfosByPaths(files []FileInfo, paths []string) []FileInfo {
	if len(paths) == 0 {
		return files
	}
	var cleanPaths []string
	for _, p := range paths {
		p = strings.TrimSpace(p)
		p = filepath.ToSlash(filepath.Clean(p))
		if p == "." || p == "" {
			return files
		}
		p = strings.TrimPrefix(p, "./")
		cleanPaths = append(cleanPaths, p)
	}

	var filtered []FileInfo
	for _, f := range files {
		cleanF := filepath.ToSlash(filepath.Clean(f.RelPath))
		cleanF = strings.TrimPrefix(cleanF, "./")
		for _, cp := range cleanPaths {
			if MatchPathPattern(cleanF, cp) {
				filtered = append(filtered, f)
				break
			}
		}
	}
	return filtered
}
