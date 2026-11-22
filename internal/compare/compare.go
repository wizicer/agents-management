package compare

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"agents_management/internal/config"
	"agents_management/internal/runner"
	"agents_management/internal/ui"
	"agents_management/internal/untracked"
	"agents_management/internal/workspace"
)

// GitStatusInfo 保存单侧 (本地或远端) 的 Git 状态
type GitStatusInfo struct {
	Branch          string   `json:"branch"`
	HeadCommitHash  string   `json:"head_commit_hash"`
	HeadCommitShort string   `json:"head_commit_short"`
	HeadCommitMsg   string   `json:"head_commit_msg"`
	HeadCommitDate  string   `json:"head_commit_date"`
	HeadCommitTime  int64    `json:"head_commit_time"`
	RecentHashes    []string `json:"recent_hashes,omitempty"`
	ModifiedFiles   []string `json:"modified_files"`
	IsClean         bool     `json:"is_clean"`
}

// GitComparison 保存本地与远端 Git 状态的比对结果
type GitComparison struct {
	Local          GitStatusInfo `json:"local"`
	Remote         GitStatusInfo `json:"remote"`
	BranchMatch    bool          `json:"branch_match"`
	CommitStatus   string        `json:"commit_status"` // "in_sync", "ahead", "behind", "diverged"
	NewerSide      string        `json:"newer_side"`    // "local", "remote", "same", "unknown"
	CommonAncestor string        `json:"common_ancestor,omitempty"`
	AheadCount     int           `json:"ahead_count,omitempty"`
	BehindCount    int           `json:"behind_count,omitempty"`
	Summary        string        `json:"summary"`
}

// UntrackedFileDiff 记录单个未追踪文件的比对状态
type UntrackedFileDiff struct {
	RelPath    string `json:"rel_path"`
	Status     string `json:"status"` // "local_only", "remote_only", "both_match", "both_size_mismatch"
	LocalSize  int64  `json:"local_size,omitempty"`
	RemoteSize int64  `json:"remote_size,omitempty"`
}

// UntrackedComparison 保存未追踪文件的整体比对结果
type UntrackedComparison struct {
	LocalOnlyCount  int                 `json:"local_only_count"`
	RemoteOnlyCount int                 `json:"remote_only_count"`
	BothCount       int                 `json:"both_count"`
	MismatchCount   int                 `json:"mismatch_count"`
	Files           []UntrackedFileDiff `json:"files"`
}

// WorkspaceSizeInfo 记录工作区各维度的磁盘存储体积 (字节)
type WorkspaceSizeInfo struct {
	RepoSize      int64 `json:"repo_size"`      // 仓库总尺寸 (字节, 包含 .git + tracked + untracked + ignored)
	GitDirSize    int64 `json:"git_dir_size"`   // .git 目录尺寸 (字节)
	TrackedSize   int64 `json:"tracked_size"`   // 已追踪文件尺寸 (字节)
	UntrackedSize int64 `json:"untracked_size"` // 未追踪文件尺寸 (字节)
	IgnoredSize   int64 `json:"ignored_size"`   // 忽略文件尺寸 (字节)
}

// FormatSummary 格式化输出体积概览
func (s *WorkspaceSizeInfo) FormatSummary() string {
	if s == nil {
		return "N/A"
	}
	untrackedStr := untracked.FormatBytes(s.UntrackedSize)
	if s.UntrackedSize > 0 {
		untrackedStr = ui.Yellow(untrackedStr)
	}
	ignoredStr := untracked.FormatBytes(s.IgnoredSize)
	if s.IgnoredSize > 0 {
		ignoredStr = ui.Cyan(ignoredStr)
	}
	return fmt.Sprintf("Repo: %s (Git: %s | Tracked: %s | Untracked: %s | Ignored: %s)",
		ui.Bold(untracked.FormatBytes(s.RepoSize)),
		untracked.FormatBytes(s.GitDirSize),
		untracked.FormatBytes(s.TrackedSize),
		untrackedStr,
		ignoredStr,
	)
}

// SizeComparison 保存本地与远端工作区的体积对比
type SizeComparison struct {
	Local  WorkspaceSizeInfo `json:"local"`
	Remote WorkspaceSizeInfo `json:"remote"`
}

// NodeCompareResult 记录单一节点的完整对比结果
type NodeCompareResult struct {
	Node            string               `json:"node"`
	RemotePath      string               `json:"remote_path"`
	RemoteOS        string               `json:"remote_os"`
	WorkspaceExists bool                 `json:"workspace_exists"`
	ErrorMessage    string               `json:"error_message,omitempty"`
	Git             *GitComparison       `json:"git,omitempty"`
	Untracked       *UntrackedComparison `json:"untracked,omitempty"`
	Size            *SizeComparison      `json:"size,omitempty"`
}

// Comparator 提供工作区对比业务
type Comparator struct {
	Runner      *runner.Runner
	WS          *workspace.Info
	Cfg         *config.Manager
	IncludeSize bool
}

// New 创建 Comparator 实例
func New(r *runner.Runner, ws *workspace.Info, cfg *config.Manager) *Comparator {
	return &Comparator{
		Runner: r,
		WS:     ws,
		Cfg:    cfg,
	}
}

// Compare 对比指定 target 或关联清单中的全部节点
func (c *Comparator) Compare(target string, jsonOutput bool) error {
	var targets []string

	if target != "" {
		targets = append(targets, target)
	} else {
		wsNodes, err := c.Cfg.GetWorkspaceNodes(c.WS.RelPath)
		if err != nil {
			return fmt.Errorf("failed to load workspace nodes: %w", err)
		}
		if len(wsNodes) == 0 {
			return fmt.Errorf("no associated counterpart nodes configured for current workspace.\n👉 Run 'am git node add <node>' or 'am git node default <node>' to associate counterpart nodes, or specify: 'am compare <node>'")
		}
		targets = append(targets, wsNodes...)
	}

	if !c.Runner.Quiet && !jsonOutput {
		if len(targets) == 1 {
			fmt.Printf("🔍 Comparing current workspace with target: %s...\n", targets[0])
		} else {
			fmt.Printf("🔍 Comparing current workspace with %d associated node(s)...\n", len(targets))
		}
	}

	var results []*NodeCompareResult
	for _, t := range targets {
		res := c.CompareNode(t)
		results = append(results, res)
	}

	return PrintResults(results, jsonOutput)
}

