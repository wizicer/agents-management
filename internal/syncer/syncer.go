package syncer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

// PushOptions 保存 push 命令的选项
type PushOptions struct {
	Branch     string
	NoCheckout bool
	Force      bool
}

// PullOptions 保存 pull 命令的选项
type PullOptions struct {
	Branch string
	Rebase bool
}

// Syncer 提供 Git 增量推送与拉取的业务协调器
type Syncer struct {
	Runner *runner.Runner
	WS     *workspace.Info
}

// New 创建 Syncer 实例
func New(r *runner.Runner, ws *workspace.Info) *Syncer {
	return &Syncer{
		Runner: r,
		WS:     ws,
	}
}

// Push 执行向远端节点的增量推送流转 (自动适配 Linux/macOS 与 Windows)
func (s *Syncer) Push(node string, opts PushOptions) error {
	branch := opts.Branch
	if branch == "" {
		branch = s.WS.Branch
	}

	// 1. 自动探测远端节点的操作系统环境
	env, err := s.Runner.DetectNodeEnv(node)
	if err != nil {
		return fmt.Errorf("failed to detect remote node environment for %s: %w", node, err)
	}

	if env.IsWindows {
		return s.pushWindows(node, branch, opts, env)
	}
	return s.pushPOSIX(node, branch, opts)
}

