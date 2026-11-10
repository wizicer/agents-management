package syncer

import (
	"fmt"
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
		cloneCmd := fmt.Sprintf("powershell -NoProfile -Command \"New-Item -ItemType Directory -Force -Path (Split-Path %s); git clone -b %s %s %s\"", psWorkDir, branch, psBarePath, psWorkDir)
		if _, cloneErr := s.Runner.RunSSH(node, cloneCmd); cloneErr != nil {
			return fmt.Errorf("failed to clone remote workspace on Windows node: %w", cloneErr)
		}
		if !s.Runner.Quiet {
			fmt.Printf("✅ Remote workspace successfully cloned on %s at %s.\n", node, psWorkDir)
		}
		return nil
	}

	// 4. 远端工作区已存在：执行 Dirty 保护检测
	dirtyCheckCmd := fmt.Sprintf("powershell -NoProfile -Command \"cd %s; git status --porcelain\"", psWorkDir)
	statusRes, err := s.Runner.RunSSH(node, dirtyCheckCmd)
	if err == nil && len(strings.TrimSpace(statusRes.Stdout)) > 0 {
		fmt.Printf("\n⚠️  [DIRTY TREE PROTECTION] Remote Windows workspace at %s on %s has uncommitted changes:\n", psWorkDir, node)
		lines := strings.Split(strings.TrimSpace(statusRes.Stdout), "\n")
		for _, line := range lines {
			fmt.Printf("   %s\n", line)
		}
		fmt.Println("\n💡 Notice: Latest commits are safely stored in remote bare repo.")
		fmt.Println("   Workspace update was aborted to prevent overwriting your remote uncommitted work.")
		return nil
	}

	// 5. 远端工作区 Clean：触发远端本地拉取更新
	if !s.Runner.Quiet {
		fmt.Printf("🔄 Updating remote Windows workspace at %s...\n", psWorkDir)
	}

	pullRemoteCmd := fmt.Sprintf("powershell -NoProfile -Command \"cd %s; git checkout %s; git pull --ff-only %s %s\"", psWorkDir, branch, psBarePath, branch)
	pullRes, pullErr := s.Runner.RunSSH(node, pullRemoteCmd)
	if pullErr != nil {
		return fmt.Errorf("failed to update remote workspace on Windows node:\n%s\n%w", pullRes.Stderr, pullErr)
	}

	if !s.Runner.Quiet {
		fmt.Printf("✅ Successfully synchronized workspace to %s on %s.\n", psWorkDir, node)
	}
	return nil
}

// pushPOSIX 处理 Linux / macOS 目标节点的流转逻辑
func (s *Syncer) pushPOSIX(node, branch string, opts PushOptions) error {
	remoteBare := fmt.Sprintf("~/Works/.bare/%s.git", s.WS.RelPath)
	remoteWorkDir := fmt.Sprintf("~/Works/%s", s.WS.RelPath)

	// 1. 探测远端 Bare 仓库是否存在，若不存在则冷启动自动创建
	checkBareCmd := fmt.Sprintf("test -d %s", remoteBare)
	_, err := s.Runner.RunSSH(node, checkBareCmd)
	if err != nil {
		if !s.Runner.Quiet {
			fmt.Printf("📦 Initializing remote bare repository at %s on %s...\n", remoteBare, node)
		}
		initBareCmd := fmt.Sprintf("mkdir -p %s && git init --bare %s", remoteBare, remoteBare)
		if _, initErr := s.Runner.RunSSH(node, initBareCmd); initErr != nil {
			return fmt.Errorf("failed to initialize remote bare repo: %w", initErr)
		}
	}

	// 2. 本地执行 git push 推入远端 Bare 仓库 (采用 scp 格式 node:~/Works/... 获得最高 POSIX 兼容性)
	pushRemoteURL := fmt.Sprintf("%s:~/Works/.bare/%s.git", node, s.WS.RelPath)
	pushArgs := []string{"push", pushRemoteURL, fmt.Sprintf("%s:%s", branch, branch)}
	if opts.Force {
		pushArgs = append(pushArgs, "--force")
	}

	if !s.Runner.Quiet {
		fmt.Printf("🚀 Pushing commits on branch %q to %s:%s...\n", branch, node, remoteBare)
	}

	if _, pushErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", pushArgs...); pushErr != nil {
		return fmt.Errorf("git push failed: %w", pushErr)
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
		cloneCmd := fmt.Sprintf("mkdir -p $(dirname %s) && git clone -b %s %s %s", remoteWorkDir, branch, remoteBare, remoteWorkDir)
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
		pushCmd := fmt.Sprintf("mkdir -p %s && [ ! -d %s/objects ] && git init --bare %s; cd %s && git push %s %s",
			remoteBare, remoteBare, remoteBare, remoteWorkDir, remoteBare, branch)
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
		pushCmd := fmt.Sprintf("powershell -NoProfile -Command \"if (-not (Test-Path '%s')) { New-Item -ItemType Directory -Force -Path '%s' | Out-Null; git init --bare '%s' | Out-Null }; Set-Location '%s'; git push '%s' %s\"",
			psBarePath, psBarePath, psBarePath, psWorkDir, psBarePath, branch)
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
