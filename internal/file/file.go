package file

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"agents_management/internal/runner"
	"agents_management/internal/untracked"
	"agents_management/internal/workspace"
)

// SyncOptions 保存 file 同步的完整配置选项
type SyncOptions struct {
	Direction string   // "push" 或 "pull"
	Node      string   // 目标节点
	Paths     []string // 要传输的目标文件或目录路径列表
	Proto     string   // "rsync" 或 "tar" (默认: "rsync")
	MaxSize   string   // 默认: "25M", 可指定 "0" 或 "unlimited" 解除限制
	SkipLarge bool     // 略过超出大小限制的大文件继续传输其余文件
	Force     bool     // 强制传输，完全绕过大文件门禁检查 (相当于 -m 0)
	DryRun    bool
}

// FileInfo 记录待同步文件的路径与体积
type FileInfo struct {
	RelPath   string // 相对于工作区根目录的 POSIX 相对路径
	SizeBytes int64
}

// FileManager 提供任意文件/目录的安全门禁与双协议传输 (不受 .gitignore 限制)
type FileManager struct {
	Runner *runner.Runner
	WS     *workspace.Info
}

// New 创建 FileManager 实例
func New(r *runner.Runner, ws *workspace.Info) *FileManager {
	return &FileManager{
		Runner: r,
		WS:     ws,
	}
}