// pushWindows 专门处理 Windows 目标节点的流转逻辑 (基准路径固定为 C:/Works)
func (s *Syncer) pushWindows(node, branch string, opts PushOptions, env *runner.NodeEnv) error {
	relPath := s.WS.RelPath
	psBarePath := fmt.Sprintf("C:/Works/.bare/%s.git", relPath)
	psWorkDir := fmt.Sprintf("C:/Works/%s", relPath)

	// 1. 探测远端 Bare 库是否存在
	checkBareCmd := fmt.Sprintf("powershell -NoProfile -Command \"Test-Path %s\"", psBarePath)
	res, _ := s.Runner.RunSSH(node, checkBareCmd)
	if !strings.EqualFold(strings.TrimSpace(res.Stdout), "True") {
		if !s.Runner.Quiet {
			fmt.Printf("📦 Initializing remote bare repository on Windows node %s at %s...\n", node, psBarePath)
		}
		initBareCmd := fmt.Sprintf("powershell -NoProfile -Command \"New-Item -ItemType Directory -Force -Path %s; git init --bare %s\"", psBarePath, psBarePath)
		if _, initErr := s.Runner.RunSSH(node, initBareCmd); initErr != nil {
			return fmt.Errorf("failed to initialize bare repo on Windows node: %w", initErr)
		}
	}

	// 2. 本地执行 git push 推入远端 Bare 仓库 (URL 采用 C:/Works/.bare/... 绝对路径结合 Git sh 包装器)
	remoteURL := fmt.Sprintf("%s:C:/Works/.bare/%s.git", node, relPath)
	receivePackArg := fmt.Sprintf("--receive-pack=\"%s\" -c 'git-receive-pack \"$@\"' --", env.GitShPath)

	pushArgs := []string{"push", receivePackArg, remoteURL, fmt.Sprintf("%s:%s", branch, branch)}
	if opts.Force {
		pushArgs = append(pushArgs, "--force")
	}

	if !s.Runner.Quiet {
		fmt.Printf("🚀 Pushing commits on branch %q to %s (Windows: %s)...\n", branch, node, psBarePath)
	}

	if _, pushErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", pushArgs...); pushErr != nil {
		return fmt.Errorf("git push to Windows node %s failed: %w", node, pushErr)
	}

	if opts.NoCheckout {
		if !s.Runner.Quiet {
			fmt.Println("ℹ️  --no-checkout specified: skipped remote workspace update.")
		}
		return nil
	}

	// 3. 探测远端工作区是否存在
	checkWorkDirCmd := fmt.Sprintf("powershell -NoProfile -Command \"Test-Path %s\"", psWorkDir)
	resWorkDir, _ := s.Runner.RunSSH(node, checkWorkDirCmd)
	if !strings.EqualFold(strings.TrimSpace(resWorkDir.Stdout), "True") {
		// 远端工作区不存在：冷启动自动 clone
		if !s.Runner.Quiet {
			fmt.Printf("📂 Remote workspace not found. Automatically cloning to %s on %s...\n", psWorkDir, node)
		}
		cloneCmd := fmt.Sprintf("powershell -NoProfile -Command \"New-Item -ItemType Directory -Force -Path (Split-Path %s); git clone -b %s %s %s; if ($LASTEXITCODE -eq 0) { git -C %s remote remove origin }\"", psWorkDir, branch, psBarePath, psWorkDir, psWorkDir)
		if _, cloneErr := s.Runner.RunSSH(node, cloneCmd); cloneErr != nil {
			return fmt.Errorf("failed to clone remote workspace on Windows node: %w", cloneErr)
		}
		// 容错兜底：确保 remote origin 被完全移除
		_, _ = s.Runner.RunSSH(node, fmt.Sprintf("powershell -NoProfile -Command \"git -C %s remote remove origin\"", psWorkDir))
		if !s.Runner.Quiet {
			fmt.Printf("✅ Remote workspace successfully cloned on %s at %s.\n", node, psWorkDir)
		}
		return nil
	}

	// 4. 远端工作区已存在：执行 Dirty 保护检测
	dirtyCheckCmd := fmt.Sprintf("powershell -NoProfile -Command \"cd %s; git status --porcelain\"", psWorkDir)
	statusRes, err := s.Runner.RunSSH(node, dirtyCheckCmd)
	if err == nil && len(strings.TrimSpace(statusRes.Stdout)) > 0 {
		fmt.Printf("\n⚠️  [DIRTY TREE PROTECTION] Remote workspace at %s on %s has uncommitted changes:\n", psWorkDir, node)
		lines := strings.Split(strings.TrimSpace(statusRes.Stdout), "\n")
		for _, line := range lines {
			fmt.Printf("   %s\n", line)
		}
		fmt.Println("\n💡 Notice: Latest commits are safely stored in remote bare repo.")
		fmt.Println("   Workspace update was aborted to prevent overwriting your remote uncommitted work.")
		return nil
	}

	// 5. 远端工作区 Clean：触发远端本地 fast-forward pull
	if !s.Runner.Quiet {
		fmt.Printf("🔄 Updating remote workspace at %s...\n", psWorkDir)
	}

	pullRemoteCmd := fmt.Sprintf("powershell -NoProfile -Command \"cd %s; git checkout %s; git pull --ff-only %s %s\"", psWorkDir, branch, psBarePath, branch)
	pullRes, pullErr := s.Runner.RunSSH(node, pullRemoteCmd)
	if pullErr != nil {
		return fmt.Errorf("failed to update remote workspace on Windows node %s (possible conflicts):\n%s\n%w", node, pullRes.Stderr, pullErr)
	}

	if !s.Runner.Quiet {
		fmt.Printf("✅ Successfully synchronized workspace to %s on Windows node %s.\n", psWorkDir, node)
	}
	return nil
}