// CompareNode 对单个远端节点或路径执行对比
func (c *Comparator) CompareNode(target string) *NodeCompareResult {
	node := target
	customRemotePath := ""
	if idx := strings.Index(target, ":"); idx != -1 {
		node = target[:idx]
		customRemotePath = target[idx+1:]
	}

	res := &NodeCompareResult{
		Node: node,
	}

	// 1. 获取本地 Git 状态与未追踪文件及本地体积
	localGit, _ := c.getLocalGitStatus()
	localUntracked, _ := c.getLocalUntrackedFiles()

	if localGit != nil {
		res.Git = &GitComparison{Local: *localGit}
	}

	var localSize *WorkspaceSizeInfo
	if c.IncludeSize {
		localSize, _ = c.getLocalWorkspaceSize(localUntracked)
		if localSize != nil {
			res.Size = &SizeComparison{Local: *localSize}
		}
	}

	env, err := c.Runner.DetectNodeEnv(node)
	if err != nil {
		res.ErrorMessage = fmt.Sprintf("failed to reach node %s: %v", node, err)
		return res
	}

	if env.OS != "" {
		res.RemoteOS = env.OS
	} else if env.IsWindows {
		res.RemoteOS = "windows"
	} else {
		res.RemoteOS = "posix"
	}

	remoteWorkDir := customRemotePath
	if remoteWorkDir == "" {
		if env.IsWindows {
			remoteWorkDir = fmt.Sprintf("C:/Works/%s", c.WS.RelPath)
		} else {
			remoteWorkDir = fmt.Sprintf("~/Works/%s", c.WS.RelPath)
		}
	}
	res.RemotePath = remoteWorkDir

	// 2. 一次性获取远端 Git 状态与未追踪文件
	remoteRaw, err := c.fetchRemoteData(node, remoteWorkDir, env.IsWindows)
	if err != nil {
		// 若使用了本地缓存的 OS 信息但执行失败，重新探测一次节点环境；若 OS 发生变化则更新后重试
		if newEnv, rErr := c.Runner.RefreshNodeEnv(node); rErr == nil && newEnv.IsWindows != env.IsWindows {
			env = newEnv
			if env.OS != "" {
				res.RemoteOS = env.OS
			} else if env.IsWindows {
				res.RemoteOS = "windows"
			} else {
				res.RemoteOS = "posix"
			}
			if customRemotePath == "" {
				if env.IsWindows {
					remoteWorkDir = fmt.Sprintf("C:/Works/%s", c.WS.RelPath)
				} else {
					remoteWorkDir = fmt.Sprintf("~/Works/%s", c.WS.RelPath)
				}
				res.RemotePath = remoteWorkDir
			}
			remoteRaw, err = c.fetchRemoteData(node, remoteWorkDir, env.IsWindows)
		}
		if err != nil {
			res.ErrorMessage = fmt.Sprintf("failed to inspect remote workspace: %v", err)
			return res
		}
	}

	if strings.Contains(remoteRaw, "---AM_NOT_FOUND---") {
		res.WorkspaceExists = false
		res.ErrorMessage = fmt.Sprintf("remote workspace does not exist at %s", remoteWorkDir)
		return res
	}
	res.WorkspaceExists = true

	// 3. 解析远端数据
	remoteGit, remoteUntracked, remoteSize := parseRemoteData(remoteRaw)

	// 4. 对比 Git 状态
	if localGit != nil {
		gitCmp := c.compareGit(localGit, remoteGit)
		res.Git = gitCmp
	}

	// 5. 对比未追踪文件
	untrackedCmp := compareUntracked(localUntracked, remoteUntracked)
	res.Untracked = untrackedCmp

	// 6. 体积对比与记录
	if c.IncludeSize && localSize != nil && remoteSize != nil {
		res.Size = &SizeComparison{
			Local:  *localSize,
			Remote: *remoteSize,
		}
	}

	return res
}

func (c *Comparator) getLocalGitStatus() (*GitStatusInfo, error) {
	branch := c.WS.Branch
	if branch == "" || branch == "HEAD" {
		res, err := c.Runner.RunLocal(c.WS.RepoRoot, "git", "branch", "--show-current")
		if err == nil && strings.TrimSpace(res.Stdout) != "" {
			branch = strings.TrimSpace(res.Stdout)
		}
	}

	resLog, err := c.Runner.RunLocal(c.WS.RepoRoot, "git", "log", "-1", "--format=%H|||%h|||%s|||%cI|||%ct", "HEAD")
	var fullHash, shortHash, msg, date string
	var commitTime int64
	if err == nil {
		parts := strings.Split(strings.TrimSpace(resLog.Stdout), "|||")
		if len(parts) >= 5 {
			fullHash = parts[0]
			shortHash = parts[1]
			msg = parts[2]
			date = parts[3]
			commitTime, _ = strconv.ParseInt(parts[4], 10, 64)
		}
	}

	var recentHashes []string
	resRecent, err := c.Runner.RunLocal(c.WS.RepoRoot, "git", "log", "-50", "--format=%H", "HEAD")
	if err == nil {
		scanner := bufio.NewScanner(strings.NewReader(resRecent.Stdout))
		for scanner.Scan() {
			h := strings.TrimSpace(scanner.Text())
			if h != "" {
				recentHashes = append(recentHashes, h)
			}
		}
	}

	resStatus, err := c.Runner.RunLocal(c.WS.RepoRoot, "git", "status", "--porcelain")
	var modified []string
	if err == nil {
		scanner := bufio.NewScanner(strings.NewReader(resStatus.Stdout))
		for scanner.Scan() {
			line := strings.TrimRight(scanner.Text(), "\r\n")
			if line == "" || strings.HasPrefix(line, "?? ") {
				continue
			}
			modified = append(modified, line)
		}
	}

	return &GitStatusInfo{
		Branch:          branch,
		HeadCommitHash:  fullHash,
		HeadCommitShort: shortHash,
		HeadCommitMsg:   msg,
		HeadCommitDate:  date,
		HeadCommitTime:  commitTime,
		RecentHashes:    recentHashes,
		ModifiedFiles:   modified,
		IsClean:         len(modified) == 0,
	}, nil
}