// Sync 执行任意文件/文件夹的安全门禁扫描与双协议传输
func (m *FileManager) Sync(opts SyncOptions) error {
	if len(opts.Paths) == 0 {
		return fmt.Errorf("no files or directories specified to transfer")
	}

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
		maxBytes, err = untracked.ParseByteSize(opts.MaxSize)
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

// syncPush 从本地将指定文件/文件夹推送至远端对应工作区
func (m *FileManager) syncPush(opts SyncOptions, proto string, maxBytes int64, env *runner.NodeEnv) error {
	candidateFiles, err := m.collectLocalFiles(opts.Paths)
	if err != nil {
		return err
	}

	if len(candidateFiles) == 0 {
		if !m.Runner.Quiet {
			fmt.Println("ℹ️  No files found matching the specified path(s). Nothing to synchronize.")
		}
		return nil
	}

	// 大文件门禁检查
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
				fmt.Fprintf(os.Stderr, "   Skipped %d file(s) exceeding %s to prevent saturating bandwidth:\n", len(oversized), opts.MaxSize)
			} else {
				fmt.Fprintf(os.Stderr, "⚠️  [LARGE FILE GATEKEEPER] Skipped %d file(s) exceeding limit (%s):\n", len(oversized), opts.MaxSize)
			}
			for _, fi := range oversized {
				fmt.Fprintf(os.Stderr, "   ⏭️  %-40s %s\n", fi.RelPath, untracked.FormatBytes(fi.SizeBytes))
			}

			if len(eligibleFiles) == 0 {
				fmt.Println("ℹ️  No remaining files to transfer after skipping oversized files.")
				return nil
			}
			candidateFiles = eligibleFiles
			totalSize -= skippedSize
		} else {
			isCautiousLimit := maxBytes > 0 && maxBytes <= 5*1024*1024
			if isCautiousLimit {
				fmt.Fprintf(os.Stderr, "\n🐢 Caution: Target node '%s' is configured with a cautious file limit of %s.\n", opts.Node, opts.MaxSize)
				fmt.Fprintf(os.Stderr, "   Pre-flight check blocked push of %d file(s) exceeding %s:\n", len(oversized), opts.MaxSize)
			} else {
				fmt.Fprintf(os.Stderr, "\n❌ Large-file pre-flight gatekeeper blocked push to %s:\n", opts.Node)
			}
			for _, fi := range oversized {
				fmt.Fprintf(os.Stderr, "   ⛔ %-40s %s (exceeds limit %s)\n", fi.RelPath, untracked.FormatBytes(fi.SizeBytes), opts.MaxSize)
			}
			fmt.Fprintf(os.Stderr, "\n💡 Options to proceed:\n")
			fmt.Fprintf(os.Stderr, "   • Force override:   re-run with '-f' (or '--force') to bypass size limit\n")
			fmt.Fprintf(os.Stderr, "   • Raise size limit: re-run with '-m <size>' (e.g. '-m 50M' or '-m 0' for unlimited)\n")
			fmt.Fprintf(os.Stderr, "   • Skip large files: re-run with '-s' (or '--skip-large') to ignore oversized files and continue\n")
			return fmt.Errorf("pre-flight check failed: %d file(s) exceed maximum allowed size (%s)", len(oversized), opts.MaxSize)
		}
	}

	if opts.DryRun {
		fmt.Printf("🔍 [DRY-RUN] %d file(s) eligible for push to %s (total: %s):\n", len(candidateFiles), opts.Node, untracked.FormatBytes(totalSize))
		for _, fi := range candidateFiles {
			fmt.Printf("   + %-50s %s\n", fi.RelPath, untracked.FormatBytes(fi.SizeBytes))
		}
		return nil
	}

	if !m.Runner.Quiet {
		fmt.Printf("📦 Synchronizing %d file(s) (%s) to %s via [%s]...\n", len(candidateFiles), untracked.FormatBytes(totalSize), opts.Node, proto)
	}

	tmpList, err := os.CreateTemp("", "am-file-push-*.txt")
	if err != nil {
		return fmt.Errorf("failed to create temporary file list: %w", err)
	}
	defer os.Remove(tmpList.Name())

	writer := bufio.NewWriter(tmpList)
	for _, fi := range candidateFiles {
		writer.WriteString(fi.RelPath + "\n")
	}
	writer.Flush()
	tmpList.Close()

	if env.IsWindows {
		// Windows 目标节点 (固定基准 C:/Works/<RelPath>)
		psWorkDir := fmt.Sprintf("C:/Works/%s", m.WS.RelPath)
		m.Runner.RunSSH(opts.Node, fmt.Sprintf("powershell -NoProfile -Command \"New-Item -ItemType Directory -Force -Path '%s'\"", psWorkDir))

		if proto == "tar" {
			tarPackCmd := fmt.Sprintf("tar -cf - -T %s | ssh %s \"powershell -NoProfile -Command \\\"tar -xf - -C '%s'\\\"\"", tmpList.Name(), opts.Node, psWorkDir)
			_, err := m.Runner.RunLocal(m.WS.RepoRoot, "bash", "-c", tarPackCmd)
			if err != nil {
				return fmt.Errorf("tar stream push to Windows node failed: %w", err)
			}
		} else {
			rsyncDest := fmt.Sprintf("%s:/cygdrive/c/Works/%s/", opts.Node, m.WS.RelPath)
			rsyncArgs := []string{"-avz", "--files-from=" + tmpList.Name(), "./", rsyncDest}
			_, err := m.Runner.RunLocal(m.WS.RepoRoot, "rsync", rsyncArgs...)
			if err != nil {
				return fmt.Errorf("rsync push to Windows node failed (hint: consider using --proto tar if remote has no rsync): %w", err)
			}
		}
	} else {
		// POSIX 目标节点 (~/Works/<RelPath>)
		remoteWorkDir := fmt.Sprintf("~/Works/%s", m.WS.RelPath)
		m.Runner.RunSSH(opts.Node, fmt.Sprintf("mkdir -p %s", remoteWorkDir))

		if proto == "rsync" {
			rsyncArgs := []string{"-avz", "--files-from=" + tmpList.Name(), "./", fmt.Sprintf("%s:%s/", opts.Node, remoteWorkDir)}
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
		fmt.Printf("✅ Successfully synchronized %d file(s) (%s) to %s.\n", len(candidateFiles), untracked.FormatBytes(totalSize), opts.Node)
	}
	return nil
}