// pushPOSIX 处理 Linux / macOS 目标节点的流转逻辑
func (s *Syncer) pushPOSIX(node, branch string, opts PushOptions) error {
	remoteBare := fmt.Sprintf("~/Works/.bare/%s.git", s.WS.RelPath)
	remoteWorkDir := fmt.Sprintf("~/Works/%s", s.WS.RelPath)

	// 1. 探测远端 Bare 库是否存在
	checkBareCmd := fmt.Sprintf("test -d %s", remoteBare)
	_, err := s.Runner.RunSSH(node, checkBareCmd)
	if err != nil {
		if !s.Runner.Quiet {
			fmt.Printf("📦 Initializing remote bare repository on %s at %s...\n", node, remoteBare)
		}
		initBareCmd := fmt.Sprintf("mkdir -p %s && git init --bare %s", remoteBare, remoteBare)
		if _, initErr := s.Runner.RunSSH(node, initBareCmd); initErr != nil {
			return fmt.Errorf("failed to initialize bare repo on %s: %w", node, initErr)
		}
	}

	// 2. 本地执行 git push 推入远端 Bare 仓库
	remoteURL := fmt.Sprintf("%s:%s", node, remoteBare)
	pushArgs := []string{"push", remoteURL, fmt.Sprintf("%s:%s", branch, branch)}
	if opts.Force {
		pushArgs = append(pushArgs, "--force")
	}

	if !s.Runner.Quiet {
		fmt.Printf("🚀 Pushing commits on branch %q to %s (%s)...\n", branch, node, remoteBare)
	}

	if _, pushErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", pushArgs...); pushErr != nil {
		return fmt.Errorf("git push to %s failed: %w", node, pushErr)
	}

	if opts.NoCheckout {
		if !s.Runner.Quiet {
			fmt.Println("ℹ️  --no-checkout specified: skipped remote workspace update.")
		}
		return nil
	}

	// 3. 探测远端工作区是否存在
	checkWorkDirCmd := fmt.Sprintf("test -d %s", remoteWorkDir)
	_, workDirErr := s.Runner.RunSSH(node, checkWorkDirCmd)
	if workDirErr != nil {
		if !s.Runner.Quiet {
			fmt.Printf("📂 Remote workspace not found. Automatically cloning to %s...\n", remoteWorkDir)
		}
		cloneCmd := fmt.Sprintf("mkdir -p $(dirname %s) && git clone -b %s %s %s && (git -C %s remote remove origin || true)", remoteWorkDir, branch, remoteBare, remoteWorkDir, remoteWorkDir)
		if _, cloneErr := s.Runner.RunSSH(node, cloneCmd); cloneErr != nil {
			return fmt.Errorf("failed to clone remote workspace: %w", cloneErr)
		}
		if !s.Runner.Quiet {
			fmt.Printf("✅ Remote workspace successfully cloned to %s on %s.\n", remoteWorkDir, node)
		}
		return nil
	}

	// 4. 远端工作区存在：执行 Dirty 树检测
	dirtyCheckCmd := fmt.Sprintf("cd %s && git status --porcelain", remoteWorkDir)
	statusRes, err := s.Runner.RunSSH(node, dirtyCheckCmd)
	if err == nil && len(strings.TrimSpace(statusRes.Stdout)) > 0 {
		fmt.Printf("\n⚠️  [DIRTY TREE PROTECTION] Remote workspace at %s on %s has uncommitted changes:\n", remoteWorkDir, node)
		lines := strings.Split(strings.TrimSpace(statusRes.Stdout), "\n")
		for _, line := range lines {
			fmt.Printf("   %s\n", line)
		}
		fmt.Println("\n💡 Notice: Latest commits are safely stored in remote bare repo.")
		fmt.Println("   Workspace update was aborted to prevent overwriting your remote uncommitted work.")
		return nil
	}

	// 5. 远端工作区 Clean：触发远端本地 fast-forward pull
	if !s.Runner.Quiet {
		fmt.Printf("🔄 Updating remote workspace at %s...\n", remoteWorkDir)
	}

	pullRemoteCmd := fmt.Sprintf("cd %s && git checkout %s && git pull --ff-only %s %s", remoteWorkDir, branch, remoteBare, branch)
	pullRes, pullErr := s.Runner.RunSSH(node, pullRemoteCmd)
	if pullErr != nil {
		return fmt.Errorf("failed to update remote workspace (possible conflicts):\n%s\n%w", pullRes.Stderr, pullErr)
	}

	if !s.Runner.Quiet {
		fmt.Printf("✅ Successfully synchronized workspace to %s on %s.\n", remoteWorkDir, node)
	}
	return nil
}

