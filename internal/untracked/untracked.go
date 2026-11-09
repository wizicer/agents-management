package untracked

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

// SyncOptions 保存 untracked 同步的全部配置选项
type SyncOptions struct {
	Direction string // "push" 或 "pull"
	Node      string // 目标远程节点
	Proto     string // "rsync" 或 "tar" (默认: "rsync")
	MaxSize   string // 例如 "25M", "50MB" (默认: "25M")
	DryRun    bool
	Delete    bool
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

	maxBytes, err := parseByteSize(opts.MaxSize)
	if err != nil {
		return fmt.Errorf("invalid --max-size format: %w", err)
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

	if len(candidateFiles) == 0 {
		if !m.Runner.Quiet {
			fmt.Println("ℹ️  No untracked (and non-ignored) files found. Nothing to synchronize.")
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

		if fi.Size() > maxBytes {
			blockedFiles = append(blockedFiles, FileInfo{
				RelPath:   rel,
				SizeBytes: fi.Size(),
			})
		} else {
			validFiles = append(validFiles, rel)
		}
	}

	if len(blockedFiles) > 0 {
		fmt.Printf("\n❌ [LARGE FILE GATEKEEPER] %d file(s) exceed maximum threshold of %s:\n", len(blockedFiles), opts.MaxSize)
		for _, f := range blockedFiles {
			fmt.Printf("   - %s (%s)\n", f.RelPath, formatBytes(f.SizeBytes))
		}
		return fmt.Errorf("transfer aborted: please add large files to .gitignore or adjust --max-size")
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
			rsyncArgs := []string{"-avz", "--files-from=" + tmpList.Name(), "./", rsyncDest}
			if opts.Delete {
				rsyncArgs = append(rsyncArgs, "--delete")
			}
			_, err := m.Runner.RunLocal(m.WS.RepoRoot, "rsync", rsyncArgs...)
			if err != nil {
				return fmt.Errorf("rsync push to Windows node failed (hint: consider using --proto tar if remote has no rsync): %w", err)
			}
		}
	} else {
		// POSIX 目标节点
		remoteWorkDir := fmt.Sprintf("~/Works/%s", m.WS.RelPath)
		m.Runner.RunSSH(opts.Node, fmt.Sprintf("mkdir -p %s", remoteWorkDir))

		if proto == "rsync" {
			rsyncArgs := []string{"-avz", "--files-from=" + tmpList.Name(), "./", fmt.Sprintf("%s:%s/", opts.Node, remoteWorkDir)}
			if opts.Delete {
				rsyncArgs = append(rsyncArgs, "--delete")
			}
			_, err := m.Runner.RunLocal(m.WS.RepoRoot, "rsync", rsyncArgs...)
			if err != nil {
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

// syncPull 从远端拉取未追踪文件
func (m *UntrackedManager) syncPull(opts SyncOptions, proto string, maxBytes int64, env *runner.NodeEnv) error {
	if env.IsWindows {
		psWorkDir := fmt.Sprintf("C:/Works/%s", m.WS.RelPath)
		if !m.Runner.Quiet {
			fmt.Printf("🔍 Scanning remote untracked files on Windows node %s:%s...\n", opts.Node, psWorkDir)
		}
		scanCmd := fmt.Sprintf("powershell -NoProfile -Command \"cd %s; git status --porcelain -uall\"", psWorkDir)
		res, err := m.Runner.RunSSH(opts.Node, scanCmd)
		if err != nil {
			return fmt.Errorf("failed to scan remote untracked files on Windows node %s: %w", opts.Node, err)
		}

		var candidateFiles []string
		scanner := bufio.NewScanner(strings.NewReader(res.Stdout))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if strings.HasPrefix(line, "?? ") {
				rel := strings.TrimPrefix(line, "?? ")
				rel = strings.Trim(rel, "\"")
				candidateFiles = append(candidateFiles, rel)
			}
		}

		if len(candidateFiles) == 0 {
			if !m.Runner.Quiet {
				fmt.Println("ℹ️  No remote untracked files found.")
			}
			return nil
		}

		if opts.DryRun {
			fmt.Printf("🔍 [DRY-RUN] %d remote untracked file(s) eligible for pull from %s:\n", len(candidateFiles), opts.Node)
			for _, rel := range candidateFiles {
				fmt.Printf("   + %s\n", rel)
			}
			return nil
		}

		// 使用 tar 流式拉回
		tarPullCmd := fmt.Sprintf("ssh %s \"powershell -NoProfile -Command \\\"cd %s; git status --porcelain -uall | Select-String '^\\?\\? ' | ForEach-Object { \\$_.Line.Substring(3).Trim('\\\\\"') } | tar -cf - -T -\\\"\" | tar -xf - -C %s/", opts.Node, psWorkDir, m.WS.RepoRoot)
		_, err = m.Runner.RunLocal(m.WS.RepoRoot, "bash", "-c", tarPullCmd)
		if err != nil {
			return fmt.Errorf("tar stream pull from Windows node failed: %w", err)
		}
	} else {
		// POSIX 目标节点
		remoteWorkDir := fmt.Sprintf("~/Works/%s", m.WS.RelPath)
		if !m.Runner.Quiet {
			fmt.Printf("🔍 Scanning remote untracked files on %s:%s...\n", opts.Node, remoteWorkDir)
		}

		scanCmd := fmt.Sprintf("cd %s && git status --porcelain -uall", remoteWorkDir)
		res, err := m.Runner.RunSSH(opts.Node, scanCmd)
		if err != nil {
			return fmt.Errorf("failed to scan remote untracked files on %s: %w", opts.Node, err)
		}

		var candidateFiles []string
		scanner := bufio.NewScanner(strings.NewReader(res.Stdout))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if strings.HasPrefix(line, "?? ") {
				rel := strings.TrimPrefix(line, "?? ")
				rel = strings.Trim(rel, "\"")
				candidateFiles = append(candidateFiles, rel)
			}
		}

		if len(candidateFiles) == 0 {
			if !m.Runner.Quiet {
				fmt.Println("ℹ️  No remote untracked files found.")
			}
			return nil
		}

		if opts.DryRun {
			fmt.Printf("🔍 [DRY-RUN] %d remote untracked file(s) eligible for pull from %s:\n", len(candidateFiles), opts.Node)
			for _, rel := range candidateFiles {
				fmt.Printf("   + %s\n", rel)
			}
			return nil
		}

		if proto == "rsync" {
			remoteListCmd := fmt.Sprintf("cd %s && git status --porcelain -uall | grep '^?? ' | cut -c4- > /tmp/am-pull-list.txt", remoteWorkDir)
			m.Runner.RunSSH(opts.Node, remoteListCmd)
			defer m.Runner.RunSSH(opts.Node, "rm -f /tmp/am-pull-list.txt")

			rsyncArgs := []string{
				"-avz",
				fmt.Sprintf("%s:%s/", opts.Node, remoteWorkDir),
				"./",
			}
			_, err := m.Runner.RunLocal(m.WS.RepoRoot, "rsync", rsyncArgs...)
			if err != nil {
				return fmt.Errorf("rsync pull failed: %w", err)
			}
		} else {
			tarPullCmd := fmt.Sprintf("ssh %s \"cd %s && git status --porcelain -uall | grep '^?? ' | cut -c4- | tar -cf - -T -\" | tar -xf - -C %s/", opts.Node, remoteWorkDir, m.WS.RepoRoot)
			_, err := m.Runner.RunLocal(m.WS.RepoRoot, "bash", "-c", tarPullCmd)
			if err != nil {
				return fmt.Errorf("tar stream pull failed: %w", err)
			}
		}
	}

	if !m.Runner.Quiet {
		fmt.Printf("✅ Successfully pulled untracked files from %s.\n", opts.Node)
	}
	return nil
}

// getLocalUntrackedFiles 扫描本地 Git 工作区获取 ?? 标记且未被 ignore 的文件
func (m *UntrackedManager) getLocalUntrackedFiles() ([]string, error) {
	res, err := m.Runner.RunLocal(m.WS.RepoRoot, "git", "status", "--porcelain", "-uall")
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

// parseByteSize 解析 "25M", "50MB", "1024K" 为字节数
func parseByteSize(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	if s == "" {
		return 25 * 1024 * 1024, nil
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
	return val * multiplier, nil
}

// formatBytes 将字节数转换为人类可读字符串
func formatBytes(b int64) string {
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