// syncPull 从远端拉取指定文件/文件夹至本地对应工作区
func (m *FileManager) syncPull(opts SyncOptions, proto string, maxBytes int64, env *runner.NodeEnv) error {
	relPaths, err := m.normalizeTargetPaths(opts.Paths)
	if err != nil {
		return err
	}

	var candidateFiles []FileInfo
	var remoteWorkDir string

	if env.IsWindows {
		remoteWorkDir = fmt.Sprintf("C:/Works/%s", m.WS.RelPath)
		if !m.Runner.Quiet {
			fmt.Printf("🔍 Scanning remote file(s) on Windows node %s:%s...\n", opts.Node, remoteWorkDir)
		}

		var quoted []string
		for _, p := range relPaths {
			quoted = append(quoted, fmt.Sprintf("'%s'", p))
		}
		psScript := fmt.Sprintf(`$ws = '%s'
if (-not (Test-Path $ws)) {
    [Console]::Error.WriteLine("AM_WS_NOT_FOUND:" + $ws)
    exit 3
}
Set-Location $ws
$paths = @(%s)
foreach ($p in $paths) {
    if ($p -match '[*?\[\]]') {
        $matched = @()
        if ($p -match '[\\/]') {
            $bdir = Split-Path $p
            $pat = Split-Path $p -Leaf
            if (Test-Path $bdir) {
                $matched = @(Get-ChildItem -Path $bdir -Recurse -File -Filter $pat -ErrorAction SilentlyContinue | Where-Object { $_.FullName -notmatch '[\\/]\.git([\\/]|$)' })
            }
        } else {
            $matched = @(Get-ChildItem -Path . -Recurse -File -Filter $p -ErrorAction SilentlyContinue | Where-Object { $_.FullName -notmatch '[\\/]\.git([\\/]|$)' })
        }
        if ($matched.Count -eq 0) {
            [Console]::Error.WriteLine("AM_NOT_FOUND:" + $p)
            exit 2
        }
        foreach ($item in $matched) {
            $rel = Resolve-Path -Relative $item.FullName
            $rel = $rel.TrimStart('.\').Replace('\', '/')
            "$($item.Length) $rel"
        }
    } else {
        if (-not (Test-Path $p)) {
            [Console]::Error.WriteLine("AM_NOT_FOUND:" + $p)
            exit 2
        }
        if ((Get-Item $p) -is [System.IO.DirectoryInfo]) {
            Get-ChildItem -Path $p -Recurse -File | Where-Object { $_.FullName -notmatch '[\\/]\.git([\\/]|$)' } | ForEach-Object {
                $rel = Resolve-Path -Relative $_.FullName
                $rel = $rel.TrimStart('.\').Replace('\', '/')
                "$($_.Length) $rel"
            }
        } else {
            $item = Get-Item $p
            $rel = Resolve-Path -Relative $item.FullName
            $rel = $rel.TrimStart('.\').Replace('\', '/')
            "$($item.Length) $rel"
        }
    }
}`, remoteWorkDir, strings.Join(quoted, ", "))
		res, err := m.Runner.RunPowerShell(opts.Node, psScript)
		if err != nil {
			return parseScanError(err, res.Stderr, opts.Node, remoteWorkDir)
		}
		candidateFiles = parseRemoteFileList(res.Stdout)
	} else {
		remoteWorkDir = fmt.Sprintf("~/Works/%s", m.WS.RelPath)
		if !m.Runner.Quiet {
			fmt.Printf("🔍 Scanning remote file(s) on %s:%s...\n", opts.Node, remoteWorkDir)
		}

		var escapedPaths []string
		for _, p := range relPaths {
			escapedPaths = append(escapedPaths, fmt.Sprintf("%q", p))
		}
		scanScript := fmt.Sprintf(`sh -c '
d="%s"
case "$d" in
  "~"/*) d="$HOME/${d#\~/}" ;;
  "~") d="$HOME" ;;
esac
if [ ! -d "$d" ]; then
    echo "AM_WS_NOT_FOUND:$d" >&2
    exit 3
fi
cd "$d" || exit 3
for p in %s; do
    case "$p" in
      *[*?[]*)
        matched_count=0
        case "$p" in
          */*)
            bdir=$(dirname "$p")
            pat=$(basename "$p")
            if [ -d "$bdir" ]; then
              flist=$(find "$bdir" -name .git -prune -o -type f -name "$pat" -print 2>/dev/null)
              if [ -n "$flist" ]; then
                echo "$flist" | while IFS= read -r f; do
                  [ -n "$f" ] && wc -c < "$f" | tr -d " " | tr "\n" " " && echo "$f"
                done
                matched_count=1
              fi
            fi
            ;;
          *)
            flist=$(find . -name .git -prune -o -type f -name "$p" -print 2>/dev/null)
            if [ -n "$flist" ]; then
              echo "$flist" | while IFS= read -r f; do
                [ -n "$f" ] && wc -c < "$f" | tr -d " " | tr "\n" " " && echo "$f"
              done
              matched_count=1
            fi
            ;;
        esac
        if [ "$matched_count" -eq 0 ]; then
            echo "AM_NOT_FOUND:$p" >&2
            exit 2
        fi
        ;;
      *)
        if [ ! -e "$p" ]; then
            echo "AM_NOT_FOUND:$p" >&2
            exit 2
        fi
        if [ -d "$p" ]; then
            find "$p" -name .git -prune -o -type f -print | while IFS= read -r f; do wc -c < "$f" | tr -d " " | tr "\n" " " && echo "$f"; done
        else
            wc -c < "$p" | tr -d " " | tr "\n" " " && echo "$p"
        fi
        ;;
    esac
done
'`, remoteWorkDir, strings.Join(escapedPaths, " "))
		res, err := m.Runner.RunSSH(opts.Node, scanScript)
		if err != nil {
			return parseScanError(err, res.Stderr, opts.Node, remoteWorkDir)
		}
		candidateFiles = parseRemoteFileList(res.Stdout)
	}

	if len(candidateFiles) == 0 {
		if !m.Runner.Quiet {
			fmt.Println("ℹ️  No files found on remote for the specified path(s).")
		}
		return nil
	}

	// 大文件门禁检查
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
				fmt.Fprintf(os.Stderr, "   Skipped %d file(s) exceeding %s to prevent saturating bandwidth:\n", len(oversized), opts.MaxSize)
			} else {
				fmt.Fprintf(os.Stderr, "⚠️  [LARGE FILE GATEKEEPER] Skipped %d file(s) exceeding limit (%s):\n", len(oversized), opts.MaxSize)
			}
			for _, fi := range oversized {
				fmt.Fprintf(os.Stderr, "   ⏭️  %-40s %s\n", fi.RelPath, untracked.FormatBytes(fi.SizeBytes))
			}

			if len(eligibleFiles) == 0 {
				fmt.Println("ℹ️  No remaining files to transfer after skipping oversized files.")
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
				fmt.Fprintf(os.Stderr, "   ⛔ %-40s %s (exceeds limit %s)\n", fi.RelPath, untracked.FormatBytes(fi.SizeBytes), opts.MaxSize)
			}
			fmt.Fprintf(os.Stderr, "\n💡 Options to proceed:\n")
			fmt.Fprintf(os.Stderr, "   • Force override:   re-run with '-f' (or '--force') to bypass size limit\n")
			fmt.Fprintf(os.Stderr, "   • Raise size limit: re-run with '-m <size>' (e.g. '-m 50M' or '-m 0' for unlimited)\n")
			fmt.Fprintf(os.Stderr, "   • Skip large files: re-run with '-s' (or '--skip-large') to ignore oversized files and continue\n")
			return fmt.Errorf("pre-flight check failed: %d file(s) exceed maximum allowed size (%s)", len(oversized), opts.MaxSize)
		}
	}

	if opts.DryRun {
		fmt.Printf("🔍 [DRY-RUN] %d remote file(s) eligible for pull from %s (total: %s):\n", len(candidateFiles), opts.Node, untracked.FormatBytes(totalSize))
		for _, fi := range candidateFiles {
			fmt.Printf("   + %-50s %s\n", fi.RelPath, untracked.FormatBytes(fi.SizeBytes))
		}
		return nil
	}

	// 执行拉取传输
	if env.IsWindows || proto == "tar" {
		if env.IsWindows {
			var tarArgs []string
			for _, fi := range candidateFiles {
				tarArgs = append(tarArgs, fmt.Sprintf("'%s'", fi.RelPath))
			}
			tarPullCmd := fmt.Sprintf("ssh %s \"powershell -NoProfile -Command \\\"Set-Location '%s'; tar -cf - %s\\\"\" | tar -xf - -C %s/", opts.Node, remoteWorkDir, strings.Join(tarArgs, " "), m.WS.RepoRoot)
			_, err := m.Runner.RunLocal(m.WS.RepoRoot, "bash", "-c", tarPullCmd)
			if err != nil {
				return fmt.Errorf("tar stream pull from Windows node failed: %w", err)
			}
		} else {
			var tarArgs []string
			for _, fi := range candidateFiles {
				tarArgs = append(tarArgs, fmt.Sprintf("%q", fi.RelPath))
			}
			tarPullCmd := fmt.Sprintf("ssh %s \"cd %s && tar -cf - %s\" | tar -xf - -C %s/", opts.Node, remoteWorkDir, strings.Join(tarArgs, " "), m.WS.RepoRoot)
			_, err := m.Runner.RunLocal(m.WS.RepoRoot, "bash", "-c", tarPullCmd)
			if err != nil {
				return fmt.Errorf("tar stream pull failed: %w", err)
			}
		}
	} else {
		// POSIX rsync 分支：使用本地临时文件作为 --files-from 清单
		tmpList, err := os.CreateTemp("", "am-file-pull-*.txt")
		if err != nil {
			return fmt.Errorf("failed to create temporary file list for pull: %w", err)
		}
		defer os.Remove(tmpList.Name())

		for _, fi := range candidateFiles {
			tmpList.WriteString(fi.RelPath + "\n")
		}
		tmpList.Close()

		rsyncArgs := []string{
			"-avz",
			"--files-from=" + tmpList.Name(),
			fmt.Sprintf("%s:%s/", opts.Node, remoteWorkDir),
			"./",
		}
		_, err = m.Runner.RunLocal(m.WS.RepoRoot, "rsync", rsyncArgs...)
		if err != nil {
			return fmt.Errorf("rsync pull failed: %w", err)
		}
	}

	if !m.Runner.Quiet {
		fmt.Printf("✅ Successfully pulled %d file(s) (%s) from %s.\n", len(candidateFiles), untracked.FormatBytes(totalSize), opts.Node)
	}
	return nil
}