// Pull 从远端拉取已提交的变更并合并入本地镜像目录
func (s *Syncer) Pull(node string, opts PullOptions) error {
	// 若本地目录尚未建立 Git 仓库，执行冷启动原地克隆 (In-place clone)
	if !s.WS.IsGitRepo {
		return s.pullColdStartClone(node, opts)
	}

	branch := opts.Branch
	if branch == "" {
		branch = s.WS.Branch
	}

	// 1. 探测远端操作系统环境
	env, err := s.Runner.DetectNodeEnv(node)
	if err != nil {
		return fmt.Errorf("failed to detect remote node environment for %s: %w", node, err)
	}

	// 2. 将远端实际工作区中的最新提交同步到远端 Bare 仓库
	if err := s.syncRemoteWorkspaceToBare(node, branch, env); err != nil {
		return err
	}

	var fetchURL string
	fetchArgs := []string{"fetch"}

	if env.IsWindows {
		fetchURL = fmt.Sprintf("%s:C:/Works/.bare/%s.git", node, s.WS.RelPath)
		uploadPackArg := fmt.Sprintf("--upload-pack=\"%s\" -c 'git-upload-pack \"$@\"' --", env.GitShPath)
		fetchArgs = append(fetchArgs, uploadPackArg, fetchURL, branch)
	} else {
		fetchURL = fmt.Sprintf("%s:~/Works/.bare/%s.git", node, s.WS.RelPath)
		fetchArgs = append(fetchArgs, fetchURL, branch)
	}

	if !s.Runner.Quiet {
		fmt.Printf("📥 Fetching latest commits from %s (branch: %s)...\n", node, branch)
	}

	// 3. 本地拉取 FETCH_HEAD
	if _, fetchErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", fetchArgs...); fetchErr != nil {
		return fmt.Errorf("git fetch from %s failed: %w", node, fetchErr)
	}

	// 4. 本地合并
	var mergeArgs []string
	if opts.Rebase {
		mergeArgs = []string{"rebase", "FETCH_HEAD"}
	} else {
		mergeArgs = []string{"merge", "FETCH_HEAD"}
	}

	if !s.Runner.Quiet {
		fmt.Printf("🔄 Merging into local branch %q...\n", branch)
	}

	if mergeRes, mergeErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", mergeArgs...); mergeErr != nil {
		return fmt.Errorf("failed to merge incoming commits from %s into local workspace:\n%s\n%w", node, mergeRes.Stderr, mergeErr)
	}

	if !s.Runner.Quiet {
		fmt.Printf("✅ Local workspace successfully updated from %s.\n", node)
	}

	return nil
}

// pullColdStartClone 处理本地目录尚未建立 Git 仓库时的冷启动拉取逻辑 (就地克隆到当前目录)
func (s *Syncer) pullColdStartClone(node string, opts PullOptions) error {
	// 1. 本地目录非空检查 (Dirty / Non-empty Protection)
	if err := VerifyLocalDirCleanForClone(s.WS.RepoRoot); err != nil {
		return err
	}

	// 2. 探测远端操作系统环境
	env, err := s.Runner.DetectNodeEnv(node)
	if err != nil {
		return fmt.Errorf("failed to detect remote node environment for %s: %w", node, err)
	}

	// 3. 确定分支 (若用户未显式传入 -b，尝试探测远端活动分支)
	branch := opts.Branch
	if branch == "" {
		detectedBranch, _ := s.detectRemoteBranch(node, env)
		if detectedBranch != "" {
			branch = detectedBranch
		}
	}

	// 4. 将远端工作区最新提交同步到远端 Bare 仓库
	if err := s.syncRemoteWorkspaceToBare(node, branch, env); err != nil {
		return err
	}

	// 5. 构造克隆参数
	var fetchURL string
	var cloneArgs []string
	cloneArgs = append(cloneArgs, "clone")

	if env.IsWindows {
		fetchURL = fmt.Sprintf("%s:C:/Works/.bare/%s.git", node, s.WS.RelPath)
		uploadPackArg := fmt.Sprintf("--upload-pack=\"%s\" -c 'git-upload-pack \"$@\"' --", env.GitShPath)
		cloneArgs = append(cloneArgs, uploadPackArg)
	} else {
		fetchURL = fmt.Sprintf("%s:~/Works/.bare/%s.git", node, s.WS.RelPath)
	}

	if branch != "" {
		cloneArgs = append(cloneArgs, "-b", branch)
	}

	// 关键：末尾参数为 "."，表示就地克隆到当前工作区目录，绝不在下方嵌套创建同名子目录
	cloneArgs = append(cloneArgs, fetchURL, ".")

	if !s.Runner.Quiet {
		if branch != "" {
			fmt.Printf("📦 Initializing local workspace via in-place clone from %s (branch: %s)...\n", node, branch)
		} else {
			fmt.Printf("📦 Initializing local workspace via in-place clone from %s...\n", node)
		}
	}

	// 6. 执行本地克隆
	if cloneRes, cloneErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", cloneArgs...); cloneErr != nil {
		return fmt.Errorf("failed to clone remote workspace into %s:\n%s\n%w", s.WS.RepoRoot, cloneRes.Stderr, cloneErr)
	}

	// 移除自动生成的 origin remote，保持本地仓库 remote 状态干净
	_, _ = s.Runner.RunLocal(s.WS.RepoRoot, "git", "remote", "remove", "origin")

	// 7. 更新本地 workspace 状态
	s.WS.IsGitRepo = true
	if curBranch, err := workspace.GetCurrentBranch(s.WS.RepoRoot); err == nil && curBranch != "" {
		s.WS.Branch = curBranch
	}

	if !s.Runner.Quiet {
		fmt.Printf("✅ Local workspace successfully cloned and initialized at %s from %s.\n", s.WS.RepoRoot, node)
	}

	return nil
}