func (c *Comparator) getLocalUntrackedFiles() (map[string]int64, error) {
	res, err := c.Runner.RunLocal(c.WS.RepoRoot, "git", "-c", "core.quotepath=false", "status", "--porcelain", "-uall")
	if err != nil {
		return nil, err
	}

	files := make(map[string]int64)
	scanner := bufio.NewScanner(strings.NewReader(res.Stdout))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "?? ") {
			rel := strings.TrimPrefix(line, "?? ")
			rel = strings.Trim(rel, "\"")
			fullPath := filepath.Join(c.WS.RepoRoot, filepath.FromSlash(rel))
			fi, err := os.Stat(fullPath)
			if err == nil && !fi.IsDir() {
				files[rel] = fi.Size()
			}
		}
	}
	return files, nil
}

// getLocalWorkspaceSize 获取本地工作区的各维度体积 (Git目录、Tracked、Untracked、Ignored、Repo总计)
func (c *Comparator) getLocalWorkspaceSize(localUntracked map[string]int64) (*WorkspaceSizeInfo, error) {
	size := &WorkspaceSizeInfo{}

	// 1. Untracked 文件体积
	for _, sz := range localUntracked {
		size.UntrackedSize += sz
	}

	// 2. Tracked 文件体积 (来自 HEAD 的 blob 尺寸总和)
	resTracked, err := c.Runner.RunLocal(c.WS.RepoRoot, "git", "ls-tree", "-r", "-l", "HEAD")
	if err == nil {
		scanner := bufio.NewScanner(strings.NewReader(resTracked.Stdout))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			parts := strings.Fields(line)
			if len(parts) >= 4 && parts[1] == "blob" {
				if sz, err := strconv.ParseInt(parts[3], 10, 64); err == nil {
					size.TrackedSize += sz
				}
			}
		}
	}

	// 3. Git 目录尺寸 (.git)
	gitDir := filepath.Join(c.WS.RepoRoot, ".git")
	resRev, err := c.Runner.RunLocal(c.WS.RepoRoot, "git", "rev-parse", "--git-dir")
	if err == nil && strings.TrimSpace(resRev.Stdout) != "" {
		outPath := strings.TrimSpace(resRev.Stdout)
		if filepath.IsAbs(outPath) {
			gitDir = outPath
		} else {
			gitDir = filepath.Join(c.WS.RepoRoot, filepath.FromSlash(outPath))
		}
	}
	_ = filepath.WalkDir(gitDir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				size.GitDirSize += info.Size()
			}
		}
		return nil
	})

	// 4. Ignored 文件/目录尺寸 (来自 git status --porcelain --ignored 中的 !! 项)
	resIgnored, err := c.Runner.RunLocal(c.WS.RepoRoot, "git", "-c", "core.quotepath=false", "status", "--porcelain", "--ignored")
	if err == nil {
		scanner := bufio.NewScanner(strings.NewReader(resIgnored.Stdout))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if strings.HasPrefix(line, "!! ") {
				rel := strings.TrimPrefix(line, "!! ")
				rel = strings.Trim(rel, "\"")
				rel = strings.TrimRight(rel, "/\\")
				fullPath := filepath.Join(c.WS.RepoRoot, filepath.FromSlash(rel))
				fi, err := os.Stat(fullPath)
				if err != nil {
					continue
				}
				if fi.IsDir() {
					_ = filepath.WalkDir(fullPath, func(path string, d os.DirEntry, err error) error {
						if err == nil && !d.IsDir() {
							if info, err := d.Info(); err == nil {
								size.IgnoredSize += info.Size()
							}
						}
						return nil
					})
				} else {
					size.IgnoredSize += fi.Size()
				}
			}
		}
	}

	size.RepoSize = size.GitDirSize + size.TrackedSize + size.UntrackedSize + size.IgnoredSize
	return size, nil
}