// HasWildcard 检查路径是否包含通配符字符 (*, ?, [])
func HasWildcard(path string) bool {
	return strings.ContainsAny(path, "*?[]")
}

// collectLocalFiles 遍历本地指定的文件或目录并收集文件信息 (递归，不受 .gitignore 影响，支持通配符模式)
func (m *FileManager) collectLocalFiles(paths []string) ([]FileInfo, error) {
	seen := make(map[string]bool)
	var files []FileInfo

	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}

		absPath := p
		if !filepath.IsAbs(absPath) {
			cwd, _ := os.Getwd()
			absPath = filepath.Clean(filepath.Join(cwd, p))
		}

		// 检查是否包含通配符模式
		if HasWildcard(absPath) {
			relPattern, rErr := filepath.Rel(m.WS.RepoRoot, absPath)
			if rErr != nil || strings.HasPrefix(relPattern, "..") {
				return nil, fmt.Errorf("path %q is outside workspace root (%s)", p, m.WS.RepoRoot)
			}
			relPatternSlash := filepath.ToSlash(relPattern)
			patternBase := filepath.Base(relPatternSlash)

			searchDir := filepath.Dir(absPath)
			for HasWildcard(searchDir) {
				searchDir = filepath.Dir(searchDir)
			}

			var matches []string
			if sFi, sErr := os.Stat(searchDir); sErr == nil && sFi.IsDir() {
				_ = filepath.Walk(searchDir, func(subPath string, info os.FileInfo, walkErr error) error {
					if walkErr != nil || info == nil {
						return walkErr
					}
					if info.IsDir() {
						if info.Name() == ".git" {
							return filepath.SkipDir
						}
						return nil
					}

					relToRepo, err := filepath.Rel(m.WS.RepoRoot, subPath)
					if err != nil || strings.HasPrefix(relToRepo, "..") {
						return nil
					}
					relToRepoSlash := filepath.ToSlash(relToRepo)

					// 1. 若模式不含子路径 (如 "*.zip")，按文件名递归匹配
					if !strings.Contains(relPatternSlash, "/") {
						if matched, _ := filepath.Match(patternBase, info.Name()); matched {
							matches = append(matches, subPath)
							return nil
						}
					}
					// 2. 若模式包含路径 (如 "nested/*.zip")，按相对于工作区的完整路径匹配
					if matched, _ := filepath.Match(relPatternSlash, relToRepoSlash); matched {
						matches = append(matches, subPath)
					}
					return nil
				})
			}

			if len(matches) == 0 {
				return nil, fmt.Errorf("local wildcard pattern %q did not match any files", p)
			}

			for _, mPath := range matches {
				fi, err := os.Stat(mPath)
				if err != nil || fi.IsDir() {
					continue
				}
				relToRepo, err := filepath.Rel(m.WS.RepoRoot, mPath)
				if err != nil || strings.HasPrefix(relToRepo, "..") {
					continue
				}
				relSlash := filepath.ToSlash(relToRepo)
				if !seen[relSlash] {
					seen[relSlash] = true
					files = append(files, FileInfo{
						RelPath:   relSlash,
						SizeBytes: fi.Size(),
					})
				}
			}
			continue
		}

		fi, err := os.Stat(absPath)
		if err != nil {
			return nil, fmt.Errorf("local path %q does not exist: %w", p, err)
		}

		relToRepo, err := filepath.Rel(m.WS.RepoRoot, absPath)
		if err != nil || strings.HasPrefix(relToRepo, "..") {
			return nil, fmt.Errorf("path %q is outside workspace root (%s)", p, m.WS.RepoRoot)
		}

		if fi.IsDir() {
			err = filepath.Walk(absPath, func(subPath string, info os.FileInfo, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if info.IsDir() {
					if info.Name() == ".git" {
						return filepath.SkipDir
					}
					return nil
				}
				rel, rErr := filepath.Rel(m.WS.RepoRoot, subPath)
				if rErr != nil {
					return rErr
				}
				relSlash := filepath.ToSlash(rel)
				if !seen[relSlash] {
					seen[relSlash] = true
					files = append(files, FileInfo{
						RelPath:   relSlash,
						SizeBytes: info.Size(),
					})
				}
				return nil
			})
			if err != nil {
				return nil, fmt.Errorf("failed to traverse directory %q: %w", p, err)
			}
		} else {
			relSlash := filepath.ToSlash(relToRepo)
			if !seen[relSlash] {
				seen[relSlash] = true
				files = append(files, FileInfo{
					RelPath:   relSlash,
					SizeBytes: fi.Size(),
				})
			}
		}
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].RelPath < files[j].RelPath
	})

	return files, nil
}