// VerifyLocalDirCleanForClone 检查目标克隆目录是否为空目录。
// 若包含良性系统杂质文件 (.DS_Store, Thumbs.db, .localized, desktop.ini) 会自动清理；
// 若包含任何其他非空用户文件或目录，主动拦截报错，避免破坏现有文件。
func VerifyLocalDirCleanForClone(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return os.MkdirAll(dir, 0755)
		}
		return fmt.Errorf("failed to inspect local directory %s: %w", dir, err)
	}

	var benignFiles []string
	var existingItems []string

	for _, entry := range entries {
		name := entry.Name()
		if isBenignSystemFile(name) {
			benignFiles = append(benignFiles, filepath.Join(dir, name))
		} else {
			if entry.IsDir() {
				existingItems = append(existingItems, name+"/")
			} else {
				existingItems = append(existingItems, name)
			}
		}
	}

	if len(existingItems) > 0 {
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("local workspace directory %q is not empty and is not managed by Git.\n", dir))
		sb.WriteString("Existing items detected:\n")
		for _, item := range existingItems {
			sb.WriteString(fmt.Sprintf("   - %s\n", item))
		}
		sb.WriteString("\n⚠️  Git clone requires an empty directory to avoid overwriting or corrupting existing files.\n")
		sb.WriteString("👉 Please backup, move, or remove existing files in this directory before pulling.")
		return errors.New(sb.String())
	}

	// 清理良性系统杂质文件，以便 git clone . 不会被阻断
	for _, bf := range benignFiles {
		_ = os.Remove(bf)
	}

	return nil
}

func isBenignSystemFile(name string) bool {
	switch strings.ToLower(name) {
	case ".ds_store", "thumbs.db", ".localized", "desktop.ini":
		return true
	default:
		return false
	}
}

// detectRemoteBranch 探测远端工作区或 Bare 库的当前活跃分支
func (s *Syncer) detectRemoteBranch(node string, env *runner.NodeEnv) (string, error) {
	if env.IsWindows {
		return s.detectRemoteBranchWindows(node)
	}
	return s.detectRemoteBranchPOSIX(node)
}

func (s *Syncer) detectRemoteBranchPOSIX(node string) (string, error) {
	remoteWorkDir := fmt.Sprintf("~/Works/%s", s.WS.RelPath)
	remoteBare := fmt.Sprintf("~/Works/.bare/%s.git", s.WS.RelPath)

	// 1. 尝试从远端工作区探测
	checkBranchCmd := fmt.Sprintf("test -d %s && cd %s && git branch --show-current", remoteWorkDir, remoteWorkDir)
	res, err := s.Runner.RunSSH(node, checkBranchCmd)
	if err == nil {
		b := strings.TrimSpace(res.Stdout)
		if b != "" {
			return b, nil
		}
	}

	// 2. 尝试从远端 Bare 库 HEAD 探测
	checkBareCmd := fmt.Sprintf("test -d %s && git --git-dir=%s symbolic-ref --short HEAD", remoteBare, remoteBare)
	resBare, errBare := s.Runner.RunSSH(node, checkBareCmd)
	if errBare == nil {
		b := strings.TrimSpace(resBare.Stdout)
		if b != "" {
			return b, nil
		}
	}

	return "", nil
}

