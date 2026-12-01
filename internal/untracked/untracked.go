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

// SyncOptions configures untracked-file synchronization.
type SyncOptions struct {
	Direction string   // Either "push" or "pull".
	Node      string   // Target remote node.
	Paths     []string // Workspace-relative paths to synchronize; empty or "." selects everything.
	Proto     string   // Either "rsync" or "tar", defaulting to "rsync".
	MaxSize   string   // Size limit such as "25M", "50MB", or "0"; defaults to "25M".
	SkipLarge bool     // Skip oversized files and transfer the remaining selection.
	Force     bool     // Bypass the per-file size gate, equivalent to an unlimited size.
	DryRun    bool
}

// FileInfo records the path and size of a file selected for synchronization.
type FileInfo struct {
	RelPath   string
	SizeBytes int64
}

// UntrackedManager scans, checks, and transfers untracked files through either protocol.
type UntrackedManager struct {
	Runner *runner.Runner
	WS     *workspace.Info
}

// New creates an UntrackedManager.
func New(r *runner.Runner, ws *workspace.Info) *UntrackedManager {
	return &UntrackedManager{
		Runner: r,
		WS:     ws,
	}
}

// Sync checks and transfers untracked files with cross-platform support.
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

// syncPush transfers local untracked files to the remote node.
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
		// Windows target using the standard Windows Works root.
		psWorkDir := fmt.Sprintf("C:/Works/%s", m.WS.RelPath)
		m.Runner.RunSSH(opts.Node, fmt.Sprintf("powershell -NoProfile -Command \"New-Item -ItemType Directory -Force -Path %s\"", psWorkDir))

		if proto == "tar" {
			// Use tar.exe provided by Windows 10 and 11.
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
		// POSIX target.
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

// parseRemoteFileList parses remote scan lines containing size and relative path.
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

// syncPull transfers remote untracked files to the local workspace.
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

	// Check the per-file size gate (F9).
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

	// Transfer only untracked files with either protocol, never .git or tracked files (F1).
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
		// For POSIX rsync, use a local temporary file as the --files-from manifest.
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

// getLocalUntrackedFiles finds non-ignored files marked ?? by Git.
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

// ParseByteSize converts sizes such as "300M", "1M", "50MB", "1024K", and "0" to bytes.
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

// FormatBytes formats a byte count for human-readable output.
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

// MatchPathPattern matches a relative path against a directory prefix or glob pattern.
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

// FilterFilesByPaths filters untracked files by workspace-relative paths.
// An empty filter or "." selects all files; otherwise retain prefix or pattern matches.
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

// FilterFileInfosByPaths filters FileInfo entries by workspace-relative paths.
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