// normalizeTargetPaths 规范化用户传入的目标相对路径
func (m *FileManager) normalizeTargetPaths(paths []string) ([]string, error) {
	seen := make(map[string]bool)
	var relPaths []string

	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}

		absPath := p
		if !filepath.IsAbs(absPath) {
			cwd, _ := os.Getwd()
			absPath = filepath.Clean(filepath.Join(cwd, p))
		}

		rel, err := filepath.Rel(m.WS.RepoRoot, absPath)
		if err != nil || strings.HasPrefix(rel, "..") {
			return nil, fmt.Errorf("path %q is outside workspace repository (%s)", p, m.WS.RepoRoot)
		}

		relSlash := filepath.ToSlash(rel)
		if !seen[relSlash] {
			seen[relSlash] = true
			relPaths = append(relPaths, relSlash)
		}
	}

	return relPaths, nil
}

// parseRemoteFileList 解析远端扫描输出为 FileInfo 列表
func parseRemoteFileList(stdout string) []FileInfo {
	var files []FileInfo
	seen := make(map[string]bool)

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
			rel = strings.TrimPrefix(rel, "./")
			rel = filepath.ToSlash(rel)
			if !seen[rel] {
				seen[rel] = true
				files = append(files, FileInfo{
					RelPath:   rel,
					SizeBytes: size,
				})
			}
		}
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].RelPath < files[j].RelPath
	})

	return files
}

// parseScanError 提炼远端文件扫描时的结构化错误并输出友好提示
func parseScanError(err error, stderr, node, remoteWorkDir string) error {
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "AM_WS_NOT_FOUND:") {
			wsPath := strings.TrimPrefix(line, "AM_WS_NOT_FOUND:")
			return fmt.Errorf("remote workspace does not exist at %s on %s\n💡 Run 'am push %s' to initialize and synchronize this repository", wsPath, node, node)
		}
		if strings.HasPrefix(line, "AM_NOT_FOUND:") {
			notFoundPath := strings.TrimPrefix(line, "AM_NOT_FOUND:")
			return fmt.Errorf("remote path not found: %q on %s (at %s/%s)", notFoundPath, node, remoteWorkDir, notFoundPath)
		}
	}

	cleanErr := strings.TrimSpace(stderr)
	if cleanErr == "" {
		cleanErr = err.Error()
	} else if idx := strings.Index(cleanErr, "\n"); idx > 0 {
		cleanErr = strings.TrimSpace(cleanErr[:idx])
	}
	return fmt.Errorf("failed to scan remote path on %s: %s", node, cleanErr)
}