func (c *Comparator) fetchRemoteData(node, remoteWorkDir string, isWindows bool) (string, error) {
	if isWindows {
		sizeSnippet := ""
		if c.IncludeSize {
			sizeSnippet = `
Write-Output "---AM_SIZE---"
$gitDir = git rev-parse --git-dir 2>$null
if (-not $gitDir) { $gitDir = ".git" }
$gitDirBytes = 0
if (Test-Path -LiteralPath $gitDir) {
	$sum = (Get-ChildItem -LiteralPath $gitDir -Recurse -File -Force -ErrorAction SilentlyContinue | Measure-Object -Property Length -Sum).Sum
	if ($sum) { $gitDirBytes = [int64]$sum }
}
$trackedBytes = 0
git ls-tree -r -l HEAD 2>$null | ForEach-Object {
	$parts = $_ -split '\s+'
	if ($parts.Length -ge 4 -and $parts[1] -eq 'blob') {
		$trackedBytes += [int64]$parts[3]
	}
}
$ignoredBytes = 0
git -c core.quotepath=false status --porcelain --ignored 2>$null | Select-String '^\!\! ' | ForEach-Object {
	$p = $_.Line.Substring(3).Trim('\"').TrimEnd('/', '\')
	if (Test-Path -LiteralPath $p) {
		$item = Get-Item -LiteralPath $p -Force -ErrorAction SilentlyContinue
		if ($item.PSIsContainer) {
			$sum = (Get-ChildItem -LiteralPath $p -Recurse -File -Force -ErrorAction SilentlyContinue | Measure-Object -Property Length -Sum).Sum
			if ($sum) { $ignoredBytes += [int64]$sum }
		} else {
			$ignoredBytes += [int64]$item.Length
		}
	}
}
Write-Output "git_dir_bytes:$gitDirBytes"
Write-Output "tracked_bytes:$trackedBytes"
Write-Output "ignored_bytes:$ignoredBytes"
`
		}
		psScript := fmt.Sprintf(`
$p = '%s'
if (-not (Test-Path $p)) {
	Write-Output "---AM_NOT_FOUND---"
	exit 0
}
Set-Location $p
$b = git branch --show-current
if (-not $b) { $b = "HEAD" }
$c = git log -1 --format="%%H|||%%h|||%%s|||%%cI|||%%ct" HEAD
Write-Output $b
Write-Output $c
Write-Output "---AM_RECENT_COMMITS---"
git log -50 --format="%%H" HEAD
Write-Output "---AM_MODIFIED---"
git -c core.quotepath=false status --porcelain | Where-Object { $_ -notmatch '^\?\? ' }
Write-Output "---AM_UNTRACKED---"
git -c core.quotepath=false status --porcelain -uall | Select-String '^\?\? ' | ForEach-Object {
	$f = $_.Line.Substring(3).Trim('\"')
	if (Test-Path -LiteralPath $f) {
		$len = (Get-Item -LiteralPath $f).Length
		"$len $f"
	}
}
%s
`, remoteWorkDir, sizeSnippet)
		res, err := c.Runner.RunPowerShell(node, psScript)
		if err != nil {
			return "", err
		}
		return res.Stdout, nil
	}

	// POSIX
	sizeSnippet := ""
	if c.IncludeSize {
		sizeSnippet = `
echo "---AM_SIZE---"
git_dir=$(git rev-parse --git-dir 2>/dev/null || echo ".git")
git_dir_size=0
if [ -d "$git_dir" ]; then
	git_dir_size=$(du -sk "$git_dir" 2>/dev/null | awk "{print \$1 * 1024}" || echo 0)
fi
tracked_size=$(git ls-tree -r -l HEAD 2>/dev/null | awk "{s+=\$4} END {print s+0}" || echo 0)
ignored_size=$(git -c core.quotepath=false status --porcelain --ignored 2>/dev/null | grep "^!! " | cut -c4- | sed -e '\''s/^"//'\'' -e '\''s/"$//'\'' | while IFS= read -r f; do [ -e "$f" ] && du -sk "$f" 2>/dev/null; done | awk "{s+=\$1} END {print (s+0)*1024}" || echo 0)
[ -z "$git_dir_size" ] && git_dir_size=0
[ -z "$tracked_size" ] && tracked_size=0
[ -z "$ignored_size" ] && ignored_size=0
echo "git_dir_bytes:$git_dir_size"
echo "tracked_bytes:$tracked_size"
echo "ignored_bytes:$ignored_size"
`
	}
	shScript := fmt.Sprintf(`sh -c '
d="%s"
case "$d" in
  "~"/*) d="$HOME/${d#\~/}" ;;
  "~") d="$HOME" ;;
esac
if [ ! -d "$d" ]; then
	echo "---AM_NOT_FOUND---"
	exit 0
fi
cd "$d" || exit 1
b=$(git branch --show-current 2>/dev/null)
[ -z "$b" ] && b="HEAD"
c=$(git log -1 --format="%%H|||%%h|||%%s|||%%cI|||%%ct" HEAD 2>/dev/null)
echo "$b"
echo "$c"
echo "---AM_RECENT_COMMITS---"
git log -50 --format="%%H" HEAD 2>/dev/null || true
echo "---AM_MODIFIED---"
git -c core.quotepath=false status --porcelain 2>/dev/null | grep -v "^?? " || true
echo "---AM_UNTRACKED---"
git -c core.quotepath=false status --porcelain -uall 2>/dev/null | grep "^?? " | cut -c4- | sed -e '\''s/^"//'\'' -e '\''s/"$//'\'' | while IFS= read -r f; do [ -f "$f" ] && wc -c < "$f" | tr -d " " | tr "\n" " " && echo "$f"; done || true
%s
'`, remoteWorkDir, sizeSnippet)

	res, err := c.Runner.RunSSH(node, shScript)
	if err != nil {
		return "", err
	}
	return res.Stdout, nil
}