func (s *Syncer) detectRemoteBranchWindows(node string) (string, error) {
	psWorkDir := fmt.Sprintf("C:/Works/%s", s.WS.RelPath)
	psBarePath := fmt.Sprintf("C:/Works/.bare/%s.git", s.WS.RelPath)

	// 1. 尝试从远端工作区探测
	checkBranchCmd := fmt.Sprintf("powershell -NoProfile -Command \"if (Test-Path '%s') { Set-Location '%s'; git branch --show-current }\"", psWorkDir, psWorkDir)
	res, err := s.Runner.RunSSH(node, checkBranchCmd)
	if err == nil {
		b := strings.TrimSpace(res.Stdout)
		if b != "" {
			return b, nil
		}
	}

	// 2. 尝试从远端 Bare 库 HEAD 探测
	checkBareCmd := fmt.Sprintf("powershell -NoProfile -Command \"if (Test-Path '%s') { git --git-dir='%s' symbolic-ref --short HEAD }\"", psBarePath, psBarePath)
	resBare, errBare := s.Runner.RunSSH(node, checkBareCmd)
	if errBare == nil {
		b := strings.TrimSpace(resBare.Stdout)
		if b != "" {
			return b, nil
		}
	}

	return "", nil
}

// syncRemoteWorkspaceToBare 在从远端拉取前，将远端工作区中的最新提交同步推送至远端 Bare 仓库
func (s *Syncer) syncRemoteWorkspaceToBare(node, branch string, env *runner.NodeEnv) error {
	if env.IsWindows {
		return s.syncRemoteWorkspaceToBareWindows(node, branch)
	}
	return s.syncRemoteWorkspaceToBarePOSIX(node, branch)
}

func (s *Syncer) syncRemoteWorkspaceToBarePOSIX(node, branch string) error {
	remoteBare := fmt.Sprintf("~/Works/.bare/%s.git", s.WS.RelPath)
	remoteWorkDir := fmt.Sprintf("~/Works/%s", s.WS.RelPath)

	// 1. 检查远端工作区是否存在
	checkWorkDirCmd := fmt.Sprintf("test -d %s", remoteWorkDir)
	if _, err := s.Runner.RunSSH(node, checkWorkDirCmd); err == nil {
		// 远端工作区存在：检测是否有未提交变更，给予友情提示
		dirtyCheckCmd := fmt.Sprintf("cd %s && git status --porcelain", remoteWorkDir)
		if statusRes, statusErr := s.Runner.RunSSH(node, dirtyCheckCmd); statusErr == nil && len(strings.TrimSpace(statusRes.Stdout)) > 0 {
			if !s.Runner.Quiet {
				fmt.Printf("ℹ️  Note: Remote workspace on %s has uncommitted changes (only committed changes will be pulled).\n", node)
			}
		}

		if !s.Runner.Quiet {
			fmt.Printf("📤 Syncing commits from remote workspace on %s to bare repository...\n", node)
		}

		// 确保 bare 目录存在并初始化（若缺失），然后将工作区当前分支提交推送到 bare 仓库
		var pushRef string
		if branch != "" {
			pushRef = " " + branch
		}
		pushCmd := fmt.Sprintf("mkdir -p %s && [ ! -d %s/objects ] && git init --bare %s; cd %s && git push %s%s",
			remoteBare, remoteBare, remoteBare, remoteWorkDir, remoteBare, pushRef)
		if pushRes, pushErr := s.Runner.RunSSH(node, pushCmd); pushErr != nil {
			errStr := strings.TrimSpace(pushRes.Stderr + " " + pushRes.Stdout)
			if strings.Contains(errStr, "src refspec") || strings.Contains(errStr, "unknown revision") {
				if !s.Runner.Quiet {
					fmt.Printf("⚠️  Branch %q not found in remote workspace on %s; checking bare repository...\n", branch, node)
				}
				return nil
			}
			return fmt.Errorf("failed to sync remote workspace commits to bare repository on %s:\n%s\n%w", node, pushRes.Stderr, pushErr)
		}
		return nil
	}

	// 远端工作区不存在，检查 Bare 仓库是否存在
	checkBareCmd := fmt.Sprintf("test -d %s", remoteBare)
	if _, bareErr := s.Runner.RunSSH(node, checkBareCmd); bareErr != nil {
		return fmt.Errorf("remote repository not found on %s (neither workspace at %s nor bare repo at %s exists)", node, remoteWorkDir, remoteBare)
	}

	return nil
}