func parseRemoteData(raw string) (*GitStatusInfo, map[string]int64, *WorkspaceSizeInfo) {
	gitInfo := &GitStatusInfo{
		Branch:  "HEAD",
		IsClean: true,
	}
	untrackedFiles := make(map[string]int64)
	remoteSize := &WorkspaceSizeInfo{}
	hasSizeSection := false

	scanner := bufio.NewScanner(strings.NewReader(raw))
	section := "header" // "header", "recent", "modified", "untracked", "size"
	headerLineIdx := 0

	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r\n")

		if line == "---AM_RECENT_COMMITS---" {
			section = "recent"
			continue
		} else if line == "---AM_MODIFIED---" {
			section = "modified"
			continue
		} else if line == "---AM_UNTRACKED---" {
			section = "untracked"
			continue
		} else if line == "---AM_SIZE---" {
			section = "size"
			hasSizeSection = true
			continue
		}

		switch section {
		case "header":
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			if headerLineIdx == 0 {
				gitInfo.Branch = trimmed
				headerLineIdx++
			} else if headerLineIdx == 1 {
				parts := strings.Split(trimmed, "|||")
				if len(parts) >= 3 {
					gitInfo.HeadCommitHash = parts[0]
					gitInfo.HeadCommitShort = parts[1]
					gitInfo.HeadCommitMsg = parts[2]
				}
				if len(parts) >= 5 {
					gitInfo.HeadCommitDate = parts[3]
					gitInfo.HeadCommitTime, _ = strconv.ParseInt(parts[4], 10, 64)
				}
				headerLineIdx++
			}
		case "recent":
			trimmed := strings.TrimSpace(line)
			if trimmed != "" {
				gitInfo.RecentHashes = append(gitInfo.RecentHashes, trimmed)
			}
		case "modified":
			trimmed := strings.TrimSpace(line)
			if trimmed != "" {
				gitInfo.ModifiedFiles = append(gitInfo.ModifiedFiles, line)
				gitInfo.IsClean = false
			}
		case "untracked":
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			parts := strings.SplitN(trimmed, " ", 2)
			if len(parts) == 2 {
				size, err := strconv.ParseInt(parts[0], 10, 64)
				if err == nil {
					rel := strings.Trim(parts[1], "\"")
					untrackedFiles[rel] = size
				}
			}
		case "size":
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			if strings.HasPrefix(trimmed, "git_dir_bytes:") {
				val, _ := strconv.ParseInt(strings.TrimPrefix(trimmed, "git_dir_bytes:"), 10, 64)
				remoteSize.GitDirSize = val
			} else if strings.HasPrefix(trimmed, "tracked_bytes:") {
				val, _ := strconv.ParseInt(strings.TrimPrefix(trimmed, "tracked_bytes:"), 10, 64)
				remoteSize.TrackedSize = val
			} else if strings.HasPrefix(trimmed, "untracked_bytes:") {
				val, _ := strconv.ParseInt(strings.TrimPrefix(trimmed, "untracked_bytes:"), 10, 64)
				remoteSize.UntrackedSize = val
			} else if strings.HasPrefix(trimmed, "ignored_bytes:") {
				val, _ := strconv.ParseInt(strings.TrimPrefix(trimmed, "ignored_bytes:"), 10, 64)
				remoteSize.IgnoredSize = val
			}
		}
	}

	if !hasSizeSection {
		return gitInfo, untrackedFiles, nil
	}

	// 若远程未单独上报 untracked_bytes，则从 untrackedFiles 累加
	if remoteSize.UntrackedSize == 0 && len(untrackedFiles) > 0 {
		for _, sz := range untrackedFiles {
			remoteSize.UntrackedSize += sz
		}
	}

	// 汇总仓库总体积
	remoteSize.RepoSize = remoteSize.GitDirSize + remoteSize.TrackedSize + remoteSize.UntrackedSize + remoteSize.IgnoredSize

	return gitInfo, untrackedFiles, remoteSize
}

func (c *Comparator) compareGit(local, remote *GitStatusInfo) *GitComparison {
	cmp := &GitComparison{
		Local:       *local,
		Remote:      *remote,
		BranchMatch: local.Branch == remote.Branch,
		NewerSide:   "unknown",
	}

	if local.HeadCommitHash == remote.HeadCommitHash {
		cmp.CommitStatus = "in_sync"
		cmp.NewerSide = "same"
		if local.HeadCommitShort != "" {
			cmp.Summary = fmt.Sprintf("Both at %s (%s)", local.HeadCommitShort, local.HeadCommitMsg)
		} else {
			cmp.Summary = "Both repositories at identical revision"
		}
		return cmp
	}

	// 比较两端创建时间
	if local.HeadCommitTime > remote.HeadCommitTime {
		cmp.NewerSide = "local"
	} else if remote.HeadCommitTime > local.HeadCommitTime {
		cmp.NewerSide = "remote"
	} else if local.HeadCommitTime != 0 && local.HeadCommitTime == remote.HeadCommitTime {
		cmp.NewerSide = "same"
	}

	// 1. 检查 remote.HeadCommitHash 是否在 local 的最近提交链中 (Local 领先 Remote)
	for i, h := range local.RecentHashes {
		if i > 0 && h == remote.HeadCommitHash {
			cmp.CommitStatus = "ahead"
			cmp.AheadCount = i
			cmp.BehindCount = 0
			cmp.NewerSide = "local"
			cmp.Summary = fmt.Sprintf("Local is ahead by %d commit(s) (fast-forwardable, Local is newer)", i)
			return cmp
		}
	}

	// 2. 检查 local.HeadCommitHash 是否在 remote 的最近提交链中 (Local 落后 Remote)
	for j, h := range remote.RecentHashes {
		if j > 0 && h == local.HeadCommitHash {
			cmp.CommitStatus = "behind"
			cmp.AheadCount = 0
			cmp.BehindCount = j
			cmp.NewerSide = "remote"
			cmp.Summary = fmt.Sprintf("Local is behind by %d commit(s) (fast-forwardable, Remote is newer)", j)
			return cmp
		}
	}

	// 3. 寻找最近共同祖先 (Diverged 分叉)
	remoteMap := make(map[string]int)
	for j, h := range remote.RecentHashes {
		remoteMap[h] = j
	}

	var commonAncestor string
	var aheadIdx, behindIdx int
	for i, h := range local.RecentHashes {
		if j, ok := remoteMap[h]; ok {
			commonAncestor = h
			aheadIdx = i
			behindIdx = j
			break
		}
	}

	if commonAncestor != "" {
		cmp.CommitStatus = "diverged"
		cmp.CommonAncestor = commonAncestor
		cmp.AheadCount = aheadIdx
		cmp.BehindCount = behindIdx
		ancestorShort := commonAncestor
		if len(ancestorShort) > 7 {
			ancestorShort = ancestorShort[:7]
		}

		newerDesc := ""
		if cmp.NewerSide == "local" {
			newerDesc = "; Local is newer"
		} else if cmp.NewerSide == "remote" {
			newerDesc = "; Remote is newer"
		}

		cmp.Summary = fmt.Sprintf("Branches have diverged from common ancestor %s (Local has +%d commit(s), Remote has +%d commit(s)%s)",
			ancestorShort, aheadIdx, behindIdx, newerDesc)
		return cmp
	}

	// 4. 若最近列表内无共同祖先，退回尝试 git cat-file 深度计算
	if local.HeadCommitHash != "" && remote.HeadCommitHash != "" {
		ahead, behind, ok := c.calculateAheadBehind(remote.HeadCommitHash, local.HeadCommitHash)
		if ok {
			cmp.AheadCount = ahead
			cmp.BehindCount = behind
			if ahead > 0 && behind == 0 {
				cmp.CommitStatus = "ahead"
				cmp.NewerSide = "local"
				cmp.Summary = fmt.Sprintf("Local is ahead by %d commit(s) (Local is newer)", ahead)
			} else if ahead == 0 && behind > 0 {
				cmp.CommitStatus = "behind"
				cmp.NewerSide = "remote"
				cmp.Summary = fmt.Sprintf("Local is behind by %d commit(s) (Remote is newer)", behind)
			} else if ahead > 0 && behind > 0 {
				cmp.CommitStatus = "diverged"
				newerDesc := ""
				if cmp.NewerSide == "local" {
					newerDesc = " (Local is newer)"
				} else if cmp.NewerSide == "remote" {
					newerDesc = " (Remote is newer)"
				}
				cmp.Summary = fmt.Sprintf("Diverged: Local has %d commit(s) ahead, %d behind%s", ahead, behind, newerDesc)
			}
			return cmp
		}
	}

	// 5. 完全分叉且无祖先交集
	cmp.CommitStatus = "diverged"
	newerDesc := "unknown"
	if cmp.NewerSide == "local" {
		newerDesc = "Local commit is newer"
	} else if cmp.NewerSide == "remote" {
		newerDesc = "Remote commit is newer"
	}
	cmp.Summary = fmt.Sprintf("Completely diverged without common recent ancestor (%s)", newerDesc)
	return cmp
}

func (c *Comparator) calculateAheadBehind(remoteHash, localHash string) (ahead int, behind int, ok bool) {
	// 检查 remoteHash 是否在本地对象库中已知
	resCat, err := c.Runner.RunLocal(c.WS.RepoRoot, "git", "cat-file", "-t", remoteHash)
	if err != nil || strings.TrimSpace(resCat.Stdout) != "commit" {
		return 0, 0, false
	}

	// local ahead of remote
	resAhead, err := c.Runner.RunLocal(c.WS.RepoRoot, "git", "rev-list", "--count", fmt.Sprintf("%s..%s", remoteHash, localHash))
	if err != nil {
		return 0, 0, false
	}
	aheadVal, _ := strconv.Atoi(strings.TrimSpace(resAhead.Stdout))

	// local behind remote
	resBehind, err := c.Runner.RunLocal(c.WS.RepoRoot, "git", "rev-list", "--count", fmt.Sprintf("%s..%s", localHash, remoteHash))
	if err != nil {
		return 0, 0, false
	}
	behindVal, _ := strconv.Atoi(strings.TrimSpace(resBehind.Stdout))

	return aheadVal, behindVal, true
}

func compareUntracked(local, remote map[string]int64) *UntrackedComparison {
	allPathsMap := make(map[string]bool)
	for p := range local {
		allPathsMap[p] = true
	}
	for p := range remote {
		allPathsMap[p] = true
	}

	var allPaths []string
	for p := range allPathsMap {
		allPaths = append(allPaths, p)
	}
	sort.Strings(allPaths)

	cmp := &UntrackedComparison{}

	for _, p := range allPaths {
		localSize, inLocal := local[p]
		remoteSize, inRemote := remote[p]

		if inLocal && !inRemote {
			cmp.LocalOnlyCount++
			cmp.Files = append(cmp.Files, UntrackedFileDiff{
				RelPath:   p,
				Status:    "local_only",
				LocalSize: localSize,
			})
		} else if !inLocal && inRemote {
			cmp.RemoteOnlyCount++
			cmp.Files = append(cmp.Files, UntrackedFileDiff{
				RelPath:    p,
				Status:     "remote_only",
				RemoteSize: remoteSize,
			})
		} else {
			cmp.BothCount++
			if localSize == remoteSize {
				cmp.Files = append(cmp.Files, UntrackedFileDiff{
					RelPath:    p,
					Status:     "both_match",
					LocalSize:  localSize,
					RemoteSize: remoteSize,
				})
			} else {
				cmp.MismatchCount++
				cmp.Files = append(cmp.Files, UntrackedFileDiff{
					RelPath:    p,
					Status:     "both_size_mismatch",
					LocalSize:  localSize,
					RemoteSize: remoteSize,
				})
			}
		}
	}

	return cmp
}