func (s *Syncer) syncRemoteWorkspaceToBareWindows(node, branch string) error {
	relPath := s.WS.RelPath
	psBarePath := fmt.Sprintf("C:/Works/.bare/%s.git", relPath)
	psWorkDir := fmt.Sprintf("C:/Works/%s", relPath)

	// 1. 检查远端工作区是否存在
	checkWorkDirCmd := fmt.Sprintf("powershell -NoProfile -Command \"Test-Path '%s'\"", psWorkDir)
	resWorkDir, _ := s.Runner.RunSSH(node, checkWorkDirCmd)
	if strings.EqualFold(strings.TrimSpace(resWorkDir.Stdout), "True") {
		// 远端工作区存在：检测未提交变更
		dirtyCheckCmd := fmt.Sprintf("powershell -NoProfile -Command \"cd '%s'; git status --porcelain\"", psWorkDir)
		if statusRes, statusErr := s.Runner.RunSSH(node, dirtyCheckCmd); statusErr == nil && len(strings.TrimSpace(statusRes.Stdout)) > 0 {
			if !s.Runner.Quiet {
				fmt.Printf("ℹ️  Note: Remote workspace on %s has uncommitted changes (only committed changes will be pulled).\n", node)
			}
		}

		if !s.Runner.Quiet {
			fmt.Printf("📤 Syncing commits from remote workspace on %s to bare repository...\n", node)
		}

		// 确保 bare 目录存在并初始化（若缺失），然后将工作区当前分支提交推送到 bare 仓库
		var pushRef string
		if branch != "" {
			pushRef = " " + branch
		}
		pushCmd := fmt.Sprintf("powershell -NoProfile -Command \"if (-not (Test-Path '%s')) { New-Item -ItemType Directory -Force -Path '%s' | Out-Null; git init --bare '%s' | Out-Null }; Set-Location '%s'; git push '%s'%s\"",
			psBarePath, psBarePath, psBarePath, psWorkDir, psBarePath, pushRef)
		if pushRes, pushErr := s.Runner.RunSSH(node, pushCmd); pushErr != nil {
			errStr := strings.TrimSpace(pushRes.Stderr + " " + pushRes.Stdout)
			if strings.Contains(errStr, "src refspec") || strings.Contains(errStr, "unknown revision") {
				if !s.Runner.Quiet {
					fmt.Printf("⚠️  Branch %q not found in remote workspace on %s; checking bare repository...\n", branch, node)
				}
				return nil
			}
			return fmt.Errorf("failed to sync remote workspace commits to bare repository on Windows node %s:\n%s\n%w", node, pushRes.Stderr, pushErr)
		}
		return nil
	}

	// 远端工作区不存在，检查 Bare 仓库是否存在
	checkBareCmd := fmt.Sprintf("powershell -NoProfile -Command \"Test-Path '%s'\"", psBarePath)
	resBare, _ := s.Runner.RunSSH(node, checkBareCmd)
	if !strings.EqualFold(strings.TrimSpace(resBare.Stdout), "True") {
		return fmt.Errorf("remote repository not found on Windows node %s (neither workspace at %s nor bare repo at %s exists)", node, psWorkDir, psBarePath)
	}

	return nil
}