// CollectDifferences 汇总当前对比结果中发现的全部差异项 (若完全一致则返回空切片)
func (res *NodeCompareResult) CollectDifferences() []string {
	var diffs []string

	if !res.WorkspaceExists {
		diffs = append(diffs, ui.Badge("Workspace", "Remote Not Found", "yellow"))
		return diffs
	}

	if res.ErrorMessage != "" {
		diffs = append(diffs, ui.Badge("Host", "Error Inspecting Remote", "red"))
		return diffs
	}

	// 1. 分支差异 (本地分支与远端分支不同)
	if res.Git != nil && !res.Git.BranchMatch {
		diffs = append(diffs, ui.Badge("Branch", fmt.Sprintf("local(%s) ≠ remote(%s)", res.Git.Local.Branch, res.Git.Remote.Branch), "magenta"))
	}

	// 2. Git 提交差异
	if res.Git != nil {
		switch res.Git.CommitStatus {
		case "ahead":
			diffs = append(diffs, ui.Badge("Git", fmt.Sprintf("Local Ahead +%d", res.Git.AheadCount), "green"))
		case "behind":
			diffs = append(diffs, ui.Badge("Git", fmt.Sprintf("Local Behind -%d", res.Git.BehindCount), "yellow"))
		case "diverged":
			diffs = append(diffs, ui.Badge("Git", fmt.Sprintf("Diverged (+%d, -%d)", res.Git.AheadCount, res.Git.BehindCount), "red"))
		}
	}

	// 3. 工作区未提交变动
	if res.Git != nil {
		if !res.Git.Local.IsClean && !res.Git.Remote.IsClean {
			diffs = append(diffs, ui.Badge("Working Tree", fmt.Sprintf("Both Dirty (local %d, remote %d)", len(res.Git.Local.ModifiedFiles), len(res.Git.Remote.ModifiedFiles)), "yellow"))
		} else if !res.Git.Local.IsClean {
			diffs = append(diffs, ui.Badge("Working Tree", fmt.Sprintf("Local Dirty (%d uncommitted)", len(res.Git.Local.ModifiedFiles)), "yellow"))
		} else if !res.Git.Remote.IsClean {
			diffs = append(diffs, ui.Badge("Working Tree", fmt.Sprintf("Remote Dirty (%d uncommitted)", len(res.Git.Remote.ModifiedFiles)), "yellow"))
		}
	}

	// 4. Untracked 文件差异
	if res.Untracked != nil && (res.Untracked.LocalOnlyCount > 0 || res.Untracked.RemoteOnlyCount > 0 || res.Untracked.MismatchCount > 0) {
		diffs = append(diffs, ui.Badge("Untracked", fmt.Sprintf("Diffs: local +%d, remote +%d, mismatch %d", res.Untracked.LocalOnlyCount, res.Untracked.RemoteOnlyCount, res.Untracked.MismatchCount), "yellow"))
	}

	// 5. 工作环境 / 操作系统差异
	if res.RemoteOS != "" && !strings.EqualFold(res.RemoteOS, runtime.GOOS) {
		diffs = append(diffs, ui.Badge("Environment", fmt.Sprintf("OS: local(%s) ⟷ remote(%s)", runtime.GOOS, res.RemoteOS), "cyan"))
	}

	return diffs
}

// PrintResults 格式化输出比对报告 (人类可读表格或纯 JSON)
func PrintResults(results []*NodeCompareResult, jsonOutput bool) error {
	if jsonOutput {
		data, err := json.MarshalIndent(results, "", "  ")
		if err != nil {
			return fmt.Errorf("failed to marshal JSON output: %w", err)
		}
		fmt.Println(string(data))
		return nil
	}

	for _, res := range results {
		fmt.Println(strings.Repeat("=", 80))
		fmt.Printf("🔍 Workspace Comparison: %s\n", ui.Bold(res.Node))
		fmt.Println(strings.Repeat("=", 80))

		osDesc := res.RemoteOS
		if res.RemoteOS != "" && !strings.EqualFold(res.RemoteOS, runtime.GOOS) {
			osDesc = ui.Cyan(fmt.Sprintf("%s (different from local %s)", res.RemoteOS, runtime.GOOS))
		}
		fmt.Printf("  Target Node:     %s (%s)\n", res.Node, osDesc)
		fmt.Printf("  Remote Path:     %s\n", res.RemotePath)

		diffs := res.CollectDifferences()
		if len(diffs) > 0 {
			fmt.Printf("\n  ⚡ %s %s\n", ui.BoldYellow("Differences Detected:"), strings.Join(diffs, " "))
		}

		if !res.WorkspaceExists {
			fmt.Printf("\n  📂 %s: %s\n", ui.BoldYellow("Remote workspace not found"), res.ErrorMessage)
			fmt.Printf("  💡 Run 'am push %s' to initialize and synchronize this repository.\n\n", res.Node)
			continue
		}

		if res.ErrorMessage != "" {
			fmt.Printf("\n  ❌ %s: %s\n\n", ui.BoldRed("Error inspecting remote node"), res.ErrorMessage)
			continue
		}

		// 1. Git 状态对比
		fmt.Println("\n📊 [1/3] Git Status Comparison:")
		fmt.Println(strings.Repeat("-", 80))

		// Branch: 若一致则平静展示，若不同则醒目标记
		if !res.Git.BranchMatch {
			fmt.Printf("  Branch:        Local: %s | Remote: %s (%s)\n",
				ui.Bold(res.Git.Local.Branch), ui.Bold(res.Git.Remote.Branch), ui.BoldMagenta("⚠️  Branch Mismatch"))
		} else {
			fmt.Printf("  Branch:        %s\n", res.Git.Local.Branch)
		}

		// Commit
		switch res.Git.CommitStatus {
		case "ahead":
			fmt.Printf("  Commit Status: %s %s\n", ui.BoldGreen("⬆️ "), ui.BoldGreen(res.Git.Summary))
		case "behind":
			fmt.Printf("  Commit Status: %s %s\n", ui.BoldYellow("⬇️ "), ui.BoldYellow(res.Git.Summary))
		case "diverged":
			fmt.Printf("  Commit Status: %s %s\n", ui.BoldRed("🔀"), ui.BoldRed(res.Git.Summary))
		case "in_sync":
			fmt.Printf("  Commit Status: In sync (HEAD: %s)\n", res.Git.Local.HeadCommitShort)
		default:
			fmt.Printf("  Commit Status: %s\n", res.Git.Summary)
		}

		if res.Git.NewerSide != "" && res.Git.NewerSide != "same" && res.Git.NewerSide != "unknown" {
			if res.Git.NewerSide == "local" {
				fmt.Printf("                 🕒 Timestamp: Local is newer (%s vs Remote %s)\n", res.Git.Local.HeadCommitDate, res.Git.Remote.HeadCommitDate)
			} else if res.Git.NewerSide == "remote" {
				fmt.Printf("                 🕒 Timestamp: Remote is newer (%s vs Local %s)\n", res.Git.Remote.HeadCommitDate, res.Git.Local.HeadCommitDate)
			}
		}
		if res.Git.CommitStatus != "in_sync" {
			if res.Git.Local.HeadCommitShort != "" {
				fmt.Printf("                 - Local:  %s %q\n", res.Git.Local.HeadCommitShort, res.Git.Local.HeadCommitMsg)
			}
			if res.Git.Remote.HeadCommitShort != "" {
				fmt.Printf("                 - Remote: %s %q\n", res.Git.Remote.HeadCommitShort, res.Git.Remote.HeadCommitMsg)
			}
		}

		// Working Tree
		if res.Git.Local.IsClean && res.Git.Remote.IsClean {
			fmt.Printf("  Working Tree:  Clean (0 uncommitted changes)\n")
		} else {
			localCleanText := "Clean (0 uncommitted changes)"
			if !res.Git.Local.IsClean {
				localCleanText = ui.BoldYellow(fmt.Sprintf("⚠️  Dirty (%d uncommitted file(s))", len(res.Git.Local.ModifiedFiles)))
			}
			remoteCleanText := "Clean (0 uncommitted changes)"
			if !res.Git.Remote.IsClean {
				remoteCleanText = ui.BoldYellow(fmt.Sprintf("⚠️  Dirty (%d uncommitted file(s))", len(res.Git.Remote.ModifiedFiles)))
			}
			fmt.Printf("  Working Tree:  Local:  %s\n", localCleanText)
			fmt.Printf("                 Remote: %s\n", remoteCleanText)

			if len(res.Git.Local.ModifiedFiles) > 0 {
				fmt.Println("                 Local modified:")
				for _, f := range res.Git.Local.ModifiedFiles {
					fmt.Printf("                   %s\n", f)
				}
			}
			if len(res.Git.Remote.ModifiedFiles) > 0 {
				fmt.Println("                 Remote modified:")
				for _, f := range res.Git.Remote.ModifiedFiles {
					fmt.Printf("                   %s\n", f)
				}
			}
		}

		// 2. Untracked 文件对比
		fmt.Println("\n📦 [2/3] Untracked Files Comparison:")
		fmt.Println(strings.Repeat("-", 80))

		u := res.Untracked
		if u.LocalOnlyCount == 0 && u.RemoteOnlyCount == 0 && u.MismatchCount == 0 {
			if u.BothCount > 0 {
				fmt.Printf("  Untracked:     All untracked files are synchronized (%d identical file(s))\n", u.BothCount)
			} else {
				fmt.Println("  Untracked:     Clean (no untracked files on either workspace)")
			}
		} else {
			fmt.Printf("  Summary: %s\n\n",
				ui.Yellow(fmt.Sprintf("%d local only, %d remote only, %d in both (%d size mismatch)",
					u.LocalOnlyCount, u.RemoteOnlyCount, u.BothCount, u.MismatchCount)))

			// 分组展示
			var localOnly, remoteOnly, sizeMismatch []UntrackedFileDiff
			for _, f := range u.Files {
				switch f.Status {
				case "local_only":
					localOnly = append(localOnly, f)
				case "remote_only":
					remoteOnly = append(remoteOnly, f)
				case "both_size_mismatch":
					sizeMismatch = append(sizeMismatch, f)
				}
			}

			if len(localOnly) > 0 {
				fmt.Printf("  + %s:\n", ui.BoldCyan(fmt.Sprintf("Local only (can push via 'am untracked push %s')", res.Node)))
				for _, f := range localOnly {
					fmt.Printf("    - %-40s (%s)\n", f.RelPath, untracked.FormatBytes(f.LocalSize))
				}
				fmt.Println()
			}

			if len(remoteOnly) > 0 {
				fmt.Printf("  - %s:\n", ui.BoldCyan(fmt.Sprintf("Remote only (can pull via 'am untracked pull %s')", res.Node)))
				for _, f := range remoteOnly {
					fmt.Printf("    - %-40s (%s)\n", f.RelPath, untracked.FormatBytes(f.RemoteSize))
				}
				fmt.Println()
			}

			if len(sizeMismatch) > 0 {
				fmt.Printf("  %s:\n", ui.BoldYellow("⚠️  Size mismatch in both sides"))
				for _, f := range sizeMismatch {
					fmt.Printf("    - %-40s Local: %s, Remote: %s\n",
						f.RelPath, untracked.FormatBytes(f.LocalSize), untracked.FormatBytes(f.RemoteSize))
				}
				fmt.Println()
			}
		}

		// 3. 存储体积对比
		if res.Size != nil {
			fmt.Println("\n💾 [3/3] Workspace Storage Comparison:")
			fmt.Println(strings.Repeat("-", 80))
			fmt.Printf("  Local Storage:  %s\n", res.Size.Local.FormatSummary())
			fmt.Printf("  Remote Storage: %s\n", res.Size.Remote.FormatSummary())
		}

		// 综合操作建议
		fmt.Println("\n💡 Next Steps & Suggestions:")
		hasSuggestion := false
		if res.Git.CommitStatus == "ahead" {
			fmt.Printf("  👉 %s\n", ui.BoldWhite(fmt.Sprintf("Run 'am push %s' to push %d committed revision(s) to remote.", res.Node, res.Git.AheadCount)))
			hasSuggestion = true
		} else if res.Git.CommitStatus == "behind" {
			fmt.Printf("  👉 %s\n", ui.BoldWhite(fmt.Sprintf("Run 'am pull %s' to pull %d remote revision(s) into local repository.", res.Node, res.Git.BehindCount)))
			hasSuggestion = true
		}

		if u.LocalOnlyCount > 0 {
			fmt.Printf("  👉 Run 'am untracked push %s' to send %d local uncommitted file(s).\n", res.Node, u.LocalOnlyCount)
			hasSuggestion = true
		}
		if u.RemoteOnlyCount > 0 {
			fmt.Printf("  👉 Run 'am untracked pull %s' to fetch %d remote uncommitted file(s).\n", res.Node, u.RemoteOnlyCount)
			hasSuggestion = true
		}

		if !hasSuggestion && res.Git.Local.IsClean && res.Git.Remote.IsClean {
			fmt.Println("  Workspaces are completely in sync! No action required.")
		}
		fmt.Println()
	}

	return nil
}
